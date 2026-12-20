package solana

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/google/uuid"

	"settlement-worker/internal/chain"
)

// Resolver looks up destination owner and token program from configuration tables.
type Resolver interface {
	DestAccount(ctx context.Context, destATA, mint string) (owner, tokenProgram string, err error)
}

// Gateway builds, simulates, sends, and reads settlement transactions.
type Gateway struct {
	rpc       *RPC
	programID string
	authority string
	feePayer  string
	nonceAuth string
	resolver  Resolver
}

func NewGateway(rpc *RPC, programID, authority, feePayer, nonceAuth string, resolver Resolver) *Gateway {
	if feePayer == "" {
		feePayer = authority
	}
	if nonceAuth == "" {
		nonceAuth = authority
	}
	return &Gateway{
		rpc:       rpc,
		programID: programID,
		authority: authority,
		feePayer:  feePayer,
		nonceAuth: nonceAuth,
		resolver:  resolver,
	}
}

func (g *Gateway) Build(ctx context.Context, in chain.Settlement) (chain.UnsignedTx, error) {
	if in.NonceAccount == "" {
		return chain.UnsignedTx{}, chain.Business("NONCE_REQUIRED", fmt.Errorf("nonce account is required"))
	}
	nonceInfo, err := g.rpc.getAccountInfo(ctx, in.NonceAccount, "confirmed", 5*time.Second)
	if err != nil {
		return chain.UnsignedTx{}, err
	}
	if !nonceInfo.Found {
		return chain.UnsignedTx{}, chain.Business("NONCE_ACCOUNT_MISSING", fmt.Errorf("nonce account not found"))
	}
	blockhash, err := parseNonceBlockhash(nonceInfo.Data)
	if err != nil {
		return chain.UnsignedTx{}, chain.Business("NONCE_ACCOUNT_INVALID", err)
	}

	tokenProgram, destOwner, createATA, err := g.destinationPlan(ctx, in)
	if err != nil {
		return chain.UnsignedTx{}, err
	}
	pda, err := SettlementPDA(g.programID, in.ID)
	if err != nil {
		return chain.UnsignedTx{}, err
	}

	ixs := []instruction{advanceNonceIx(in.NonceAccount, g.nonceAuth)}
	if createATA {
		ixs = append(ixs, createATAIx(g.feePayer, in.Destination, destOwner, in.Mint, tokenProgram))
	}
	ixs = append(ixs, settleIx(g.programID, g.feePayer, g.authority, in.Source, in.Destination, in.Mint, pda, tokenProgram, in.ID, in.AmountRaw))

	msg, err := compileLegacy(g.feePayer, ixs, blockhash)
	if err != nil {
		return chain.UnsignedTx{}, err
	}
	tx := versionedTx{
		Signatures: unsignedSignatures(int(msg.NumRequiredSignatures)),
		Message:    msg,
	}
	if err := g.rpc.simulate(ctx, encodeWire(tx)); err != nil {
		return chain.UnsignedTx{}, err
	}
	return chain.UnsignedTx{Bytes: encodeBincode(tx), NonceBlockhash: blockhash}, nil
}

func (g *Gateway) destinationPlan(ctx context.Context, in chain.Settlement) (tokenProgram, destOwner string, createATA bool, err error) {
	mintInfo, err := g.rpc.getAccountInfo(ctx, in.Mint, "confirmed", 5*time.Second)
	if err != nil {
		return "", "", false, err
	}
	if !mintInfo.Found {
		return "", "", false, chain.Business("MINT_MISMATCH", fmt.Errorf("mint account missing"))
	}
	tokenProgram = mintInfo.Owner
	if tokenProgram != TokenProgramID && tokenProgram != Token2022ProgramID {
		return "", "", false, chain.Business("BAD_TOKEN_PROGRAM", fmt.Errorf("mint owner %s", tokenProgram))
	}

	destInfo, err := g.rpc.getAccountInfo(ctx, in.Destination, "confirmed", 5*time.Second)
	if err != nil {
		return "", "", false, err
	}
	if destInfo.Found {
		mint, err := parseTokenMint(destInfo.Data)
		if err != nil {
			return "", "", false, chain.Business("ACCOUNT_MISMATCH", err)
		}
		if mint != in.Mint {
			return "", "", false, chain.Business("MINT_MISMATCH", fmt.Errorf("destination mint"))
		}
		return tokenProgram, "", false, nil
	}
	if g.resolver == nil {
		return "", "", false, chain.Business("ACCOUNT_NOT_LINKED", fmt.Errorf("destination ata missing"))
	}
	owner, configuredProgram, err := g.resolver.DestAccount(ctx, in.Destination, in.Mint)
	if err != nil {
		return "", "", false, err
	}
	if configuredProgram != "" && configuredProgram != tokenProgram {
		return "", "", false, chain.Business("BAD_TOKEN_PROGRAM", fmt.Errorf("configured token program"))
	}
	derived, err := AssociatedTokenAddress(owner, in.Mint, tokenProgram)
	if err != nil {
		return "", "", false, err
	}
	if derived != in.Destination {
		return "", "", false, chain.Business("ACCOUNT_MISMATCH", fmt.Errorf("destination is not the owner ata"))
	}
	return tokenProgram, owner, true, nil
}

func (g *Gateway) Send(ctx context.Context, tx chain.SignedTx) (string, error) {
	decoded, err := decodeBincode(tx.Bytes)
	if err != nil {
		return "", chain.Business("BAD_TRANSACTION", err)
	}
	sig, err := g.rpc.send(ctx, encodeWire(decoded))
	if err != nil {
		return "", classifySendErr(err)
	}
	if tx.Signature != "" && sig != tx.Signature {
		return sig, nil
	}
	return sig, nil
}

func (g *Gateway) SignatureStatus(ctx context.Context, sig string) (chain.Status, error) {
	return g.rpc.signatureStatus(ctx, sig)
}

func (g *Gateway) SettlementExists(ctx context.Context, settlementID uuid.UUID) (bool, error) {
	_, found, err := g.ReadSettlement(ctx, settlementID)
	return found, err
}

func (g *Gateway) TokenAmount(ctx context.Context, ata string) (uint64, error) {
	info, err := g.rpc.getAccountInfo(ctx, ata, "confirmed", 5*time.Second)
	if err != nil {
		return 0, err
	}
	if !info.Found {
		return 0, chain.Business("SOURCE_ACCOUNT_MISSING", fmt.Errorf("token account %s missing", ata))
	}
	amount, err := parseTokenAmount(info.Data)
	if err != nil {
		return 0, chain.Business("ACCOUNT_MISMATCH", err)
	}
	return amount, nil
}

func (g *Gateway) NonceBlockhash(ctx context.Context, nonceAccount string) (string, error) {
	info, err := g.rpc.getAccountInfo(ctx, nonceAccount, "confirmed", 3*time.Second)
	if err != nil {
		return "", err
	}
	if !info.Found {
		return "", chain.Business("NONCE_ACCOUNT_MISSING", fmt.Errorf("nonce account not found"))
	}
	return parseNonceBlockhash(info.Data)
}

func (g *Gateway) ReadSettlement(ctx context.Context, settlementID uuid.UUID) (chain.Record, bool, error) {
	pda, err := SettlementPDA(g.programID, settlementID)
	if err != nil {
		return chain.Record{}, false, err
	}
	info, err := g.rpc.getAccountInfo(ctx, pda, "finalized", 5*time.Second)
	if err != nil {
		return chain.Record{}, false, err
	}
	if !info.Found {
		return chain.Record{}, false, nil
	}
	fields, err := parseSettlementRecord(info.Data)
	if err != nil {
		return chain.Record{}, true, chain.UnknownProgram(err)
	}
	return chain.Record{
		SettlementID: fields.ID,
		Mint:         fields.Mint,
		Source:       fields.Source,
		Destination:  fields.Destination,
		AmountRaw:    fields.AmountRaw,
		Slot:         fields.Slot,
	}, true, nil
}

func (g *Gateway) TokenDeltas(ctx context.Context, sig, source, dest string) (chain.TokenDelta, error) {
	meta, keys, err := g.rpc.getTransaction(ctx, sig)
	if err != nil {
		return chain.TokenDelta{}, err
	}
	srcIdx, dstIdx := indexOf(keys, source), indexOf(keys, dest)
	if srcIdx < 0 || dstIdx < 0 {
		return chain.TokenDelta{}, chain.UnknownProgram(fmt.Errorf("token accounts missing from transaction"))
	}
	srcBefore, srcAfter, err := balances(meta, srcIdx)
	if err != nil {
		return chain.TokenDelta{}, err
	}
	dstBefore, dstAfter, err := balances(meta, dstIdx)
	if err != nil {
		return chain.TokenDelta{}, err
	}
	return chain.TokenDelta{
		SourceBefore: srcBefore,
		SourceAfter:  srcAfter,
		DestBefore:   dstBefore,
		DestAfter:    dstAfter,
		Slot:         meta.Slot,
	}, nil
}

func indexOf(keys []string, want string) int {
	for i, key := range keys {
		if key == want {
			return i
		}
	}
	return -1
}

func balances(meta txMeta, accountIndex int) (before, after uint64, err error) {
	before, err = findBalance(meta.Pre, accountIndex)
	if err != nil {
		return 0, 0, err
	}
	after, err = findBalance(meta.Post, accountIndex)
	return before, after, err
}

func findBalance(rows []tokenBalance, accountIndex int) (uint64, error) {
	for _, row := range rows {
		if row.AccountIndex == accountIndex {
			n, err := strconv.ParseUint(row.UITokenAmount.Amount, 10, 64)
			if err != nil {
				return 0, chain.UnknownProgram(err)
			}
			return n, nil
		}
	}
	return 0, nil
}

// DecodeSigned converts signer output into stored bytes and the first signature.
func DecodeSigned(raw []byte) (chain.SignedTx, error) {
	tx, err := decodeBincode(raw)
	if err != nil {
		return chain.SignedTx{}, err
	}
	return chain.SignedTx{Bytes: raw, Signature: firstSignature(tx)}, nil
}
