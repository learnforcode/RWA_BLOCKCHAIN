package solana

import (
	"encoding/binary"
	"fmt"

	"github.com/google/uuid"
)

func parseNonceBlockhash(data []byte) (string, error) {
	if len(data) < nonceAccountDataLen {
		return "", fmt.Errorf("nonce account data too short")
	}
	version := binary.LittleEndian.Uint32(data[0:4])
	state := binary.LittleEndian.Uint32(data[4:8])
	if version != 1 || state != 1 {
		return "", fmt.Errorf("nonce account is not initialized")
	}
	var hash [32]byte
	copy(hash[:], data[40:72])
	return encodeHash(hash), nil
}

func parseSettlementRecord(data []byte) (recordFields, error) {
	if len(data) != settlementRecordLen {
		return recordFields{}, fmt.Errorf("settlement pda length %d", len(data))
	}
	var id uuid.UUID
	copy(id[:], data[0:16])
	var mint, source, dest [32]byte
	copy(mint[:], data[16:48])
	copy(source[:], data[48:80])
	copy(dest[:], data[80:112])
	return recordFields{
		ID:          id,
		Mint:        encodePubkey(mint),
		Source:      encodePubkey(source),
		Destination: encodePubkey(dest),
		AmountRaw:   binary.LittleEndian.Uint64(data[112:120]),
		Slot:        binary.LittleEndian.Uint64(data[120:128]),
	}, nil
}

type recordFields struct {
	ID          uuid.UUID
	Mint        string
	Source      string
	Destination string
	AmountRaw   uint64
	Slot        uint64
}
