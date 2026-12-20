package index

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"chain-indexer/internal/chain/solana"
	"chain-indexer/internal/model"
	"chain-indexer/internal/obs"
	"chain-indexer/internal/store"
)

// Chain is the read-only Solana access used by the indexer.
type Chain interface {
	FinalizedSlot(ctx context.Context) (uint64, error)
	ConfirmedSlot(ctx context.Context) (uint64, error)
	Block(ctx context.Context, slot uint64, commitment string) (*solana.Block, error)
}

// Store persists checkpoints and events. It must not update settlement state.
type Store interface {
	Checkpoint(ctx context.Context) (int64, bool, error)
	InitCheckpoint(ctx context.Context, startSlot int64) (int64, error)
	CommitSlot(ctx context.Context, slot int64, events []model.Event) (int, error)
}

// Locker serializes writers when more than one replica is running.
type Locker interface {
	Held(ctx context.Context) (bool, error)
}

// Service replays finalized slots and writes chain_events.
type Service struct {
	chain     Chain
	store     Store
	lock      Locker
	programID string
	startSlot int64
	startSet  bool
	log       *slog.Logger
}

func New(chain Chain, st Store, programID string, startSlot int64, startSet bool, log *slog.Logger) *Service {
	if log == nil {
		log = slog.Default()
	}
	return &Service{
		chain:     chain,
		store:     st,
		programID: programID,
		startSlot: startSlot,
		startSet:  startSet,
		log:       log,
	}
}

func (s *Service) WithLock(lock Locker) *Service {
	s.lock = lock
	return s
}

// EnsureCheckpoint loads the stream checkpoint. A missing row requires START_SLOT.
func (s *Service) EnsureCheckpoint(ctx context.Context) (int64, error) {
	slot, ok, err := s.store.Checkpoint(ctx)
	if err != nil {
		return 0, err
	}
	if ok {
		return slot, nil
	}
	if !s.startSet {
		return 0, fmt.Errorf("START_SLOT is required when indexer_checkpoint has no row")
	}
	return s.store.InitCheckpoint(ctx, s.startSlot)
}

// CatchUp indexes every finalized slot after the checkpoint.
func (s *Service) CatchUp(ctx context.Context) error {
	checkpoint, err := s.EnsureCheckpoint(ctx)
	if err != nil {
		return err
	}
	finalized, err := s.chain.FinalizedSlot(ctx)
	if err != nil {
		return err
	}
	s.observe(checkpoint, finalized)

	// Pre-read confirmed blocks without moving the checkpoint.
	if confirmed, err := s.chain.ConfirmedSlot(ctx); err == nil && confirmed > finalized {
		for slot := finalized + 1; slot <= confirmed; slot++ {
			if _, err := s.chain.Block(ctx, slot, "confirmed"); err != nil {
				s.log.Debug("confirmed pre-read skipped", "slot", slot, "err", err)
				break
			}
		}
	}

	for slot := uint64(checkpoint + 1); slot <= finalized; slot++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := s.requireLock(ctx); err != nil {
			return err
		}
		if err := s.indexSlot(ctx, slot); err != nil {
			return err
		}
		checkpoint = int64(slot)
		s.observe(checkpoint, finalized)
	}
	return nil
}

func (s *Service) indexSlot(ctx context.Context, slot uint64) error {
	block, err := s.chain.Block(ctx, slot, "finalized")
	if err != nil {
		return err
	}
	var events []model.Event
	if block != nil && !block.Skipped {
		for _, tx := range block.Transactions {
			if tx.Slot == 0 {
				tx.Slot = slot
			}
			parsed := ParseTransaction(s.programID, tx)
			for _, ev := range parsed {
				ev.Slot = int64(slot)
				if ev.Payload == nil {
					ev.Payload = map[string]any{}
				}
				ev.Payload["slot"] = slot
				s.logEvent(ev)
				events = append(events, ev)
			}
		}
	}
	inserted, err := s.store.CommitSlot(ctx, int64(slot), events)
	if err != nil {
		return err
	}
	if inserted > 0 {
		obs.EventsWritten.Add(float64(inserted))
	}
	for _, ev := range events {
		if ev.Kind == model.KindUnparsed {
			obs.UnparsedTotal.Inc()
		}
	}
	if len(events) == 0 {
		s.log.Debug("indexed empty slot", "slot", slot)
	} else {
		s.log.Info("indexed slot", "slot", slot, "events", len(events), "inserted", inserted)
	}
	return nil
}

func (s *Service) requireLock(ctx context.Context) error {
	if s.lock == nil {
		return nil
	}
	held, err := s.lock.Held(ctx)
	if err != nil {
		return err
	}
	if !held {
		return store.ErrLockLost
	}
	return nil
}

func (s *Service) observe(checkpoint int64, finalized uint64) {
	obs.CheckpointSlot.Set(float64(checkpoint))
	lag := int64(finalized) - checkpoint
	if lag < 0 {
		lag = 0
	}
	obs.LagSlots.Set(float64(lag))
}

func (s *Service) logEvent(ev model.Event) {
	attrs := []any{"signature", ev.Signature, "slot", ev.Slot, "kind", ev.Kind}
	if ev.SettlementID != nil {
		attrs = append(attrs, "settlement_id", ev.SettlementID.String())
	}
	s.log.Info("settlement event", attrs...)
}

// Run keeps catching up, then follows slot notifications until ctx is cancelled.
func Run(ctx context.Context, svc *Service, wsURL string, poll time.Duration, log *slog.Logger) {
	if log == nil {
		log = slog.Default()
	}
	if poll <= 0 {
		poll = time.Second
	}
	for {
		if err := ctx.Err(); err != nil {
			return
		}
		if err := svc.CatchUp(ctx); err != nil {
			log.Error("catch-up failed", "err", err)
			if !sleep(ctx, poll) {
				return
			}
			continue
		}
		if err := follow(ctx, svc, wsURL, poll, log); err != nil && ctx.Err() == nil {
			log.Warn("subscription ended", "err", err)
		}
		if !sleep(ctx, poll) {
			return
		}
	}
}

func follow(ctx context.Context, svc *Service, wsURL string, poll time.Duration, log *slog.Logger) error {
	sub, err := solana.DialSlots(ctx, wsURL)
	if err != nil {
		return err
	}
	defer sub.Close()
	log.Info("subscribed to slots", "url", wsURL)
	for {
		recvCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
		_, _, err := sub.Recv(recvCtx)
		cancel()
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			// Fall back to HTTP polling so a quiet websocket still advances.
			if catchErr := svc.CatchUp(ctx); catchErr != nil {
				return catchErr
			}
			if !sleep(ctx, poll) {
				return ctx.Err()
			}
			return err
		}
		if err := svc.CatchUp(ctx); err != nil {
			return err
		}
	}
}

func sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}
