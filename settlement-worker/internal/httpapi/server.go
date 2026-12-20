package httpapi

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/google/uuid"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"settlement-worker/internal/model"
	"settlement-worker/internal/settlement"
	"settlement-worker/internal/store"
)

type Server struct {
	svc   *settlement.Service
	db    *store.Store
	log   *slog.Logger
	token string
}

func New(svc *settlement.Service, db *store.Store, log *slog.Logger, token string) http.Handler {
	s := &Server{svc: svc, db: db, log: log, token: token}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /ready", s.ready)
	mux.Handle("GET /metrics", promhttp.Handler())
	mux.HandleFunc("POST /internal/settlements/{id}/retry", s.internal(s.retry))
	return mux
}

func (s *Server) ready(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"ready": true})
}

func (s *Server) retry(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"code": "INVALID_REQUEST"})
		return
	}
	if err := s.svc.Retry(r.Context(), id); err != nil {
		if settlement.IsNotRetryable(err) {
			writeJSON(w, http.StatusConflict, map[string]string{"code": model.ErrSettlementNotRetryable})
			return
		}
		if errors.Is(err, store.ErrNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]string{"code": "SETTLEMENT_NOT_FOUND"})
			return
		}
		s.log.Error("retry failed", "settlement_id", id.String(), "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"code": "INTERNAL"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": model.StatusPersisted})
}

func (s *Server) internal(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		got := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		if subtle.ConstantTimeCompare([]byte(got), []byte(s.token)) != 1 {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"code": "UNAUTHORIZED"})
			return
		}
		next(w, r)
	}
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
