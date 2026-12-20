package settlement

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"

	"settlement-worker/internal/chain"
	"settlement-worker/internal/model"
	"settlement-worker/internal/obs"
	"settlement-worker/internal/payload"
	"settlement-worker/internal/store"
)

// Signer signs an unsigned settlement transaction.
type Signer interface {
	Sign(ctx context.Context, settlementID uuid.UUID, hashHex string, unsigned []byte) (string, []byte, error)
}

// Repository is the persistence used by the settlement state machine.
type Repository interface {
	Claim(ctx context.Context, worker string, statuses []string) (model.Instruction, error)
	Get(ctx context.Context, id uuid.UUID) (model.Instruction, error)
	Renew(ctx context.Context, id uuid.UUID, worker string, hold time.Duration) error
	BindNonce(ctx context.Context, id uuid.UUID, version int64, worker string) (string, error)
	ReleaseNonce(ctx context.Context, id uuid.UUID, clearBinding bool) error
	Transition(ctx context.Context, tr store.Transition) (model.Instruction, bool, error)
	Resign(ctx context.Context, id uuid.UUID, version int64) (model.Instruction, bool, error)
	SetLastError(ctx context.Context, id uuid.UUID, version int64, status, lastError string, hold time.Duration) error
}

// Service advances persisted settlement instructions.
type Service struct {
	store  Repository
	chain  chain.Confirmer
	signer Signer
	worker string
	log    *slog.Logger
}

func New(store Repository, gw chain.Confirmer, signer Signer, worker string, log *slog.Logger) *Service {
	if log == nil {
		log = slog.Default()
	}
	return &Service{store: store, chain: gw, signer: signer, worker: worker, log: log}
}

func (s *Service) SubmitOnce(ctx context.Context) (bool, error) {
	in, err := s.store.Claim(ctx, s.worker, []string{model.StatusPersisted})
	if errors.Is(err, store.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, s.submit(ctx, in)
}

func (s *Service) ConfirmOnce(ctx context.Context) (bool, error) {
	in, err := s.store.Claim(ctx, s.worker, []string{model.StatusSigned, model.StatusBroadcast, model.StatusConfirming})
	if errors.Is(err, store.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, s.confirm(ctx, in)
}

func (s *Service) Retry(ctx context.Context, id uuid.UUID) error {
	in, err := s.store.Get(ctx, id)
	if err != nil {
		return err
	}
	if in.Status != model.StatusFailed {
		return errNotRetryable
	}
	exists, err := s.chain.SettlementExists(ctx, id)
	if err != nil {
		return err
	}
	if exists {
		return errNotRetryable
	}
	code := ""
	if in.LastError != nil {
		code = *in.LastError
	}
	if !model.RecoverableFailure(code) || in.AttemptCount >= model.MaxAttempts {
		return errNotRetryable
	}
	_, ok, err := s.store.Resign(ctx, in.ID, in.Version)
	if err != nil {
		return err
	}
	if !ok {
		return errNotRetryable
	}
	return nil
}

var errNotRetryable = errors.New(model.ErrSettlementNotRetryable)

func IsNotRetryable(err error) bool {
	return errors.Is(err, errNotRetryable)
}

func (s *Service) submit(ctx context.Context, in model.Instruction) error {
	log := s.log.With("settlement_id", in.ID.String())
	stop := s.keepLease(ctx, in.ID)
	defer stop()

	if in.HasSignature() {
		log.Info("signature already stored, switching to confirm")
		return s.confirm(ctx, in)
	}

	if in.NonceAccount == nil || *in.NonceAccount == "" {
		addr, err := s.store.BindNonce(ctx, in.ID, in.Version, s.worker)
		if err != nil {
			return err
		}
		in, err = s.store.Get(ctx, in.ID)
		if err != nil {
			return err
		}
		if in.NonceAccount == nil {
			in.NonceAccount = &addr
		}
	}

	want, err := payload.Hash(in.ID, in.Mint, in.Source, in.Destination, in.AmountRaw)
	if err != nil {
		return s.failBusiness(ctx, in, "ACCOUNT_MISMATCH")
	}
	if !payload.Equal(want, in.PayloadHash) {
		return s.failBusiness(ctx, in, model.ErrHashMismatch)
	}

	exists, err := s.chain.SettlementExists(ctx, in.ID)
	if err != nil {
		return s.hold(ctx, in, err)
	}
	if exists {
		return s.finishFromChain(ctx, in)
	}

	amount, err := s.chain.TokenAmount(ctx, in.Source)
	if err != nil {
		if chain.Classify(err).Kind == chain.KindBusiness {
			return s.failBusiness(ctx, in, chain.Classify(err).Code)
		}
		return s.releaseAndHold(ctx, in, err)
	}
	if amount < in.AmountRaw {
		return s.failBusiness(ctx, in, model.ErrInsufficientBalance)
	}

	built, err := s.chain.Build(ctx, chain.Settlement{
		ID:           in.ID,
		Mint:         in.Mint,
		Source:       in.Source,
		Destination:  in.Destination,
		AmountRaw:    in.AmountRaw,
		NonceAccount: *in.NonceAccount,
	})
	if err != nil {
		ce := chain.Classify(err)
		switch ce.Kind {
		case chain.KindBusiness:
			return s.failBusiness(ctx, in, ce.Code)
		case chain.KindAlreadySettled:
			return s.finishFromChain(ctx, in)
		default:
			return s.releaseAndHold(ctx, in, err)
		}
	}

	signedHash, err := payload.SignedHash(in.ID, in.Mint, in.Source, in.Destination, in.AmountRaw, *in.NonceAccount)
	if err != nil {
		return s.failBusiness(ctx, in, "ACCOUNT_MISMATCH")
	}
	sig, signedBytes, err := s.signer.Sign(ctx, in.ID, payload.Hex(signedHash), built.Bytes)
	if err != nil {
		return s.releaseAndHold(ctx, in, err)
	}

	nonceHash := built.NonceBlockhash
	next, ok, err := s.store.Transition(ctx, store.Transition{
		ID:            in.ID,
		Version:       in.Version,
		From:          model.StatusPersisted,
		To:            model.StatusSigned,
		Signature:     &sig,
		SignedHash:    signedHash,
		SignedTx:      signedBytes,
		NonceHash:     &nonceHash,
		ExecutionTo:   model.ExecutionSettling,
		AttemptStatus: model.AttemptSigned,
	})
	if err != nil {
		return err
	}
	if !ok {
		if next.Status == model.StatusFinalized {
			return nil
		}
		return s.confirm(ctx, next)
	}
	return s.broadcast(ctx, next)
}

func (s *Service) confirm(ctx context.Context, in model.Instruction) error {
	if in.Status == model.StatusFinalized {
		return nil
	}
	if !in.HasSignature() || len(in.SignedTx) == 0 {
		return s.reconcile(ctx, in, "MISSING_SIGNATURE")
	}
	if in.Status == model.StatusSigned || in.Status == model.StatusBroadcast {
		if err := s.broadcast(ctx, in); err != nil {
			return err
		}
		fresh, err := s.store.Get(ctx, in.ID)
		if err != nil {
			return err
		}
		in = fresh
	}
	return s.poll(ctx, in)
}

func (s *Service) broadcast(ctx context.Context, in model.Instruction) error {
	_, err := s.chain.Send(ctx, chain.SignedTx{Bytes: in.SignedTx, Signature: deref(in.Signature)})
	attempt := model.AttemptReplay
	var attemptErr *string
	if in.Status == model.StatusSigned {
		attempt = model.StatusBroadcast
	}
	if err != nil {
		ce := chain.Classify(err)
		if ce.Kind == chain.KindAlreadySettled {
			return s.finishFromChain(ctx, in)
		}
		if ce.Kind == chain.KindBusiness {
			return s.failOnchain(ctx, in, ce.Code)
		}
		msg := err.Error()
		attempt = model.AttemptUnknown
		attemptErr = &msg
	}
	from := in.Status
	to := model.StatusBroadcast
	next, ok, err2 := s.store.Transition(ctx, store.Transition{
		ID:            in.ID,
		Version:       in.Version,
		From:          from,
		To:            to,
		LastError:     attemptErr,
		AttemptStatus: attempt,
		AttemptError:  attemptErr,
		IncAttempt:    in.Status != model.StatusSigned,
	})
	if err2 != nil {
		return err2
	}
	if !ok {
		in = next
	} else {
		in = next
	}
	if in.Status == model.StatusBroadcast {
		_, _, err2 = s.store.Transition(ctx, store.Transition{
			ID:      in.ID,
			Version: in.Version,
			From:    model.StatusBroadcast,
			To:      model.StatusConfirming,
		})
		return err2
	}
	return nil
}

func (s *Service) poll(ctx context.Context, in model.Instruction) error {
	if in.AttemptCount >= model.MaxAttempts && in.Status == model.StatusConfirming {
		msg := model.ErrRetryExhausted
		s.log.Error("settlement retry exhausted", "settlement_id", in.ID.String())
		return s.store.SetLastError(ctx, in.ID, in.Version, in.Status, msg, 2*time.Minute)
	}

	st, err := s.chain.SignatureStatus(ctx, *in.Signature)
	if err != nil {
		return s.backoff(ctx, in, err)
	}
	if st.Missing {
		return s.handleMissing(ctx, in)
	}
	switch st.ConfirmationStatus {
	case "processed", "confirmed":
		slot := int64(st.Slot)
		_, _, err := s.store.Transition(ctx, store.Transition{
			ID:            in.ID,
			Version:       in.Version,
			From:          in.Status,
			To:            model.StatusConfirming,
			FinalizedSlot: &slot,
		})
		return err
	case "finalized":
		if st.Err != "" {
			return s.failOnchain(ctx, in, classifyFinalizedErr(st.Err))
		}
		return s.complete(ctx, in, st.Slot)
	default:
		return s.store.SetLastError(ctx, in.ID, in.Version, in.Status, "UNKNOWN_CONFIRMATION", 5*time.Second)
	}
}

func (s *Service) handleMissing(ctx context.Context, in model.Instruction) error {
	if in.NonceAccount == nil || in.NonceBlockhash == nil {
		return s.reconcile(ctx, in, "MISSING_NONCE_STATE")
	}
	live, err := s.chain.NonceBlockhash(ctx, *in.NonceAccount)
	if err != nil {
		return s.backoff(ctx, in, err)
	}
	if live == *in.NonceBlockhash {
		_, sendErr := s.chain.Send(ctx, chain.SignedTx{Bytes: in.SignedTx, Signature: *in.Signature})
		msg := ""
		if sendErr != nil {
			msg = sendErr.Error()
		}
		var last *string
		if msg != "" {
			last = &msg
		}
		_, _, err := s.store.Transition(ctx, store.Transition{
			ID:            in.ID,
			Version:       in.Version,
			From:          in.Status,
			To:            model.StatusConfirming,
			LastError:     last,
			IncAttempt:    true,
			AttemptStatus: model.AttemptReplay,
			AttemptError:  last,
		})
		return err
	}
	exists, err := s.chain.SettlementExists(ctx, in.ID)
	if err != nil {
		return s.backoff(ctx, in, err)
	}
	if exists {
		return s.finishFromChain(ctx, in)
	}
	return s.failOnchain(ctx, in, model.ErrNonceAdvancedWithoutTx)
}

func (s *Service) complete(ctx context.Context, in model.Instruction, slot uint64) error {
	rec, found, err := s.chain.ReadSettlement(ctx, in.ID)
	if err != nil {
		return s.backoff(ctx, in, err)
	}
	if !found || rec.SettlementID != in.ID || rec.Mint != in.Mint || rec.Source != in.Source || rec.Destination != in.Destination || rec.AmountRaw != in.AmountRaw {
		return s.reconcile(ctx, in, "PDA_MISMATCH")
	}
	delta, err := s.chain.TokenDeltas(ctx, *in.Signature, in.Source, in.Destination)
	if err != nil {
		return s.backoff(ctx, in, err)
	}
	if delta.SourceBefore < delta.SourceAfter || delta.SourceBefore-delta.SourceAfter != in.AmountRaw || delta.DestAfter < delta.DestBefore || delta.DestAfter-delta.DestBefore != in.AmountRaw {
		return s.reconcile(ctx, in, "AMOUNT_MISMATCH")
	}
	finalSlot := int64(slot)
	if delta.Slot != 0 {
		finalSlot = int64(delta.Slot)
	}
	next, ok, err := s.store.Transition(ctx, store.Transition{
		ID:            in.ID,
		Version:       in.Version,
		From:          in.Status,
		To:            model.StatusFinalized,
		FinalizedSlot: &finalSlot,
		ExecutionTo:   model.ExecutionSettled,
		ReleaseNonce:  true,
	})
	if err != nil {
		return err
	}
	if ok {
		obs.SettlementFinalizeSeconds.Observe(time.Since(in.CreatedAt).Seconds())
		s.log.Info("settlement finalized", "settlement_id", in.ID.String(), "slot", finalSlot)
	}
	_ = next
	return nil
}

func (s *Service) finishFromChain(ctx context.Context, in model.Instruction) error {
	rec, found, err := s.chain.ReadSettlement(ctx, in.ID)
	if err != nil {
		return s.hold(ctx, in, err)
	}
	if !found {
		return s.reconcile(ctx, in, "PDA_MISSING_AFTER_SETTLED")
	}
	if rec.Mint != in.Mint || rec.Source != in.Source || rec.Destination != in.Destination || rec.AmountRaw != in.AmountRaw {
		return s.reconcile(ctx, in, "PDA_MISMATCH")
	}
	if in.HasSignature() {
		return s.complete(ctx, in, rec.Slot)
	}
	slot := int64(rec.Slot)
	_, _, err = s.store.Transition(ctx, store.Transition{
		ID:            in.ID,
		Version:       in.Version,
		From:          in.Status,
		To:            model.StatusFinalized,
		FinalizedSlot: &slot,
		ExecutionTo:   model.ExecutionSettled,
		ReleaseNonce:  true,
	})
	return err
}

func (s *Service) failBusiness(ctx context.Context, in model.Instruction, code string) error {
	_, _, err := s.store.Transition(ctx, store.Transition{
		ID:           in.ID,
		Version:      in.Version,
		From:         in.Status,
		To:           model.StatusFailed,
		LastError:    &code,
		ExecutionTo:  model.ExecutionFailed,
		ReleaseNonce: true,
	})
	return err
}

func (s *Service) failOnchain(ctx context.Context, in model.Instruction, code string) error {
	exists, err := s.chain.SettlementExists(ctx, in.ID)
	if err != nil {
		return s.backoff(ctx, in, err)
	}
	if exists {
		return s.finishFromChain(ctx, in)
	}
	if code == "UNKNOWN_PROGRAM_ERROR" || code == "ALREADY_SETTLED" {
		return s.reconcile(ctx, in, code)
	}
	return s.failBusiness(ctx, in, code)
}

func (s *Service) reconcile(ctx context.Context, in model.Instruction, code string) error {
	_, _, err := s.store.Transition(ctx, store.Transition{
		ID:          in.ID,
		Version:     in.Version,
		From:        in.Status,
		To:          model.StatusReconcile,
		LastError:   &code,
		ExecutionTo: model.ExecutionReconcile,
	})
	return err
}

func (s *Service) releaseAndHold(ctx context.Context, in model.Instruction, cause error) error {
	_ = s.store.ReleaseNonce(ctx, in.ID, true)
	return s.hold(ctx, in, cause)
}

func (s *Service) hold(ctx context.Context, in model.Instruction, cause error) error {
	msg := cause.Error()
	return s.store.SetLastError(ctx, in.ID, in.Version, in.Status, msg, 5*time.Second)
}

func (s *Service) backoff(ctx context.Context, in model.Instruction, cause error) error {
	msg := cause.Error()
	hold := backoff(in.AttemptCount)
	return s.store.SetLastError(ctx, in.ID, in.Version, in.Status, msg, hold)
}

func (s *Service) keepLease(ctx context.Context, id uuid.UUID) func() {
	done := make(chan struct{})
	go func() {
		t := time.NewTicker(10 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-done:
				return
			case <-ctx.Done():
				return
			case <-t.C:
				_ = s.store.Renew(ctx, id, s.worker, 30*time.Second)
			}
		}
	}()
	return func() { close(done) }
}

func backoff(attempt int) time.Duration {
	d := 2 * time.Second
	for i := 0; i < attempt; i++ {
		d *= 2
		if d >= 2*time.Minute {
			return 2 * time.Minute
		}
	}
	return d
}

func classifyFinalizedErr(errText string) string {
	switch {
	case strings.Contains(errText, "AlreadySettled") || strings.Contains(errText, "already settled"):
		return "ALREADY_SETTLED"
	case strings.Contains(errText, "Insufficient") || strings.Contains(errText, "insufficient"):
		return model.ErrInsufficientBalance
	case strings.Contains(errText, "MintMismatch"):
		return "MINT_MISMATCH"
	case strings.Contains(errText, "nonce") || strings.Contains(errText, "Blockhash"):
		return "NONCE_MISMATCH"
	default:
		return "UNKNOWN_PROGRAM_ERROR"
	}
}

func deref(v *string) string {
	if v == nil {
		return ""
	}
	return *v
}
