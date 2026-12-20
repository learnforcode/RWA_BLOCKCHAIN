package index

import (
	"context"
	"fmt"
	"sync"
	"testing"

	"github.com/google/uuid"

	"chain-indexer/internal/chain/solana"
	"chain-indexer/internal/model"
)

func TestCatchUpDoesNotAdvancePastFinalized(t *testing.T) {
	id := uuid.MustParse("2c0e8a7b-91d4-4f6a-bc31-7a5e0d9c4b18")
	chain := &fakeChain{
		finalized: 10,
		confirmed: 12,
		blocks: map[uint64]*solana.Block{
			10: {Slot: 10, Transactions: []solana.Transaction{settleTx(id, 1, true, "result:ok")}},
			11: {Slot: 11, Transactions: []solana.Transaction{settleTx(id, 1, true, "result:ok")}},
			12: {Slot: 12},
		},
	}
	st := newMemStore()
	svc := New(chain, st, programID, 10, true, nil)
	if err := svc.CatchUp(context.Background()); err != nil {
		t.Fatal(err)
	}
	if st.checkpoint != 10 {
		t.Fatalf("checkpoint = %d, want 10", st.checkpoint)
	}
	if len(st.events) != 1 {
		t.Fatalf("events = %d", len(st.events))
	}
	if chain.confirmedReads == 0 {
		t.Fatal("expected confirmed pre-read")
	}
}

func TestReplaySlotDoesNotDuplicateEvents(t *testing.T) {
	id := uuid.MustParse("aaaaaaaa-91d4-4f6a-bc31-7a5e0d9c4b18")
	tx := settleTx(id, 7, true, "result:ok")
	chain := &fakeChain{
		finalized: 5,
		confirmed: 5,
		blocks:    map[uint64]*solana.Block{5: {Slot: 5, Transactions: []solana.Transaction{tx}}},
	}
	st := newMemStore()
	svc := New(chain, st, programID, 5, true, nil)
	if err := svc.CatchUp(context.Background()); err != nil {
		t.Fatal(err)
	}
	st.checkpoint = 4
	if err := svc.CatchUp(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(st.events) != 1 {
		t.Fatalf("replay inserted duplicates: %d", len(st.events))
	}
}

func TestCrashAfterInsertBeforeCheckpointDoesNotLoseEvents(t *testing.T) {
	id := uuid.MustParse("bbbbbbbb-91d4-4f6a-bc31-7a5e0d9c4b18")
	tx := settleTx(id, 7, true, "result:ok")
	chain := &fakeChain{
		finalized: 8,
		confirmed: 8,
		blocks:    map[uint64]*solana.Block{8: {Slot: 8, Transactions: []solana.Transaction{tx}}},
	}
	st := newMemStore()
	st.checkpoint = 7
	st.inited = true
	events := ParseTransaction(programID, tx)
	st.insertOnly(events)
	if st.checkpoint != 7 {
		t.Fatal("simulated crash moved checkpoint")
	}
	svc := New(chain, st, programID, 8, true, nil)
	if err := svc.CatchUp(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(st.events) != 1 {
		t.Fatalf("events = %d", len(st.events))
	}
	if st.checkpoint != 8 {
		t.Fatalf("checkpoint = %d", st.checkpoint)
	}
}

func TestMissingStartSlotRejected(t *testing.T) {
	svc := New(&fakeChain{finalized: 1}, newMemStore(), programID, 0, false, nil)
	if err := svc.CatchUp(context.Background()); err == nil {
		t.Fatal("expected START_SLOT error")
	}
}

func TestIndexerDoesNotTouchSettlementStatus(t *testing.T) {
	st := newMemStore()
	st.execStatus = "PENDING_SETTLEMENT"
	st.ixStatus = "CONFIRMING"
	id := uuid.MustParse("cccccccc-91d4-4f6a-bc31-7a5e0d9c4b18")
	chain := &fakeChain{
		finalized: 3,
		confirmed: 3,
		blocks:    map[uint64]*solana.Block{3: {Slot: 3, Transactions: []solana.Transaction{settleTx(id, 2, true, "result:ok")}}},
	}
	svc := New(chain, st, programID, 3, true, nil)
	if err := svc.CatchUp(context.Background()); err != nil {
		t.Fatal(err)
	}
	if st.execStatus != "PENDING_SETTLEMENT" || st.ixStatus != "CONFIRMING" {
		t.Fatalf("status changed: exec=%s ix=%s", st.execStatus, st.ixStatus)
	}
}

type fakeChain struct {
	finalized      uint64
	confirmed      uint64
	blocks         map[uint64]*solana.Block
	confirmedReads int
}

func (f *fakeChain) FinalizedSlot(context.Context) (uint64, error) { return f.finalized, nil }
func (f *fakeChain) ConfirmedSlot(context.Context) (uint64, error) { return f.confirmed, nil }
func (f *fakeChain) Block(_ context.Context, slot uint64, commitment string) (*solana.Block, error) {
	if commitment == "confirmed" {
		f.confirmedReads++
	}
	if commitment == "finalized" && slot > f.finalized {
		return nil, fmt.Errorf("slot %d not finalized", slot)
	}
	if b, ok := f.blocks[slot]; ok {
		return b, nil
	}
	return &solana.Block{Slot: slot, Skipped: true}, nil
}

type memStore struct {
	mu         sync.Mutex
	inited     bool
	checkpoint int64
	events     map[string]model.Event
	execStatus string
	ixStatus   string
}

func newMemStore() *memStore {
	return &memStore{events: map[string]model.Event{}}
}

func (m *memStore) Checkpoint(context.Context) (int64, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.checkpoint, m.inited, nil
}

func (m *memStore) InitCheckpoint(_ context.Context, startSlot int64) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.inited {
		m.checkpoint = startSlot - 1
		m.inited = true
	}
	return m.checkpoint, nil
}

func (m *memStore) CommitSlot(_ context.Context, slot int64, events []model.Event) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := m.insertLocked(events)
	if slot > m.checkpoint {
		m.checkpoint = slot
		m.inited = true
	}
	return n, nil
}

func (m *memStore) insertOnly(events []model.Event) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.insertLocked(events)
}

func (m *memStore) insertLocked(events []model.Event) int {
	n := 0
	for _, ev := range events {
		key := fmt.Sprintf("%s/%s/%d", ev.Chain, ev.Signature, ev.EventIndex)
		if _, ok := m.events[key]; ok {
			continue
		}
		m.events[key] = ev
		n++
	}
	return n
}
