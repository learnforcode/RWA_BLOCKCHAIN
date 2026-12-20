package solana

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"chain-indexer/internal/obs"
)

// RPC talks to at least one Solana JSON-RPC endpoint. It is read-only.
type RPC struct {
	endpoints []string
	client    *http.Client
}

func NewRPC(endpoints []string) (*RPC, error) {
	clean := make([]string, 0, len(endpoints))
	for _, ep := range endpoints {
		ep = strings.TrimSpace(ep)
		if ep != "" {
			clean = append(clean, ep)
		}
	}
	if len(clean) == 0 {
		return nil, fmt.Errorf("at least one RPC endpoint is required")
	}
	return &RPC{
		endpoints: clean,
		client:    &http.Client{Timeout: 15 * time.Second},
	}, nil
}

type rpcRequest struct {
	JSONRPC string `json:"jsonrpc"`
	ID      int    `json:"id"`
	Method  string `json:"method"`
	Params  any    `json:"params"`
}

type rpcError struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data"`
}

type rpcResponse struct {
	Result json.RawMessage `json:"result"`
	Error  *rpcError       `json:"error"`
}

type Error struct {
	Code    int
	Message string
}

func (e *Error) Error() string {
	return fmt.Sprintf("rpc %d: %s", e.Code, e.Message)
}

func (r *RPC) call(ctx context.Context, method string, params any, timeout time.Duration) (json.RawMessage, error) {
	var last error
	for i, ep := range r.endpoints {
		raw, err := r.callOne(ctx, ep, method, params, timeout)
		if err == nil {
			return raw, nil
		}
		obs.ChainRPCErrors.WithLabelValues(method, ep).Inc()
		last = err
		if i == len(r.endpoints)-1 {
			break
		}
	}
	if last == nil {
		last = fmt.Errorf("rpc %s failed", method)
	}
	return nil, last
}

func (r *RPC) callOne(ctx context.Context, endpoint, method string, params any, timeout time.Duration) (json.RawMessage, error) {
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	body, err := json.Marshal(rpcRequest{JSONRPC: "2.0", ID: 1, Method: method, Params: params})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(cctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := r.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	payload, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusTooManyRequests {
		return nil, fmt.Errorf("rpc 429 from %s", endpoint)
	}
	if resp.StatusCode >= 500 {
		return nil, fmt.Errorf("rpc %d from %s", resp.StatusCode, endpoint)
	}
	var decoded rpcResponse
	if err := json.Unmarshal(payload, &decoded); err != nil {
		return nil, fmt.Errorf("decode rpc: %w", err)
	}
	if decoded.Error != nil {
		return nil, &Error{Code: decoded.Error.Code, Message: decoded.Error.Message}
	}
	return decoded.Result, nil
}

func (r *RPC) FinalizedSlot(ctx context.Context) (uint64, error) {
	raw, err := r.call(ctx, "getSlot", []any{map[string]any{"commitment": "finalized"}}, 3*time.Second)
	if err != nil {
		return 0, err
	}
	var slot uint64
	if err := json.Unmarshal(raw, &slot); err != nil {
		return 0, err
	}
	return slot, nil
}

func (r *RPC) ConfirmedSlot(ctx context.Context) (uint64, error) {
	raw, err := r.call(ctx, "getSlot", []any{map[string]any{"commitment": "confirmed"}}, 3*time.Second)
	if err != nil {
		return 0, err
	}
	var slot uint64
	if err := json.Unmarshal(raw, &slot); err != nil {
		return 0, err
	}
	return slot, nil
}

type SignatureInfo struct {
	Signature string
	Slot      uint64
	Err       any
}

func (r *RPC) SignaturesForAddress(ctx context.Context, address, before string, limit int) ([]SignatureInfo, error) {
	opts := map[string]any{
		"commitment": "finalized",
		"limit":      limit,
	}
	if before != "" {
		opts["before"] = before
	}
	raw, err := r.call(ctx, "getSignaturesForAddress", []any{address, opts}, 8*time.Second)
	if err != nil {
		return nil, err
	}
	var rows []struct {
		Signature string `json:"signature"`
		Slot      uint64 `json:"slot"`
		Err       any    `json:"err"`
	}
	if err := json.Unmarshal(raw, &rows); err != nil {
		return nil, err
	}
	out := make([]SignatureInfo, 0, len(rows))
	for _, row := range rows {
		out = append(out, SignatureInfo{Signature: row.Signature, Slot: row.Slot, Err: row.Err})
	}
	return out, nil
}

func skippedSlot(err error) bool {
	if err == nil {
		return false
	}
	var rpcErr *Error
	if errorsAsRPC(err, &rpcErr) {
		if rpcErr.Code == -32007 || rpcErr.Code == -32009 {
			return true
		}
		msg := strings.ToLower(rpcErr.Message)
		return strings.Contains(msg, "skipped") || strings.Contains(msg, "missing due to ledger")
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "skipped") || strings.Contains(msg, "missing due to ledger")
}

func errorsAsRPC(err error, target **Error) bool {
	if err == nil {
		return false
	}
	e, ok := err.(*Error)
	if ok {
		*target = e
		return true
	}
	return false
}

// Block returns finalized transactions in slot. A skipped slot yields an empty block.
func (r *RPC) Block(ctx context.Context, slot uint64, commitment string) (*Block, error) {
	raw, err := r.call(ctx, "getBlock", []any{
		slot,
		map[string]any{
			"encoding":                       "json",
			"commitment":                     commitment,
			"maxSupportedTransactionVersion": 0,
			"transactionDetails":             "full",
			"rewards":                        false,
		},
	}, 10*time.Second)
	if err != nil {
		if skippedSlot(err) {
			return &Block{Slot: slot, Skipped: true}, nil
		}
		return nil, err
	}
	if string(raw) == "null" {
		return nil, fmt.Errorf("block %d not available at %s", slot, commitment)
	}
	var decoded rawBlock
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return nil, err
	}
	block := &Block{Slot: slot, Transactions: make([]Transaction, 0, len(decoded.Transactions))}
	for _, item := range decoded.Transactions {
		tx, err := decodeTx(item, slot)
		if err != nil {
			return nil, err
		}
		block.Transactions = append(block.Transactions, tx)
	}
	return block, nil
}

func (r *RPC) Transaction(ctx context.Context, sig string) (*Transaction, error) {
	raw, err := r.call(ctx, "getTransaction", []any{
		sig,
		map[string]any{
			"encoding":                       "json",
			"commitment":                     "finalized",
			"maxSupportedTransactionVersion": 0,
		},
	}, 5*time.Second)
	if err != nil {
		return nil, err
	}
	if string(raw) == "null" {
		return nil, fmt.Errorf("transaction %s not found", sig)
	}
	var item rawTxEnvelope
	if err := json.Unmarshal(raw, &item); err != nil {
		return nil, err
	}
	tx, err := decodeTx(item, item.Slot)
	if err != nil {
		return nil, err
	}
	return &tx, nil
}
