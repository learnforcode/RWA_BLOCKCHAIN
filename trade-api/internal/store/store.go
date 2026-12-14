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
	"github.com/shopspring/decimal"

	"rwa/internal/obs"
)

// ErrNotFound is returned when a row does not exist.
var ErrNotFound = errors.New("not found")

// Store is the PostgreSQL access used by trade-api.
type Store struct {
	pool      *pgxpool.Pool
	txTimeout time.Duration
}

func New(pool *pgxpool.Pool, txTimeout time.Duration) *Store {
	return &Store{pool: pool, txTimeout: txTimeout}
}

// Open creates a pool. Each connection is marked app.service=trade-api so
// database triggers reject settlement and execution updates from this process.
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
		_, err := conn.Exec(ctx, `SELECT set_config('app.service', 'trade-api', false)`)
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

func (s *Store) Close() {
	s.pool.Close()
}

// Tx is a read-committed transaction.
type Tx struct {
	tx       pgx.Tx
	ctx      context.Context
	cancel   context.CancelFunc
	start    time.Time
	op       string
	finished bool
}

func (s *Store) Begin(ctx context.Context, op string) (*Tx, error) {
	tctx, cancel := context.WithTimeout(ctx, s.txTimeout)
	tx, err := s.pool.BeginTx(tctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		cancel()
		return nil, err
	}
	return &Tx{tx: tx, ctx: tctx, cancel: cancel, start: time.Now(), op: op}, nil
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
	obs.DBTxSeconds.WithLabelValues(t.op).Observe(time.Since(t.start).Seconds())
	t.cancel()
}

func (s *Store) query(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, s.txTimeout)
}

func (s *Store) observe(op string, start time.Time) {
	obs.DBTxSeconds.WithLabelValues(op).Observe(time.Since(start).Seconds())
}

// IsUniqueViolation reports a primary-key or unique-index conflict.
func IsUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

// IsUnavailable reports pool timeouts and transient database failures.
func IsUnavailable(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "40001", "40P01", "53300", "57P03":
			return true
		}
		if len(pgErr.Code) >= 2 && pgErr.Code[:2] == "08" {
			return true
		}
	}
	return false
}

func numeric(d decimal.Decimal) pgtype.Numeric {
	coeff := new(big.Int).Set(d.Coefficient())
	return pgtype.Numeric{Int: coeff, Exp: d.Exponent(), Valid: true}
}
