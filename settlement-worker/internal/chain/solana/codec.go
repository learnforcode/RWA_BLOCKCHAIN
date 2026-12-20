package solana

import (
	"fmt"

	"github.com/mr-tron/base58"
)

// compiled instruction used by the Solana wire format.
type compiledIx struct {
	ProgramIDIndex uint8
	Accounts       []uint8
	Data           []byte
}

type legacyMessage struct {
	NumRequiredSignatures       uint8
	NumReadonlySignedAccounts   uint8
	NumReadonlyUnsignedAccounts uint8
	AccountKeys                 [][32]byte
	RecentBlockhash             [32]byte
	Instructions                []compiledIx
}

type versionedTx struct {
	Signatures [][64]byte
	Message    legacyMessage
}

func decodePubkey(s string) ([32]byte, error) {
	var out [32]byte
	b, err := base58.Decode(s)
	if err != nil || len(b) != 32 {
		return out, fmt.Errorf("invalid pubkey %q", s)
	}
	copy(out[:], b)
	return out, nil
}

func encodePubkey(k [32]byte) string {
	return base58.Encode(k[:])
}

func decodeHash(s string) ([32]byte, error) {
	var out [32]byte
	b, err := base58.Decode(s)
	if err != nil || len(b) != 32 {
		return out, fmt.Errorf("invalid hash %q", s)
	}
	copy(out[:], b)
	return out, nil
}

func encodeHash(h [32]byte) string {
	return base58.Encode(h[:])
}

// EncodeBincode serializes a legacy transaction the way signer does.
// For legacy messages this is the Solana wire format.
func encodeBincode(tx versionedTx) []byte {
	return encodeWire(tx)
}

// DecodeBincode parses a signer transaction.
func decodeBincode(raw []byte) (versionedTx, error) {
	r := reader{buf: raw}
	n, err := r.compact()
	if err != nil {
		return versionedTx{}, err
	}
	tx := versionedTx{Signatures: make([][64]byte, n)}
	for i := range tx.Signatures {
		sig, err := r.take(64)
		if err != nil {
			return versionedTx{}, err
		}
		copy(tx.Signatures[i][:], sig)
	}
	hdr, err := r.take(3)
	if err != nil {
		return versionedTx{}, err
	}
	if hdr[0]&0x80 != 0 {
		return versionedTx{}, fmt.Errorf("only legacy messages are supported")
	}
	tx.Message.NumRequiredSignatures = hdr[0]
	tx.Message.NumReadonlySignedAccounts = hdr[1]
	tx.Message.NumReadonlyUnsignedAccounts = hdr[2]
	keyCount, err := r.compact()
	if err != nil {
		return versionedTx{}, err
	}
	tx.Message.AccountKeys = make([][32]byte, keyCount)
	for i := range tx.Message.AccountKeys {
		key, err := r.take(32)
		if err != nil {
			return versionedTx{}, err
		}
		copy(tx.Message.AccountKeys[i][:], key)
	}
	bh, err := r.take(32)
	if err != nil {
		return versionedTx{}, err
	}
	copy(tx.Message.RecentBlockhash[:], bh)
	ixCount, err := r.compact()
	if err != nil {
		return versionedTx{}, err
	}
	tx.Message.Instructions = make([]compiledIx, ixCount)
	for i := range tx.Message.Instructions {
		prog, err := r.take(1)
		if err != nil {
			return versionedTx{}, err
		}
		accN, err := r.compact()
		if err != nil {
			return versionedTx{}, err
		}
		accs, err := r.take(accN)
		if err != nil {
			return versionedTx{}, err
		}
		dataN, err := r.compact()
		if err != nil {
			return versionedTx{}, err
		}
		data, err := r.take(dataN)
		if err != nil {
			return versionedTx{}, err
		}
		tx.Message.Instructions[i] = compiledIx{
			ProgramIDIndex: prog[0],
			Accounts:       append([]byte(nil), accs...),
			Data:           append([]byte(nil), data...),
		}
	}
	if r.off != len(r.buf) {
		return versionedTx{}, fmt.Errorf("trailing transaction bytes")
	}
	if int(tx.Message.NumRequiredSignatures) != len(tx.Signatures) {
		return versionedTx{}, fmt.Errorf("signature count mismatch")
	}
	return tx, nil
}

// EncodeWire serializes the transaction for sendTransaction.
func encodeWire(tx versionedTx) []byte {
	var b []byte
	b = appendCompact(b, len(tx.Signatures))
	for _, sig := range tx.Signatures {
		b = append(b, sig[:]...)
	}
	b = append(b, tx.Message.NumRequiredSignatures, tx.Message.NumReadonlySignedAccounts, tx.Message.NumReadonlyUnsignedAccounts)
	b = appendCompact(b, len(tx.Message.AccountKeys))
	for _, key := range tx.Message.AccountKeys {
		b = append(b, key[:]...)
	}
	b = append(b, tx.Message.RecentBlockhash[:]...)
	b = appendCompact(b, len(tx.Message.Instructions))
	for _, ix := range tx.Message.Instructions {
		b = append(b, ix.ProgramIDIndex)
		b = appendCompact(b, len(ix.Accounts))
		b = append(b, ix.Accounts...)
		b = appendCompact(b, len(ix.Data))
		b = append(b, ix.Data...)
	}
	return b
}

func firstSignature(tx versionedTx) string {
	if len(tx.Signatures) == 0 {
		return ""
	}
	return base58.Encode(tx.Signatures[0][:])
}

func unsignedSignatures(n int) [][64]byte {
	return make([][64]byte, n)
}

func appendCompact(b []byte, n int) []byte {
	for {
		elem := byte(n & 0x7f)
		n >>= 7
		if n == 0 {
			return append(b, elem)
		}
		b = append(b, elem|0x80)
	}
}

type reader struct {
	buf []byte
	off int
}

func (r *reader) take(n int) ([]byte, error) {
	if n < 0 || r.off+n > len(r.buf) {
		return nil, fmt.Errorf("truncated transaction")
	}
	out := r.buf[r.off : r.off+n]
	r.off += n
	return out, nil
}

func (r *reader) compact() (int, error) {
	var n int
	for i := 0; i < 3; i++ {
		b, err := r.take(1)
		if err != nil {
			return 0, err
		}
		n |= int(b[0]&0x7f) << (7 * i)
		if b[0]&0x80 == 0 {
			return n, nil
		}
	}
	return 0, fmt.Errorf("invalid compact length")
}
