package model

import (
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

const (
	SideBuy  = "BUY"
	SideSell = "SELL"

	OrderAccepted        = "ACCEPTED"
	OrderWorking         = "WORKING"
	OrderPartiallyFilled = "PARTIALLY_FILLED"
	OrderFilled          = "FILLED"
	OrderCanceled        = "CANCELED"
	OrderRejected        = "REJECTED"

	ExecutionPendingSettlement = "PENDING_SETTLEMENT"

	SettlementPersisted = "PERSISTED"
)

// Order is a persisted order row.
type Order struct {
	ID             uuid.UUID       `json:"id"`
	ClientOrderID  string          `json:"client_order_id"`
	AccountID      uuid.UUID       `json:"account_id"`
	AssetID        uuid.UUID       `json:"asset_id"`
	Side           string          `json:"side"`
	Quantity       decimal.Decimal `json:"quantity"`
	FilledQuantity decimal.Decimal `json:"filled_quantity"`
	Price          decimal.Decimal `json:"price"`
	Status         string          `json:"status"`
	Version        int64           `json:"version"`
	CreatedAt      time.Time       `json:"created_at"`
	UpdatedAt      time.Time       `json:"updated_at"`
}

// OrderDetail is an order plus its executions and settlement statuses.
type OrderDetail struct {
	Order
	Executions []ExecutionDetail `json:"executions"`
}

// ExecutionDetail is one fill and the settlement instruction created from it.
type ExecutionDetail struct {
	ID              uuid.UUID       `json:"id"`
	Quantity        decimal.Decimal `json:"quantity"`
	Price           decimal.Decimal `json:"price"`
	BuyerAccountID  uuid.UUID       `json:"buyer_account_id"`
	SellerAccountID uuid.UUID       `json:"seller_account_id"`
	Status          string          `json:"status"`
	Settlement      *Settlement     `json:"settlement"`
}

// Execution is the row used to compare an idempotent replay.
type Execution struct {
	ID              uuid.UUID
	OrderID         uuid.UUID
	AssetID         uuid.UUID
	Quantity        decimal.Decimal
	Price           decimal.Decimal
	BuyerAccountID  uuid.UUID
	SellerAccountID uuid.UUID
	Status          string
	MatchID         uuid.UUID
	BuyOrderID      uuid.UUID
	SellOrderID     uuid.UUID
}

// Match is a persisted two-sided fill keyed by match_id.
type Match struct {
	MatchID         uuid.UUID
	ExecutionID     uuid.UUID
	AssetID         uuid.UUID
	BuyOrderID      uuid.UUID
	SellOrderID     uuid.UUID
	Quantity        decimal.Decimal
	Price           decimal.Decimal
	BuyerAccountID  uuid.UUID
	SellerAccountID uuid.UUID
	Status          string
}

// MatchResult is the response of a successful or replayed match.
type MatchResult struct {
	MatchID      uuid.UUID `json:"match_id"`
	ExecutionID  uuid.UUID `json:"execution_id"`
	SettlementID uuid.UUID `json:"settlement_id"`
	Status       string    `json:"status"`
	Replay       bool      `json:"replay,omitempty"`
}

// OpenOrder is an order the matching engine may still rest or fill.
type OpenOrder struct {
	ID             uuid.UUID       `json:"id"`
	AccountID      uuid.UUID       `json:"account_id"`
	AssetID        uuid.UUID       `json:"asset_id"`
	Side           string          `json:"side"`
	Quantity       decimal.Decimal `json:"quantity"`
	FilledQuantity decimal.Decimal `json:"filled_quantity"`
	Remaining      decimal.Decimal `json:"remaining"`
	Price          decimal.Decimal `json:"price"`
	Status         string          `json:"status"`
	Version        int64           `json:"version"`
	CreatedAt      time.Time       `json:"created_at"`
	UpdatedAt      time.Time       `json:"updated_at"`
}

// Settlement is the client view of a settlement instruction.
// Status is returned as stored. CONFIRMING is not presented as delivered.
type Settlement struct {
	ID            uuid.UUID `json:"settlement_id"`
	ExecutionID   uuid.UUID `json:"execution_id"`
	Status        string    `json:"status"`
	Signature     *string   `json:"signature"`
	FinalizedSlot *int64    `json:"finalized_slot"`
	LastError     *string   `json:"last_error"`
}

// Asset is a configured mint.
type Asset struct {
	ID           uuid.UUID `json:"id"`
	Mint         string    `json:"mint"`
	Name         string    `json:"name"`
	Decimals     int       `json:"decimals"`
	TokenProgram string    `json:"token_program"`
	Tradable     bool      `json:"tradable"`
}

// AssetAccount is the token account bound to a business account and asset.
type AssetAccount struct {
	AccountID    uuid.UUID
	AssetID      uuid.UUID
	OwnerPubkey  string
	TokenAccount string
}

// SubmitResult is the response of a successful or replayed execution.
type SubmitResult struct {
	ExecutionID  uuid.UUID `json:"execution_id"`
	SettlementID uuid.UUID `json:"settlement_id"`
	Status       string    `json:"status"`
	Replay       bool      `json:"replay,omitempty"`
}

// OrderOpen reports whether a new fill may be applied.
func OrderOpen(status string) bool {
	switch status {
	case OrderAccepted, OrderWorking, OrderPartiallyFilled:
		return true
	default:
		return false
	}
}

// OrderCancelable reports whether the remaining quantity may be canceled.
func OrderCancelable(status string) bool {
	return OrderOpen(status)
}
