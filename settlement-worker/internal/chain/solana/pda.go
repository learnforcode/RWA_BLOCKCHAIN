package solana

import (
	"crypto/sha256"
	"fmt"

	"filippo.io/edwards25519"
	"github.com/google/uuid"
)

const pdaMarker = "ProgramDerivedAddress"

// FindProgramAddress derives a Solana PDA. The hash must not land on the ed25519 curve.
func FindProgramAddress(seeds [][]byte, programID string) (string, uint8, error) {
	prog, err := decodePubkey(programID)
	if err != nil {
		return "", 0, err
	}
	for bump := 255; bump >= 0; bump-- {
		h := sha256.New()
		for _, seed := range seeds {
			if len(seed) > 32 {
				return "", 0, fmt.Errorf("seed longer than 32 bytes")
			}
			_, _ = h.Write(seed)
		}
		_, _ = h.Write([]byte{byte(bump)})
		_, _ = h.Write(prog[:])
		_, _ = h.Write([]byte(pdaMarker))
		sum := h.Sum(nil)
		if !onCurve(sum) {
			var key [32]byte
			copy(key[:], sum)
			return encodePubkey(key), uint8(bump), nil
		}
		if bump == 0 {
			break
		}
	}
	return "", 0, fmt.Errorf("unable to find program address")
}

func SettlementPDA(programID string, id uuid.UUID) (string, error) {
	addr, _, err := FindProgramAddress([][]byte{[]byte(settlementSeed), id[:]}, programID)
	return addr, err
}

func AssociatedTokenAddress(owner, mint, tokenProgram string) (string, error) {
	ownerB, err := decodePubkey(owner)
	if err != nil {
		return "", err
	}
	mintB, err := decodePubkey(mint)
	if err != nil {
		return "", err
	}
	progB, err := decodePubkey(tokenProgram)
	if err != nil {
		return "", err
	}
	addr, _, err := FindProgramAddress([][]byte{ownerB[:], progB[:], mintB[:]}, AssociatedTokenProgramID)
	return addr, err
}

func onCurve(b []byte) bool {
	_, err := new(edwards25519.Point).SetBytes(b)
	return err == nil
}
