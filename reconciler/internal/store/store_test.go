package store

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"

	"reconciler/internal/model"
)

func TestUpsertBreakKeepsOneOpenRow(t *testing.T) {
	db := openTestStore(t)
	ctx := context.Background()
	id := uuid.New()
	first, created, err := db.UpsertBreak(ctx, id, model.BreakStuckUnknown, map[string]any{"n": 1})
	if err != nil {
		t.Fatal(err)
	}
	if !created {
		t.Fatal("expected insert")
	}
	second, created, err := db.UpsertBreak(ctx, id, model.BreakStuckUnknown, map[string]any{"n": 2})
	if err != nil {
		t.Fatal(err)
	}
	if created {
		t.Fatal("repeat scan must update the open row")
	}
	if first.ID != second.ID {
		t.Fatalf("break id changed")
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
