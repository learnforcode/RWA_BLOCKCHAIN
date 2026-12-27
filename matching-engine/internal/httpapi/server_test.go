package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"

	"matching-engine/internal/engine"
)

func TestReadyBeforeRecover(t *testing.T) {
	h := New(engine.New(nil, nil, 10), nil, 10)
	req := httptest.NewRequest(http.MethodGet, "/ready", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d", rec.Code)
	}
}

func TestBookOmitsAccounts(t *testing.T) {
	h := New(engine.New(nil, nil, 10), nil, 10)
	asset := uuid.New()
	req := httptest.NewRequest(http.MethodGet, "/market/assets/"+asset.String()+"/book", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if _, ok := body["account_id"]; ok {
		t.Fatal("book leaked account_id")
	}
}
