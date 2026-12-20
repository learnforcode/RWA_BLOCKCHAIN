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

	NonceFree   = "FREE"
	NonceLeased = "LEASED"

	AttemptSigned  = "SIGNED"
	AttemptUnknown = "UNKNOWN"
	AttemptReplay  = "REPLAY"
	AttemptResign  = "RESIGN"

	ErrInsufficientBalance    = "INSUFFICIENT_ONCHAIN_BALANCE"
	ErrNonceAdvancedWithoutTx = "NONCE_ADVANCED_WITHOUT_TX"
	ErrRetryExhausted         = "RETRY_EXHAUSTED"
	ErrSettlementNotRetryable = "SETTLEMENT_NOT_RETRYABLE"
	ErrHashMismatch           = "HASH_MISMATCH"
	MaxAttempts               = 8
)

// Instruction is a settlement_instructions row.
type Instruction struct {
	ID                uuid.UUID
	ExecutionID       uuid.UUID
	AssetID           uuid.UUID
	Mint              string
	Source            string
	Destination       string
	AmountRaw         uint64
	Status            string
	NonceAccount      *string
	Signature         *string
	PayloadHash       []byte
	SignedPayloadHash []byte
	SignedTx          []byte
	NonceBlockhash    *string
	AttemptCount      int
	LeaseUntil        *time.Time
	LeaseOwner        *string
	LastError         *string
	FinalizedSlot     *int64
	Version           int64
	CreatedAt         time.Time
	UpdatedAt         time.Time
}

func (in Instruction) HasSignature() bool {
	return in.Signature != nil && *in.Signature != ""
}

func RecoverableFailure(code string) bool {
	switch code {
	case ErrNonceAdvancedWithoutTx, "NONCE_MISMATCH", "TRANSACTION_EXPIRED":
		return true
	default:
		return false
	}
}
