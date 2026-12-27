package engine

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"

	"matching-engine/internal/client"
	"matching-engine/internal/model"
)

func TestMatchSubmittedOnceAndBookWaits(t *testing.T) {
	asset := uuid.New()
	sell := openOrder(asset, uuid.New(), model.SideSell, "10", "25.50")
	buy := openOrder(asset, uuid.New(), model.SideBuy, "4", "26.00")
	api := newFakeAPI(sell, buy)
	eng := New(api, nil, 10)

	if err := eng.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(api.matches) != 1 {
		t.Fatalf("matches = %d", len(api.matches))
	}
	if !api.matches[0].Quantity.Equal(decimal.RequireFromString("4")) {
		t.Fatalf("qty = %s", api.matches[0].Quantity)
	}
	if !api.matches[0].Price.Equal(decimal.RequireFromString("25.50")) {
		t.Fatalf("price = %s", api.matches[0].Price)
	}
	book := eng.Book(asset, 5)
	if len(book.Asks) != 1 || !book.Asks[0].Quantity.Equal(decimal.RequireFromString("6")) {
		t.Fatalf("asks = %+v", book.Asks)
	}
	if len(book.Bids) != 0 {
		t.Fatalf("bids = %+v", book.Bids)
	}
	trades := eng.Trades(asset)
	if len(trades.Trades) != 1 {
		t.Fatalf("trades = %d", len(trades.Trades))
	}
}

func TestRetryKeepsMatchID(t *testing.T) {
	asset := uuid.New()
	api := newFakeAPI(
		openOrder(asset, uuid.New(), model.SideSell, "2", "10"),
		openOrder(asset, uuid.New(), model.SideBuy, "2", "10"),
	)
	api.failOnce = true
	eng := New(api, nil, 10)
	if err := eng.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(api.seen) != 2 {
		t.Fatalf("submits = %d", len(api.seen))
	}
	if api.seen[0] != api.seen[1] {
		t.Fatalf("match_id changed: %s vs %s", api.seen[0], api.seen[1])
	}
}

func TestRejectedMatchIsNotRecorded(t *testing.T) {
	asset := uuid.New()
	api := newFakeAPI(
		openOrder(asset, uuid.New(), model.SideSell, "2", "10"),
		openOrder(asset, uuid.New(), model.SideBuy, "2", "10"),
	)
	api.reject = true
	eng := New(api, nil, 10)
	if err := eng.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(eng.Trades(asset).Trades) != 0 {
		t.Fatal("rejected match was shown as a trade")
	}
}

func TestCancelRemovesResting(t *testing.T) {
	asset := uuid.New()
	sell := openOrder(asset, uuid.New(), model.SideSell, "3", "11")
	api := newFakeAPI(sell)
	eng := New(api, nil, 10)
	if err := eng.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(eng.Book(asset, 5).Asks) != 1 {
		t.Fatal("expected resting ask")
	}
	api.setOpen()
	if err := eng.Sync(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(eng.Book(asset, 5).Asks) != 0 {
		t.Fatal("canceled order remained on the book")
	}
}

type fakeAPI struct {
	mu       sync.Mutex
	open     []model.OpenOrder
	matches  []model.MatchRequest
	seen     []uuid.UUID
	failOnce bool
	reject   bool
}

func newFakeAPI(orders ...model.OpenOrder) *fakeAPI {
	return &fakeAPI{open: append([]model.OpenOrder{}, orders...)}
}

func (f *fakeAPI) setOpen(orders ...model.OpenOrder) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.open = append([]model.OpenOrder{}, orders...)
}

func (f *fakeAPI) ListOpen(context.Context) ([]model.OpenOrder, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]model.OpenOrder, len(f.open))
	copy(out, f.open)
	return out, nil
}

func (f *fakeAPI) MarkWorking(_ context.Context, id uuid.UUID) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := range f.open {
		if f.open[i].ID == id {
			f.open[i].Status = model.OrderWorking
		}
	}
	return nil
}

func (f *fakeAPI) SubmitMatch(_ context.Context, req model.MatchRequest) (model.MatchResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.seen = append(f.seen, req.MatchID)
	if f.failOnce {
		f.failOnce = false
		return model.MatchResult{}, &client.APIError{Status: 503, Code: "DB_UNAVAILABLE", Message: "down"}
	}
	if f.reject {
		return model.MatchResult{}, &client.APIError{Status: 409, Code: "ORDER_NOT_OPEN", Message: "canceled"}
	}
	f.matches = append(f.matches, req)
	kept := make([]model.OpenOrder, 0, len(f.open))
	for _, o := range f.open {
		if o.ID == req.BuyOrderID || o.ID == req.SellOrderID {
			o.FilledQuantity = o.FilledQuantity.Add(req.Quantity)
			o.Remaining = o.Quantity.Sub(o.FilledQuantity)
			if !o.Remaining.IsPositive() {
				continue
			}
		}
		kept = append(kept, o)
	}
	f.open = kept
	return model.MatchResult{MatchID: req.MatchID, Status: "PENDING_SETTLEMENT"}, nil
}

func openOrder(asset, account uuid.UUID, side, qty, price string) model.OpenOrder {
	q := decimal.RequireFromString(qty)
	return model.OpenOrder{
		ID: uuid.New(), AccountID: account, AssetID: asset, Side: side,
		Quantity: q, Remaining: q, Price: decimal.RequireFromString(price),
		Status: model.OrderAccepted, CreatedAt: time.Now().UTC(),
	}
}
