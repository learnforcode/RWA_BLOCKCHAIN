package model

import "github.com/google/uuid"

const (
	ChainSolana      = "solana"
	StreamSettlement = "solana-settlement"
	KindSettled      = "settlement_settled"
	KindFailed       = "settlement_failed"
	KindUnparsed     = "unparsed_settlement_tx"
	AdvisoryLockKey  = int64(0x525741534554544c) // "RWASETTL"
)

// Event is one indexed settlement-program fact.
type Event struct {
	Chain        string
	Signature    string
	EventIndex   int
	Slot         int64
	SettlementID *uuid.UUID
	Kind         string
	Payload      map[string]any
}
