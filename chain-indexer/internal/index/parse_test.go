package index

import (
	"encoding/binary"
	"testing"

	"github.com/google/uuid"
	"github.com/mr-tron/base58"

	"chain-indexer/internal/chain/solana"
	"chain-indexer/internal/model"
)

const programID = "6CSYwzbDszYjLcz71SpWVwnkozcjZfU2WRjKTb4hKcXX"

func TestParseSuccessLog(t *testing.T) {
	id := uuid.MustParse("2c0e8a7b-91d4-4f6a-bc31-7a5e0d9c4b18")
	tx := settleTx(id, 250000, true, "result:ok")
	events := ParseTransaction(programID, tx)
	if len(events) != 1 {
		t.Fatalf("events = %d", len(events))
	}
	ev := events[0]
	if ev.Kind != model.KindSettled {
		t.Fatalf("kind = %s", ev.Kind)
	}
	if ev.SettlementID == nil || *ev.SettlementID != id {
		t.Fatalf("settlement_id = %v", ev.SettlementID)
	}
	if ev.Payload["source"] != "Source111111111111111111111111111111111" {
		t.Fatalf("source = %v", ev.Payload["source"])
	}
	if ev.Payload["amount_raw"] != uint64(250000) {
		t.Fatalf("amount_raw = %v", ev.Payload["amount_raw"])
	}
}

func TestParseFailedLog(t *testing.T) {
	id := uuid.MustParse("2c0e8a7b-91d4-4f6a-bc31-7a5e0d9c4b18")
	tx := settleTx(id, 250000, false, "result:err TransferFailed")
	events := ParseTransaction(programID, tx)
	if len(events) != 1 || events[0].Kind != model.KindFailed {
		t.Fatalf("got %+v", events)
	}
	if events[0].SettlementID == nil || *events[0].SettlementID != id {
		t.Fatal("expected settlement id on failed settlement")
	}
}

func TestParseUnparsedWhenLogHasNoUUID(t *testing.T) {
	tx := solana.Transaction{
		Signature: "sig-bad",
		Slot:      9,
		Success:   false,
		AccountKeys: []string{
			programID, "Source111111111111111111111111111111111",
		},
		Instructions: []solana.Instruction{{
			ProgramID: programID,
			Accounts:  dummyAccounts(),
			Data:      make([]byte, 24),
		}},
		Logs: []string{
			"Program " + programID + " invoke [1]",
			"Program log: settlement:not-a-uuid mint:Mint111 amount:1 result:ok",
			"Program " + programID + " failed: custom program error: 0x1",
		},
	}
	events := ParseTransaction(programID, tx)
	if len(events) != 1 {
		t.Fatalf("events = %d", len(events))
	}
	if events[0].Kind != model.KindUnparsed {
		t.Fatalf("kind = %s", events[0].Kind)
	}
	if events[0].SettlementID != nil {
		t.Fatal("unparsed rows must not guess settlement_id")
	}
}

func TestParseSkipsOtherPrograms(t *testing.T) {
	tx := solana.Transaction{
		Signature:    "sig-other",
		Slot:         3,
		Success:      true,
		Instructions: []solana.Instruction{{ProgramID: "TokenkegQfeZyiNwAJbNbGKPFXCWuBvf9Ss623VQ5DA"}},
		Logs:         []string{"Program TokenkegQfeZyiNwAJbNbGKPFXCWuBvf9Ss623VQ5DA invoke [1]"},
	}
	if events := ParseTransaction(programID, tx); len(events) != 0 {
		t.Fatalf("expected skip, got %+v", events)
	}
}

func TestParseMissingLogIsUnparsed(t *testing.T) {
	tx := solana.Transaction{
		Signature: "sig-nolog",
		Slot:      4,
		Success:   false,
		Err:       "InstructionError",
		Instructions: []solana.Instruction{{
			ProgramID: programID,
			Accounts:  dummyAccounts(),
			Data:      make([]byte, 24),
		}},
		Logs: []string{
			"Program " + programID + " invoke [1]",
			"Program " + programID + " failed: custom program error: 0x0",
		},
	}
	events := ParseTransaction(programID, tx)
	if len(events) != 1 || events[0].Kind != model.KindUnparsed {
		t.Fatalf("got %+v", events)
	}
}

func settleTx(id uuid.UUID, amount uint64, success bool, result string) solana.Transaction {
	data := make([]byte, 24)
	copy(data[:16], id[:])
	binary.LittleEndian.PutUint64(data[16:], amount)
	mint := "Mint11111111111111111111111111111111111"
	logs := []string{
		"Program " + programID + " invoke [1]",
		"Program log: settlement:" + id.String() + " mint:" + mint + " amount:" + itoa(amount) + " " + result,
	}
	if success {
		logs = append(logs, "Program "+programID+" success")
	} else {
		logs = append(logs, "Program "+programID+" failed: custom program error: 0x1")
	}
	return solana.Transaction{
		Signature: "sig-" + id.String(),
		Slot:      42,
		Success:   success,
		Instructions: []solana.Instruction{{
			ProgramID: programID,
			Accounts:  dummyAccounts(),
			Data:      data,
		}},
		Logs: logs,
	}
}

func dummyAccounts() []string {
	return []string{
		"Payer1111111111111111111111111111111111",
		"Auth11111111111111111111111111111111111",
		"Source111111111111111111111111111111111",
		"Dest11111111111111111111111111111111111",
		"Mint11111111111111111111111111111111111",
		"Pda111111111111111111111111111111111111",
		"TokenkegQfeZyiNwAJbNbGKPFXCWuBvf9Ss623VQ5DA",
		"11111111111111111111111111111111",
	}
}

func itoa(n uint64) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}

func TestDecodeIxDataRoundTrip(t *testing.T) {
	raw := []byte{1, 2, 3, 4}
	enc := base58.Encode(raw)
	got, err := base58.Decode(enc)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(raw) {
		t.Fatalf("decode mismatch")
	}
}
