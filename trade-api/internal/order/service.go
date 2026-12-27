package order

import (
	"context"
	"errors"
	"strings"
	"unicode"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"

	"rwa/internal/apierr"
	"rwa/internal/logx"
	"rwa/internal/model"
	"rwa/internal/money"
	"rwa/internal/obs"
	"rwa/internal/store"
)

// CreateRequest is a new order. Quantity and price are decimal strings in JSON.
type CreateRequest struct {
	ClientOrderID string
	AccountID     uuid.UUID
	AssetID       uuid.UUID
	Side          string
	Quantity      decimal.Decimal
	Price         decimal.Decimal
}

// Service accepts and cancels orders.
type Service struct {
	store *store.Store
}

func New(st *store.Store) *Service {
	return &Service{store: st}
}

// Create inserts an ACCEPTED order. A repeated client_order_id with the same
// body returns the existing order and replay=true. A different body is a conflict.
func (s *Service) Create(ctx context.Context, req CreateRequest) (model.Order, bool, error) {
	ctx, span := obs.Start(ctx, "order.create")
	defer span.End()
	logx.Set(ctx, func(f *logx.Fields) { f.ClientOrderID = req.ClientOrderID })

	if err := validateCreate(req); err != nil {
		return model.Order{}, false, err
	}

	tx, err := s.store.Begin(ctx, "create_order")
	if err != nil {
		return model.Order{}, false, err
	}
	defer tx.Rollback()

	asset, err := tx.GetAsset(req.AssetID)
	if errors.Is(err, store.ErrNotFound) {
		return model.Order{}, false, apierr.NotFound(apierr.AssetNotFound, "asset not found")
	}
	if err != nil {
		return model.Order{}, false, err
	}
	if !asset.Tradable {
		return model.Order{}, false, apierr.Conflict(apierr.AssetNotTradable, "asset is not tradable")
	}
	if _, err := tx.GetAssetAccount(req.AccountID, req.AssetID); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return model.Order{}, false, apierr.Conflict(apierr.AccountNotLinked, "account is not linked to asset")
		}
		return model.Order{}, false, err
	}
	if _, err := money.AmountRaw(req.Quantity, asset.Decimals); err != nil {
		return model.Order{}, false, mapMoney(err)
	}

	inserted, ok, err := tx.InsertOrder(model.Order{
		ID:            uuid.New(),
		ClientOrderID: req.ClientOrderID,
		AccountID:     req.AccountID,
		AssetID:       req.AssetID,
		Side:          req.Side,
		Quantity:      req.Quantity,
		Price:         req.Price,
	})
	if err != nil {
		return model.Order{}, false, err
	}
	if !ok {
		existing, err := tx.GetOrderByClientID(req.ClientOrderID)
		if err != nil {
			return model.Order{}, false, err
		}
		if !sameOrder(existing, req) {
			return model.Order{}, false, apierr.Conflict(apierr.IdempotentMismatch, "client_order_id already exists with a different request")
		}
		if err := tx.Commit(); err != nil {
			return model.Order{}, false, err
		}
		logx.Set(ctx, func(f *logx.Fields) { f.OrderID = existing.ID.String() })
		return existing, true, nil
	}
	if err := tx.Commit(); err != nil {
		return model.Order{}, false, err
	}
	obs.OrdersCreated.Inc()
	logx.Set(ctx, func(f *logx.Fields) { f.OrderID = inserted.ID.String() })
	return inserted, false, nil
}

// Get returns the order, its executions, and each settlement status as stored.
func (s *Service) Get(ctx context.Context, id uuid.UUID) (model.OrderDetail, error) {
	logx.Set(ctx, func(f *logx.Fields) { f.OrderID = id.String() })
	o, err := s.store.GetOrder(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return model.OrderDetail{}, apierr.NotFound(apierr.OrderNotFound, "order not found")
	}
	if err != nil {
		return model.OrderDetail{}, err
	}
	logx.Set(ctx, func(f *logx.Fields) { f.ClientOrderID = o.ClientOrderID })
	execs, err := s.store.ListExecutionsByOrder(ctx, id)
	if err != nil {
		return model.OrderDetail{}, err
	}
	return model.OrderDetail{Order: o, Executions: execs}, nil
}

// Cancel cancels the remaining quantity. Filled executions are left in place.
func (s *Service) Cancel(ctx context.Context, id uuid.UUID) (model.Order, error) {
	logx.Set(ctx, func(f *logx.Fields) { f.OrderID = id.String() })
	current, err := s.store.GetOrder(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return model.Order{}, apierr.NotFound(apierr.OrderNotFound, "order not found")
	}
	if err != nil {
		return model.Order{}, err
	}
	logx.Set(ctx, func(f *logx.Fields) { f.ClientOrderID = current.ClientOrderID })
	if !model.OrderCancelable(current.Status) {
		return model.Order{}, apierr.Conflict(apierr.OrderNotCancelable, "order cannot be canceled")
	}
	updated, ok, err := s.store.CancelOrder(ctx, id, current.Version)
	if err != nil {
		return model.Order{}, err
	}
	if ok {
		return updated, nil
	}
	again, err := s.store.GetOrder(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return model.Order{}, apierr.NotFound(apierr.OrderNotFound, "order not found")
	}
	if err != nil {
		return model.Order{}, err
	}
	if !model.OrderCancelable(again.Status) {
		return model.Order{}, apierr.Conflict(apierr.OrderNotCancelable, "order cannot be canceled")
	}
	return model.Order{}, apierr.Conflict(apierr.VersionConflict, "order version changed")
}

// ListByAccount returns orders for one business account, newest first.
func (s *Service) ListByAccount(ctx context.Context, accountID uuid.UUID) ([]model.Order, error) {
	if accountID == uuid.Nil {
		return nil, apierr.Invalid("account_id is required")
	}
	return s.store.ListOrdersByAccount(ctx, accountID)
}

// ListOpen returns orders that can still rest or fill.
func (s *Service) ListOpen(ctx context.Context, assetID uuid.UUID) ([]model.OpenOrder, error) {
	return s.store.ListOpenOrders(ctx, assetID)
}

// ListAssets returns tradable assets for the public catalog.
func (s *Service) ListAssets(ctx context.Context) ([]model.Asset, error) {
	return s.store.ListTradableAssets(ctx)
}

// MarkWorking records that matching-engine has accepted the order onto the book.
func (s *Service) MarkWorking(ctx context.Context, id uuid.UUID) (model.Order, error) {
	logx.Set(ctx, func(f *logx.Fields) { f.OrderID = id.String() })
	updated, err := s.store.MarkWorking(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return model.Order{}, apierr.NotFound(apierr.OrderNotFound, "order not found")
	}
	if err != nil {
		return model.Order{}, err
	}
	logx.Set(ctx, func(f *logx.Fields) { f.ClientOrderID = updated.ClientOrderID })
	switch updated.Status {
	case model.OrderWorking, model.OrderPartiallyFilled, model.OrderAccepted:
		return updated, nil
	default:
		return model.Order{}, apierr.Conflict(apierr.OrderNotOpen, "order is not open")
	}
}

func validateCreate(req CreateRequest) error {
	if strings.TrimSpace(req.ClientOrderID) == "" || len(req.ClientOrderID) > 128 || hasControl(req.ClientOrderID) {
		return apierr.Invalid("client_order_id is required and must be at most 128 characters")
	}
	if req.AccountID == uuid.Nil || req.AssetID == uuid.Nil {
		return apierr.Invalid("account_id and asset_id are required")
	}
	if req.Side != model.SideBuy && req.Side != model.SideSell {
		return apierr.Invalid("side must be BUY or SELL")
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

func sameOrder(o model.Order, req CreateRequest) bool {
	return o.ClientOrderID == req.ClientOrderID &&
		o.AccountID == req.AccountID &&
		o.AssetID == req.AssetID &&
		o.Side == req.Side &&
		o.Quantity.Equal(req.Quantity) &&
		o.Price.Equal(req.Price)
}

func hasControl(s string) bool {
	for _, r := range s {
		if unicode.IsControl(r) {
			return true
		}
	}
	return false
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
