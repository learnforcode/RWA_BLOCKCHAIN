package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"chain-indexer/internal/model"
)

var ErrLockLost = errors.New("indexer advisory lock lost")

// Checkpoint returns the last fully indexed slot. ok is false when no row exists.
func (s *Store) Checkpoint(ctx context.Context) (slot int64, ok bool, err error) {
	qctx, cancel := s.query(ctx)
	defer cancel()
	err = s.pool.QueryRow(qctx, `
		SELECT slot FROM indexer_checkpoint WHERE stream = $1
	`, model.StreamSettlement).Scan(&slot)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	return slot, true, nil
}

// InitCheckpoint inserts startSlot-1 so catch-up begins at startSlot.
// An existing row is left unchanged. startSlot must be provided by config.
func (s *Store) InitCheckpoint(ctx context.Context, startSlot int64) (int64, error) {
	if startSlot < 0 {
		return 0, fmt.Errorf("start slot must be >= 0")
	}
	initial := startSlot - 1
	qctx, cancel := s.query(ctx)
	defer cancel()
	_, err := s.pool.Exec(qctx, `
		INSERT INTO indexer_checkpoint (stream, slot, updated_at)
		VALUES ($1, $2, now())
		ON CONFLICT (stream) DO NOTHING
	`, model.StreamSettlement, initial)
	if err != nil {
		return 0, err
	}
	slot, ok, err := s.Checkpoint(ctx)
	if err != nil {
		return 0, err
	}
	if !ok {
		return 0, fmt.Errorf("checkpoint missing after init")
	}
	return slot, nil
}

// InsertEvents writes events without moving the checkpoint. Used to recover
// from a crash between insert and checkpoint update.
func (s *Store) InsertEvents(ctx context.Context, events []model.Event) (int, error) {
	qctx, cancel := s.query(ctx)
	defer cancel()
	tx, err := s.pool.Begin(qctx)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback(qctx) }()
	n, err := insertEvents(qctx, tx, events)
	if err != nil {
		return 0, err
	}
	if err := tx.Commit(qctx); err != nil {
		return 0, err
	}
	return n, nil
}

// CommitSlot inserts every event for slot and then advances the checkpoint.
// The whole slot is one transaction. A failure leaves the checkpoint unchanged.
func (s *Store) CommitSlot(ctx context.Context, slot int64, events []model.Event) (int, error) {
	qctx, cancel := s.query(ctx)
	defer cancel()
	tx, err := s.pool.Begin(qctx)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback(qctx) }()
	n, err := insertEvents(qctx, tx, events)
	if err != nil {
		return 0, err
	}
	tag, err := tx.Exec(qctx, `
		UPDATE indexer_checkpoint
		SET slot = $2, updated_at = now()
		WHERE stream = $1 AND slot < $2
	`, model.StreamSettlement, slot)
	if err != nil {
		return 0, err
	}
	if tag.RowsAffected() == 0 {
		var current int64
		if err := tx.QueryRow(qctx, `SELECT slot FROM indexer_checkpoint WHERE stream = $1`, model.StreamSettlement).Scan(&current); err != nil {
			return 0, err
		}
		if current < slot {
			return 0, fmt.Errorf("checkpoint did not advance")
		}
	}
	if err := tx.Commit(qctx); err != nil {
		return 0, err
	}
	return n, nil
}

func insertEvents(ctx context.Context, tx pgx.Tx, events []model.Event) (int, error) {
	inserted := 0
	for _, ev := range events {
		payload, err := json.Marshal(ev.Payload)
		if err != nil {
			return 0, err
		}
		var settlement any
		if ev.SettlementID != nil {
			settlement = *ev.SettlementID
		}
		tag, err := tx.Exec(ctx, `
			INSERT INTO chain_events (chain, signature, event_index, slot, settlement_id, kind, payload)
			VALUES ($1, $2, $3, $4, $5, $6, $7)
			ON CONFLICT (chain, signature, event_index) DO NOTHING
		`, ev.Chain, ev.Signature, ev.EventIndex, ev.Slot, settlement, ev.Kind, payload)
		if err != nil {
			return 0, err
		}
		inserted += int(tag.RowsAffected())
	}
	return inserted, nil
}

// CountEvents is used by tests.
func (s *Store) CountEvents(ctx context.Context) (int, error) {
	qctx, cancel := s.query(ctx)
	defer cancel()
	var n int
	err := s.pool.QueryRow(qctx, `SELECT count(*) FROM chain_events WHERE chain = $1`, model.ChainSolana).Scan(&n)
	return n, err
}

// SettlementStatuses returns execution and instruction statuses for tests.
func (s *Store) SettlementStatuses(ctx context.Context) (exec []string, inst []string, err error) {
	qctx, cancel := s.query(ctx)
	defer cancel()
	rows, err := s.pool.Query(qctx, `SELECT status FROM executions ORDER BY id`)
	if err != nil {
		return nil, nil, err
	}
	exec, err = scanStrings(rows)
	if err != nil {
		return nil, nil, err
	}
	rows, err = s.pool.Query(qctx, `SELECT status FROM settlement_instructions ORDER BY id`)
	if err != nil {
		return nil, nil, err
	}
	inst, err = scanStrings(rows)
	return exec, inst, err
}

func scanStrings(rows pgx.Rows) ([]string, error) {
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// Lock holds a session advisory lock on one pooled connection.
type Lock struct {
	conn *pgxpool.Conn
}

func (s *Store) TryLock(ctx context.Context) (*Lock, bool, error) {
	conn, err := s.pool.Acquire(ctx)
	if err != nil {
		return nil, false, err
	}
	var held bool
	if err := conn.QueryRow(ctx, `SELECT pg_try_advisory_lock($1)`, model.AdvisoryLockKey).Scan(&held); err != nil {
		conn.Release()
		return nil, false, err
	}
	if !held {
		conn.Release()
		return nil, false, nil
	}
	return &Lock{conn: conn}, true, nil
}

func (l *Lock) Held(ctx context.Context) (bool, error) {
	if l == nil || l.conn == nil {
		return false, nil
	}
	var n int
	err := l.conn.QueryRow(ctx, `
		SELECT count(*) FROM pg_locks
		WHERE locktype = 'advisory' AND pid = pg_backend_pid() AND granted
	`).Scan(&n)
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

func (l *Lock) Release(ctx context.Context) {
	if l == nil || l.conn == nil {
		return
	}
	_, _ = l.conn.Exec(ctx, `SELECT pg_advisory_unlock($1)`, model.AdvisoryLockKey)
	l.conn.Release()
	l.conn = nil
}

// EventIDs lists stored settlement ids. Used by tests.
func (s *Store) EventKinds(ctx context.Context) ([]string, error) {
	qctx, cancel := s.query(ctx)
	defer cancel()
	rows, err := s.pool.Query(qctx, `
		SELECT kind FROM chain_events WHERE chain = $1 ORDER BY slot, signature, event_index
	`, model.ChainSolana)
	if err != nil {
		return nil, err
	}
	return scanStrings(rows)
}
