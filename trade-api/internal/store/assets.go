package store

import (
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"rwa/internal/model"
)

func (t *Tx) GetAsset(id uuid.UUID) (model.Asset, error) {
	var a model.Asset
	err := t.tx.QueryRow(t.ctx, `
		SELECT id, mint, decimals, token_program, tradable
		FROM assets
		WHERE id = $1`, id).Scan(&a.ID, &a.Mint, &a.Decimals, &a.TokenProgram, &a.Tradable)
	if errors.Is(err, pgx.ErrNoRows) {
		return model.Asset{}, ErrNotFound
	}
	return a, err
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
