package model

import (
	"time"

	"github.com/google/uuid"
)

const (
	StatusPersisted  = "PERSISTED"
	StatusSigned     = "SIGNED"
	StatusBroadcast  = "BROADCAST"
	StatusConfirming = "CONFIRMING"
	StatusFinalized  = "FINALIZED"
	StatusFailed     = "FAILED"
	StatusReconcile  = "RECONCILE"

	ExecutionPending   = "PENDING_SETTLEMENT"
	ExecutionSettling  = "SETTLING"
	ExecutionSettled   = "SETTLED"
	ExecutionFailed    = "SETTLEMENT_FAILED"
	ExecutionReconcile = "RECONCILE_REQUIRED"

	BreakOpen     = "OPEN"
	BreakResolved = "RESOLVED"

	BreakDBOpenChainFinal    = "DB_OPEN_CHAIN_FINAL"
	BreakDBFinalChainMissing = "DB_FINAL_CHAIN_MISSING"
	BreakAmountMismatch      = "AMOUNT_MISMATCH"
	BreakSigWithoutExecution = "SIG_WITHOUT_EXECUTION"
	BreakStuckUnknown        = "STUCK_UNKNOWN"

	ActionAcceptChain = "ACCEPT_CHAIN"
	ActionRetry       = "RETRY"
	ActionClose       = "CLOSE"
	ActionAutoRepair  = "AUTO_REPAIR"
	ActionFreeze      = "FREEZE"
	ActionRecord      = "RECORD"

	ActorReconciler = "reconciler"

	ErrSettlementNotRetryable = "SETTLEMENT_NOT_RETRYABLE"
	ErrAmountMismatch         = "AMOUNT_MISMATCH"
	ErrInvalidAction          = "INVALID_ACTION"
	ErrTicketRequired         = "TICKET_REQUIRED"
)

// Instruction is a settlement_instructions row used by reconciliation.
type Instruction struct {
	ID             uuid.UUID
	ExecutionID    uuid.UUID
	AssetID        uuid.UUID
	Mint           string
	Source         string
	Destination    string
	AmountRaw      uint64
	Status         string
	NonceAccount   *string
	NonceBlockhash *string
	Signature      *string
	LeaseUntil     *time.Time
	LastError      *string
	FinalizedSlot  *int64
	Version        int64
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

func (in Instruction) HasSignature() bool {
	return in.Signature != nil && *in.Signature != ""
}

func (in Instruction) Open() bool {
	switch in.Status {
	case StatusPersisted, StatusSigned, StatusBroadcast, StatusConfirming, StatusReconcile:
		return true
	default:
		return false
	}
}

func (in Instruction) LeaseHeld(now time.Time) bool {
	return in.LeaseUntil != nil && in.LeaseUntil.After(now)
}

// Record is the on-chain settlement PDA.
type Record struct {
	SettlementID uuid.UUID
	Mint         string
	Source       string
	Destination  string
	AmountRaw    uint64
	Slot         uint64
}

func (r Record) Matches(in Instruction) bool {
	return r.SettlementID == in.ID &&
		r.Mint == in.Mint &&
		r.Source == in.Source &&
		r.Destination == in.Destination &&
		r.AmountRaw == in.AmountRaw
}

// Status is a signature observation. Missing is true when the cluster has no record.
type Status struct {
	Missing            bool
	ConfirmationStatus string
	Slot               uint64
	Err                string
}

func (s Status) FinalizedOK() bool {
	return !s.Missing && s.ConfirmationStatus == "finalized" && s.Err == ""
}

// Break is a reconciliation_breaks row.
type Break struct {
	ID           uuid.UUID
	SettlementID uuid.UUID
	BreakType    string
	Detail       map[string]any
	Status       string
	CreatedAt    time.Time
	ResolvedAt   *time.Time
}

// OrphanEvent is a chain_events row whose settlement_id is absent from instructions.
type OrphanEvent struct {
	SettlementID uuid.UUID
	Signature    string
	Slot         int64
	Kind         string
}

func FreezeBreak(kind string) bool {
	return kind == BreakDBFinalChainMissing || kind == BreakAmountMismatch
}
