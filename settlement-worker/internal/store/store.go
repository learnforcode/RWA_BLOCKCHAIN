package store

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

var ErrNotFound = errors.New("not found")

// Store is the PostgreSQL access used by settlement-worker.
type Store struct {
	pool      *pgxpool.Pool
	txTimeout time.Duration
}

func New(pool *pgxpool.Pool, txTimeout time.Duration) *Store {
	return &Store{pool: pool, txTimeout: txTimeout}
}

func Open(ctx context.Context, databaseURL string, maxConns int32, txTimeout time.Duration) (*Store, error) {
	cfg, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		return nil, fmt.Errorf("parse database url: %w", err)
	}
	cfg.MaxConns = maxConns
	cfg.MaxConnIdleTime = 5 * time.Minute
	cfg.MaxConnLifetime = 30 * time.Minute
	cfg.HealthCheckPeriod = 30 * time.Second
	cfg.AfterConnect = func(ctx context.Context, conn *pgx.Conn) error {
		_, err := conn.Exec(ctx, `SELECT set_config('app.service', 'settlement-worker', false)`)
		return err
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("open pool: %w", err)
	}
	pingCtx, cancel := context.WithTimeout(ctx, txTimeout)
	defer cancel()
	if err := pool.Ping(pingCtx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("ping database: %w", err)
	}
	return New(pool, txTimeout), nil
}

func (s *Store) Close() { s.pool.Close() }

type Tx struct {
	tx       pgx.Tx
	ctx      context.Context
	cancel   context.CancelFunc
	finished bool
}

func (s *Store) Begin(ctx context.Context) (*Tx, error) {
	tctx, cancel := context.WithTimeout(ctx, s.txTimeout)
	tx, err := s.pool.BeginTx(tctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		cancel()
		return nil, err
	}
	return &Tx{tx: tx, ctx: tctx, cancel: cancel}, nil
}

func (t *Tx) Commit() error {
	if t.finished {
		return nil
	}
	err := t.tx.Commit(t.ctx)
	t.finish()
	return err
}

func (t *Tx) Rollback() {
	if t.finished {
		return
	}
	_ = t.tx.Rollback(t.ctx)
	t.finish()
}

func (t *Tx) finish() {
	t.finished = true
	t.cancel()
}

func (s *Store) query(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, s.txTimeout)
}

func IsUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

func numericU64(v uint64) pgtype.Numeric {
	return pgtype.Numeric{Int: new(big.Int).SetUint64(v), Exp: 0, Valid: true}
}

func scanU64(n pgtype.Numeric) (uint64, error) {
	if !n.Valid || n.Int == nil {
		return 0, fmt.Errorf("null amount_raw")
	}
	if n.Exp != 0 {
		scaled := new(big.Int).Set(n.Int)
		if n.Exp > 0 {
			scaled.Mul(scaled, new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(n.Exp)), nil))
		} else {
			return 0, fmt.Errorf("amount_raw is not an integer")
		}
		if !scaled.IsUint64() {
			return 0, fmt.Errorf("amount_raw exceeds uint64")
		}
		return scaled.Uint64(), nil
	}
	if !n.Int.IsUint64() {
		return 0, fmt.Errorf("amount_raw exceeds uint64")
	}
	return n.Int.Uint64(), nil
}
