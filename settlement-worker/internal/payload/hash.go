package payload

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"encoding/hex"
	"errors"

	"github.com/google/uuid"
	"github.com/mr-tron/base58"
)

// ErrInvalidPubkey means a mint, token account, or nonce is not a 32-byte key.
var ErrInvalidPubkey = errors.New("invalid pubkey")

// Hash is SHA-256(settlement_id || mint || source || destination || amount_raw).
// trade-api writes this value. Nonce is excluded.
func Hash(id uuid.UUID, mint, source, destination string, amountRaw uint64) ([]byte, error) {
	return digest(id, mint, source, destination, amountRaw, "")
}

// SignedHash is SHA-256(settlement_id || mint || source || destination || amount_raw || nonce_account).
// Encoding matches signer: UUID 16 bytes, pubkey 32 bytes, amount_raw little-endian uint64.
func SignedHash(id uuid.UUID, mint, source, destination string, amountRaw uint64, nonce string) ([]byte, error) {
	if nonce == "" {
		return nil, ErrInvalidPubkey
	}
	return digest(id, mint, source, destination, amountRaw, nonce)
}

func digest(id uuid.UUID, mint, source, destination string, amountRaw uint64, nonce string) ([]byte, error) {
	mintB, err := Pubkey(mint)
	if err != nil {
		return nil, err
	}
	sourceB, err := Pubkey(source)
	if err != nil {
		return nil, err
	}
	destB, err := Pubkey(destination)
	if err != nil {
		return nil, err
	}
	var amount [8]byte
	binary.LittleEndian.PutUint64(amount[:], amountRaw)

	h := sha256.New()
	_, _ = h.Write(id[:])
	_, _ = h.Write(mintB)
	_, _ = h.Write(sourceB)
	_, _ = h.Write(destB)
	_, _ = h.Write(amount[:])
	if nonce != "" {
		nonceB, err := Pubkey(nonce)
		if err != nil {
			return nil, err
		}
		_, _ = h.Write(nonceB)
	}
	return h.Sum(nil), nil
}

// Hex encodes a digest for the signer request.
func Hex(sum []byte) string {
	return hex.EncodeToString(sum)
}

// Equal compares two digests in constant time.
func Equal(left, right []byte) bool {
	return len(left) == len(right) && subtle.ConstantTimeCompare(left, right) == 1
}

// Pubkey decodes a base58 Solana public key.
func Pubkey(s string) ([]byte, error) {
	b, err := base58.Decode(s)
	if err != nil || len(b) != 32 {
		return nil, ErrInvalidPubkey
	}
	return b, nil
}
