package book

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"

	"matching-engine/internal/model"
)

func TestPriceTimeAndMakerPrice(t *testing.T) {
	asset := uuid.New()
	b := New(asset)
	sellerA := uuid.New()
	sellerB := uuid.New()
	buyer := uuid.New()
	early := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	later := early.Add(time.Second)

	restSell(b, sellerA, "10", "25.50", early)
	second := restSell(b, sellerB, "10", "25.50", later)
	restSell(b, uuid.New(), "10", "26.00", early)

	taker := model.Resting{
		ID: uuid.New(), AccountID: buyer, AssetID: asset, Side: model.SideBuy,
		Price: decimal.RequireFromString("26.00"), Remaining: decimal.RequireFromString("12"), CreatedAt: later,
	}
	got := b.Propose(taker)
	if len(got) != 2 {
		t.Fatalf("matches = %d", len(got))
	}
	if !got[0].Price.Equal(decimal.RequireFromString("25.50")) || !got[0].Quantity.Equal(decimal.RequireFromString("10")) {
		t.Fatalf("first fill = %+v", got[0])
	}
	if got[1].SellOrderID != second {
		t.Fatalf("time priority lost: %s", got[1].SellOrderID)
	}
	if !got[1].Quantity.Equal(decimal.RequireFromString("2")) {
		t.Fatalf("partial qty = %s", got[1].Quantity)
	}
}

func TestSelfTradeSkipped(t *testing.T) {
	asset := uuid.New()
	account := uuid.New()
	b := New(asset)
	now := time.Now().UTC()
	own := restSell(b, account, "5", "25.00", now)
	other := restSell(b, uuid.New(), "5", "25.10", now.Add(time.Second))

	taker := model.Resting{
		ID: uuid.New(), AccountID: account, AssetID: asset, Side: model.SideBuy,
		Price: decimal.RequireFromString("26.00"), Remaining: decimal.RequireFromString("5"), CreatedAt: now.Add(2 * time.Second),
	}
	got := b.Propose(taker)
	if len(got) != 1 {
		t.Fatalf("matches = %d", len(got))
	}
	if got[0].SellOrderID != other {
		t.Fatalf("matched own order %s", own)
	}
}

func TestPublicBookHidesAccounts(t *testing.T) {
	asset := uuid.New()
	b := New(asset)
	now := time.Now().UTC()
	restBuy(b, uuid.New(), "3", "25.00", now)
	restBuy(b, uuid.New(), "2", "25.00", now.Add(time.Second))
	snap := b.Snapshot(5)
	if len(snap.Bids) != 1 || !snap.Bids[0].Quantity.Equal(decimal.RequireFromString("5")) {
		t.Fatalf("bids = %+v", snap.Bids)
	}
}

func restSell(b *Book, account uuid.UUID, qty, price string, at time.Time) uuid.UUID {
	id := uuid.New()
	b.Upsert(model.Resting{
		ID: id, AccountID: account, AssetID: b.AssetID(), Side: model.SideSell,
		Price: decimal.RequireFromString(price), Remaining: decimal.RequireFromString(qty), CreatedAt: at,
	})
	return id
}

func restBuy(b *Book, account uuid.UUID, qty, price string, at time.Time) uuid.UUID {
	id := uuid.New()
	b.Upsert(model.Resting{
		ID: id, AccountID: account, AssetID: b.AssetID(), Side: model.SideBuy,
		Price: decimal.RequireFromString(price), Remaining: decimal.RequireFromString(qty), CreatedAt: at,
	})
	return id
}
