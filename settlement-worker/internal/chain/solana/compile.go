package solana

import (
	"bytes"
	"fmt"
	"sort"

	"github.com/google/uuid"
)

type accountMeta struct {
	Key      string
	Signer   bool
	Writable bool
}

type instruction struct {
	ProgramID string
	Accounts  []accountMeta
	Data      []byte
}

func compileLegacy(payer string, ixs []instruction, recentBlockhash string) (legacyMessage, error) {
	type flags struct {
		signer   bool
		writable bool
	}
	order := make([]string, 0)
	seen := map[string]flags{}
	add := func(key string, signer, writable bool) {
		cur, ok := seen[key]
		if !ok {
			order = append(order, key)
			seen[key] = flags{signer: signer, writable: writable}
			return
		}
		cur.signer = cur.signer || signer
		cur.writable = cur.writable || writable
		seen[key] = cur
	}
	add(payer, true, true)
	for _, ix := range ixs {
		for _, acc := range ix.Accounts {
			add(acc.Key, acc.Signer, acc.Writable)
		}
		add(ix.ProgramID, false, false)
	}

	var writableSigners, readonlySigners, writableUnsigned, readonlyUnsigned []string
	for _, key := range order {
		f := seen[key]
		switch {
		case f.signer && f.writable:
			writableSigners = append(writableSigners, key)
		case f.signer:
			readonlySigners = append(readonlySigners, key)
		case f.writable:
			writableUnsigned = append(writableUnsigned, key)
		default:
			readonlyUnsigned = append(readonlyUnsigned, key)
		}
	}
	sortKeys(writableSigners)
	sortKeys(readonlySigners)
	sortKeys(writableUnsigned)
	sortKeys(readonlyUnsigned)
	writableSigners = moveFront(writableSigners, payer)
	if len(writableSigners) == 0 || writableSigners[0] != payer {
		return legacyMessage{}, fmt.Errorf("fee payer must be the first writable signer")
	}
	keys := append(append(append(writableSigners, readonlySigners...), writableUnsigned...), readonlyUnsigned...)
	index := map[string]uint8{}
	accountKeys := make([][32]byte, len(keys))
	for i, key := range keys {
		pk, err := decodePubkey(key)
		if err != nil {
			return legacyMessage{}, err
		}
		accountKeys[i] = pk
		index[key] = uint8(i)
	}
	bh, err := decodeHash(recentBlockhash)
	if err != nil {
		return legacyMessage{}, err
	}
	compiled := make([]compiledIx, len(ixs))
	for i, ix := range ixs {
		prog, ok := index[ix.ProgramID]
		if !ok {
			return legacyMessage{}, fmt.Errorf("missing program %s", ix.ProgramID)
		}
		accs := make([]uint8, len(ix.Accounts))
		for j, acc := range ix.Accounts {
			idx, ok := index[acc.Key]
			if !ok {
				return legacyMessage{}, fmt.Errorf("missing account %s", acc.Key)
			}
			accs[j] = idx
		}
		compiled[i] = compiledIx{ProgramIDIndex: prog, Accounts: accs, Data: ix.Data}
	}
	return legacyMessage{
		NumRequiredSignatures:       uint8(len(writableSigners) + len(readonlySigners)),
		NumReadonlySignedAccounts:   uint8(len(readonlySigners)),
		NumReadonlyUnsignedAccounts: uint8(len(readonlyUnsigned)),
		AccountKeys:                 accountKeys,
		RecentBlockhash:             bh,
		Instructions:                compiled,
	}, nil
}

func sortKeys(keys []string) {
	sort.Slice(keys, func(i, j int) bool {
		a, _ := decodePubkey(keys[i])
		b, _ := decodePubkey(keys[j])
		return bytes.Compare(a[:], b[:]) < 0
	})
}

func moveFront(keys []string, payer string) []string {
	out := make([]string, 0, len(keys))
	out = append(out, payer)
	for _, key := range keys {
		if key != payer {
			out = append(out, key)
		}
	}
	return out
}

func advanceNonceIx(nonce, authority string) instruction {
	return instruction{
		ProgramID: SystemProgramID,
		Accounts: []accountMeta{
			{Key: nonce, Writable: true},
			{Key: RecentBlockhashesSysvarID},
			{Key: authority, Signer: true},
		},
		Data: encodeAdvanceNonce(),
	}
}

func encodeAdvanceNonce() []byte {
	// SystemInstruction::AdvanceNonceAccount is variant 4 in bincode (u32 LE).
	return []byte{4, 0, 0, 0}
}

func createATAIx(payer, ata, owner, mint, tokenProgram string) instruction {
	return instruction{
		ProgramID: AssociatedTokenProgramID,
		Accounts: []accountMeta{
			{Key: payer, Signer: true, Writable: true},
			{Key: ata, Writable: true},
			{Key: owner},
			{Key: mint},
			{Key: SystemProgramID},
			{Key: tokenProgram},
		},
		Data: []byte{1}, // CreateIdempotent
	}
}

func settleIx(programID, payer, authority, source, dest, mint, pda, tokenProgram string, settlementID uuid.UUID, amount uint64) instruction {
	data := make([]byte, 24)
	copy(data[:16], settlementID[:])
	for i := 0; i < 8; i++ {
		data[16+i] = byte(amount >> (8 * i))
	}
	return instruction{
		ProgramID: programID,
		Accounts: []accountMeta{
			{Key: payer, Signer: true, Writable: true},
			{Key: authority, Signer: true},
			{Key: source, Writable: true},
			{Key: dest, Writable: true},
			{Key: mint},
			{Key: pda, Writable: true},
			{Key: tokenProgram},
			{Key: SystemProgramID},
		},
		Data: data,
	}
}
