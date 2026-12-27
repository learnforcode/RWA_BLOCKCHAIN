package store

import (
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"rwa/internal/model"
)

func (t *Tx) GetMatch(matchID uuid.UUID) (model.Match, error) {
	var m model.Match
	var qty, price pgtype.Numeric
	err := t.tx.QueryRow(t.ctx, `
		SELECT match_id, id, asset_id, buy_order_id, sell_order_id,
		       quantity, price, buyer_account_id, seller_account_id, status
		FROM executions
		WHERE match_id = $1`, matchID).Scan(
		&m.MatchID, &m.ExecutionID, &m.AssetID, &m.BuyOrderID, &m.SellOrderID,
		&qty, &price, &m.BuyerAccountID, &m.SellerAccountID, &m.Status,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return model.Match{}, ErrNotFound
	}
	if err != nil {
		return model.Match{}, err
	}
	m.Quantity, err = fromNumeric(qty)
	if err != nil {
		return model.Match{}, err
	}
	m.Price, err = fromNumeric(price)
	if err != nil {
		return model.Match{}, err
	}
	return m, nil
}

func (t *Tx) InsertMatchExecution(e model.Execution) error {
	_, err := t.tx.Exec(t.ctx, `
		INSERT INTO executions (
			id, order_id, asset_id, quantity, price,
			buyer_account_id, seller_account_id, status, version, created_at, updated_at,
			match_id, buy_order_id, sell_order_id
		) VALUES (
			$1, $2, $3, $4, $5,
			$6, $7, 'PENDING_SETTLEMENT', 0, now(), now(),
			$8, $9, $10
		)`,
		e.ID, e.OrderID, e.AssetID, numeric(e.Quantity), numeric(e.Price),
		e.BuyerAccountID, e.SellerAccountID,
		e.MatchID, e.BuyOrderID, e.SellOrderID,
	)
	return err
}
