package chain

import (
	"context"

	"github.com/google/uuid"
)

// Settlement is the persisted instruction used to build a chain transaction.
// Build must not take accounts from a request body.
type Settlement struct {
	ID           uuid.UUID
	Mint         string
	Source       string
	Destination  string
	AmountRaw    uint64
	NonceAccount string
}

// UnsignedTx is a bincode-serialized unsigned transaction for signer.
type UnsignedTx struct {
	Bytes          []byte
	NonceBlockhash string
}

// SignedTx is a bincode-serialized signed transaction.
type SignedTx struct {
	Bytes     []byte
	Signature string
}

// Status is a signature observation. Missing is true when the cluster has no record.
type Status struct {
	Missing            bool
	ConfirmationStatus string
	Slot               uint64
	Err                string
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

// TokenDelta is the finalized source and destination balance change.
type TokenDelta struct {
	SourceBefore uint64
	SourceAfter  uint64
	DestBefore   uint64
	DestAfter    uint64
	Slot         uint64
}

// ChainGateway is the only chain surface used by the settlement state machine.
type ChainGateway interface {
	Build(ctx context.Context, in Settlement) (UnsignedTx, error)
	Send(ctx context.Context, tx SignedTx) (sig string, err error)
	SignatureStatus(ctx context.Context, sig string) (Status, error)
	SettlementExists(ctx context.Context, settlementID uuid.UUID) (bool, error)
	TokenAmount(ctx context.Context, ata string) (uint64, error)
}

// Confirmer adds the finalized reads required before writing SETTLED.
type Confirmer interface {
	ChainGateway
	NonceBlockhash(ctx context.Context, nonceAccount string) (string, error)
	ReadSettlement(ctx context.Context, settlementID uuid.UUID) (Record, bool, error)
	TokenDeltas(ctx context.Context, sig, source, dest string) (TokenDelta, error)
}
