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

func parseTokenAmount(data []byte) (uint64, error) {
	if len(data) < tokenAccountMinLen {
		return 0, fmt.Errorf("token account data too short")
	}
	return binary.LittleEndian.Uint64(data[64:72]), nil
}

func parseTokenMint(data []byte) (string, error) {
	if len(data) < 32 {
		return "", fmt.Errorf("token account data too short")
	}
	var mint [32]byte
	copy(mint[:], data[0:32])
	return encodePubkey(mint), nil
}

func parseTokenOwner(data []byte) (string, error) {
	if len(data) < 64 {
		return "", fmt.Errorf("token account data too short")
	}
	var owner [32]byte
	copy(owner[:], data[32:64])
	return encodePubkey(owner), nil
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
