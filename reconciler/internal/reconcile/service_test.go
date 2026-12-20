package reconcile

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"reconciler/internal/model"
	"reconciler/internal/store"
)

func TestConfirmingPDAMatchBecomesSettled(t *testing.T) {
	fx := newFixture(t)
	fx.row.Status = model.StatusConfirming
	sig := "sig-final"
	fx.row.Signature = &sig
	fx.repo.put(fx.row)
	fx.chain.found = true
	fx.chain.rec = matchRecord(fx.row)
	fx.chain.status = model.Status{ConfirmationStatus: "finalized", Slot: 42}

	if err := fx.svc.Inspect(context.Background(), fx.row); err != nil {
		t.Fatal(err)
	}
	got := fx.repo.mustGet(fx.row.ID)
	if got.Status != model.StatusFinalized {
		t.Fatalf("status = %s", got.Status)
	}
	if fx.repo.exec[fx.row.ExecutionID] != model.ExecutionSettled {
		t.Fatalf("execution = %s", fx.repo.exec[fx.row.ExecutionID])
	}
}

func TestFinalizedMissingPDAFreezesAsset(t *testing.T) {
	fx := newFixture(t)
	fx.row.Status = model.StatusFinalized
	fx.repo.put(fx.row)
	fx.chain.found = false

	if err := fx.svc.Inspect(context.Background(), fx.row); err != nil {
		t.Fatal(err)
	}
	got := fx.repo.mustGet(fx.row.ID)
	if got.Status != model.StatusReconcile {
		t.Fatalf("status = %s", got.Status)
	}
	if !fx.repo.frozen[fx.row.AssetID] {
		t.Fatal("asset was not frozen")
	}
	if fx.repo.claimPersisted(fx.row.AssetID) {
		t.Fatal("frozen asset must not yield a new PERSISTED claim")
	}
}

func TestOrphanEventDoesNotInsertExecution(t *testing.T) {
	fx := newFixture(t)
	orphan := uuid.MustParse("aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa")
	fx.repo.orphans = []model.OrphanEvent{{
		SettlementID: orphan,
		Signature:    "orphan-sig",
		Slot:         9,
		Kind:         "settlement_settled",
	}}
	fx.repo.execCount = 3
	if err := fx.svc.Round(context.Background()); err != nil {
		t.Fatal(err)
	}
	if fx.repo.execCount != 3 {
		t.Fatalf("executions = %d", fx.repo.execCount)
	}
	if len(fx.repo.breaks) != 1 || fx.repo.breaks[0].BreakType != model.BreakSigWithoutExecution {
		t.Fatalf("breaks = %+v", fx.repo.breaks)
	}
}

func TestConcurrentFinalizedWriteDoesNotOverwrite(t *testing.T) {
	fx := newFixture(t)
	fx.row.Status = model.StatusConfirming
	fx.row.Version = 2
	fx.repo.put(fx.row)
	stale := fx.row

	first := fx.row
	res, err := fx.repo.ApplyFinalized(context.Background(), first, ptrSlot(7))
	if err != nil || !res.Applied {
		t.Fatalf("first write: applied=%v err=%v", res.Applied, err)
	}
	res, err = fx.repo.ApplyFinalized(context.Background(), stale, ptrSlot(8))
	if err != nil {
		t.Fatal(err)
	}
	if res.Applied {
		t.Fatal("stale reconciler must not overwrite FINALIZED")
	}
	got := fx.repo.mustGet(fx.row.ID)
	if got.Status != model.StatusFinalized || got.Version != 3 {
		t.Fatalf("got status=%s version=%d", got.Status, got.Version)
	}
}

func TestCloseLeavesSettlementUnsettled(t *testing.T) {
	fx := newFixture(t)
	fx.row.Status = model.StatusReconcile
	fx.repo.put(fx.row)
	fx.repo.exec[fx.row.ExecutionID] = model.ExecutionReconcile
	_, _, err := fx.repo.UpsertBreak(context.Background(), fx.row.ID, model.BreakAmountMismatch, map[string]any{"pda_amount": 1})
	if err != nil {
		t.Fatal(err)
	}
	got, err := fx.svc.Resolve(context.Background(), ResolveRequest{
		SettlementID: fx.row.ID,
		Action:       model.ActionClose,
		Reason:       "loss booked",
		Ticket:       "INC-1001",
		Actor:        "ops",
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != model.StatusReconcile {
		t.Fatalf("status = %s", got.Status)
	}
	if fx.repo.exec[fx.row.ExecutionID] == model.ExecutionSettled {
		t.Fatal("CLOSE must not mark SETTLED")
	}
}

func TestStuckUnknownDoesNotChangeStatus(t *testing.T) {
	fx := newFixture(t)
	fx.row.Status = model.StatusConfirming
	sig := "sig-unknown"
	nonce := "nonce"
	hash := "hash-1"
	fx.row.Signature = &sig
	fx.row.NonceAccount = &nonce
	fx.row.NonceBlockhash = &hash
	fx.repo.put(fx.row)
	fx.chain.found = false
	fx.chain.status = model.Status{Missing: true}
	fx.chain.nonce = hash

	if err := fx.svc.Inspect(context.Background(), fx.row); err != nil {
		t.Fatal(err)
	}
	got := fx.repo.mustGet(fx.row.ID)
	if got.Status != model.StatusConfirming {
		t.Fatalf("status = %s", got.Status)
	}
	if fx.chain.sendCalled {
		t.Fatal("reconciler must not send")
	}
	if len(fx.repo.breaks) != 1 || fx.repo.breaks[0].BreakType != model.BreakStuckUnknown {
		t.Fatalf("breaks = %+v", fx.repo.breaks)
	}
}

func TestAcceptChainRejectsMismatch(t *testing.T) {
	fx := newFixture(t)
	fx.row.Status = model.StatusReconcile
	fx.repo.put(fx.row)
	fx.chain.found = true
	fx.chain.rec = matchRecord(fx.row)
	fx.chain.rec.AmountRaw = fx.row.AmountRaw + 1

	_, err := fx.svc.Resolve(context.Background(), ResolveRequest{
		SettlementID: fx.row.ID,
		Action:       model.ActionAcceptChain,
		Reason:       "looks fine",
	})
	if err != ErrMismatch {
		t.Fatalf("err = %v", err)
	}
}

func TestRetryRejectedWhenPDAExists(t *testing.T) {
	fx := newFixture(t)
	fx.row.Status = model.StatusFailed
	fx.repo.put(fx.row)
	fx.chain.found = true
	fx.chain.rec = matchRecord(fx.row)
	_, err := fx.svc.Resolve(context.Background(), ResolveRequest{
		SettlementID: fx.row.ID,
		Action:       model.ActionRetry,
		Reason:       "try again",
	})
	if err != ErrNotRetryable {
		t.Fatalf("err = %v", err)
	}
}

func TestAmountMismatchFreezes(t *testing.T) {
	fx := newFixture(t)
	fx.row.Status = model.StatusConfirming
	fx.repo.put(fx.row)
	fx.chain.found = true
	fx.chain.rec = matchRecord(fx.row)
	fx.chain.rec.AmountRaw = 1
	if err := fx.svc.Inspect(context.Background(), fx.row); err != nil {
		t.Fatal(err)
	}
	if fx.repo.mustGet(fx.row.ID).Status != model.StatusReconcile {
		t.Fatal("expected RECONCILE")
	}
	if !fx.repo.frozen[fx.row.AssetID] {
		t.Fatal("expected freeze")
	}
}

type fixture struct {
	row   model.Instruction
	repo  *memRepo
	chain *fakeChain
	svc   *Service
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	id := uuid.MustParse("2c0e8a7b-91d4-4f6a-bc31-7a5e0d9c4b18")
	execID := uuid.MustParse("91aa0c32-6e5b-4d8f-a1c4-55e2b7d0c6f4")
	asset := uuid.MustParse("6b8d0a14-1f0e-4c3a-8d77-2e5a9c1b7d33")
	row := model.Instruction{
		ID:          id,
		ExecutionID: execID,
		AssetID:     asset,
		Mint:        "mint",
		Source:      "source",
		Destination: "dest",
		AmountRaw:   100,
		Status:      model.StatusConfirming,
		Version:     1,
		UpdatedAt:   time.Now().Add(-10 * time.Minute),
	}
	repo := newMemRepo()
	repo.put(row)
	repo.exec[execID] = model.ExecutionSettling
	ch := &fakeChain{}
	svc := New(repo, ch, Options{StaleAfter: time.Minute, SampleRatio: 1, Now: time.Now}, nil)
	return &fixture{row: row, repo: repo, chain: ch, svc: svc}
}

func matchRecord(in model.Instruction) model.Record {
	return model.Record{
		SettlementID: in.ID,
		Mint:         in.Mint,
		Source:       in.Source,
		Destination:  in.Destination,
		AmountRaw:    in.AmountRaw,
		Slot:         11,
	}
}

func ptrSlot(v int64) *int64 { return &v }

type fakeChain struct {
	found      bool
	rec        model.Record
	status     model.Status
	nonce      string
	txFinal    bool
	sendCalled bool
}

func (f *fakeChain) SignatureStatus(context.Context, string) (model.Status, error) {
	return f.status, nil
}
func (f *fakeChain) SettlementExists(context.Context, uuid.UUID) (bool, error) {
	return f.found, nil
}
func (f *fakeChain) ReadSettlement(context.Context, uuid.UUID) (model.Record, bool, error) {
	return f.rec, f.found, nil
}
func (f *fakeChain) TransactionFinalized(context.Context, string) (bool, error) {
	return f.txFinal || f.status.FinalizedOK(), nil
}
func (f *fakeChain) NonceBlockhash(context.Context, string) (string, error) {
	return f.nonce, nil
}

type memRepo struct {
	mu        sync.Mutex
	rows      map[uuid.UUID]model.Instruction
	exec      map[uuid.UUID]string
	breaks    []model.Break
	actions   int
	frozen    map[uuid.UUID]bool
	orphans   []model.OrphanEvent
	execCount int
}

func newMemRepo() *memRepo {
	return &memRepo{
		rows:   map[uuid.UUID]model.Instruction{},
		exec:   map[uuid.UUID]string{},
		frozen: map[uuid.UUID]bool{},
	}
}

func (m *memRepo) put(in model.Instruction) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.rows[in.ID] = in
}

func (m *memRepo) mustGet(id uuid.UUID) model.Instruction {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.rows[id]
}

func (m *memRepo) claimPersisted(asset uuid.UUID) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.frozen[asset] {
		return false
	}
	return true
}

func (m *memRepo) Get(_ context.Context, id uuid.UUID) (model.Instruction, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	in, ok := m.rows[id]
	if !ok {
		return model.Instruction{}, store.ErrNotFound
	}
	return in, nil
}

func (m *memRepo) ExecutionStatus(_ context.Context, executionID uuid.UUID) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	st, ok := m.exec[executionID]
	if !ok {
		return "", store.ErrNotFound
	}
	return st, nil
}

func (m *memRepo) ListStaleOpen(context.Context, time.Time) ([]model.Instruction, error) {
	return nil, nil
}
func (m *memRepo) ListRecentFinalized(context.Context, time.Time) ([]model.Instruction, error) {
	return nil, nil
}
func (m *memRepo) ListOrphanEvents(context.Context) ([]model.OrphanEvent, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]model.OrphanEvent(nil), m.orphans...), nil
}
func (m *memRepo) CountExecutions(context.Context) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.execCount, nil
}

func (m *memRepo) UpsertBreak(_ context.Context, settlementID uuid.UUID, breakType string, detail map[string]any) (model.Break, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i, br := range m.breaks {
		if br.SettlementID == settlementID && br.BreakType == breakType && br.Status == model.BreakOpen {
			m.breaks[i].Detail = detail
			return m.breaks[i], false, nil
		}
	}
	br := model.Break{ID: uuid.New(), SettlementID: settlementID, BreakType: breakType, Detail: detail, Status: model.BreakOpen, CreatedAt: time.Now()}
	m.breaks = append(m.breaks, br)
	return br, true, nil
}

func (m *memRepo) OpenBreaks(_ context.Context, settlementID uuid.UUID) ([]model.Break, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []model.Break
	for _, br := range m.breaks {
		if br.SettlementID == settlementID && br.Status == model.BreakOpen {
			out = append(out, br)
		}
	}
	return out, nil
}

func (m *memRepo) InsertAction(context.Context, uuid.UUID, *uuid.UUID, string, string, string, string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.actions++
	return nil
}

func (m *memRepo) Freeze(_ context.Context, assetID uuid.UUID, _ string, _ uuid.UUID) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.frozen[assetID] = true
	return nil
}

func (m *memRepo) UnfreezeIfClear(_ context.Context, assetID uuid.UUID) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, br := range m.breaks {
		if br.Status == model.BreakOpen && model.FreezeBreak(br.BreakType) {
			in := m.rows[br.SettlementID]
			if in.AssetID == assetID {
				return nil
			}
		}
	}
	delete(m.frozen, assetID)
	return nil
}

func (m *memRepo) ResolveOpenBreaks(_ context.Context, settlementID uuid.UUID) ([]model.Break, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []model.Break
	now := time.Now()
	for i, br := range m.breaks {
		if br.SettlementID == settlementID && br.Status == model.BreakOpen {
			m.breaks[i].Status = model.BreakResolved
			m.breaks[i].ResolvedAt = &now
			out = append(out, m.breaks[i])
		}
	}
	return out, nil
}

func (m *memRepo) ApplyFinalized(_ context.Context, in model.Instruction, slot *int64) (store.ApplyResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cur, ok := m.rows[in.ID]
	if !ok {
		return store.ApplyResult{}, store.ErrNotFound
	}
	if cur.Version != in.Version || cur.Status != in.Status || cur.Status == model.StatusFinalized {
		return store.ApplyResult{Instruction: cur, Applied: false}, nil
	}
	cur.Status = model.StatusFinalized
	cur.Version++
	cur.FinalizedSlot = slot
	m.rows[in.ID] = cur
	m.exec[cur.ExecutionID] = model.ExecutionSettled
	return store.ApplyResult{Instruction: cur, Applied: true}, nil
}

func (m *memRepo) ApplyReconcile(_ context.Context, in model.Instruction, _ string) (store.ApplyResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cur, ok := m.rows[in.ID]
	if !ok {
		return store.ApplyResult{}, store.ErrNotFound
	}
	if cur.Version != in.Version || cur.Status != in.Status {
		return store.ApplyResult{Instruction: cur, Applied: false}, nil
	}
	cur.Status = model.StatusReconcile
	cur.Version++
	m.rows[in.ID] = cur
	m.exec[cur.ExecutionID] = model.ExecutionReconcile
	return store.ApplyResult{Instruction: cur, Applied: true}, nil
}

func (m *memRepo) ApplyRetry(_ context.Context, in model.Instruction) (store.ApplyResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cur, ok := m.rows[in.ID]
	if !ok {
		return store.ApplyResult{}, store.ErrNotFound
	}
	if cur.Version != in.Version || (cur.Status != model.StatusFailed && cur.Status != model.StatusReconcile) {
		return store.ApplyResult{Instruction: cur, Applied: false}, nil
	}
	cur.Status = model.StatusPersisted
	cur.Signature = nil
	cur.Version++
	m.rows[in.ID] = cur
	m.exec[cur.ExecutionID] = model.ExecutionPending
	return store.ApplyResult{Instruction: cur, Applied: true}, nil
}

func (m *memRepo) CountOpenBreaks(context.Context) (map[string]int, error) {
	return map[string]int{}, nil
}
func (m *memRepo) CountFreezes(context.Context) (int, error) { return 0, nil }
