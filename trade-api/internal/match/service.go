package match

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"

	"rwa/internal/apierr"
	"rwa/internal/logx"
	"rwa/internal/model"
	"rwa/internal/money"
	"rwa/internal/obs"
	"rwa/internal/payload"
	"rwa/internal/store"
)

// SubmitRequest is one two-sided fill from matching-engine.
// match_id is the caller-supplied idempotency key. Accounts come from the orders.
type SubmitRequest struct {
	MatchID     uuid.UUID
	AssetID     uuid.UUID
	BuyOrderID  uuid.UUID
	SellOrderID uuid.UUID
	Quantity    decimal.Decimal
	Price       decimal.Decimal
}

// Service persists a match as one execution and one settlement instruction.
type Service struct {
	store *store.Store
}

func New(st *store.Store) *Service {
	return &Service{store: st}
}

// Submit updates both orders, writes one fill, and creates one settlement.
func (s *Service) Submit(ctx context.Context, req SubmitRequest) (model.MatchResult, error) {
	ctx, span := obs.Start(ctx, "match.submit")
	defer span.End()
	logx.Set(ctx, func(f *logx.Fields) { f.MatchID = req.MatchID.String() })
	if err := validateSubmit(req); err != nil {
		return model.MatchResult{}, err
	}

	tx, err := s.store.Begin(ctx, "submit_match")
	if err != nil {
		return model.MatchResult{}, err
	}
	defer tx.Rollback()

	buy, sell, err := lockOrders(tx, req.BuyOrderID, req.SellOrderID)
	if err != nil {
		return model.MatchResult{}, err
	}

	existing, err := tx.GetMatch(req.MatchID)
	switch {
	case err == nil:
		return s.finishReplay(ctx, tx, existing, req)
	case errors.Is(err, store.ErrNotFound):
	default:
		return model.MatchResult{}, err
	}

	if err := validatePair(buy, sell, req); err != nil {
		return model.MatchResult{}, err
	}

	asset, err := tx.GetAsset(req.AssetID)
	if errors.Is(err, store.ErrNotFound) {
		return model.MatchResult{}, apierr.NotFound(apierr.AssetNotFound, "asset not found")
	}
	if err != nil {
		return model.MatchResult{}, err
	}
	if !asset.Tradable {
		return model.MatchResult{}, apierr.Conflict(apierr.AssetNotTradable, "asset is not tradable")
	}
	raw, err := money.AmountRaw(req.Quantity, asset.Decimals)
	if err != nil {
		return model.MatchResult{}, mapMoney(err)
	}

	seller, err := tx.GetAssetAccount(sell.AccountID, req.AssetID)
	if errors.Is(err, store.ErrNotFound) {
		return model.MatchResult{}, apierr.Conflict(apierr.AccountNotLinked, "account is not linked to asset")
	}
	if err != nil {
		return model.MatchResult{}, err
	}
	buyer, err := tx.GetAssetAccount(buy.AccountID, req.AssetID)
	if errors.Is(err, store.ErrNotFound) {
		return model.MatchResult{}, apierr.Conflict(apierr.AccountNotLinked, "account is not linked to asset")
	}
	if err != nil {
		return model.MatchResult{}, err
	}

	executionID := uuid.New()
	settlementID := uuid.New()
	sum, err := payload.Hash(settlementID, asset.Mint, seller.TokenAccount, buyer.TokenAccount, raw)
	if errors.Is(err, payload.ErrInvalidPubkey) {
		return model.MatchResult{}, apierr.New(500, apierr.AssetAccountInvalid, "configured mint or token account is not a pubkey")
	}
	if err != nil {
		return model.MatchResult{}, err
	}

	exec := model.Execution{
		ID:              executionID,
		OrderID:         buy.ID,
		AssetID:         req.AssetID,
		Quantity:        req.Quantity,
		Price:           req.Price,
		BuyerAccountID:  buy.AccountID,
		SellerAccountID: sell.AccountID,
		Status:          model.ExecutionPendingSettlement,
		MatchID:         req.MatchID,
		BuyOrderID:      buy.ID,
		SellOrderID:     sell.ID,
	}
	if err := tx.InsertMatchExecution(exec); err != nil {
		if store.IsUniqueViolation(err) {
			tx.Rollback()
			return s.replay(ctx, req)
		}
		return model.MatchResult{}, err
	}
	ok, err := tx.ApplyFill(buy.ID, buy.Version, req.Quantity)
	if err != nil {
		return model.MatchResult{}, err
	}
	if !ok {
		return model.MatchResult{}, apierr.Conflict(apierr.VersionConflict, "buy order changed during fill")
	}
	ok, err = tx.ApplyFill(sell.ID, sell.Version, req.Quantity)
	if err != nil {
		return model.MatchResult{}, err
	}
	if !ok {
		return model.MatchResult{}, apierr.Conflict(apierr.VersionConflict, "sell order changed during fill")
	}
	if err := tx.InsertSettlement(store.SettlementInsert{
		ID:          settlementID,
		ExecutionID: executionID,
		AssetID:     req.AssetID,
		Mint:        asset.Mint,
		Source:      seller.TokenAccount,
		Destination: buyer.TokenAccount,
		AmountRaw:   raw,
		PayloadHash: sum,
	}); err != nil {
		return model.MatchResult{}, err
	}
	if err := tx.InsertSettlementRequested(store.OutboxSettlement{
		SettlementID:       settlementID,
		ExecutionID:        executionID,
		OrderID:            buy.ID,
		AssetID:            req.AssetID,
		Mint:               asset.Mint,
		SourceTokenAccount: seller.TokenAccount,
		DestTokenAccount:   buyer.TokenAccount,
		AmountRaw:          raw,
		PayloadHashHex:     hex.EncodeToString(sum),
	}); err != nil {
		return model.MatchResult{}, err
	}
	if err := tx.Commit(); err != nil {
		return model.MatchResult{}, err
	}
	obs.MatchesAccepted.Inc()
	logx.Set(ctx, func(f *logx.Fields) {
		f.ExecutionID = executionID.String()
		f.SettlementID = settlementID.String()
		f.OrderID = buy.ID.String()
	})
	return model.MatchResult{
		MatchID:      req.MatchID,
		ExecutionID:  executionID,
		SettlementID: settlementID,
		Status:       model.ExecutionPendingSettlement,
	}, nil
}

func lockOrders(tx *store.Tx, buyID, sellID uuid.UUID) (buy, sell model.Order, err error) {
	first, second := buyID, sellID
	if bytes.Compare(sellID[:], buyID[:]) < 0 {
		first, second = sellID, buyID
	}
	lockedFirst, err := tx.LockOrder(first)
	if errors.Is(err, store.ErrNotFound) {
		return model.Order{}, model.Order{}, apierr.NotFound(apierr.OrderNotFound, "order not found")
	}
	if err != nil {
		return model.Order{}, model.Order{}, err
	}
	lockedSecond, err := tx.LockOrder(second)
	if errors.Is(err, store.ErrNotFound) {
		return model.Order{}, model.Order{}, apierr.NotFound(apierr.OrderNotFound, "order not found")
	}
	if err != nil {
		return model.Order{}, model.Order{}, err
	}
	if lockedFirst.ID == buyID {
		return lockedFirst, lockedSecond, nil
	}
	return lockedSecond, lockedFirst, nil
}

func validatePair(buy, sell model.Order, req SubmitRequest) error {
	if buy.AssetID != req.AssetID || sell.AssetID != req.AssetID {
		return apierr.Conflict(apierr.AssetMismatch, "both orders must belong to the match asset")
	}
	if buy.Side != model.SideBuy || sell.Side != model.SideSell {
		return apierr.Conflict(apierr.SideMismatch, "buy_order_id must be BUY and sell_order_id must be SELL")
	}
	if buy.AccountID == sell.AccountID {
		return apierr.Conflict(apierr.SelfTrade, "buyer and seller must be different accounts")
	}
	if !model.OrderOpen(buy.Status) || !model.OrderOpen(sell.Status) {
		return apierr.Conflict(apierr.OrderNotOpen, "order is not open")
	}
	if req.Quantity.GreaterThan(buy.Quantity.Sub(buy.FilledQuantity)) ||
		req.Quantity.GreaterThan(sell.Quantity.Sub(sell.FilledQuantity)) {
		return apierr.Conflict(apierr.QuantityExceeds, "quantity exceeds remaining order quantity")
	}
	if buy.Price.LessThan(req.Price) || sell.Price.GreaterThan(req.Price) {
		return apierr.Conflict(apierr.PriceOutsideLimit, "price is outside the order limits")
	}
	return nil
}

func (s *Service) finishReplay(ctx context.Context, tx *store.Tx, existing model.Match, req SubmitRequest) (model.MatchResult, error) {
	if !sameMatch(existing, req) {
		return model.MatchResult{}, apierr.Conflict(apierr.IdempotentMismatch, "match_id already exists with a different request")
	}
	st, err := tx.GetSettlementByExecution(existing.ExecutionID)
	if errors.Is(err, store.ErrNotFound) {
		return model.MatchResult{}, apierr.New(500, apierr.InconsistentState, "match has no settlement instruction")
	}
	if err != nil {
		return model.MatchResult{}, err
	}
	if err := tx.Commit(); err != nil {
		return model.MatchResult{}, err
	}
	logx.Set(ctx, func(f *logx.Fields) {
		f.ExecutionID = existing.ExecutionID.String()
		f.SettlementID = st.ID.String()
	})
	return model.MatchResult{
		MatchID:      existing.MatchID,
		ExecutionID:  existing.ExecutionID,
		SettlementID: st.ID,
		Status:       existing.Status,
		Replay:       true,
	}, nil
}

func (s *Service) replay(ctx context.Context, req SubmitRequest) (model.MatchResult, error) {
	tx, err := s.store.Begin(ctx, "replay_match")
	if err != nil {
		return model.MatchResult{}, err
	}
	defer tx.Rollback()
	existing, err := tx.GetMatch(req.MatchID)
	if errors.Is(err, store.ErrNotFound) {
		return model.MatchResult{}, apierr.New(500, apierr.InconsistentState, "match conflict could not be reread")
	}
	if err != nil {
		return model.MatchResult{}, err
	}
	return s.finishReplay(ctx, tx, existing, req)
}

func sameMatch(m model.Match, req SubmitRequest) bool {
	return m.MatchID == req.MatchID &&
		m.AssetID == req.AssetID &&
		m.BuyOrderID == req.BuyOrderID &&
		m.SellOrderID == req.SellOrderID &&
		m.Quantity.Equal(req.Quantity) &&
		m.Price.Equal(req.Price)
}

func validateSubmit(req SubmitRequest) error {
	if req.MatchID == uuid.Nil || req.AssetID == uuid.Nil || req.BuyOrderID == uuid.Nil || req.SellOrderID == uuid.Nil {
		return apierr.Invalid("match_id, asset_id, buy_order_id, and sell_order_id are required")
	}
	if req.BuyOrderID == req.SellOrderID {
		return apierr.Invalid("buy_order_id and sell_order_id must be different")
	}
	if !req.Quantity.IsPositive() {
		return apierr.Invalid("quantity must be positive")
	}
	if !req.Price.IsPositive() {
		return apierr.Invalid("price must be positive")
	}
	if err := money.FitsQuote(req.Quantity); err != nil {
		return apierr.Precision("quantity exceeds numeric precision")
	}
	if err := money.FitsQuote(req.Price); err != nil {
		return apierr.Precision("price exceeds numeric precision")
	}
	return nil
}

func mapMoney(err error) error {
	switch {
	case errors.Is(err, money.ErrAmountOverflow):
		return apierr.Overflow()
	case errors.Is(err, money.ErrInvalidPrecision):
		return apierr.Precision("quantity is not an integer number of minor units")
	default:
		return err
	}
}
