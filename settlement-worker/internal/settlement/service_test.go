package settlement

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"settlement-worker/internal/chain"
	"settlement-worker/internal/model"
	"settlement-worker/internal/payload"
	"settlement-worker/internal/store"
)

func TestFinalizedCannotMoveBackward(t *testing.T) {
	fx := newFixture(t)
	fx.row.Status = model.StatusFinalized
	fx.row.Version = 4
	fx.repo.row = fx.row
	_, ok, err := fx.repo.Transition(context.Background(), store.Transition{
		ID:      fx.row.ID,
		Version: 4,
		From:    model.StatusFinalized,
		To:      model.StatusFailed,
	})
	if err != nil {
		t.Fatal(err)
	}
	if ok {
		t.Fatal("FINALIZED must not change")
	}
	if fx.repo.row.Status != model.StatusFinalized {
		t.Fatalf("status = %s", fx.repo.row.Status)
	}
}

func TestVersionConflictDoesNotOverwriteFinalized(t *testing.T) {
	fx := newFixture(t)
	fx.row.Status = model.StatusConfirming
	fx.row.Version = 2
	fx.repo.row = fx.row
	// Another writer finalized the row first.
	fx.repo.row.Status = model.StatusFinalized
	fx.repo.row.Version = 3
	_, ok, err := fx.repo.Transition(context.Background(), store.Transition{
		ID:      fx.row.ID,
		Version: 2,
		From:    model.StatusConfirming,
		To:      model.StatusFailed,
	})
	if err != nil {
		t.Fatal(err)
	}
	if ok {
		t.Fatal("stale version must not apply")
	}
	if fx.repo.row.Status != model.StatusFinalized {
		t.Fatalf("status = %s", fx.repo.row.Status)
	}
}

func TestRetryRejectedWhenPDAExists(t *testing.T) {
	fx := newFixture(t)
	fx.row.Status = model.StatusFailed
	code := model.ErrNonceAdvancedWithoutTx
	fx.row.LastError = &code
	fx.repo.row = fx.row
	fx.gw.exists = true
	err := fx.svc.Retry(context.Background(), fx.row.ID)
	if !IsNotRetryable(err) {
		t.Fatalf("err = %v", err)
	}
}

func TestSubmitPersistsSignatureBeforeSend(t *testing.T) {
	fx := newFixture(t)
	fx.gw.sendErr = chain.Timeout(context.DeadlineExceeded)
	if err := fx.svc.submit(context.Background(), fx.row); err != nil {
		t.Fatal(err)
	}
	if fx.repo.row.Signature == nil || *fx.repo.row.Signature == "" {
		t.Fatal("signature was not stored")
	}
	if len(fx.repo.row.SignedTx) == 0 {
		t.Fatal("signed tx was not stored")
	}
	if fx.gw.sendCount == 0 {
		t.Fatal("send was not attempted")
	}
	if fx.repo.row.Status != model.StatusConfirming && fx.repo.row.Status != model.StatusBroadcast {
		t.Fatalf("status = %s", fx.repo.row.Status)
	}
}

func TestConfirmDoesNotSettleBeforeFinalized(t *testing.T) {
	fx := newFixture(t)
	sig := "sig"
	fx.row.Status = model.StatusConfirming
	fx.row.Signature = &sig
	fx.row.SignedTx = []byte{1, 2, 3}
	nonce := fx.nonce
	hash := "nonce-hash"
	fx.row.NonceAccount = &nonce
	fx.row.NonceBlockhash = &hash
	fx.repo.row = fx.row
	fx.gw.status = chain.Status{ConfirmationStatus: "confirmed", Slot: 9}
	if err := fx.svc.confirm(context.Background(), fx.row); err != nil {
		t.Fatal(err)
	}
	if fx.repo.row.Status == model.StatusFinalized {
		t.Fatal("confirmed is not settlement complete")
	}
	if fx.repo.execution != model.ExecutionSettled {
		if fx.repo.row.Status != model.StatusConfirming {
			t.Fatalf("status = %s", fx.repo.row.Status)
		}
	}
}

type fixture struct {
	row   model.Instruction
	nonce string
	repo  *memStore
	gw    *fakeGateway
	svc   *Service
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	id := uuid.MustParse("2c0e8a7b-91d4-4f6a-bc31-7a5e0d9c4b18")
	mint := "Mint111111111111111111111111111111111111111"
	source := "Src1111111111111111111111111111111111111111"
	dest := "Dst1111111111111111111111111111111111111111"
	// Use real 32-byte keys so payload hashes can be computed.
	mint = mustKey(3)
	source = mustKey(4)
	dest = mustKey(9)
	hash, err := payload.Hash(id, mint, source, dest, 10)
	if err != nil {
		t.Fatal(err)
	}
	row := model.Instruction{
		ID:          id,
		ExecutionID: uuid.New(),
		Mint:        mint,
		Source:      source,
		Destination: dest,
		AmountRaw:   10,
		Status:      model.StatusPersisted,
		PayloadHash: hash,
		CreatedAt:   time.Now(),
	}
	repo := &memStore{row: row, nonce: mustKey(5)}
	gw := &fakeGateway{amount: 10, nonceHash: "nonce-hash"}
	svc := New(repo, gw, fakeSigner{}, "worker-a", nil)
	return &fixture{row: row, nonce: repo.nonce, repo: repo, gw: gw, svc: svc}
}

func mustKey(b byte) string {
	raw := make([]byte, 32)
	for i := range raw {
		raw[i] = b
	}
	return encodeKey(raw)
}

type memStore struct {
	mu        sync.Mutex
	row       model.Instruction
	nonce     string
	execution string
}

func (m *memStore) Claim(_ context.Context, worker string, statuses []string) (model.Instruction, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, st := range statuses {
		if m.row.Status == st {
			owner := worker
			m.row.LeaseOwner = &owner
			return m.row, nil
		}
	}
	return model.Instruction{}, store.ErrNotFound
}

func (m *memStore) Get(context.Context, uuid.UUID) (model.Instruction, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.row, nil
}

func (m *memStore) Renew(context.Context, uuid.UUID, string, time.Duration) error { return nil }

func (m *memStore) BindNonce(_ context.Context, _ uuid.UUID, version int64, _ string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.row.Version != version {
		return "", store.ErrNotFound
	}
	if m.row.NonceAccount == nil {
		n := m.nonce
		m.row.NonceAccount = &n
		m.row.Version++
	}
	return m.nonce, nil
}

func (m *memStore) ReleaseNonce(_ context.Context, _ uuid.UUID, clear bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if clear {
		m.row.NonceAccount = nil
	}
	return nil
}

func (m *memStore) Transition(_ context.Context, tr store.Transition) (model.Instruction, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.row.Status == model.StatusFinalized || m.row.Version != tr.Version || m.row.Status != tr.From {
		return m.row, false, nil
	}
	m.row.Status = tr.To
	m.row.Version++
	if tr.Signature != nil {
		m.row.Signature = tr.Signature
	}
	if tr.SignedTx != nil {
		m.row.SignedTx = tr.SignedTx
	}
	if tr.SignedHash != nil {
		m.row.SignedPayloadHash = tr.SignedHash
	}
	if tr.NonceHash != nil {
		m.row.NonceBlockhash = tr.NonceHash
	}
	if tr.LastError != nil {
		m.row.LastError = tr.LastError
	}
	if tr.IncAttempt {
		m.row.AttemptCount++
	}
	if tr.ExecutionTo != "" {
		m.execution = tr.ExecutionTo
	}
	return m.row, true, nil
}

func (m *memStore) Resign(_ context.Context, _ uuid.UUID, version int64) (model.Instruction, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.row.Status != model.StatusFailed || m.row.Version != version {
		return m.row, false, nil
	}
	m.row.Status = model.StatusPersisted
	m.row.Signature = nil
	m.row.SignedTx = nil
	m.row.Version++
	return m.row, true, nil
}

func (m *memStore) SetLastError(_ context.Context, _ uuid.UUID, version int64, status, lastError string, _ time.Duration) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.row.Version == version && m.row.Status == status && m.row.Status != model.StatusFinalized {
		m.row.LastError = &lastError
	}
	return nil
}

type fakeGateway struct {
	amount    uint64
	exists    bool
	nonceHash string
	status    chain.Status
	sendErr   error
	sendCount int
}

func (f *fakeGateway) Build(context.Context, chain.Settlement) (chain.UnsignedTx, error) {
	return chain.UnsignedTx{Bytes: []byte{9, 9, 9}, NonceBlockhash: f.nonceHash}, nil
}
func (f *fakeGateway) Send(context.Context, chain.SignedTx) (string, error) {
	f.sendCount++
	return "sig", f.sendErr
}
func (f *fakeGateway) SignatureStatus(context.Context, string) (chain.Status, error) {
	return f.status, nil
}
func (f *fakeGateway) SettlementExists(context.Context, uuid.UUID) (bool, error) {
	return f.exists, nil
}
func (f *fakeGateway) TokenAmount(context.Context, string) (uint64, error) { return f.amount, nil }
func (f *fakeGateway) NonceBlockhash(context.Context, string) (string, error) {
	return f.nonceHash, nil
}
func (f *fakeGateway) ReadSettlement(context.Context, uuid.UUID) (chain.Record, bool, error) {
	return chain.Record{}, f.exists, nil
}
func (f *fakeGateway) TokenDeltas(context.Context, string, string, string) (chain.TokenDelta, error) {
	return chain.TokenDelta{}, nil
}

type fakeSigner struct{}

func (fakeSigner) Sign(context.Context, uuid.UUID, string, []byte) (string, []byte, error) {
	return "sig", []byte{7, 7, 7}, nil
}
