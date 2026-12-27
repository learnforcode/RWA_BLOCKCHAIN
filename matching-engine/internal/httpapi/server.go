package httpapi

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/google/uuid"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"matching-engine/internal/engine"
	"matching-engine/internal/obs"
)

type Server struct {
	eng   *engine.Engine
	log   *slog.Logger
	depth int
}

func New(eng *engine.Engine, log *slog.Logger, depth int) http.Handler {
	s := &Server{eng: eng, log: log, depth: depth}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /ready", s.ready)
	mux.Handle("GET /metrics", promhttp.Handler())
	mux.HandleFunc("GET /market/assets/{asset_id}/book", s.book)
	mux.HandleFunc("GET /market/assets/{asset_id}/trades", s.trades)
	return s.observe(mux)
}

func (s *Server) ready(w http.ResponseWriter, _ *http.Request) {
	if !s.eng.Ready() {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ready": false})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ready": true})
}

func (s *Server) book(w http.ResponseWriter, r *http.Request) {
	assetID, err := uuid.Parse(r.PathValue("asset_id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"code": "INVALID_REQUEST"})
		return
	}
	depth := s.depth
	if raw := r.URL.Query().Get("depth"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"code": "INVALID_REQUEST"})
			return
		}
		depth = n
	}
	writeJSON(w, http.StatusOK, s.eng.Book(assetID, depth))
}

func (s *Server) trades(w http.ResponseWriter, r *http.Request) {
	assetID, err := uuid.Parse(r.PathValue("asset_id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"code": "INVALID_REQUEST"})
		return
	}
	writeJSON(w, http.StatusOK, s.eng.Trades(assetID))
}

func (s *Server) observe(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(sw, r)
		path := r.Pattern
		if path == "" {
			path = "unmatched"
		}
		obs.HTTPRequests.WithLabelValues(r.Method, path, strconv.Itoa(sw.status)).Inc()
	})
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(status int) {
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}
