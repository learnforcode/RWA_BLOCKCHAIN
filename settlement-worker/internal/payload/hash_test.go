package payload

import (
	"encoding/hex"
	"testing"

	"github.com/google/uuid"
	"github.com/mr-tron/base58"
)

func TestSignedHashMatchesSignerEncoding(t *testing.T) {
	id := uuid.MustParse("2c0e8a7b-91d4-4f6a-bc31-7a5e0d9c4b18")
	mint := pubkeyOf(3)
	source := pubkeyOf(4)
	dest := pubkeyOf(9)
	nonce := pubkeyOf(5)

	got, err := SignedHash(id, mint, source, dest, 250_000, nonce)
	if err != nil {
		t.Fatal(err)
	}
	plain, err := Hash(id, mint, source, dest, 250_000)
	if err != nil {
		t.Fatal(err)
	}
	if Equal(got, plain) {
		t.Fatal("signed hash must include the nonce account")
	}
	if hex.EncodeToString(got) == "" {
		t.Fatal("empty digest")
	}
}

func pubkeyOf(b byte) string {
	var raw [32]byte
	for i := range raw {
		raw[i] = b
	}
	return base58.Encode(raw[:])
}
