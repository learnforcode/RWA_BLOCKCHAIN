package store

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"rwa/internal/model"
)

const orderSelect = `
	id, client_order_id, account_id, asset_id, side,
	quantity, filled_quantity, price, status, version, created_at, updated_at`

func scanOrder(row pgx.Row) (model.Order, error) {
	var o model.Order
	var qty, filled, price pgtype.Numeric
	err := row.Scan(
		&o.ID, &o.ClientOrderID, &o.AccountID, &o.AssetID, &o.Side,
		&qty, &filled, &price, &o.Status, &o.Version, &o.CreatedAt, &o.UpdatedAt,
	)
	if err != nil {
		return model.Order{}, err
	}
	var convErr error
	o.Quantity, convErr = fromNumeric(qty)
	if convErr != nil {
		return model.Order{}, convErr
	}
	o.FilledQuantity, convErr = fromNumeric(filled)
	if convErr != nil {
		return model.Order{}, convErr
	}
	o.Price, convErr = fromNumericPtr(price)
	if convErr != nil {
		return model.Order{}, convErr
	}
	o.CreatedAt = utc(o.CreatedAt)
	o.UpdatedAt = utc(o.UpdatedAt)
	return o, nil
}

func (s *Store) GetOrder(ctx context.Context, id uuid.UUID) (model.Order, error) {
	defer s.observe("get_order", time.Now())
	qctx, cancel := s.query(ctx)
	defer cancel()
	o, err := scanOrder(s.pool.QueryRow(qctx, `SELECT `+orderSelect+` FROM orders WHERE id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return model.Order{}, ErrNotFound
	}
	return o, err
}

func (s *Store) GetOrderByClientID(ctx context.Context, clientOrderID string) (model.Order, error) {
	defer s.observe("get_order_by_client_id", time.Now())
	qctx, cancel := s.query(ctx)
	defer cancel()
	o, err := scanOrder(s.pool.QueryRow(qctx, `SELECT `+orderSelect+` FROM orders WHERE client_order_id = $1`, clientOrderID))
	if errors.Is(err, pgx.ErrNoRows) {
		return model.Order{}, ErrNotFound
	}
	return o, err
}

func (t *Tx) LockOrder(id uuid.UUID) (model.Order, error) {
	o, err := scanOrder(t.tx.QueryRow(t.ctx, `SELECT `+orderSelect+` FROM orders WHERE id = $1 FOR UPDATE`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return model.Order{}, ErrNotFound
	}
	return o, err
}

func (t *Tx) InsertOrder(o model.Order) (model.Order, bool, error) {
	row := t.tx.QueryRow(t.ctx, `
		INSERT INTO orders (
			id, client_order_id, account_id, asset_id, side,
			quantity, filled_quantity, price, status, version, created_at, updated_at
		) VALUES (
			$1, $2, $3, $4, $5,
			$6, 0, $7, 'ACCEPTED', 0, now(), now()
		)
		ON CONFLICT (client_order_id) DO NOTHING
		RETURNING `+orderSelect,
		o.ID, o.ClientOrderID, o.AccountID, o.AssetID, o.Side,
		numeric(o.Quantity), numeric(o.Price),
	)
	inserted, err := scanOrder(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return model.Order{}, false, nil
	}
	if err != nil {
		return model.Order{}, false, err
	}
	return inserted, true, nil
}

func (t *Tx) GetOrderByClientID(clientOrderID string) (model.Order, error) {
	o, err := scanOrder(t.tx.QueryRow(t.ctx, `SELECT `+orderSelect+` FROM orders WHERE client_order_id = $1`, clientOrderID))
	if errors.Is(err, pgx.ErrNoRows) {
		return model.Order{}, ErrNotFound
	}
	return o, err
}

// CancelOrder sets status to CANCELED when version and status still match.
// updated is false when the conditional update matches no row.
func (s *Store) CancelOrder(ctx context.Context, id uuid.UUID, version int64) (model.Order, bool, error) {
	defer s.observe("cancel_order", time.Now())
	qctx, cancel := s.query(ctx)
	defer cancel()
	o, err := scanOrder(s.pool.QueryRow(qctx, `
		UPDATE orders
		SET status = 'CANCELED', version = version + 1, updated_at = now()
		WHERE id = $1 AND version = $2
		  AND status IN ('ACCEPTED', 'WORKING', 'PARTIALLY_FILLED')
		RETURNING `+orderSelect, id, version))
	if errors.Is(err, pgx.ErrNoRows) {
		return model.Order{}, false, nil
	}
	if err != nil {
		return model.Order{}, false, err
	}
	return o, true, nil
}

func (s *Store) ListOrdersByAccount(ctx context.Context, accountID uuid.UUID) ([]model.Order, error) {
	defer s.observe("list_orders", time.Now())
	qctx, cancel := s.query(ctx)
	defer cancel()
	rows, err := s.pool.Query(qctx, `SELECT `+orderSelect+` FROM orders WHERE account_id = $1 ORDER BY created_at DESC, id DESC`, accountID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.Order{}
	for rows.Next() {
		o, err := scanOrder(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

func (s *Store) ListOpenOrders(ctx context.Context, assetID uuid.UUID) ([]model.OpenOrder, error) {
	defer s.observe("list_open_orders", time.Now())
	qctx, cancel := s.query(ctx)
	defer cancel()
	query := `
		SELECT id, account_id, asset_id, side, quantity, filled_quantity, price, status, version, created_at, updated_at
		FROM orders
		WHERE status IN ('ACCEPTED', 'WORKING', 'PARTIALLY_FILLED')
		  AND filled_quantity < quantity`
	args := []any{}
	if assetID != uuid.Nil {
		query += ` AND asset_id = $1`
		args = append(args, assetID)
	}
	query += ` ORDER BY created_at, id`
	rows, err := s.pool.Query(qctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.OpenOrder{}
	for rows.Next() {
		var o model.OpenOrder
		var qty, filled, price pgtype.Numeric
		if err := rows.Scan(
			&o.ID, &o.AccountID, &o.AssetID, &o.Side, &qty, &filled, &price,
			&o.Status, &o.Version, &o.CreatedAt, &o.UpdatedAt,
		); err != nil {
			return nil, err
		}
		o.Quantity, err = fromNumeric(qty)
		if err != nil {
			return nil, err
		}
		o.FilledQuantity, err = fromNumeric(filled)
		if err != nil {
			return nil, err
		}
		o.Price, err = fromNumericPtr(price)
		if err != nil {
			return nil, err
		}
		o.Remaining = o.Quantity.Sub(o.FilledQuantity)
		o.CreatedAt = utc(o.CreatedAt)
		o.UpdatedAt = utc(o.UpdatedAt)
		out = append(out, o)
	}
	return out, rows.Err()
}

// MarkWorking moves ACCEPTED to WORKING. Other open statuses are left unchanged.
func (s *Store) MarkWorking(ctx context.Context, id uuid.UUID) (model.Order, error) {
	defer s.observe("mark_working", time.Now())
	qctx, cancel := s.query(ctx)
	defer cancel()
	o, err := scanOrder(s.pool.QueryRow(qctx, `
		UPDATE orders
		SET status = 'WORKING', version = version + 1, updated_at = now()
		WHERE id = $1 AND status = 'ACCEPTED'
		RETURNING `+orderSelect, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return s.GetOrder(ctx, id)
	}
	return o, err
}
