package store

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/shopspring/decimal"

	"rwa/internal/model"
)

func scanExecution(row pgx.Row) (model.Execution, error) {
	var e model.Execution
	var qty, price pgtype.Numeric
	var matchID, buyOrderID, sellOrderID pgtype.UUID
	err := row.Scan(
		&e.ID, &e.OrderID, &e.AssetID, &qty, &price,
		&e.BuyerAccountID, &e.SellerAccountID, &e.Status,
		&matchID, &buyOrderID, &sellOrderID,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return model.Execution{}, ErrNotFound
	}
	if err != nil {
		return model.Execution{}, err
	}
	e.Quantity, err = fromNumeric(qty)
	if err != nil {
		return model.Execution{}, err
	}
	e.Price, err = fromNumeric(price)
	if err != nil {
		return model.Execution{}, err
	}
	if matchID.Valid {
		e.MatchID = uuid.UUID(matchID.Bytes)
	}
	if buyOrderID.Valid {
		e.BuyOrderID = uuid.UUID(buyOrderID.Bytes)
	}
	if sellOrderID.Valid {
		e.SellOrderID = uuid.UUID(sellOrderID.Bytes)
	}
	return e, nil
}

const executionSelect = `
	SELECT id, order_id, asset_id, quantity, price,
	       buyer_account_id, seller_account_id, status,
	       match_id, buy_order_id, sell_order_id
	FROM executions`

func (s *Store) GetExecution(ctx context.Context, id uuid.UUID) (model.Execution, error) {
	defer s.observe("get_execution", time.Now())
	qctx, cancel := s.query(ctx)
	defer cancel()
	return scanExecution(s.pool.QueryRow(qctx, executionSelect+` WHERE id = $1`, id))
}

func (t *Tx) GetExecution(id uuid.UUID) (model.Execution, error) {
	return scanExecution(t.tx.QueryRow(t.ctx, executionSelect+` WHERE id = $1`, id))
}

func (t *Tx) InsertExecution(e model.Execution) error {
	_, err := t.tx.Exec(t.ctx, `
		INSERT INTO executions (
			id, order_id, asset_id, quantity, price,
			buyer_account_id, seller_account_id, status, version, created_at, updated_at
		) VALUES (
			$1, $2, $3, $4, $5,
			$6, $7, 'PENDING_SETTLEMENT', 0, now(), now()
		)`,
		e.ID, e.OrderID, e.AssetID, numeric(e.Quantity), numeric(e.Price),
		e.BuyerAccountID, e.SellerAccountID,
	)
	return err
}

// ApplyFill increases filled_quantity and moves the order to PARTIALLY_FILLED or FILLED.
// The WHERE clause is the optimistic lock. ok is false when no row changes.
func (t *Tx) ApplyFill(orderID uuid.UUID, version int64, quantity decimal.Decimal) (bool, error) {
	tag, err := t.tx.Exec(t.ctx, `
		UPDATE orders
		SET filled_quantity = filled_quantity + $2,
		    status = CASE
		        WHEN filled_quantity + $2 = quantity THEN 'FILLED'
		        ELSE 'PARTIALLY_FILLED'
		    END,
		    version = version + 1,
		    updated_at = now()
		WHERE id = $1
		  AND version = $3
		  AND status IN ('ACCEPTED', 'WORKING', 'PARTIALLY_FILLED')
		  AND filled_quantity + $2 <= quantity`,
		orderID, numeric(quantity), version,
	)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() == 1, nil
}

// SettlementInsert is the initial PERSISTED instruction written with an execution.
type SettlementInsert struct {
	ID          uuid.UUID
	ExecutionID uuid.UUID
	AssetID     uuid.UUID
	Mint        string
	Source      string
	Destination string
	AmountRaw   uint64
	PayloadHash []byte
}

func (t *Tx) InsertSettlement(in SettlementInsert) error {
	_, err := t.tx.Exec(t.ctx, `
		INSERT INTO settlement_instructions (
			id, execution_id, asset_id, mint, source_token_account, dest_token_account,
			amount_raw, status, payload_hash, attempt_count, version, created_at, updated_at
		) VALUES (
			$1, $2, $3, $4, $5, $6,
			$7, 'PERSISTED', $8, 0, 0, now(), now()
		)`,
		in.ID, in.ExecutionID, in.AssetID, in.Mint, in.Source, in.Destination,
		numericU64(in.AmountRaw), in.PayloadHash,
	)
	return err
}

// OutboxSettlement is the SettlementRequested payload.
type OutboxSettlement struct {
	SettlementID       uuid.UUID
	ExecutionID        uuid.UUID
	OrderID            uuid.UUID
	AssetID            uuid.UUID
	Mint               string
	SourceTokenAccount string
	DestTokenAccount   string
	AmountRaw          uint64
	PayloadHashHex     string
}

func (t *Tx) InsertSettlementRequested(ev OutboxSettlement) error {
	body, err := json.Marshal(map[string]string{
		"settlement_id":        ev.SettlementID.String(),
		"execution_id":         ev.ExecutionID.String(),
		"order_id":             ev.OrderID.String(),
		"asset_id":             ev.AssetID.String(),
		"mint":                 ev.Mint,
		"source_token_account": ev.SourceTokenAccount,
		"dest_token_account":   ev.DestTokenAccount,
		"amount_raw":           strconv.FormatUint(ev.AmountRaw, 10),
		"payload_hash":         ev.PayloadHashHex,
	})
	if err != nil {
		return err
	}
	_, err = t.tx.Exec(t.ctx, `
		INSERT INTO outbox (aggregate_type, aggregate_id, event_type, payload, created_at)
		VALUES ('settlement', $1, 'SettlementRequested', $2::jsonb, now())`,
		ev.SettlementID, string(body),
	)
	return err
}

const settlementSelect = `
	SELECT id, execution_id, status, signature, finalized_slot, last_error
	FROM settlement_instructions`

func scanSettlement(row pgx.Row) (model.Settlement, error) {
	var s model.Settlement
	err := row.Scan(&s.ID, &s.ExecutionID, &s.Status, &s.Signature, &s.FinalizedSlot, &s.LastError)
	if errors.Is(err, pgx.ErrNoRows) {
		return model.Settlement{}, ErrNotFound
	}
	return s, err
}

func (t *Tx) GetSettlementByExecution(executionID uuid.UUID) (model.Settlement, error) {
	return scanSettlement(t.tx.QueryRow(t.ctx, settlementSelect+` WHERE execution_id = $1`, executionID))
}

func (s *Store) GetSettlementByExecution(ctx context.Context, executionID uuid.UUID) (model.Settlement, error) {
	defer s.observe("get_settlement_by_execution", time.Now())
	qctx, cancel := s.query(ctx)
	defer cancel()
	return scanSettlement(s.pool.QueryRow(qctx, settlementSelect+` WHERE execution_id = $1`, executionID))
}

func (s *Store) GetSettlement(ctx context.Context, id uuid.UUID) (model.Settlement, error) {
	defer s.observe("get_settlement", time.Now())
	qctx, cancel := s.query(ctx)
	defer cancel()
	return scanSettlement(s.pool.QueryRow(qctx, settlementSelect+` WHERE id = $1`, id))
}

func (s *Store) ListExecutionsByOrder(ctx context.Context, orderID uuid.UUID) ([]model.ExecutionDetail, error) {
	defer s.observe("list_executions", time.Now())
	qctx, cancel := s.query(ctx)
	defer cancel()
	rows, err := s.pool.Query(qctx, `
		SELECT e.id, e.quantity, e.price, e.buyer_account_id, e.seller_account_id, e.status,
		       s.id, s.execution_id, s.status, s.signature, s.finalized_slot, s.last_error
		FROM executions e
		LEFT JOIN settlement_instructions s ON s.execution_id = e.id
		WHERE e.order_id = $1 OR e.buy_order_id = $1 OR e.sell_order_id = $1
		ORDER BY e.created_at, e.id`, orderID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []model.ExecutionDetail{}
	for rows.Next() {
		var d model.ExecutionDetail
		var qty, price pgtype.Numeric
		var settlementID, settlementExecutionID pgtype.UUID
		var settlementStatus *string
		var signature, lastError *string
		var slot *int64
		if err := rows.Scan(
			&d.ID, &qty, &price, &d.BuyerAccountID, &d.SellerAccountID, &d.Status,
			&settlementID, &settlementExecutionID, &settlementStatus, &signature, &slot, &lastError,
		); err != nil {
			return nil, err
		}
		d.Quantity, err = fromNumeric(qty)
		if err != nil {
			return nil, err
		}
		d.Price, err = fromNumeric(price)
		if err != nil {
			return nil, err
		}
		if settlementID.Valid && settlementExecutionID.Valid && settlementStatus != nil {
			d.Settlement = &model.Settlement{
				ID:            uuid.UUID(settlementID.Bytes),
				ExecutionID:   uuid.UUID(settlementExecutionID.Bytes),
				Status:        *settlementStatus,
				Signature:     signature,
				FinalizedSlot: slot,
				LastError:     lastError,
			}
		}
		out = append(out, d)
	}
	return out, rows.Err()
}
