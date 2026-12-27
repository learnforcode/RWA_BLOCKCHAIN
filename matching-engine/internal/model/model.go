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
)

// OpenOrder is a still-matchable order from trade-api.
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

// MatchRequest is posted to trade-api. Accounts are resolved from the orders.
type MatchRequest struct {
	MatchID     uuid.UUID       `json:"match_id"`
	AssetID     uuid.UUID       `json:"asset_id"`
	BuyOrderID  uuid.UUID       `json:"buy_order_id"`
	SellOrderID uuid.UUID       `json:"sell_order_id"`
	Quantity    decimal.Decimal `json:"quantity"`
	Price       decimal.Decimal `json:"price"`
}

// MatchResult is the trade-api response for a match submit.
type MatchResult struct {
	MatchID      uuid.UUID `json:"match_id"`
	ExecutionID  uuid.UUID `json:"execution_id"`
	SettlementID uuid.UUID `json:"settlement_id"`
	Status       string    `json:"status"`
	Replay       bool      `json:"replay,omitempty"`
}

// BookLevel is a public price level. Account ids are omitted.
type BookLevel struct {
	Price    decimal.Decimal `json:"price"`
	Quantity decimal.Decimal `json:"quantity"`
}

// Book is the public order book for one asset.
type Book struct {
	AssetID uuid.UUID   `json:"asset_id"`
	Bids    []BookLevel `json:"bids"`
	Asks    []BookLevel `json:"asks"`
}

// Trade is a fill that trade-api has already accepted.
type Trade struct {
	MatchID   uuid.UUID       `json:"match_id"`
	Price     decimal.Decimal `json:"price"`
	Quantity  decimal.Decimal `json:"quantity"`
	CreatedAt time.Time       `json:"created_at"`
}

// TradeList is the public recent-trade view.
type TradeList struct {
	AssetID uuid.UUID `json:"asset_id"`
	Trades  []Trade   `json:"trades"`
}

// Resting is one live order on the in-memory book.
type Resting struct {
	ID        uuid.UUID
	AccountID uuid.UUID
	AssetID   uuid.UUID
	Side      string
	Price     decimal.Decimal
	Remaining decimal.Decimal
	CreatedAt time.Time
}

// Proposed is a local match that is not a fill until trade-api accepts it.
type Proposed struct {
	MatchID     uuid.UUID
	AssetID     uuid.UUID
	BuyOrderID  uuid.UUID
	SellOrderID uuid.UUID
	Quantity    decimal.Decimal
	Price       decimal.Decimal
	TakerID     uuid.UUID
	MakerID     uuid.UUID
}
