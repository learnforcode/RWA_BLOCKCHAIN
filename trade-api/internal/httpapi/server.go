package httpapi

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/shopspring/decimal"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"

	"rwa/internal/apierr"
	"rwa/internal/execution"
	"rwa/internal/logx"
	"rwa/internal/match"
	"rwa/internal/model"
	"rwa/internal/obs"
	"rwa/internal/order"
	"rwa/internal/store"
)

// Server is the trade-api HTTP surface.
type Server struct {
	orders *order.Service
	exec   *execution.Service
	match  *match.Service
	log    *slog.Logger
	token  string
}

func New(orders *order.Service, exec *execution.Service, matches *match.Service, log *slog.Logger, internalToken string) http.Handler {
	s := &Server{orders: orders, exec: exec, match: matches, log: log, token: internalToken}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/orders", s.createOrder)
	mux.HandleFunc("GET /v1/orders", s.listOrders)
	mux.HandleFunc("GET /v1/orders/{id}", s.getOrder)
	mux.HandleFunc("POST /v1/orders/{id}/cancel", s.cancelOrder)
	mux.HandleFunc("GET /v1/assets", s.listAssets)
	mux.HandleFunc("GET /v1/settlements/{id}", s.getSettlement)
	mux.HandleFunc("POST /internal/executions", s.internal(s.submitExecution))
	mux.HandleFunc("POST /internal/matches", s.internal(s.submitMatch))
	mux.HandleFunc("GET /internal/orders/open", s.internal(s.listOpenOrders))
	mux.HandleFunc("POST /internal/orders/{id}/working", s.internal(s.markWorking))
	mux.Handle("GET /metrics", promhttp.Handler())
	return otelhttp.NewHandler(s.recover(s.observe(mux)), "trade-api",
		otelhttp.WithFilter(func(r *http.Request) bool {
			return r.URL.Path != "/metrics"
		}),
	)
}

func (s *Server) createOrder(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ClientOrderID string          `json:"client_order_id"`
		AccountID     uuid.UUID       `json:"account_id"`
		AssetID       uuid.UUID       `json:"asset_id"`
		Side          string          `json:"side"`
		Quantity      decimal.Decimal `json:"quantity"`
		Price         decimal.Decimal `json:"price"`
	}
	if err := decode(w, r, &body); err != nil {
		writeErr(w, err)
		return
	}
	created, replay, err := s.orders.Create(r.Context(), order.CreateRequest{
		ClientOrderID: body.ClientOrderID,
		AccountID:     body.AccountID,
		AssetID:       body.AssetID,
		Side:          body.Side,
		Quantity:      body.Quantity,
		Price:         body.Price,
	})
	if err != nil {
		writeErr(w, err)
		return
	}
	status := http.StatusCreated
	if replay {
		status = http.StatusOK
		w.Header().Set("X-Error-Code", apierr.IdempotentReplay)
	}
	writeJSON(w, status, struct {
		model.Order
		Replay bool `json:"replay,omitempty"`
	}{Order: created, Replay: replay})
}

func (s *Server) listOrders(w http.ResponseWriter, r *http.Request) {
	raw := strings.TrimSpace(r.URL.Query().Get("account_id"))
	accountID, err := uuid.Parse(raw)
	if err != nil {
		writeErr(w, apierr.Invalid("account_id is required"))
		return
	}
	orders, err := s.orders.ListByAccount(r.Context(), accountID)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"orders": orders})
}

func (s *Server) listAssets(w http.ResponseWriter, r *http.Request) {
	assets, err := s.orders.ListAssets(r.Context())
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"assets": assets})
}

func (s *Server) getOrder(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r)
	if err != nil {
		writeErr(w, err)
		return
	}
	detail, err := s.orders.Get(r.Context(), id)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, detail)
}

func (s *Server) cancelOrder(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r)
	if err != nil {
		writeErr(w, err)
		return
	}
	updated, err := s.orders.Cancel(r.Context(), id)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) getSettlement(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r)
	if err != nil {
		writeErr(w, err)
		return
	}
	st, err := s.exec.GetSettlement(r.Context(), id)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) submitExecution(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ExecutionID     uuid.UUID       `json:"execution_id"`
		OrderID         uuid.UUID       `json:"order_id"`
		Quantity        decimal.Decimal `json:"quantity"`
		Price           decimal.Decimal `json:"price"`
		BuyerAccountID  uuid.UUID       `json:"buyer_account_id"`
		SellerAccountID uuid.UUID       `json:"seller_account_id"`
	}
	if err := decode(w, r, &body); err != nil {
		writeErr(w, err)
		return
	}
	result, err := s.exec.Submit(r.Context(), execution.SubmitRequest{
		ExecutionID:     body.ExecutionID,
		OrderID:         body.OrderID,
		Quantity:        body.Quantity,
		Price:           body.Price,
		BuyerAccountID:  body.BuyerAccountID,
		SellerAccountID: body.SellerAccountID,
	})
	if err != nil {
		writeErr(w, err)
		return
	}
	status := http.StatusCreated
	if result.Replay {
		status = http.StatusOK
		w.Header().Set("X-Error-Code", apierr.IdempotentReplay)
	}
	writeJSON(w, status, result)
}

func (s *Server) submitMatch(w http.ResponseWriter, r *http.Request) {
	var body struct {
		MatchID     uuid.UUID       `json:"match_id"`
		AssetID     uuid.UUID       `json:"asset_id"`
		BuyOrderID  uuid.UUID       `json:"buy_order_id"`
		SellOrderID uuid.UUID       `json:"sell_order_id"`
		Quantity    decimal.Decimal `json:"quantity"`
		Price       decimal.Decimal `json:"price"`
	}
	if err := decode(w, r, &body); err != nil {
		writeErr(w, err)
		return
	}
	result, err := s.match.Submit(r.Context(), match.SubmitRequest{
		MatchID:     body.MatchID,
		AssetID:     body.AssetID,
		BuyOrderID:  body.BuyOrderID,
		SellOrderID: body.SellOrderID,
		Quantity:    body.Quantity,
		Price:       body.Price,
	})
	if err != nil {
		writeErr(w, err)
		return
	}
	status := http.StatusCreated
	if result.Replay {
		status = http.StatusOK
		w.Header().Set("X-Error-Code", apierr.IdempotentReplay)
	}
	writeJSON(w, status, result)
}

func (s *Server) listOpenOrders(w http.ResponseWriter, r *http.Request) {
	var assetID uuid.UUID
	if raw := strings.TrimSpace(r.URL.Query().Get("asset_id")); raw != "" {
		id, err := uuid.Parse(raw)
		if err != nil {
			writeErr(w, apierr.Invalid("invalid asset_id"))
			return
		}
		assetID = id
	}
	orders, err := s.orders.ListOpen(r.Context(), assetID)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"orders": orders})
}

func (s *Server) markWorking(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r)
	if err != nil {
		writeErr(w, err)
		return
	}
	updated, err := s.orders.MarkWorking(r.Context(), id)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) internal(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		got, ok := bearer(r.Header.Get("Authorization"))
		if !ok || !tokenMatch(got, s.token) {
			writeErr(w, apierr.New(http.StatusUnauthorized, apierr.Unauthorized, "internal authentication required"))
			return
		}
		next(w, r)
	}
}

func (s *Server) observe(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := logx.With(r.Context())
		sw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(sw, r.WithContext(ctx))
		path := r.Pattern
		if path == "" {
			path = "unmatched"
		}
		obs.HTTPRequests.WithLabelValues(r.Method, path, strconv.Itoa(sw.status)).Inc()
		if r.URL.Path == "/metrics" {
			return
		}
		fields := logx.From(ctx)
		attrs := []any{"method", r.Method, "path", path, "status", sw.status}
		if fields.OrderID != "" {
			attrs = append(attrs, "order_id", fields.OrderID)
		}
		if fields.ExecutionID != "" {
			attrs = append(attrs, "execution_id", fields.ExecutionID)
		}
		if fields.ClientOrderID != "" {
			attrs = append(attrs, "client_order_id", fields.ClientOrderID)
		}
		if fields.SettlementID != "" {
			attrs = append(attrs, "settlement_id", fields.SettlementID)
		}
		if fields.MatchID != "" {
			attrs = append(attrs, "match_id", fields.MatchID)
		}
		s.log.Log(ctx, slog.LevelInfo, "request", attrs...)
	})
}

func (s *Server) recover(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if v := recover(); v != nil {
				s.log.Error("panic", "err", v)
				writeErr(w, apierr.New(http.StatusInternalServerError, apierr.Internal, "internal error"))
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func decode(w http.ResponseWriter, r *http.Request, dst any) error {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return apierr.Invalid("invalid json body")
	}
	if dec.More() {
		return apierr.Invalid("invalid json body")
	}
	return nil
}

func parseID(r *http.Request) (uuid.UUID, error) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		return uuid.Nil, apierr.Invalid("invalid id")
	}
	return id, nil
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func writeErr(w http.ResponseWriter, err error) {
	var ae *apierr.Error
	switch {
	case errors.As(err, &ae):
		w.Header().Set("X-Error-Code", ae.Code)
		writeJSON(w, ae.Status, map[string]string{"code": ae.Code, "message": ae.Message})
	case errors.Is(err, context.Canceled):
		writeJSON(w, 499, map[string]string{"code": "REQUEST_CANCELED", "message": "request canceled"})
	case store.IsUnavailable(err):
		slog.Error("database unavailable", "err", err)
		w.Header().Set("X-Error-Code", apierr.DBUnavailable)
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{
			"code":    apierr.DBUnavailable,
			"message": "database unavailable",
		})
	default:
		slog.Error("request failed", "err", err)
		w.Header().Set("X-Error-Code", apierr.Internal)
		writeJSON(w, http.StatusInternalServerError, map[string]string{
			"code":    apierr.Internal,
			"message": "internal error",
		})
	}
}

func bearer(header string) (string, bool) {
	const prefix = "Bearer "
	if len(header) <= len(prefix) || !strings.EqualFold(header[:len(prefix)], prefix) {
		return "", false
	}
	token := strings.TrimSpace(header[len(prefix):])
	if token == "" {
		return "", false
	}
	return token, true
}

func tokenMatch(got, want string) bool {
	sumGot := sha256.Sum256([]byte(got))
	sumWant := sha256.Sum256([]byte(want))
	return subtle.ConstantTimeCompare(sumGot[:], sumWant[:]) == 1
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(status int) {
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}
