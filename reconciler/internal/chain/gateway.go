package chain

import (
	"context"

	"github.com/google/uuid"

	"reconciler/internal/model"
)

// Reader is the read-only chain surface used by reconciliation.
// Reconciler does not build, sign, or send transactions.
type Reader interface {
	SignatureStatus(ctx context.Context, sig string) (model.Status, error)
	SettlementExists(ctx context.Context, settlementID uuid.UUID) (bool, error)
	ReadSettlement(ctx context.Context, settlementID uuid.UUID) (model.Record, bool, error)
	TransactionFinalized(ctx context.Context, sig string) (bool, error)
	NonceBlockhash(ctx context.Context, nonceAccount string) (string, error)
}
