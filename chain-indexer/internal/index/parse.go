package index

import (
	"encoding/binary"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"chain-indexer/internal/chain/solana"
	"chain-indexer/internal/model"
)

var (
	uuidText = regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	logLine  = regexp.MustCompile(`^settlement:(\S+)(?:\s+mint:(\S+)\s+amount:(\d+)\s+result:(ok|err)(?:\s+(\S+))?)?`)
)

type parsedLog struct {
	raw          string
	settlementID *uuid.UUID
	mint         string
	amountRaw    *uint64
	ok           bool
	hasResult    bool
	errName      string
}

type ixFields struct {
	settlementID *uuid.UUID
	amountRaw    *uint64
	mint         string
	source       string
	destination  string
}

// ParseTransaction extracts settlement events from one transaction.
// Only the configured program id is inspected. Missing UUIDs become
// unparsed_settlement_tx rows; the indexer never guesses a settlement id.
func ParseTransaction(programID string, tx solana.Transaction) []model.Event {
	if programID == "" || !invokesProgram(programID, tx) {
		return nil
	}
	logs := settlementLogs(programID, tx.Logs)
	ixs := settlementInstructions(programID, tx)
	if len(logs) == 0 {
		return []model.Event{unparsedEvent(tx, 0, "missing settlement log")}
	}
	events := make([]model.Event, 0, len(logs))
	for i, line := range logs {
		parsed := parseSettlementLog(line)
		var ix ixFields
		if i < len(ixs) {
			ix = decodeSettleIx(ixs[i])
		} else if len(ixs) == 1 {
			ix = decodeSettleIx(ixs[0])
		}
		events = append(events, eventFrom(tx, i, parsed, ix))
	}
	return events
}

func invokesProgram(programID string, tx solana.Transaction) bool {
	for _, ix := range tx.Instructions {
		if ix.ProgramID == programID {
			return true
		}
	}
	for _, ix := range tx.Inner {
		if ix.ProgramID == programID {
			return true
		}
	}
	prefix := "Program " + programID + " invoke"
	for _, line := range tx.Logs {
		if strings.HasPrefix(line, prefix) {
			return true
		}
	}
	return false
}

func settlementInstructions(programID string, tx solana.Transaction) []solana.Instruction {
	var out []solana.Instruction
	for _, ix := range tx.Instructions {
		if ix.ProgramID == programID {
			out = append(out, ix)
		}
	}
	for _, ix := range tx.Inner {
		if ix.ProgramID == programID {
			out = append(out, ix)
		}
	}
	return out
}

func settlementLogs(programID string, logs []string) []string {
	var (
		stack []string
		out   []string
	)
	for _, line := range logs {
		if program, depth, ok := parseInvoke(line); ok {
			_ = depth
			stack = append(stack, program)
			continue
		}
		if program, ok := parseExit(line); ok {
			if n := len(stack); n > 0 && stack[n-1] == program {
				stack = stack[:n-1]
			} else if n := len(stack); n > 0 {
				stack = stack[:n-1]
			}
			continue
		}
		msg, ok := programLogMessage(line)
		if !ok {
			continue
		}
		current := ""
		if n := len(stack); n > 0 {
			current = stack[n-1]
		}
		if current != programID {
			continue
		}
		if strings.HasPrefix(msg, "settlement:") {
			out = append(out, msg)
		}
	}
	return out
}

func parseInvoke(line string) (string, int, bool) {
	// Program <id> invoke [<n>]
	if !strings.HasPrefix(line, "Program ") || !strings.Contains(line, " invoke [") {
		return "", 0, false
	}
	rest := strings.TrimPrefix(line, "Program ")
	id, _, ok := strings.Cut(rest, " invoke [")
	if !ok || id == "" {
		return "", 0, false
	}
	return id, 0, true
}

func parseExit(line string) (string, bool) {
	if !strings.HasPrefix(line, "Program ") {
		return "", false
	}
	rest := strings.TrimPrefix(line, "Program ")
	if id, ok := strings.CutSuffix(rest, " success"); ok {
		return id, true
	}
	if id, _, ok := strings.Cut(rest, " failed"); ok {
		return id, true
	}
	return "", false
}

func programLogMessage(line string) (string, bool) {
	const prefix = "Program log: "
	if strings.HasPrefix(line, prefix) {
		return strings.TrimPrefix(line, prefix), true
	}
	return "", false
}

func parseSettlementLog(msg string) parsedLog {
	out := parsedLog{raw: msg}
	m := logLine.FindStringSubmatch(msg)
	if m == nil {
		return out
	}
	if uuidText.MatchString(m[1]) {
		id, err := uuid.Parse(m[1])
		if err == nil {
			out.settlementID = &id
		}
	}
	if m[2] != "" {
		out.mint = m[2]
	}
	if m[3] != "" {
		n, err := strconv.ParseUint(m[3], 10, 64)
		if err == nil {
			out.amountRaw = &n
		}
	}
	if m[4] != "" {
		out.hasResult = true
		out.ok = m[4] == "ok"
		out.errName = m[5]
	}
	return out
}

func decodeSettleIx(ix solana.Instruction) ixFields {
	var out ixFields
	if len(ix.Data) >= 24 {
		id, err := uuid.FromBytes(ix.Data[:16])
		if err == nil {
			out.settlementID = &id
		}
		amount := binary.LittleEndian.Uint64(ix.Data[16:24])
		out.amountRaw = &amount
	}
	if len(ix.Accounts) >= 5 {
		out.source = ix.Accounts[2]
		out.destination = ix.Accounts[3]
		out.mint = ix.Accounts[4]
	}
	return out
}

func eventFrom(tx solana.Transaction, index int, parsed parsedLog, ix ixFields) model.Event {
	mint := parsed.mint
	if mint == "" {
		mint = ix.mint
	}
	amount := parsed.amountRaw
	if amount == nil {
		amount = ix.amountRaw
	}
	success := tx.Success
	if parsed.hasResult {
		success = parsed.ok
	}

	payload := map[string]any{
		"slot":      tx.Slot,
		"success":   success,
		"signature": tx.Signature,
	}
	if mint != "" {
		payload["mint"] = mint
	}
	if amount != nil {
		payload["amount_raw"] = *amount
	}
	if ix.source != "" {
		payload["source"] = ix.source
	}
	if ix.destination != "" {
		payload["destination"] = ix.destination
	}
	if parsed.errName != "" {
		payload["error"] = parsed.errName
	}
	if tx.Err != nil {
		payload["tx_err"] = fmt.Sprint(tx.Err)
	}

	complete := parsed.settlementID != nil && mint != "" && amount != nil && ix.source != "" && ix.destination != ""
	if !complete {
		reason := "incomplete settlement fields"
		if parsed.settlementID == nil {
			reason = "settlement id missing from logs"
		}
		payload["reason"] = reason
		payload["log"] = parsed.raw
		return model.Event{
			Chain:      model.ChainSolana,
			Signature:  tx.Signature,
			EventIndex: index,
			Slot:       int64(tx.Slot),
			Kind:       model.KindUnparsed,
			Payload:    payload,
		}
	}

	kind := model.KindFailed
	if success {
		kind = model.KindSettled
	}
	id := *parsed.settlementID
	return model.Event{
		Chain:        model.ChainSolana,
		Signature:    tx.Signature,
		EventIndex:   index,
		Slot:         int64(tx.Slot),
		SettlementID: &id,
		Kind:         kind,
		Payload:      payload,
	}
}

func unparsedEvent(tx solana.Transaction, index int, reason string) model.Event {
	payload := map[string]any{
		"slot":      tx.Slot,
		"success":   tx.Success,
		"signature": tx.Signature,
		"reason":    reason,
	}
	if tx.Err != nil {
		payload["error"] = fmt.Sprint(tx.Err)
	}
	return model.Event{
		Chain:      model.ChainSolana,
		Signature:  tx.Signature,
		EventIndex: index,
		Slot:       int64(tx.Slot),
		Kind:       model.KindUnparsed,
		Payload:    payload,
	}
}
