package store

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"settlement-worker/internal/model"
)

const instructionSelect = `
	SELECT id, execution_id, asset_id, mint, source_token_account, dest_token_account,
	       amount_raw, status, nonce_account, signature, payload_hash, signed_payload_hash,
	       signed_tx, nonce_blockhash, attempt_count, lease_until, lease_owner, last_error,
	       finalized_slot, version, created_at, updated_at
	FROM settlement_instructions`

func scanInstruction(row pgx.Row) (model.Instruction, error) {
	var in model.Instruction
	var amount pgtype.Numeric
	err := row.Scan(
		&in.ID, &in.ExecutionID, &in.AssetID, &in.Mint, &in.Source, &in.Destination,
		&amount, &in.Status, &in.NonceAccount, &in.Signature, &in.PayloadHash, &in.SignedPayloadHash,
		&in.SignedTx, &in.NonceBlockhash, &in.AttemptCount, &in.LeaseUntil, &in.LeaseOwner, &in.LastError,
		&in.FinalizedSlot, &in.Version, &in.CreatedAt, &in.UpdatedAt,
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

func (s *Store) Claim(ctx context.Context, worker string, statuses []string) (model.Instruction, error) {
	tx, err := s.Begin(ctx)
	if err != nil {
		return model.Instruction{}, err
	}
	defer tx.Rollback()
	in, err := scanInstruction(tx.tx.QueryRow(tx.ctx, `
		UPDATE settlement_instructions
		SET lease_owner = $1, lease_until = now() + interval '30 seconds'
		WHERE id = (
			SELECT id FROM settlement_instructions
			WHERE status = ANY($2)
			  AND (lease_until IS NULL OR lease_until < now())
			  AND NOT (
			    status = 'PERSISTED'
			    AND EXISTS (
			      SELECT 1 FROM asset_settlement_freezes f
			      WHERE f.asset_id = settlement_instructions.asset_id
			    )
			  )
			ORDER BY created_at
			FOR UPDATE SKIP LOCKED
			LIMIT 1
		)
		RETURNING id, execution_id, asset_id, mint, source_token_account, dest_token_account,
		          amount_raw, status, nonce_account, signature, payload_hash, signed_payload_hash,
		          signed_tx, nonce_blockhash, attempt_count, lease_until, lease_owner, last_error,
		          finalized_slot, version, created_at, updated_at`,
		worker, statuses,
	))
	if err != nil {
		return model.Instruction{}, err
	}
	if err := tx.Commit(); err != nil {
		return model.Instruction{}, err
	}
	return in, nil
}

func (s *Store) Renew(ctx context.Context, id uuid.UUID, worker string, hold time.Duration) error {
	qctx, cancel := s.query(ctx)
	defer cancel()
	if hold <= 0 {
		hold = 30 * time.Second
	}
	_, err := s.pool.Exec(qctx, `
		UPDATE settlement_instructions
		SET lease_until = now() + ($3 * interval '1 millisecond')
		WHERE id = $1 AND lease_owner = $2 AND status <> 'FINALIZED'`,
		id, worker, hold.Milliseconds(),
	)
	return err
}

func (s *Store) BindNonce(ctx context.Context, id uuid.UUID, version int64, worker string) (string, error) {
	tx, err := s.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()

	var existing *string
	if err := tx.tx.QueryRow(tx.ctx, `
		SELECT nonce_account FROM settlement_instructions
		WHERE id = $1 AND version = $2 AND lease_owner = $3`, id, version, worker,
	).Scan(&existing); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", ErrNotFound
		}
		return "", err
	}
	if existing != nil && *existing != "" {
		if err := tx.Commit(); err != nil {
			return "", err
		}
		return *existing, nil
	}

	var address string
	err = tx.tx.QueryRow(tx.ctx, `
		UPDATE nonce_accounts
		SET status = 'LEASED', settlement_id = $1, leased_until = now() + interval '30 seconds'
		WHERE address = (
			SELECT address FROM nonce_accounts
			WHERE status = 'FREE'
			ORDER BY address
			FOR UPDATE SKIP LOCKED
			LIMIT 1
		)
		RETURNING address`, id,
	).Scan(&address)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", err
	}
	tag, err := tx.tx.Exec(tx.ctx, `
		UPDATE settlement_instructions
		SET nonce_account = $2, version = version + 1, updated_at = now()
		WHERE id = $1 AND version = $3 AND status = 'PERSISTED' AND status <> 'FINALIZED'`,
		id, address, version,
	)
	if err != nil {
		return "", err
	}
	if tag.RowsAffected() != 1 {
		return "", ErrNotFound
	}
	if err := tx.Commit(); err != nil {
		return "", err
	}
	return address, nil
}

func (s *Store) ReleaseNonce(ctx context.Context, id uuid.UUID, clearBinding bool) error {
	tx, err := s.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.tx.Exec(tx.ctx, `
		UPDATE nonce_accounts
		SET status = 'FREE', settlement_id = NULL, leased_until = NULL
		WHERE settlement_id = $1`, id); err != nil {
		return err
	}
	if clearBinding {
		if _, err := tx.tx.Exec(tx.ctx, `
			UPDATE settlement_instructions
			SET nonce_account = NULL, nonce_blockhash = NULL, updated_at = now()
			WHERE id = $1 AND status <> 'FINALIZED'`, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

type Transition struct {
	ID            uuid.UUID
	Version       int64
	From          string
	To            string
	Signature     *string
	SignedHash    []byte
	SignedTx      []byte
	NonceHash     *string
	LastError     *string
	FinalizedSlot *int64
	IncAttempt    bool
	ExecutionTo   string
	AttemptStatus string
	AttemptError  *string
	ReleaseNonce  bool
}

func (s *Store) Transition(ctx context.Context, tr Transition) (model.Instruction, bool, error) {
	tx, err := s.Begin(ctx)
	if err != nil {
		return model.Instruction{}, false, err
	}
	defer tx.Rollback()

	tag, err := tx.tx.Exec(tx.ctx, `
		UPDATE settlement_instructions
		SET status = $1,
		    version = version + 1,
		    updated_at = now(),
		    signature = COALESCE($5, signature),
		    signed_payload_hash = COALESCE($6, signed_payload_hash),
		    signed_tx = COALESCE($7, signed_tx),
		    nonce_blockhash = COALESCE($8, nonce_blockhash),
		    last_error = $9,
		    finalized_slot = COALESCE($10, finalized_slot),
		    attempt_count = attempt_count + CASE WHEN $11 THEN 1 ELSE 0 END
		WHERE id = $2 AND version = $3 AND status = $4 AND status <> 'FINALIZED'`,
		tr.To, tr.ID, tr.Version, tr.From, tr.Signature, tr.SignedHash, tr.SignedTx,
		tr.NonceHash, tr.LastError, tr.FinalizedSlot, tr.IncAttempt,
	)
	if err != nil {
		return model.Instruction{}, false, err
	}
	if tag.RowsAffected() != 1 {
		current, getErr := scanInstruction(tx.tx.QueryRow(tx.ctx, instructionSelect+` WHERE id = $1`, tr.ID))
		if getErr != nil {
			return model.Instruction{}, false, getErr
		}
		return current, false, tx.Commit()
	}

	if tr.ExecutionTo != "" {
		if tr.To == model.StatusFinalized {
			execTag, err := tx.tx.Exec(tx.ctx, `
				UPDATE executions
				SET status = 'SETTLED', version = version + 1, updated_at = now()
				WHERE id = (SELECT execution_id FROM settlement_instructions WHERE id = $1 AND status = 'FINALIZED')`,
				tr.ID,
			)
			if err != nil {
				return model.Instruction{}, false, err
			}
			if execTag.RowsAffected() != 1 {
				return model.Instruction{}, false, errors.New("execution was not updated with FINALIZED settlement")
			}
		} else {
			if _, err := tx.tx.Exec(tx.ctx, `
				UPDATE executions
				SET status = $2, version = version + 1, updated_at = now()
				WHERE id = (SELECT execution_id FROM settlement_instructions WHERE id = $1)`,
				tr.ID, tr.ExecutionTo,
			); err != nil {
				return model.Instruction{}, false, err
			}
		}
	}

	if tr.AttemptStatus != "" {
		if _, err := tx.tx.Exec(tx.ctx, `
			INSERT INTO chain_tx_attempts (settlement_id, signature, nonce_account, status, rpc_error, created_at)
			SELECT id, signature, nonce_account, $2, $3, now()
			FROM settlement_instructions WHERE id = $1`,
			tr.ID, tr.AttemptStatus, tr.AttemptError,
		); err != nil {
			return model.Instruction{}, false, err
		}
	}

	if tr.ReleaseNonce {
		if _, err := tx.tx.Exec(tx.ctx, `
			UPDATE nonce_accounts
			SET status = 'FREE', settlement_id = NULL, leased_until = NULL
			WHERE settlement_id = $1`, tr.ID); err != nil {
			return model.Instruction{}, false, err
		}
	}

	if tr.To == model.StatusSigned || tr.To == model.StatusConfirming || tr.To == model.StatusFinalized {
		if _, err := tx.tx.Exec(tx.ctx, `
			UPDATE outbox
			SET published_at = COALESCE(published_at, now())
			WHERE aggregate_type = 'settlement' AND aggregate_id = $1 AND event_type = 'SettlementRequested'`,
			tr.ID,
		); err != nil {
			return model.Instruction{}, false, err
		}
	}

	current, err := scanInstruction(tx.tx.QueryRow(tx.ctx, instructionSelect+` WHERE id = $1`, tr.ID))
	if err != nil {
		return model.Instruction{}, false, err
	}
	if err := tx.Commit(); err != nil {
		return model.Instruction{}, false, err
	}
	return current, true, nil
}

func (s *Store) Resign(ctx context.Context, id uuid.UUID, version int64) (model.Instruction, bool, error) {
	tx, err := s.Begin(ctx)
	if err != nil {
		return model.Instruction{}, false, err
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
		    updated_at = now()
		WHERE id = $1 AND version = $2 AND status = 'FAILED' AND status <> 'FINALIZED'`,
		id, version,
	)
	if err != nil {
		return model.Instruction{}, false, err
	}
	if tag.RowsAffected() != 1 {
		current, getErr := scanInstruction(tx.tx.QueryRow(tx.ctx, instructionSelect+` WHERE id = $1`, id))
		if getErr != nil {
			return model.Instruction{}, false, getErr
		}
		return current, false, tx.Commit()
	}
	if _, err := tx.tx.Exec(tx.ctx, `
		UPDATE nonce_accounts
		SET status = 'FREE', settlement_id = NULL, leased_until = NULL
		WHERE settlement_id = $1`, id); err != nil {
		return model.Instruction{}, false, err
	}
	if _, err := tx.tx.Exec(tx.ctx, `
		INSERT INTO chain_tx_attempts (settlement_id, status, created_at)
		VALUES ($1, 'RESIGN', now())`, id); err != nil {
		return model.Instruction{}, false, err
	}
	current, err := scanInstruction(tx.tx.QueryRow(tx.ctx, instructionSelect+` WHERE id = $1`, id))
	if err != nil {
		return model.Instruction{}, false, err
	}
	if err := tx.Commit(); err != nil {
		return model.Instruction{}, false, err
	}
	return current, true, nil
}

func (s *Store) SeedNonces(ctx context.Context, authority string, addresses []string) error {
	qctx, cancel := s.query(ctx)
	defer cancel()
	for _, addr := range addresses {
		if _, err := s.pool.Exec(qctx, `
			INSERT INTO nonce_accounts (address, authority, status)
			VALUES ($1, $2, 'FREE')
			ON CONFLICT (address) DO NOTHING`, addr, authority); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) DestAccount(ctx context.Context, destATA, mint string) (string, string, error) {
	qctx, cancel := s.query(ctx)
	defer cancel()
	var owner, tokenProgram string
	err := s.pool.QueryRow(qctx, `
		SELECT aa.owner_pubkey, a.token_program
		FROM asset_accounts aa
		JOIN assets a ON a.id = aa.asset_id
		WHERE aa.token_account = $1 AND a.mint = $2`, destATA, mint,
	).Scan(&owner, &tokenProgram)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", ErrNotFound
	}
	return owner, tokenProgram, err
}

func (s *Store) CountByStatus(ctx context.Context) (map[string]int, error) {
	qctx, cancel := s.query(ctx)
	defer cancel()
	rows, err := s.pool.Query(qctx, `SELECT status, count(*) FROM settlement_instructions GROUP BY status`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var status string
		var n int
		if err := rows.Scan(&status, &n); err != nil {
			return nil, err
		}
		out[status] = n
	}
	return out, rows.Err()
}

func (s *Store) FreeNonces(ctx context.Context) (int, error) {
	qctx, cancel := s.query(ctx)
	defer cancel()
	var n int
	err := s.pool.QueryRow(qctx, `SELECT count(*) FROM nonce_accounts WHERE status = 'FREE'`).Scan(&n)
	return n, err
}

func (s *Store) SetLastError(ctx context.Context, id uuid.UUID, version int64, status, lastError string, hold time.Duration) error {
	qctx, cancel := s.query(ctx)
	defer cancel()
	if hold <= 0 {
		hold = 2 * time.Second
	}
	_, err := s.pool.Exec(qctx, `
		UPDATE settlement_instructions
		SET last_error = $4, lease_until = now() + ($5 * interval '1 millisecond'), updated_at = now()
		WHERE id = $1 AND version = $2 AND status = $3 AND status <> 'FINALIZED'`,
		id, version, status, lastError, hold.Milliseconds(),
	)
	return err
}
