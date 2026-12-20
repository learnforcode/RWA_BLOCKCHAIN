package solana

import (
	"fmt"

	"github.com/mr-tron/base58"
)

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

func encodeHash(h [32]byte) string {
	return base58.Encode(h[:])
}
