package httpapi

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"

	"reconciler/internal/reconcile"
)

func TestResolveRequiresToken(t *testing.T) {
	h := New(nil, nil, "secret")
	req := httptest.NewRequest(http.MethodPost, "/internal/reconcile/"+uuid.NewString()+"/resolve", bytes.NewBufferString(`{"action":"CLOSE","ticket":"INC-1"}`))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d", rec.Code)
	}
}

func TestReady(t *testing.T) {
	h := New(&reconcile.Service{}, nil, "secret")
	req := httptest.NewRequest(http.MethodGet, "/ready", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body["ready"] != true {
		t.Fatalf("%v", body)
	}
}
