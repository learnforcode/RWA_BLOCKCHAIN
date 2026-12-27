package book

import (
	"sort"
	"sync"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"

	"matching-engine/internal/model"
)

// Book is a price-time limit order book for one asset.
type Book struct {
	mu     sync.Mutex
	asset  uuid.UUID
	orders map[uuid.UUID]*model.Resting
	bids   []*model.Resting
	asks   []*model.Resting
}

func New(assetID uuid.UUID) *Book {
	return &Book{
		asset:  assetID,
		orders: map[uuid.UUID]*model.Resting{},
	}
}

func (b *Book) AssetID() uuid.UUID { return b.asset }

// Upsert inserts or replaces a resting order. Remaining must be positive.
func (b *Book) Upsert(o model.Resting) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.removeLocked(o.ID)
	if !o.Remaining.IsPositive() {
		return
	}
	cp := o
	b.orders[o.ID] = &cp
	if o.Side == model.SideBuy {
		b.bids = append(b.bids, &cp)
		sortBids(b.bids)
		return
	}
	b.asks = append(b.asks, &cp)
	sortAsks(b.asks)
}

func (b *Book) Remove(id uuid.UUID) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.removeLocked(id)
}

func (b *Book) Get(id uuid.UUID) (model.Resting, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	o, ok := b.orders[id]
	if !ok {
		return model.Resting{}, false
	}
	return *o, true
}

func (b *Book) IDs() []uuid.UUID {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]uuid.UUID, 0, len(b.orders))
	for id := range b.orders {
		out = append(out, id)
	}
	return out
}

// Propose walks the opposite side and returns matches for taker.
// Same-account resting orders are skipped. The local book is not changed.
func (b *Book) Propose(taker model.Resting) []model.Proposed {
	b.mu.Lock()
	defer b.mu.Unlock()
	remaining := taker.Remaining
	var opposite []*model.Resting
	if taker.Side == model.SideBuy {
		opposite = b.asks
	} else {
		opposite = b.bids
	}
	var out []model.Proposed
	for _, maker := range opposite {
		if !remaining.IsPositive() {
			break
		}
		if !crosses(taker, *maker) {
			break
		}
		if maker.AccountID == taker.AccountID {
			continue
		}
		qty := decimal.Min(remaining, maker.Remaining)
		if !qty.IsPositive() {
			continue
		}
		p := model.Proposed{
			MatchID:  uuid.New(),
			AssetID:  b.asset,
			Quantity: qty,
			Price:    maker.Price,
			TakerID:  taker.ID,
			MakerID:  maker.ID,
		}
		if taker.Side == model.SideBuy {
			p.BuyOrderID = taker.ID
			p.SellOrderID = maker.ID
		} else {
			p.BuyOrderID = maker.ID
			p.SellOrderID = taker.ID
		}
		out = append(out, p)
		remaining = remaining.Sub(qty)
	}
	return out
}

// Apply reduces both sides after trade-api accepts a match.
func (b *Book) Apply(buyID, sellID uuid.UUID, qty decimal.Decimal) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.reduceLocked(buyID, qty)
	b.reduceLocked(sellID, qty)
}

func (b *Book) Snapshot(depth int) model.Book {
	b.mu.Lock()
	defer b.mu.Unlock()
	if depth <= 0 {
		depth = 10
	}
	return model.Book{
		AssetID: b.asset,
		Bids:    aggregate(b.bids, depth),
		Asks:    aggregate(b.asks, depth),
	}
}

func (b *Book) removeLocked(id uuid.UUID) {
	o, ok := b.orders[id]
	if !ok {
		return
	}
	delete(b.orders, id)
	if o.Side == model.SideBuy {
		b.bids = removePtr(b.bids, o)
		return
	}
	b.asks = removePtr(b.asks, o)
}

func (b *Book) reduceLocked(id uuid.UUID, qty decimal.Decimal) {
	o, ok := b.orders[id]
	if !ok {
		return
	}
	o.Remaining = o.Remaining.Sub(qty)
	if !o.Remaining.IsPositive() {
		b.removeLocked(id)
	}
}

func crosses(taker, maker model.Resting) bool {
	if taker.Side == model.SideBuy {
		return taker.Price.GreaterThanOrEqual(maker.Price)
	}
	return taker.Price.LessThanOrEqual(maker.Price)
}

func sortBids(orders []*model.Resting) {
	sort.SliceStable(orders, func(i, j int) bool {
		if !orders[i].Price.Equal(orders[j].Price) {
			return orders[i].Price.GreaterThan(orders[j].Price)
		}
		if !orders[i].CreatedAt.Equal(orders[j].CreatedAt) {
			return orders[i].CreatedAt.Before(orders[j].CreatedAt)
		}
		return orders[i].ID.String() < orders[j].ID.String()
	})
}

func sortAsks(orders []*model.Resting) {
	sort.SliceStable(orders, func(i, j int) bool {
		if !orders[i].Price.Equal(orders[j].Price) {
			return orders[i].Price.LessThan(orders[j].Price)
		}
		if !orders[i].CreatedAt.Equal(orders[j].CreatedAt) {
			return orders[i].CreatedAt.Before(orders[j].CreatedAt)
		}
		return orders[i].ID.String() < orders[j].ID.String()
	})
}

func removePtr(orders []*model.Resting, target *model.Resting) []*model.Resting {
	out := orders[:0]
	for _, o := range orders {
		if o != target {
			out = append(out, o)
		}
	}
	return out
}

func aggregate(orders []*model.Resting, depth int) []model.BookLevel {
	levels := []model.BookLevel{}
	for _, o := range orders {
		if len(levels) > 0 && levels[len(levels)-1].Price.Equal(o.Price) {
			levels[len(levels)-1].Quantity = levels[len(levels)-1].Quantity.Add(o.Remaining)
			continue
		}
		if len(levels) == depth {
			break
		}
		levels = append(levels, model.BookLevel{Price: o.Price, Quantity: o.Remaining})
	}
	return levels
}
