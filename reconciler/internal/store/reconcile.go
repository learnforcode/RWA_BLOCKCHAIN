package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"reconciler/internal/model"
)

const instructionSelect = `
	SELECT id, execution_id, asset_id, mint, source_token_account, dest_token_account,
	       amount_raw, status, nonce_account, nonce_blockhash, signature, lease_until,
	       last_error, finalized_slot, version, created_at, updated_at
	FROM settlement_instructions`

func scanInstruction(row pgx.Row) (model.Instruction, error) {
	var in model.Instruction
	var amount pgtype.Numeric
	err := row.Scan(
		&in.ID, &in.ExecutionID, &in.AssetID, &in.Mint, &in.Source, &in.Destination,
		&amount, &in.Status, &in.NonceAccount, &in.NonceBlockhash, &in.Signature, &in.LeaseUntil,
		&in.LastError, &in.FinalizedSlot, &in.Version, &in.CreatedAt, &in.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return model.Instruction{}, ErrNotFound
	}
	if err != nil {
		return model.Instruction{}, err
	}
	in.AmountRaw, err = scanU64(amount)
	return in, err
}

func (s *Store) Get(ctx context.Context, id uuid.UUID) (model.Instruction, error) {
	qctx, cancel := s.query(ctx)
	defer cancel()
	return scanInstruction(s.pool.QueryRow(qctx, instructionSelect+` WHERE id = $1`, id))
}

func (s *Store) ExecutionStatus(ctx context.Context, executionID uuid.UUID) (string, error) {
	qctx, cancel := s.query(ctx)
	defer cancel()
	var status string
	err := s.pool.QueryRow(qctx, `SELECT status FROM executions WHERE id = $1`, executionID).Scan(&status)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNotFound
	}
	return status, err
}

func (s *Store) ListStaleOpen(ctx context.Context, staleBefore time.Time) ([]model.Instruction, error) {
	qctx, cancel := s.query(ctx)
	defer cancel()
	rows, err := s.pool.Query(qctx, instructionSelect+`
		WHERE status IN ('PERSISTED', 'SIGNED', 'BROADCAST', 'CONFIRMING', 'RECONCILE')
		  AND updated_at < $1
		  AND (lease_until IS NULL OR lease_until < now())
		ORDER BY updated_at, id`, staleBefore)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return collectInstructions(rows)
}

func (s *Store) ListRecentFinalized(ctx context.Context, since time.Time) ([]model.Instruction, error) {
	qctx, cancel := s.query(ctx)
	defer cancel()
	rows, err := s.pool.Query(qctx, instructionSelect+`
		WHERE status = 'FINALIZED'
		  AND updated_at >= $1
		  AND (lease_until IS NULL OR lease_until < now())
		ORDER BY updated_at, id`, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return collectInstructions(rows)
}

func collectInstructions(rows pgx.Rows) ([]model.Instruction, error) {
	var out []model.Instruction
	for rows.Next() {
		in, err := scanInstruction(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, in)
	}
	return out, rows.Err()
}

func (s *Store) ListOrphanEvents(ctx context.Context) ([]model.OrphanEvent, error) {
	qctx, cancel := s.query(ctx)
	defer cancel()
	rows, err := s.pool.Query(qctx, `
		SELECT DISTINCT ON (e.settlement_id) e.settlement_id, e.signature, e.slot, e.kind
		FROM chain_events e
		WHERE e.settlement_id IS NOT NULL
		  AND NOT EXISTS (
		    SELECT 1 FROM settlement_instructions s WHERE s.id = e.settlement_id
		  )
		ORDER BY e.settlement_id, e.slot DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.OrphanEvent
	for rows.Next() {
		var ev model.OrphanEvent
		if err := rows.Scan(&ev.SettlementID, &ev.Signature, &ev.Slot, &ev.Kind); err != nil {
			return nil, err
		}
		out = append(out, ev)
	}
	return out, rows.Err()
}

func (s *Store) CountExecutions(ctx context.Context) (int, error) {
	qctx, cancel := s.query(ctx)
	defer cancel()
	var n int
	err := s.pool.QueryRow(qctx, `SELECT count(*) FROM executions`).Scan(&n)
	return n, err
}

func (s *Store) UpsertBreak(ctx context.Context, settlementID uuid.UUID, breakType string, detail map[string]any) (model.Break, bool, error) {
	if detail == nil {
		detail = map[string]any{}
	}
	body, err := json.Marshal(detail)
	if err != nil {
		return model.Break{}, false, err
	}
	tx, err := s.Begin(ctx)
	if err != nil {
		return model.Break{}, false, err
	}
	defer tx.Rollback()

	var existing model.Break
	var raw []byte
	err = tx.tx.QueryRow(tx.ctx, `
		SELECT id, settlement_id, break_type, detail, status, created_at, resolved_at
		FROM reconciliation_breaks
		WHERE settlement_id = $1 AND break_type = $2 AND status = 'OPEN'
		FOR UPDATE`, settlementID, breakType,
	).Scan(&existing.ID, &existing.SettlementID, &existing.BreakType, &raw, &existing.Status, &existing.CreatedAt, &existing.ResolvedAt)
	if err == nil {
		if _, err := tx.tx.Exec(tx.ctx, `
			UPDATE reconciliation_breaks SET detail = $2 WHERE id = $1 AND status = 'OPEN'`,
			existing.ID, body,
		); err != nil {
			return model.Break{}, false, err
		}
		if err := json.Unmarshal(body, &existing.Detail); err != nil {
			return model.Break{}, false, err
		}
		if err := tx.Commit(); err != nil {
			return model.Break{}, false, err
		}
		return existing, false, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return model.Break{}, false, err
	}

	created := model.Break{
		ID:           uuid.New(),
		SettlementID: settlementID,
		BreakType:    breakType,
		Detail:       detail,
		Status:       model.BreakOpen,
		CreatedAt:    time.Now().UTC(),
	}
	_, err = tx.tx.Exec(tx.ctx, `
		INSERT INTO reconciliation_breaks (id, settlement_id, break_type, detail, status, created_at)
		VALUES ($1, $2, $3, $4, 'OPEN', $5)`,
		created.ID, created.SettlementID, created.BreakType, body, created.CreatedAt,
	)
	if IsUniqueViolation(err) {
		tx.Rollback()
		return s.UpsertBreak(ctx, settlementID, breakType, detail)
	}
	if err != nil {
		return model.Break{}, false, err
	}
	if err := tx.Commit(); err != nil {
		return model.Break{}, false, err
	}
	return created, true, nil
}

func (s *Store) OpenBreaks(ctx context.Context, settlementID uuid.UUID) ([]model.Break, error) {
	qctx, cancel := s.query(ctx)
	defer cancel()
	rows, err := s.pool.Query(qctx, `
		SELECT id, settlement_id, break_type, detail, status, created_at, resolved_at
		FROM reconciliation_breaks
		WHERE settlement_id = $1 AND status = 'OPEN'
		ORDER BY created_at`, settlementID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Break
	for rows.Next() {
		var b model.Break
		var raw []byte
		if err := rows.Scan(&b.ID, &b.SettlementID, &b.BreakType, &raw, &b.Status, &b.CreatedAt, &b.ResolvedAt); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(raw, &b.Detail)
		out = append(out, b)
	}
	return out, rows.Err()
}

func (s *Store) InsertAction(ctx context.Context, breakID uuid.UUID, settlementID *uuid.UUID, actor, action, before, after string) error {
	qctx, cancel := s.query(ctx)
	defer cancel()
	_, err := s.pool.Exec(qctx, `
		INSERT INTO reconciliation_actions (break_id, settlement_id, actor, action, before_status, after_status, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, now())`,
		breakID, settlementID, actor, action, nullIfEmpty(before), nullIfEmpty(after),
	)
	return err
}

func (s *Store) Freeze(ctx context.Context, assetID uuid.UUID, reason string, breakID uuid.UUID) error {
	qctx, cancel := s.query(ctx)
	defer cancel()
	_, err := s.pool.Exec(qctx, `
		INSERT INTO asset_settlement_freezes (asset_id, reason, break_id, created_at)
		VALUES ($1, $2, $3, now())
		ON CONFLICT (asset_id) DO NOTHING`, assetID, reason, breakID)
	return err
}

func (s *Store) Frozen(ctx context.Context, assetID uuid.UUID) (bool, error) {
	qctx, cancel := s.query(ctx)
	defer cancel()
	var n int
	err := s.pool.QueryRow(qctx, `SELECT count(*) FROM asset_settlement_freezes WHERE asset_id = $1`, assetID).Scan(&n)
	return n > 0, err
}

func (s *Store) UnfreezeIfClear(ctx context.Context, assetID uuid.UUID) error {
	qctx, cancel := s.query(ctx)
	defer cancel()
	_, err := s.pool.Exec(qctx, `
		DELETE FROM asset_settlement_freezes
		WHERE asset_id = $1
		  AND NOT EXISTS (
		    SELECT 1
		    FROM reconciliation_breaks b
		    JOIN settlement_instructions s ON s.id = b.settlement_id
		    WHERE s.asset_id = $1
		      AND b.status = 'OPEN'
		      AND b.break_type IN ('DB_FINAL_CHAIN_MISSING', 'AMOUNT_MISMATCH')
		  )`, assetID)
	return err
}

func (s *Store) ResolveOpenBreaks(ctx context.Context, settlementID uuid.UUID) ([]model.Break, error) {
	tx, err := s.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	rows, err := tx.tx.Query(tx.ctx, `
		UPDATE reconciliation_breaks
		SET status = 'RESOLVED', resolved_at = now()
		WHERE settlement_id = $1 AND status = 'OPEN'
		RETURNING id, settlement_id, break_type, detail, status, created_at, resolved_at`, settlementID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Break
	for rows.Next() {
		var b model.Break
		var raw []byte
		if err := rows.Scan(&b.ID, &b.SettlementID, &b.BreakType, &raw, &b.Status, &b.CreatedAt, &b.ResolvedAt); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(raw, &b.Detail)
		out = append(out, b)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return out, nil
}

type ApplyResult struct {
	Instruction model.Instruction
	Applied     bool
}

func (s *Store) ApplyFinalized(ctx context.Context, in model.Instruction, slot *int64) (ApplyResult, error) {
	tx, err := s.Begin(ctx)
	if err != nil {
		return ApplyResult{}, err
	}
	defer tx.Rollback()

	tag, err := tx.tx.Exec(tx.ctx, `
		UPDATE settlement_instructions
		SET status = 'FINALIZED',
		    version = version + 1,
		    updated_at = now(),
		    finalized_slot = COALESCE($4, finalized_slot),
		    last_error = NULL,
		    lease_until = NULL,
		    lease_owner = NULL
		WHERE id = $1 AND version = $2 AND status = $3 AND status <> 'FINALIZED'`,
		in.ID, in.Version, in.Status, slot,
	)
	if err != nil {
		return ApplyResult{}, err
	}
	if tag.RowsAffected() != 1 {
		current, getErr := scanInstruction(tx.tx.QueryRow(tx.ctx, instructionSelect+` WHERE id = $1`, in.ID))
		if getErr != nil {
			return ApplyResult{}, getErr
		}
		return ApplyResult{Instruction: current, Applied: false}, tx.Commit()
	}
	execTag, err := tx.tx.Exec(tx.ctx, `
		UPDATE executions
		SET status = 'SETTLED', version = version + 1, updated_at = now()
		WHERE id = (SELECT execution_id FROM settlement_instructions WHERE id = $1 AND status = 'FINALIZED')`,
		in.ID,
	)
	if err != nil {
		return ApplyResult{}, err
	}
	if execTag.RowsAffected() != 1 {
		return ApplyResult{}, errors.New("execution was not updated with FINALIZED settlement")
	}
	if _, err := tx.tx.Exec(tx.ctx, `
		UPDATE nonce_accounts
		SET status = 'FREE', settlement_id = NULL, leased_until = NULL
		WHERE settlement_id = $1`, in.ID); err != nil {
		return ApplyResult{}, err
	}
	current, err := scanInstruction(tx.tx.QueryRow(tx.ctx, instructionSelect+` WHERE id = $1`, in.ID))
	if err != nil {
		return ApplyResult{}, err
	}
	if err := tx.Commit(); err != nil {
		return ApplyResult{}, err
	}
	return ApplyResult{Instruction: current, Applied: true}, nil
}

func (s *Store) ApplyReconcile(ctx context.Context, in model.Instruction, lastError string) (ApplyResult, error) {
	tx, err := s.Begin(ctx)
	if err != nil {
		return ApplyResult{}, err
	}
	defer tx.Rollback()
	tag, err := tx.tx.Exec(tx.ctx, `
		UPDATE settlement_instructions
		SET status = 'RECONCILE',
		    version = version + 1,
		    updated_at = now(),
		    last_error = $4,
		    lease_until = NULL,
		    lease_owner = NULL
		WHERE id = $1 AND version = $2 AND status = $3`,
		in.ID, in.Version, in.Status, lastError,
	)
	if err != nil {
		return ApplyResult{}, err
	}
	if tag.RowsAffected() != 1 {
		current, getErr := scanInstruction(tx.tx.QueryRow(tx.ctx, instructionSelect+` WHERE id = $1`, in.ID))
		if getErr != nil {
			return ApplyResult{}, getErr
		}
		return ApplyResult{Instruction: current, Applied: false}, tx.Commit()
	}
	if _, err := tx.tx.Exec(tx.ctx, `
		UPDATE executions
		SET status = 'RECONCILE_REQUIRED', version = version + 1, updated_at = now()
		WHERE id = (SELECT execution_id FROM settlement_instructions WHERE id = $1)`,
		in.ID,
	); err != nil {
		return ApplyResult{}, err
	}
	current, err := scanInstruction(tx.tx.QueryRow(tx.ctx, instructionSelect+` WHERE id = $1`, in.ID))
	if err != nil {
		return ApplyResult{}, err
	}
	if err := tx.Commit(); err != nil {
		return ApplyResult{}, err
	}
	return ApplyResult{Instruction: current, Applied: true}, nil
}

func (s *Store) ApplyRetry(ctx context.Context, in model.Instruction) (ApplyResult, error) {
	tx, err := s.Begin(ctx)
	if err != nil {
		return ApplyResult{}, err
	}
	defer tx.Rollback()
	tag, err := tx.tx.Exec(tx.ctx, `
		UPDATE settlement_instructions
		SET status = 'PERSISTED',
		    signature = NULL,
		    signed_tx = NULL,
		    signed_payload_hash = NULL,
		    nonce_account = NULL,
		    nonce_blockhash = NULL,
		    last_error = NULL,
		    version = version + 1,
		    updated_at = now(),
		    lease_until = NULL,
		    lease_owner = NULL
		WHERE id = $1 AND version = $2 AND status = $3 AND status IN ('FAILED', 'RECONCILE') AND status <> 'FINALIZED'`,
		in.ID, in.Version, in.Status,
	)
	if err != nil {
		return ApplyResult{}, err
	}
	if tag.RowsAffected() != 1 {
		current, getErr := scanInstruction(tx.tx.QueryRow(tx.ctx, instructionSelect+` WHERE id = $1`, in.ID))
		if getErr != nil {
			return ApplyResult{}, getErr
		}
		return ApplyResult{Instruction: current, Applied: false}, tx.Commit()
	}
	if _, err := tx.tx.Exec(tx.ctx, `
		UPDATE nonce_accounts
		SET status = 'FREE', settlement_id = NULL, leased_until = NULL
		WHERE settlement_id = $1`, in.ID); err != nil {
		return ApplyResult{}, err
	}
	if _, err := tx.tx.Exec(tx.ctx, `
		UPDATE executions
		SET status = 'PENDING_SETTLEMENT', version = version + 1, updated_at = now()
		WHERE id = (SELECT execution_id FROM settlement_instructions WHERE id = $1)`,
		in.ID,
	); err != nil {
		return ApplyResult{}, err
	}
	if _, err := tx.tx.Exec(tx.ctx, `
		INSERT INTO chain_tx_attempts (settlement_id, status, created_at)
		VALUES ($1, 'RESIGN', now())`, in.ID); err != nil {
		return ApplyResult{}, err
	}
	current, err := scanInstruction(tx.tx.QueryRow(tx.ctx, instructionSelect+` WHERE id = $1`, in.ID))
	if err != nil {
		return ApplyResult{}, err
	}
	if err := tx.Commit(); err != nil {
		return ApplyResult{}, err
	}
	return ApplyResult{Instruction: current, Applied: true}, nil
}

func (s *Store) CountOpenBreaks(ctx context.Context) (map[string]int, error) {
	qctx, cancel := s.query(ctx)
	defer cancel()
	rows, err := s.pool.Query(qctx, `
		SELECT break_type, count(*) FROM reconciliation_breaks WHERE status = 'OPEN' GROUP BY break_type`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var kind string
		var n int
		if err := rows.Scan(&kind, &n); err != nil {
			return nil, err
		}
		out[kind] = n
	}
	return out, rows.Err()
}

func (s *Store) CountFreezes(ctx context.Context) (int, error) {
	qctx, cancel := s.query(ctx)
	defer cancel()
	var n int
	err := s.pool.QueryRow(qctx, `SELECT count(*) FROM asset_settlement_freezes`).Scan(&n)
	return n, err
}

func nullIfEmpty(v string) *string {
	if v == "" {
		return nil
	}
	return &v
}
