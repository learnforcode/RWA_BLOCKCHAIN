package store

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"

	"chain-indexer/internal/model"
)

func TestCommitSlotIdempotent(t *testing.T) {
	db := openTestStore(t)
	ctx := context.Background()
	if _, err := db.InitCheckpoint(ctx, 100); err != nil {
		t.Fatal(err)
	}
	id := uuid.MustParse("2c0e8a7b-91d4-4f6a-bc31-7a5e0d9c4b18")
	ev := model.Event{
		Chain:        model.ChainSolana,
		Signature:    "sig-store-1",
		EventIndex:   0,
		Slot:         100,
		SettlementID: &id,
		Kind:         model.KindSettled,
		Payload:      map[string]any{"slot": 100, "success": true},
	}
	n, err := db.CommitSlot(ctx, 100, []model.Event{ev})
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("inserted = %d", n)
	}
	n, err = db.CommitSlot(ctx, 100, []model.Event{ev})
	if err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("replay inserted = %d", n)
	}
	count, err := db.CountEvents(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if count < 1 {
		t.Fatal("event missing")
	}
}

func TestInsertWithoutCheckpointThenReplay(t *testing.T) {
	db := openTestStore(t)
	ctx := context.Background()
	if _, err := db.InitCheckpoint(ctx, 50); err != nil {
		t.Fatal(err)
	}
	ev := model.Event{
		Chain:      model.ChainSolana,
		Signature:  "sig-crash-1",
		EventIndex: 0,
		Slot:       50,
		Kind:       model.KindUnparsed,
		Payload:    map[string]any{"slot": 50, "signature": "sig-crash-1"},
	}
	if _, err := db.InsertEvents(ctx, []model.Event{ev}); err != nil {
		t.Fatal(err)
	}
	slot, ok, err := db.Checkpoint(ctx)
	if err != nil || !ok {
		t.Fatalf("checkpoint: %v %v", slot, err)
	}
	if slot != 49 {
		t.Fatalf("checkpoint moved to %d", slot)
	}
	if _, err := db.CommitSlot(ctx, 50, []model.Event{ev}); err != nil {
		t.Fatal(err)
	}
	slot, _, err = db.Checkpoint(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if slot != 50 {
		t.Fatalf("checkpoint = %d", slot)
	}
}

func openTestStore(t *testing.T) *Store {
	t.Helper()
	url := os.Getenv("DATABASE_URL")
	if url == "" {
		t.Skip("DATABASE_URL not set")
	}
	ctx := context.Background()
	db, err := Open(ctx, url, 4, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	dir := os.Getenv("MIGRATIONS_DIR")
	if dir == "" {
		dir = "../../../migrations"
	}
	if err := db.Migrate(ctx, dir); err != nil {
		t.Fatal(err)
	}
	return db
}
