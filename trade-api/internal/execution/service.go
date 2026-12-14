package execution

import (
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

// SubmitRequest is one fill from the execution component.
// execution_id is the caller-supplied idempotency key.
type SubmitRequest struct {
	ExecutionID     uuid.UUID
	OrderID         uuid.UUID
	Quantity        decimal.Decimal
	Price           decimal.Decimal
	BuyerAccountID  uuid.UUID
	SellerAccountID uuid.UUID
}

// Service turns a fill into one PERSISTED settlement and one outbox event.
type Service struct {
	store *store.Store
}

func New(st *store.Store) *Service {
	return &Service{store: st}
}

// Submit persists the execution, order fill, settlement instruction, and outbox
// event in one transaction. The caller returns after commit. This process does
// not call Solana.
func (s *Service) Submit(ctx context.Context, req SubmitRequest) (model.SubmitResult, error) {
	ctx, span := obs.Start(ctx, "execution.submit")
	defer span.End()
	logx.Set(ctx, func(f *logx.Fields) {
		f.ExecutionID = req.ExecutionID.String()
		f.OrderID = req.OrderID.String()
	})
	if err := validateSubmit(req); err != nil {
		return model.SubmitResult{}, err
	}

	tx, err := s.store.Begin(ctx, "submit_execution")
	if err != nil {
		return model.SubmitResult{}, err
	}
	defer tx.Rollback()

	order, err := tx.LockOrder(req.OrderID)
	if errors.Is(err, store.ErrNotFound) {
		return model.SubmitResult{}, apierr.NotFound(apierr.OrderNotFound, "order not found")
	}
	if err != nil {
		return model.SubmitResult{}, err
	}
	logx.Set(ctx, func(f *logx.Fields) { f.ClientOrderID = order.ClientOrderID })

	existing, err := tx.GetExecution(req.ExecutionID)
	switch {
	case err == nil:
		return s.finishReplay(ctx, tx, existing, req)
	case errors.Is(err, store.ErrNotFound):
	default:
		return model.SubmitResult{}, err
	}

	if !model.OrderOpen(order.Status) {
		return model.SubmitResult{}, apierr.Conflict(apierr.OrderNotOpen, "order is not open")
	}
	if err := accountsMatch(order, req); err != nil {
		return model.SubmitResult{}, err
	}
	remaining := order.Quantity.Sub(order.FilledQuantity)
	if req.Quantity.GreaterThan(remaining) {
		return model.SubmitResult{}, apierr.Conflict(apierr.QuantityExceeds, "quantity exceeds remaining order quantity")
	}

	asset, err := tx.GetAsset(order.AssetID)
	if errors.Is(err, store.ErrNotFound) {
		return model.SubmitResult{}, apierr.NotFound(apierr.AssetNotFound, "asset not found")
	}
	if err != nil {
		return model.SubmitResult{}, err
	}
	if !asset.Tradable {
		return model.SubmitResult{}, apierr.Conflict(apierr.AssetNotTradable, "asset is not tradable")
	}
	raw, err := money.AmountRaw(req.Quantity, asset.Decimals)
	if err != nil {
		return model.SubmitResult{}, mapMoney(err)
	}

	seller, buyer, err := loadAccounts(tx, order.AssetID, req)
	if err != nil {
		return model.SubmitResult{}, err
	}

	settlementID := uuid.New()
	sum, err := payload.Hash(settlementID, asset.Mint, seller.TokenAccount, buyer.TokenAccount, raw)
	if errors.Is(err, payload.ErrInvalidPubkey) {
		return model.SubmitResult{}, apierr.New(500, apierr.AssetAccountInvalid, "configured mint or token account is not a pubkey")
	}
	if err != nil {
		return model.SubmitResult{}, err
	}

	exec := model.Execution{
		ID:              req.ExecutionID,
		OrderID:         order.ID,
		AssetID:         order.AssetID,
		Quantity:        req.Quantity,
		Price:           req.Price,
		BuyerAccountID:  req.BuyerAccountID,
		SellerAccountID: req.SellerAccountID,
		Status:          model.ExecutionPendingSettlement,
	}
	if err := tx.InsertExecution(exec); err != nil {
		if store.IsUniqueViolation(err) {
			tx.Rollback()
			return s.replay(ctx, req)
		}
		return model.SubmitResult{}, err
	}
	ok, err := tx.ApplyFill(order.ID, order.Version, req.Quantity)
	if err != nil {
		return model.SubmitResult{}, err
	}
	if !ok {
		return model.SubmitResult{}, apierr.Conflict(apierr.VersionConflict, "order changed during fill")
	}
	if err := tx.InsertSettlement(store.SettlementInsert{
		ID:          settlementID,
		ExecutionID: req.ExecutionID,
		AssetID:     order.AssetID,
		Mint:        asset.Mint,
		Source:      seller.TokenAccount,
		Destination: buyer.TokenAccount,
		AmountRaw:   raw,
		PayloadHash: sum,
	}); err != nil {
		return model.SubmitResult{}, err
	}
	if err := tx.InsertSettlementRequested(store.OutboxSettlement{
		SettlementID:       settlementID,
		ExecutionID:        req.ExecutionID,
		OrderID:            order.ID,
		AssetID:            order.AssetID,
		Mint:               asset.Mint,
		SourceTokenAccount: seller.TokenAccount,
		DestTokenAccount:   buyer.TokenAccount,
		AmountRaw:          raw,
		PayloadHashHex:     hex.EncodeToString(sum),
	}); err != nil {
		return model.SubmitResult{}, err
	}
	if err := tx.Commit(); err != nil {
		return model.SubmitResult{}, err
	}
	obs.ExecutionsAccepted.Inc()
	logx.Set(ctx, func(f *logx.Fields) { f.SettlementID = settlementID.String() })
	return model.SubmitResult{
		ExecutionID:  req.ExecutionID,
		SettlementID: settlementID,
		Status:       model.ExecutionPendingSettlement,
	}, nil
}

// GetSettlement returns the instruction status, signature, slot, and last error.
func (s *Service) GetSettlement(ctx context.Context, id uuid.UUID) (model.Settlement, error) {
	logx.Set(ctx, func(f *logx.Fields) { f.SettlementID = id.String() })
	st, err := s.store.GetSettlement(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return model.Settlement{}, apierr.NotFound(apierr.SettlementNotFound, "settlement not found")
	}
	if err != nil {
		return model.Settlement{}, err
	}
	logx.Set(ctx, func(f *logx.Fields) { f.ExecutionID = st.ExecutionID.String() })
	return st, nil
}

func (s *Service) finishReplay(ctx context.Context, tx *store.Tx, existing model.Execution, req SubmitRequest) (model.SubmitResult, error) {
	if !sameExecution(existing, req) {
		return model.SubmitResult{}, apierr.Conflict(apierr.IdempotentMismatch, "execution_id already exists with a different request")
	}
	st, err := tx.GetSettlementByExecution(existing.ID)
	if errors.Is(err, store.ErrNotFound) {
		return model.SubmitResult{}, apierr.New(500, apierr.InconsistentState, "execution has no settlement instruction")
	}
	if err != nil {
		return model.SubmitResult{}, err
	}
	if err := tx.Commit(); err != nil {
		return model.SubmitResult{}, err
	}
	logx.Set(ctx, func(f *logx.Fields) { f.SettlementID = st.ID.String() })
	return model.SubmitResult{
		ExecutionID:  existing.ID,
		SettlementID: st.ID,
		Status:       existing.Status,
		Replay:       true,
	}, nil
}

func (s *Service) replay(ctx context.Context, req SubmitRequest) (model.SubmitResult, error) {
	existing, err := s.store.GetExecution(ctx, req.ExecutionID)
	if errors.Is(err, store.ErrNotFound) {
		return model.SubmitResult{}, apierr.New(500, apierr.InconsistentState, "execution conflict could not be reread")
	}
	if err != nil {
		return model.SubmitResult{}, err
	}
	if !sameExecution(existing, req) {
		return model.SubmitResult{}, apierr.Conflict(apierr.IdempotentMismatch, "execution_id already exists with a different request")
	}
	st, err := s.store.GetSettlementByExecution(ctx, existing.ID)
	if errors.Is(err, store.ErrNotFound) {
		return model.SubmitResult{}, apierr.New(500, apierr.InconsistentState, "execution has no settlement instruction")
	}
	if err != nil {
		return model.SubmitResult{}, err
	}
	logx.Set(ctx, func(f *logx.Fields) { f.SettlementID = st.ID.String() })
	return model.SubmitResult{
		ExecutionID:  existing.ID,
		SettlementID: st.ID,
		Status:       existing.Status,
		Replay:       true,
	}, nil
}

func loadAccounts(tx *store.Tx, assetID uuid.UUID, req SubmitRequest) (seller, buyer model.AssetAccount, err error) {
	seller, err = tx.GetAssetAccount(req.SellerAccountID, assetID)
	if errors.Is(err, store.ErrNotFound) {
		return model.AssetAccount{}, model.AssetAccount{}, apierr.Conflict(apierr.AccountNotLinked, "account is not linked to asset")
	}
	if err != nil {
		return model.AssetAccount{}, model.AssetAccount{}, err
	}
	buyer, err = tx.GetAssetAccount(req.BuyerAccountID, assetID)
	if errors.Is(err, store.ErrNotFound) {
		return model.AssetAccount{}, model.AssetAccount{}, apierr.Conflict(apierr.AccountNotLinked, "account is not linked to asset")
	}
	if err != nil {
		return model.AssetAccount{}, model.AssetAccount{}, err
	}
	return seller, buyer, nil
}

func accountsMatch(order model.Order, req SubmitRequest) error {
	if req.BuyerAccountID == req.SellerAccountID {
		return apierr.Conflict(apierr.AccountMismatch, "buyer and seller must be different accounts")
	}
	switch order.Side {
	case model.SideBuy:
		if order.AccountID != req.BuyerAccountID {
			return apierr.Conflict(apierr.AccountMismatch, "buyer does not match the order")
		}
	case model.SideSell:
		if order.AccountID != req.SellerAccountID {
			return apierr.Conflict(apierr.AccountMismatch, "seller does not match the order")
		}
	default:
		return apierr.Conflict(apierr.AccountMismatch, "order side is not buy or sell")
	}
	return nil
}

func sameExecution(e model.Execution, req SubmitRequest) bool {
	return e.ID == req.ExecutionID &&
		e.OrderID == req.OrderID &&
		e.Quantity.Equal(req.Quantity) &&
		e.Price.Equal(req.Price) &&
		e.BuyerAccountID == req.BuyerAccountID &&
		e.SellerAccountID == req.SellerAccountID
}

func validateSubmit(req SubmitRequest) error {
	if req.ExecutionID == uuid.Nil || req.OrderID == uuid.Nil || req.BuyerAccountID == uuid.Nil || req.SellerAccountID == uuid.Nil {
		return apierr.Invalid("execution_id, order_id, buyer_account_id, and seller_account_id are required")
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
