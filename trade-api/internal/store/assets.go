package store

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"rwa/internal/model"
)

func scanAsset(mint, name *string, a *model.Asset) {
	if name != nil && *name != "" {
		a.Name = *name
		return
	}
	if mint != nil {
		a.Name = *mint
	}
}

func (t *Tx) GetAsset(id uuid.UUID) (model.Asset, error) {
	var a model.Asset
	var name *string
	err := t.tx.QueryRow(t.ctx, `
		SELECT id, mint, name, decimals, token_program, tradable
		FROM assets
		WHERE id = $1`, id).Scan(&a.ID, &a.Mint, &name, &a.Decimals, &a.TokenProgram, &a.Tradable)
	if errors.Is(err, pgx.ErrNoRows) {
		return model.Asset{}, ErrNotFound
	}
	if err != nil {
		return model.Asset{}, err
	}
	scanAsset(&a.Mint, name, &a)
	return a, nil
}

func (s *Store) ListTradableAssets(ctx context.Context) ([]model.Asset, error) {
	defer s.observe("list_assets", time.Now())
	qctx, cancel := s.query(ctx)
	defer cancel()
	rows, err := s.pool.Query(qctx, `
		SELECT id, mint, name, decimals, token_program, tradable
		FROM assets
		WHERE tradable = true
		ORDER BY mint, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.Asset{}
	for rows.Next() {
		var a model.Asset
		var name *string
		if err := rows.Scan(&a.ID, &a.Mint, &name, &a.Decimals, &a.TokenProgram, &a.Tradable); err != nil {
			return nil, err
		}
		scanAsset(&a.Mint, name, &a)
		out = append(out, a)
	}
	return out, rows.Err()
}

func (t *Tx) GetAssetAccount(accountID, assetID uuid.UUID) (model.AssetAccount, error) {
	var a model.AssetAccount
	err := t.tx.QueryRow(t.ctx, `
		SELECT account_id, asset_id, owner_pubkey, token_account
		FROM asset_accounts
		WHERE account_id = $1 AND asset_id = $2`, accountID, assetID).Scan(
		&a.AccountID, &a.AssetID, &a.OwnerPubkey, &a.TokenAccount,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return model.AssetAccount{}, ErrNotFound
	}
	return a, err
}
