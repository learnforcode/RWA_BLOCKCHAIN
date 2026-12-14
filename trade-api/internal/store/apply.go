package store

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
)

func applySQL(ctx context.Context, tx pgx.Tx, sql string) error {
	mrr := tx.Conn().PgConn().Exec(ctx, sql)
	if err := mrr.Close(); err != nil {
		return fmt.Errorf("exec sql: %w", err)
	}
	return nil
}
