package solana

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"

	"reconciler/internal/chain"
	"reconciler/internal/model"
)

// Gateway reads signatures, PDAs, nonce accounts, and finalized transactions.
type Gateway struct {
	rpc       *RPC
	programID string
}

func NewGateway(rpc *RPC, programID string) *Gateway {
	return &Gateway{rpc: rpc, programID: programID}
}

func (g *Gateway) SignatureStatus(ctx context.Context, sig string) (model.Status, error) {
	return g.rpc.signatureStatus(ctx, sig)
}

func (g *Gateway) SettlementExists(ctx context.Context, settlementID uuid.UUID) (bool, error) {
	_, found, err := g.ReadSettlement(ctx, settlementID)
	return found, err
}

func (g *Gateway) ReadSettlement(ctx context.Context, settlementID uuid.UUID) (model.Record, bool, error) {
	pda, err := SettlementPDA(g.programID, settlementID)
	if err != nil {
		return model.Record{}, false, err
	}
	info, err := g.rpc.getAccountInfo(ctx, pda, "finalized", 5*time.Second)
	if err != nil {
		return model.Record{}, false, err
	}
	if !info.Found {
		return model.Record{}, false, nil
	}
	fields, err := parseSettlementRecord(info.Data)
	if err != nil {
		return model.Record{}, true, chain.Transport(err)
	}
	return model.Record{
		SettlementID: fields.ID,
		Mint:         fields.Mint,
		Source:       fields.Source,
		Destination:  fields.Destination,
		AmountRaw:    fields.AmountRaw,
		Slot:         fields.Slot,
	}, true, nil
}

func (g *Gateway) TransactionFinalized(ctx context.Context, sig string) (bool, error) {
	return g.rpc.transactionFinalized(ctx, sig)
}

func (g *Gateway) NonceBlockhash(ctx context.Context, nonceAccount string) (string, error) {
	info, err := g.rpc.getAccountInfo(ctx, nonceAccount, "confirmed", 3*time.Second)
	if err != nil {
		return "", err
	}
	if !info.Found {
		return "", chain.Transport(fmt.Errorf("nonce account not found"))
	}
	return parseNonceBlockhash(info.Data)
}
