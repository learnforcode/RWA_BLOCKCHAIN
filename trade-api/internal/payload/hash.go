package payload

import (
	"crypto/sha256"
	"encoding/binary"
	"errors"

	"github.com/google/uuid"
	"github.com/mr-tron/base58"
)

// ErrInvalidPubkey means a configured mint or token account is not a 32-byte key.
var ErrInvalidPubkey = errors.New("invalid pubkey")

// Hash is SHA-256(settlement_id || mint || source || destination || amount_raw).
// Nonce is not included. Encoding matches signer: UUID 16 bytes, pubkey 32 bytes,
// amount_raw as a little-endian uint64.
func Hash(id uuid.UUID, mint, source, destination string, amountRaw uint64) ([]byte, error) {
	mintB, err := pubkey(mint)
	if err != nil {
		return nil, err
	}
	sourceB, err := pubkey(source)
	if err != nil {
		return nil, err
	}
	destB, err := pubkey(destination)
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
	return h.Sum(nil), nil
}

func pubkey(s string) ([]byte, error) {
	b, err := base58.Decode(s)
	if err != nil || len(b) != 32 {
		return nil, ErrInvalidPubkey
	}
	return b, nil
}
