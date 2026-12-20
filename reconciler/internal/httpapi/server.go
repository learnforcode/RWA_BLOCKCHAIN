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

	"reconciler/internal/model"
	"reconciler/internal/reconcile"
	"reconciler/internal/store"
)

type Server struct {
	svc   *reconcile.Service
	log   *slog.Logger
	token string
}

func New(svc *reconcile.Service, log *slog.Logger, token string) http.Handler {
	s := &Server{svc: svc, log: log, token: token}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /ready", s.ready)
	mux.Handle("GET /metrics", promhttp.Handler())
	mux.HandleFunc("POST /internal/reconcile/{settlement_id}/resolve", s.internal(s.resolve))
	return mux
}

func (s *Server) ready(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"ready": true})
}

func (s *Server) resolve(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("settlement_id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"code": "INVALID_REQUEST"})
		return
	}
	var body struct {
		Action string `json:"action"`
		Reason string `json:"reason"`
		Ticket string `json:"ticket"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"code": "INVALID_REQUEST"})
		return
	}
	actor := strings.TrimSpace(r.Header.Get("X-Actor"))
	in, err := s.svc.Resolve(r.Context(), reconcile.ResolveRequest{
		SettlementID: id,
		Action:       body.Action,
		Reason:       body.Reason,
		Ticket:       body.Ticket,
		Actor:        actor,
	})
	if err != nil {
		switch {
		case errors.Is(err, reconcile.ErrNotRetryable):
			writeJSON(w, http.StatusConflict, map[string]string{"code": model.ErrSettlementNotRetryable})
		case errors.Is(err, reconcile.ErrMismatch):
			writeJSON(w, http.StatusConflict, map[string]string{"code": model.ErrAmountMismatch})
		case errors.Is(err, reconcile.ErrTicket), errors.Is(err, reconcile.ErrInvalid):
			writeJSON(w, http.StatusBadRequest, map[string]string{"code": errCode(err)})
		case errors.Is(err, store.ErrNotFound):
			writeJSON(w, http.StatusNotFound, map[string]string{"code": "SETTLEMENT_NOT_FOUND"})
		default:
			s.log.Error("resolve failed", "settlement_id", id.String(), "err", err)
			writeJSON(w, http.StatusInternalServerError, map[string]string{"code": "INTERNAL"})
		}
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"settlement_id": in.ID,
		"status":        in.Status,
	})
}

func errCode(err error) string {
	if errors.Is(err, reconcile.ErrTicket) {
		return model.ErrTicketRequired
	}
	return model.ErrInvalidAction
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
