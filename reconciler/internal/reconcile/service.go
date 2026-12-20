package reconcile

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"log/slog"
	"time"

	"github.com/google/uuid"

	"reconciler/internal/chain"
	"reconciler/internal/model"
	"reconciler/internal/store"
)

var (
	ErrNotRetryable = errors.New(model.ErrSettlementNotRetryable)
	ErrMismatch     = errors.New(model.ErrAmountMismatch)
	ErrInvalid      = errors.New(model.ErrInvalidAction)
	ErrTicket       = errors.New(model.ErrTicketRequired)
)

// Repository is the persistence used by reconciliation.
type Repository interface {
	Get(ctx context.Context, id uuid.UUID) (model.Instruction, error)
	ExecutionStatus(ctx context.Context, executionID uuid.UUID) (string, error)
	ListStaleOpen(ctx context.Context, staleBefore time.Time) ([]model.Instruction, error)
	ListRecentFinalized(ctx context.Context, since time.Time) ([]model.Instruction, error)
	ListOrphanEvents(ctx context.Context) ([]model.OrphanEvent, error)
	CountExecutions(ctx context.Context) (int, error)
	UpsertBreak(ctx context.Context, settlementID uuid.UUID, breakType string, detail map[string]any) (model.Break, bool, error)
	OpenBreaks(ctx context.Context, settlementID uuid.UUID) ([]model.Break, error)
	InsertAction(ctx context.Context, breakID uuid.UUID, settlementID *uuid.UUID, actor, action, before, after string) error
	Freeze(ctx context.Context, assetID uuid.UUID, reason string, breakID uuid.UUID) error
	UnfreezeIfClear(ctx context.Context, assetID uuid.UUID) error
	ResolveOpenBreaks(ctx context.Context, settlementID uuid.UUID) ([]model.Break, error)
	ApplyFinalized(ctx context.Context, in model.Instruction, slot *int64) (store.ApplyResult, error)
	ApplyReconcile(ctx context.Context, in model.Instruction, lastError string) (store.ApplyResult, error)
	ApplyRetry(ctx context.Context, in model.Instruction) (store.ApplyResult, error)
	CountOpenBreaks(ctx context.Context) (map[string]int, error)
	CountFreezes(ctx context.Context) (int, error)
}

// Options controls one scan round.
type Options struct {
	StaleAfter        time.Duration
	FinalizedLookback time.Duration
	SampleRatio       float64
	SampleByAsset     bool
	Now               func() time.Time
}

// Service compares off-chain instructions with on-chain evidence.
type Service struct {
	store Repository
	chain chain.Reader
	opt   Options
	log   *slog.Logger
}

func New(store Repository, reader chain.Reader, opt Options, log *slog.Logger) *Service {
	if log == nil {
		log = slog.Default()
	}
	if opt.StaleAfter <= 0 {
		opt.StaleAfter = 5 * time.Minute
	}
	if opt.FinalizedLookback <= 0 {
		opt.FinalizedLookback = 24 * time.Hour
	}
	if opt.SampleRatio <= 0 {
		opt.SampleRatio = 1
	}
	if opt.Now == nil {
		opt.Now = time.Now
	}
	return &Service{store: store, chain: reader, opt: opt, log: log}
}

// Round scans stale instructions, recent FINALIZED rows, and orphan chain events.
func (s *Service) Round(ctx context.Context) error {
	now := s.opt.Now()
	open, err := s.store.ListStaleOpen(ctx, now.Add(-s.opt.StaleAfter))
	if err != nil {
		return err
	}
	for _, in := range open {
		if in.LeaseHeld(now) {
			continue
		}
		if err := s.Inspect(ctx, in); err != nil {
			s.log.Error("inspect open settlement", "settlement_id", in.ID.String(), "err", err)
		}
	}

	finalized, err := s.store.ListRecentFinalized(ctx, now.Add(-s.opt.FinalizedLookback))
	if err != nil {
		return err
	}
	for _, in := range sampleFinalized(finalized, s.opt.SampleRatio, s.opt.SampleByAsset) {
		if in.LeaseHeld(now) {
			continue
		}
		if err := s.Inspect(ctx, in); err != nil {
			s.log.Error("inspect finalized settlement", "settlement_id", in.ID.String(), "err", err)
		}
	}

	orphans, err := s.store.ListOrphanEvents(ctx)
	if err != nil {
		return err
	}
	before, err := s.store.CountExecutions(ctx)
	if err != nil {
		return err
	}
	for _, ev := range orphans {
		if err := s.recordOrphan(ctx, ev); err != nil {
			s.log.Error("record orphan event", "settlement_id", ev.SettlementID.String(), "err", err)
		}
	}
	after, err := s.store.CountExecutions(ctx)
	if err != nil {
		return err
	}
	if after != before {
		return fmt.Errorf("orphan scan inserted executions")
	}
	return nil
}

// Inspect compares one instruction with chain evidence and applies the documented action.
func (s *Service) Inspect(ctx context.Context, in model.Instruction) error {
	log := s.log.With("settlement_id", in.ID.String(), "status", in.Status)
	rec, found, err := s.chain.ReadSettlement(ctx, in.ID)
	if err != nil {
		return err
	}

	if in.Status == model.StatusFinalized {
		return s.inspectFinalized(ctx, in, rec, found)
	}
	if !in.Open() && in.Status != model.StatusFailed {
		return nil
	}

	if found {
		if rec.Matches(in) {
			ok, slot, err := s.chainSettled(ctx, in, rec)
			if err != nil {
				return err
			}
			if !ok {
				return nil
			}
			return s.repairFinalized(ctx, in, slot, model.ActorReconciler, model.ActionAutoRepair)
		}
		return s.markMismatch(ctx, in, rec)
	}

	if in.HasSignature() {
		return s.inspectUnknown(ctx, in)
	}
	log.Debug("open settlement still waiting for chain evidence")
	return nil
}

func (s *Service) inspectFinalized(ctx context.Context, in model.Instruction, rec model.Record, found bool) error {
	if !found {
		return s.markMissing(ctx, in)
	}
	if !rec.Matches(in) {
		return s.markMismatch(ctx, in, rec)
	}
	return nil
}

func (s *Service) inspectUnknown(ctx context.Context, in model.Instruction) error {
	st, err := s.chain.SignatureStatus(ctx, *in.Signature)
	if err != nil {
		return err
	}
	if !st.Missing {
		return nil
	}
	if in.NonceAccount == nil || *in.NonceAccount == "" || in.NonceBlockhash == nil || *in.NonceBlockhash == "" {
		return nil
	}
	live, err := s.chain.NonceBlockhash(ctx, *in.NonceAccount)
	if err != nil {
		return err
	}
	if live != *in.NonceBlockhash {
		return nil
	}
	detail := map[string]any{
		"signature":     *in.Signature,
		"nonce_account": *in.NonceAccount,
		"status":        in.Status,
		"action":        "rebroadcast_original_signature",
	}
	br, created, err := s.store.UpsertBreak(ctx, in.ID, model.BreakStuckUnknown, detail)
	if err != nil {
		return err
	}
	if created {
		sid := in.ID
		_ = s.store.InsertAction(ctx, br.ID, &sid, model.ActorReconciler, model.ActionRecord, in.Status, in.Status)
		s.log.Warn("stuck unknown settlement", "settlement_id", in.ID.String(), "signature", *in.Signature)
	}
	return nil
}

func (s *Service) chainSettled(ctx context.Context, in model.Instruction, rec model.Record) (bool, *int64, error) {
	slot := int64(rec.Slot)
	if !in.HasSignature() {
		return true, &slot, nil
	}
	st, err := s.chain.SignatureStatus(ctx, *in.Signature)
	if err != nil {
		return false, nil, err
	}
	if st.FinalizedOK() {
		if st.Slot != 0 {
			slot = int64(st.Slot)
		}
		return true, &slot, nil
	}
	finalized, err := s.chain.TransactionFinalized(ctx, *in.Signature)
	if err != nil {
		return false, nil, err
	}
	if finalized {
		return true, &slot, nil
	}
	return false, nil, nil
}

func (s *Service) repairFinalized(ctx context.Context, in model.Instruction, slot *int64, actor, action string) error {
	if in.Status == model.StatusFinalized {
		return nil
	}
	res, err := s.store.ApplyFinalized(ctx, in, slot)
	if err != nil {
		return err
	}
	if !res.Applied {
		s.log.Info("finalized write skipped after version conflict", "settlement_id", in.ID.String(), "status", res.Instruction.Status)
		return nil
	}
	br, _, err := s.store.UpsertBreak(ctx, in.ID, model.BreakDBOpenChainFinal, map[string]any{
		"from":   in.Status,
		"to":     model.StatusFinalized,
		"slot":   slot,
		"pda_ok": true,
	})
	if err != nil {
		return err
	}
	sid := in.ID
	if err := s.store.InsertAction(ctx, br.ID, &sid, actor, action, in.Status, model.StatusFinalized); err != nil {
		return err
	}
	if _, err := s.store.ResolveOpenBreaks(ctx, in.ID); err != nil {
		return err
	}
	return s.store.UnfreezeIfClear(ctx, in.AssetID)
}

func (s *Service) markMissing(ctx context.Context, in model.Instruction) error {
	res, err := s.store.ApplyReconcile(ctx, in, model.BreakDBFinalChainMissing)
	if err != nil {
		return err
	}
	current := in
	if res.Applied {
		current = res.Instruction
	} else if res.Instruction.Status != model.StatusReconcile && res.Instruction.Status != model.StatusFinalized {
		return nil
	}
	detail := map[string]any{"status": in.Status, "pda": false}
	br, created, err := s.store.UpsertBreak(ctx, in.ID, model.BreakDBFinalChainMissing, detail)
	if err != nil {
		return err
	}
	if err := s.store.Freeze(ctx, in.AssetID, model.BreakDBFinalChainMissing, br.ID); err != nil {
		return err
	}
	if created || res.Applied {
		sid := in.ID
		after := current.Status
		if res.Applied {
			after = model.StatusReconcile
		}
		_ = s.store.InsertAction(ctx, br.ID, &sid, model.ActorReconciler, model.ActionFreeze, in.Status, after)
		s.log.Warn("finalized settlement missing pda", "settlement_id", in.ID.String(), "asset_id", in.AssetID.String())
	}
	return nil
}

func (s *Service) markMismatch(ctx context.Context, in model.Instruction, rec model.Record) error {
	if in.Status != model.StatusReconcile {
		res, err := s.store.ApplyReconcile(ctx, in, model.BreakAmountMismatch)
		if err != nil {
			return err
		}
		if !res.Applied && res.Instruction.Status != model.StatusReconcile {
			return nil
		}
	}
	detail := map[string]any{
		"instruction_mint":   in.Mint,
		"instruction_source": in.Source,
		"instruction_dest":   in.Destination,
		"instruction_amount": in.AmountRaw,
		"pda_mint":           rec.Mint,
		"pda_source":         rec.Source,
		"pda_dest":           rec.Destination,
		"pda_amount":         rec.AmountRaw,
	}
	br, created, err := s.store.UpsertBreak(ctx, in.ID, model.BreakAmountMismatch, detail)
	if err != nil {
		return err
	}
	if err := s.store.Freeze(ctx, in.AssetID, model.BreakAmountMismatch, br.ID); err != nil {
		return err
	}
	if created {
		sid := in.ID
		_ = s.store.InsertAction(ctx, br.ID, &sid, model.ActorReconciler, model.ActionFreeze, in.Status, model.StatusReconcile)
		s.log.Warn("settlement pda mismatch", "settlement_id", in.ID.String(), "asset_id", in.AssetID.String())
	}
	return nil
}

func (s *Service) recordOrphan(ctx context.Context, ev model.OrphanEvent) error {
	detail := map[string]any{
		"signature": ev.Signature,
		"slot":      ev.Slot,
		"kind":      ev.Kind,
	}
	br, created, err := s.store.UpsertBreak(ctx, ev.SettlementID, model.BreakSigWithoutExecution, detail)
	if err != nil {
		return err
	}
	if created {
		sid := ev.SettlementID
		_ = s.store.InsertAction(ctx, br.ID, &sid, model.ActorReconciler, model.ActionRecord, "", "")
		s.log.Warn("chain event without settlement instruction", "settlement_id", ev.SettlementID.String(), "signature", ev.Signature)
	}
	return nil
}

// ResolveRequest is a manual reconciliation decision.
type ResolveRequest struct {
	SettlementID uuid.UUID
	Action       string
	Reason       string
	Ticket       string
	Actor        string
}

// Resolve applies ACCEPT_CHAIN, RETRY, or CLOSE.
func (s *Service) Resolve(ctx context.Context, req ResolveRequest) (model.Instruction, error) {
	if req.Actor == "" {
		req.Actor = "operator"
	}
	in, err := s.store.Get(ctx, req.SettlementID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) && req.Action == model.ActionClose {
			return s.closeOrphan(ctx, req)
		}
		return model.Instruction{}, err
	}
	switch req.Action {
	case model.ActionAcceptChain:
		return s.acceptChain(ctx, in, req)
	case model.ActionRetry:
		return s.retry(ctx, in, req)
	case model.ActionClose:
		return s.closeBreak(ctx, in, req)
	default:
		return model.Instruction{}, ErrInvalid
	}
}

func (s *Service) closeOrphan(ctx context.Context, req ResolveRequest) (model.Instruction, error) {
	if req.Ticket == "" {
		return model.Instruction{}, ErrTicket
	}
	breaks, err := s.store.OpenBreaks(ctx, req.SettlementID)
	if err != nil {
		return model.Instruction{}, err
	}
	if len(breaks) == 0 {
		return model.Instruction{}, store.ErrNotFound
	}
	sid := req.SettlementID
	for _, br := range breaks {
		if err := s.store.InsertAction(ctx, br.ID, &sid, req.Actor, model.ActionClose, "", ""); err != nil {
			return model.Instruction{}, err
		}
	}
	if _, err := s.store.ResolveOpenBreaks(ctx, req.SettlementID); err != nil {
		return model.Instruction{}, err
	}
	return model.Instruction{ID: req.SettlementID}, nil
}

func (s *Service) acceptChain(ctx context.Context, in model.Instruction, req ResolveRequest) (model.Instruction, error) {
	rec, found, err := s.chain.ReadSettlement(ctx, in.ID)
	if err != nil {
		return model.Instruction{}, err
	}
	if !found || !rec.Matches(in) {
		if found && !rec.Matches(in) {
			_ = s.markMismatch(ctx, in, rec)
		}
		return model.Instruction{}, ErrMismatch
	}
	slot := int64(rec.Slot)
	if in.Status != model.StatusFinalized {
		if err := s.repairFinalized(ctx, in, &slot, req.Actor, model.ActionAcceptChain); err != nil {
			return model.Instruction{}, err
		}
	} else {
		breaks, err := s.store.OpenBreaks(ctx, in.ID)
		if err != nil {
			return model.Instruction{}, err
		}
		sid := in.ID
		for _, br := range breaks {
			if err := s.store.InsertAction(ctx, br.ID, &sid, req.Actor, model.ActionAcceptChain, in.Status, model.StatusFinalized); err != nil {
				return model.Instruction{}, err
			}
		}
		if _, err := s.store.ResolveOpenBreaks(ctx, in.ID); err != nil {
			return model.Instruction{}, err
		}
		if err := s.store.UnfreezeIfClear(ctx, in.AssetID); err != nil {
			return model.Instruction{}, err
		}
	}
	return s.store.Get(ctx, in.ID)
}

func (s *Service) retry(ctx context.Context, in model.Instruction, req ResolveRequest) (model.Instruction, error) {
	exists, err := s.chain.SettlementExists(ctx, in.ID)
	if err != nil {
		return model.Instruction{}, err
	}
	if exists {
		return model.Instruction{}, ErrNotRetryable
	}
	if in.Status != model.StatusFailed && in.Status != model.StatusReconcile {
		return model.Instruction{}, ErrNotRetryable
	}
	res, err := s.store.ApplyRetry(ctx, in)
	if err != nil {
		return model.Instruction{}, err
	}
	if !res.Applied {
		return model.Instruction{}, ErrNotRetryable
	}
	breaks, err := s.store.OpenBreaks(ctx, in.ID)
	if err != nil {
		return model.Instruction{}, err
	}
	sid := in.ID
	if len(breaks) == 0 {
		br, _, err := s.store.UpsertBreak(ctx, in.ID, model.BreakStuckUnknown, map[string]any{"reason": req.Reason, "action": model.ActionRetry})
		if err != nil {
			return model.Instruction{}, err
		}
		breaks = []model.Break{br}
	}
	for _, br := range breaks {
		if err := s.store.InsertAction(ctx, br.ID, &sid, req.Actor, model.ActionRetry, in.Status, model.StatusPersisted); err != nil {
			return model.Instruction{}, err
		}
	}
	if _, err := s.store.ResolveOpenBreaks(ctx, in.ID); err != nil {
		return model.Instruction{}, err
	}
	if err := s.store.UnfreezeIfClear(ctx, in.AssetID); err != nil {
		return model.Instruction{}, err
	}
	return res.Instruction, nil
}

func (s *Service) closeBreak(ctx context.Context, in model.Instruction, req ResolveRequest) (model.Instruction, error) {
	if req.Ticket == "" {
		return model.Instruction{}, ErrTicket
	}
	breaks, err := s.store.OpenBreaks(ctx, in.ID)
	if err != nil {
		return model.Instruction{}, err
	}
	sid := in.ID
	if len(breaks) == 0 {
		br, _, err := s.store.UpsertBreak(ctx, in.ID, model.BreakStuckUnknown, map[string]any{"ticket": req.Ticket, "reason": req.Reason})
		if err != nil {
			return model.Instruction{}, err
		}
		breaks = []model.Break{br}
	}
	for _, br := range breaks {
		if err := s.store.InsertAction(ctx, br.ID, &sid, req.Actor, model.ActionClose, in.Status, in.Status); err != nil {
			return model.Instruction{}, err
		}
	}
	if _, err := s.store.ResolveOpenBreaks(ctx, in.ID); err != nil {
		return model.Instruction{}, err
	}
	if err := s.store.UnfreezeIfClear(ctx, in.AssetID); err != nil {
		return model.Instruction{}, err
	}
	current, err := s.store.Get(ctx, in.ID)
	if err != nil {
		return model.Instruction{}, err
	}
	return current, nil
}

func sampleFinalized(rows []model.Instruction, ratio float64, byAsset bool) []model.Instruction {
	if ratio >= 1 {
		return rows
	}
	if ratio <= 0 {
		return nil
	}
	out := make([]model.Instruction, 0, len(rows))
	for _, in := range rows {
		key := in.ID.String()
		if byAsset {
			key = in.AssetID.String() + ":" + in.ID.String()
		}
		if sampled(key, ratio) {
			out = append(out, in)
		}
	}
	return out
}

func sampled(key string, ratio float64) bool {
	h := fnv.New32a()
	_, _ = h.Write([]byte(key))
	return float64(h.Sum32()%10000)/10000 < ratio
}
