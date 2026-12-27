package engine

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"

	"matching-engine/internal/book"
	"matching-engine/internal/client"
	"matching-engine/internal/model"
	"matching-engine/internal/obs"
)

// TradeAPI is the subset of trade-api used by the engine.
type TradeAPI interface {
	ListOpen(ctx context.Context) ([]model.OpenOrder, error)
	MarkWorking(ctx context.Context, id uuid.UUID) error
	SubmitMatch(ctx context.Context, req model.MatchRequest) (model.MatchResult, error)
}

// Engine keeps per-asset books and submits matches. Local fills wait for trade-api.
type Engine struct {
	api        TradeAPI
	log        *slog.Logger
	tradeLimit int
	mu         sync.Mutex
	books      map[uuid.UUID]*book.Book
	trades     map[uuid.UUID][]model.Trade
	ready      bool
}

func New(api TradeAPI, log *slog.Logger, tradeLimit int) *Engine {
	if log == nil {
		log = slog.Default()
	}
	if tradeLimit < 1 {
		tradeLimit = 50
	}
	return &Engine{
		api:        api,
		log:        log,
		tradeLimit: tradeLimit,
		books:      map[uuid.UUID]*book.Book{},
		trades:     map[uuid.UUID][]model.Trade{},
	}
}

func (e *Engine) Ready() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.ready
}

func (e *Engine) Book(assetID uuid.UUID, depth int) model.Book {
	e.mu.Lock()
	b := e.books[assetID]
	e.mu.Unlock()
	if b == nil {
		return model.Book{AssetID: assetID, Bids: []model.BookLevel{}, Asks: []model.BookLevel{}}
	}
	return b.Snapshot(depth)
}

func (e *Engine) Trades(assetID uuid.UUID) model.TradeList {
	e.mu.Lock()
	defer e.mu.Unlock()
	src := e.trades[assetID]
	out := make([]model.Trade, len(src))
	copy(out, src)
	return model.TradeList{AssetID: assetID, Trades: out}
}

// Recover rebuilds books from trade-api. Matching stays off until this returns.
func (e *Engine) Recover(ctx context.Context) error {
	orders, err := e.api.ListOpen(ctx)
	if err != nil {
		return err
	}
	e.mu.Lock()
	e.books = map[uuid.UUID]*book.Book{}
	e.ready = false
	e.mu.Unlock()

	if err := e.ingest(ctx, orders, true); err != nil {
		return err
	}
	e.mu.Lock()
	e.ready = true
	e.mu.Unlock()
	e.log.Info("order books recovered", "orders", len(orders))
	return nil
}

// Sync pulls the current open set, drops canceled remainder, and matches new orders.
func (e *Engine) Sync(ctx context.Context) error {
	if !e.Ready() {
		return e.Recover(ctx)
	}
	orders, err := e.api.ListOpen(ctx)
	if err != nil {
		return err
	}
	return e.ingest(ctx, orders, false)
}

func (e *Engine) ingest(ctx context.Context, orders []model.OpenOrder, rebuild bool) error {
	live := map[uuid.UUID]model.OpenOrder{}
	for _, o := range orders {
		live[o.ID] = o
	}

	if !rebuild {
		e.dropMissing(live)
		e.refreshRemaining(live)
	}

	for _, o := range orders {
		if err := ctx.Err(); err != nil {
			return err
		}
		if o.Status == model.OrderAccepted {
			if err := e.api.MarkWorking(ctx, o.ID); err != nil {
				var apiErr *client.APIError
				if errors.As(err, &apiErr) && apiErr.Conflict() {
					continue
				}
				return err
			}
		}
		if !rebuild {
			if _, resting := e.lookup(o.ID); resting {
				continue
			}
		}
		if err := e.take(ctx, o); err != nil {
			return err
		}
	}
	e.publishOpenCount()
	return nil
}

func (e *Engine) take(ctx context.Context, o model.OpenOrder) error {
	taker := model.Resting{
		ID: o.ID, AccountID: o.AccountID, AssetID: o.AssetID, Side: o.Side,
		Price: o.Price, Remaining: remainingOf(o), CreatedAt: o.CreatedAt,
	}
	if !taker.Remaining.IsPositive() {
		return nil
	}
	b := e.bookFor(o.AssetID)
	for taker.Remaining.IsPositive() {
		proposed := b.Propose(taker)
		if len(proposed) == 0 {
			break
		}
		p := proposed[0]
		ok, err := e.submit(ctx, p)
		if err != nil {
			return err
		}
		if !ok {
			return nil
		}
		b.Apply(p.BuyOrderID, p.SellOrderID, p.Quantity)
		taker.Remaining = taker.Remaining.Sub(p.Quantity)
		e.recordTrade(p)
	}
	if taker.Remaining.IsPositive() {
		b.Upsert(taker)
	}
	return nil
}

func (e *Engine) submit(ctx context.Context, p model.Proposed) (bool, error) {
	req := model.MatchRequest{
		MatchID: p.MatchID, AssetID: p.AssetID,
		BuyOrderID: p.BuyOrderID, SellOrderID: p.SellOrderID,
		Quantity: p.Quantity, Price: p.Price,
	}
	var last error
	for attempt := 0; attempt < 5; attempt++ {
		_, err := e.api.SubmitMatch(ctx, req)
		if err == nil {
			obs.MatchesSubmitted.Inc()
			e.log.Info("match accepted", "match_id", p.MatchID.String(), "asset_id", p.AssetID.String())
			return true, nil
		}
		last = err
		var apiErr *client.APIError
		if errors.As(err, &apiErr) && apiErr.Status < 500 && apiErr.Status != 429 {
			obs.MatchSubmitErrors.Inc()
			e.log.Info("match rejected", "match_id", p.MatchID.String(), "code", apiErr.Code, "status", apiErr.Status)
			return false, nil
		}
		obs.MatchSubmitErrors.Inc()
		if !sleep(ctx, time.Duration(attempt+1)*200*time.Millisecond) {
			return false, ctx.Err()
		}
	}
	return false, last
}

func (e *Engine) dropMissing(live map[uuid.UUID]model.OpenOrder) {
	e.mu.Lock()
	books := make([]*book.Book, 0, len(e.books))
	for _, b := range e.books {
		books = append(books, b)
	}
	e.mu.Unlock()
	for _, b := range books {
		for _, id := range b.IDs() {
			if _, ok := live[id]; !ok {
				b.Remove(id)
			}
		}
	}
}

func (e *Engine) refreshRemaining(live map[uuid.UUID]model.OpenOrder) {
	for _, o := range live {
		resting, ok := e.lookup(o.ID)
		if !ok {
			continue
		}
		remain := remainingOf(o)
		if resting.Remaining.Equal(remain) {
			continue
		}
		if !remain.IsPositive() {
			e.bookFor(o.AssetID).Remove(o.ID)
			continue
		}
		resting.Remaining = remain
		e.bookFor(o.AssetID).Upsert(resting)
	}
}

func (e *Engine) lookup(id uuid.UUID) (model.Resting, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, b := range e.books {
		if o, ok := b.Get(id); ok {
			return o, true
		}
	}
	return model.Resting{}, false
}

func (e *Engine) bookFor(assetID uuid.UUID) *book.Book {
	e.mu.Lock()
	defer e.mu.Unlock()
	b, ok := e.books[assetID]
	if !ok {
		b = book.New(assetID)
		e.books[assetID] = b
	}
	return b
}

func (e *Engine) recordTrade(p model.Proposed) {
	e.mu.Lock()
	defer e.mu.Unlock()
	tr := model.Trade{MatchID: p.MatchID, Price: p.Price, Quantity: p.Quantity, CreatedAt: time.Now().UTC()}
	list := append([]model.Trade{tr}, e.trades[p.AssetID]...)
	if len(list) > e.tradeLimit {
		list = list[:e.tradeLimit]
	}
	e.trades[p.AssetID] = list
}

func (e *Engine) publishOpenCount() {
	e.mu.Lock()
	defer e.mu.Unlock()
	n := 0
	for _, b := range e.books {
		n += len(b.IDs())
	}
	obs.OpenOrders.Set(float64(n))
}

func remainingOf(o model.OpenOrder) decimal.Decimal {
	if o.Remaining.IsPositive() {
		return o.Remaining
	}
	return o.Quantity.Sub(o.FilledQuantity)
}

// Run recovers, then polls until ctx is canceled.
func Run(ctx context.Context, e *Engine, interval time.Duration, log *slog.Logger) {
	if log == nil {
		log = slog.Default()
	}
	for {
		if err := e.Recover(ctx); err != nil {
			if ctx.Err() != nil {
				return
			}
			log.Error("recover failed", "err", err)
			if !sleep(ctx, interval) {
				return
			}
			continue
		}
		break
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := e.Sync(ctx); err != nil && ctx.Err() == nil {
				log.Error("sync failed", "err", err)
			}
		}
	}
}

func sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}
