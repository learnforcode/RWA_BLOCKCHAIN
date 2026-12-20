package solana

import (
	"encoding/json"
	"fmt"

	"github.com/mr-tron/base58"
)

// Block is a finalized slot and the transactions it contains.
type Block struct {
	Slot         uint64
	Skipped      bool
	Transactions []Transaction
}

// Transaction is the subset of getTransaction/getBlock used by the indexer.
type Transaction struct {
	Signature    string
	Slot         uint64
	Success      bool
	Err          any
	AccountKeys  []string
	Instructions []Instruction
	Inner        []Instruction
	Logs         []string
}

// Instruction is a compiled instruction with resolved program id when possible.
type Instruction struct {
	ProgramID string
	Accounts  []string
	Data      []byte
}

type rawBlock struct {
	Transactions []rawTxEnvelope `json:"transactions"`
}

type rawTxEnvelope struct {
	Slot        uint64          `json:"slot"`
	Transaction json.RawMessage `json:"transaction"`
	Meta        *rawMeta        `json:"meta"`
}

type rawMeta struct {
	Err               any        `json:"err"`
	LogMessages       []string   `json:"logMessages"`
	InnerInstructions []rawInner `json:"innerInstructions"`
	LoadedAddresses   *rawLoaded `json:"loadedAddresses"`
}

type rawLoaded struct {
	Writable []string `json:"writable"`
	Readonly []string `json:"readonly"`
}

type rawInner struct {
	Index        int              `json:"index"`
	Instructions []rawInstruction `json:"instructions"`
}

type rawTxBody struct {
	Signatures []string   `json:"signatures"`
	Message    rawMessage `json:"message"`
}

type rawMessage struct {
	AccountKeys  json.RawMessage  `json:"accountKeys"`
	Instructions []rawInstruction `json:"instructions"`
}

type rawInstruction struct {
	ProgramIDIndex int             `json:"programIdIndex"`
	Accounts       json.RawMessage `json:"accounts"`
	Data           string          `json:"data"`
	ProgramID      string          `json:"programId"`
}

func decodeTx(item rawTxEnvelope, slot uint64) (Transaction, error) {
	var body rawTxBody
	if err := json.Unmarshal(item.Transaction, &body); err != nil {
		return Transaction{}, fmt.Errorf("decode transaction: %w", err)
	}
	keys, err := decodeAccountKeys(body.Message.AccountKeys)
	if err != nil {
		return Transaction{}, err
	}
	if item.Meta != nil && item.Meta.LoadedAddresses != nil {
		keys = append(keys, item.Meta.LoadedAddresses.Writable...)
		keys = append(keys, item.Meta.LoadedAddresses.Readonly...)
	}
	sig := ""
	if len(body.Signatures) > 0 {
		sig = body.Signatures[0]
	}
	tx := Transaction{
		Signature:   sig,
		Slot:        slot,
		Success:     item.Meta == nil || item.Meta.Err == nil,
		AccountKeys: keys,
	}
	if item.Slot != 0 {
		tx.Slot = item.Slot
	}
	if item.Meta != nil {
		tx.Err = item.Meta.Err
		tx.Logs = item.Meta.LogMessages
		tx.Success = item.Meta.Err == nil
	}
	for _, ix := range body.Message.Instructions {
		decoded, err := decodeInstruction(ix, keys)
		if err != nil {
			return Transaction{}, err
		}
		tx.Instructions = append(tx.Instructions, decoded)
	}
	if item.Meta != nil {
		for _, inner := range item.Meta.InnerInstructions {
			for _, ix := range inner.Instructions {
				decoded, err := decodeInstruction(ix, keys)
				if err != nil {
					return Transaction{}, err
				}
				tx.Inner = append(tx.Inner, decoded)
			}
		}
	}
	return tx, nil
}

func decodeAccountKeys(raw json.RawMessage) ([]string, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	var asStrings []string
	if err := json.Unmarshal(raw, &asStrings); err == nil {
		return asStrings, nil
	}
	var asObjects []struct {
		Pubkey string `json:"pubkey"`
	}
	if err := json.Unmarshal(raw, &asObjects); err != nil {
		return nil, fmt.Errorf("decode account keys: %w", err)
	}
	out := make([]string, len(asObjects))
	for i, obj := range asObjects {
		out[i] = obj.Pubkey
	}
	return out, nil
}

func decodeInstruction(ix rawInstruction, keys []string) (Instruction, error) {
	programID := ix.ProgramID
	if programID == "" {
		if ix.ProgramIDIndex < 0 || ix.ProgramIDIndex >= len(keys) {
			return Instruction{}, fmt.Errorf("program id index %d out of range", ix.ProgramIDIndex)
		}
		programID = keys[ix.ProgramIDIndex]
	}
	accounts, err := decodeIxAccounts(ix.Accounts, keys)
	if err != nil {
		return Instruction{}, err
	}
	data, err := decodeIxData(ix.Data)
	if err != nil {
		return Instruction{}, err
	}
	return Instruction{ProgramID: programID, Accounts: accounts, Data: data}, nil
}

func decodeIxAccounts(raw json.RawMessage, keys []string) ([]string, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	var indexes []int
	if err := json.Unmarshal(raw, &indexes); err == nil {
		out := make([]string, 0, len(indexes))
		for _, idx := range indexes {
			if idx < 0 || idx >= len(keys) {
				return nil, fmt.Errorf("account index %d out of range", idx)
			}
			out = append(out, keys[idx])
		}
		return out, nil
	}
	var asStrings []string
	if err := json.Unmarshal(raw, &asStrings); err != nil {
		return nil, fmt.Errorf("decode instruction accounts: %w", err)
	}
	return asStrings, nil
}

func decodeIxData(data string) ([]byte, error) {
	if data == "" {
		return nil, nil
	}
	decoded, err := base58.Decode(data)
	if err != nil {
		return nil, fmt.Errorf("decode instruction data: %w", err)
	}
	return decoded, nil
}
