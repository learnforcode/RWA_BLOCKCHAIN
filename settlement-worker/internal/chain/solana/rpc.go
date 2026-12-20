package solana

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"settlement-worker/internal/chain"
	"settlement-worker/internal/obs"
)

// RPC talks to at least one Solana JSON-RPC endpoint.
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
		client:    &http.Client{Timeout: 8 * time.Second},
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
	if ctx.Err() != nil || isTimeout(last) {
		return nil, chain.Timeout(last)
	}
	return nil, chain.Transport(last)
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
	payload, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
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
		return nil, fmt.Errorf("rpc %s: %s", method, decoded.Error.Message)
	}
	return decoded.Result, nil
}

func isTimeout(err error) bool {
	if err == nil {
		return false
	}
	if err == context.DeadlineExceeded || err == context.Canceled {
		return true
	}
	return strings.Contains(err.Error(), "deadline exceeded") || strings.Contains(err.Error(), "Client.Timeout")
}

type accountInfo struct {
	Owner string
	Data  []byte
	Found bool
}

func (r *RPC) getAccountInfo(ctx context.Context, address, commitment string, timeout time.Duration) (accountInfo, error) {
	raw, err := r.call(ctx, "getAccountInfo", []any{
		address,
		map[string]any{"encoding": "base64", "commitment": commitment},
	}, timeout)
	if err != nil {
		return accountInfo{}, err
	}
	var wrap struct {
		Value *struct {
			Owner string `json:"owner"`
			Data  any    `json:"data"`
		} `json:"value"`
	}
	if err := json.Unmarshal(raw, &wrap); err != nil {
		return accountInfo{}, chain.Transport(err)
	}
	if wrap.Value == nil {
		return accountInfo{}, nil
	}
	data, err := decodeAccountData(wrap.Value.Data)
	if err != nil {
		return accountInfo{}, chain.Transport(err)
	}
	return accountInfo{Owner: wrap.Value.Owner, Data: data, Found: true}, nil
}

func decodeAccountData(v any) ([]byte, error) {
	switch d := v.(type) {
	case []any:
		if len(d) == 0 {
			return nil, nil
		}
		s, _ := d[0].(string)
		return base64.StdEncoding.DecodeString(s)
	case string:
		return base64.StdEncoding.DecodeString(d)
	default:
		return nil, fmt.Errorf("unexpected account data")
	}
}

func (r *RPC) simulate(ctx context.Context, wire []byte) error {
	raw, err := r.call(ctx, "simulateTransaction", []any{
		base64.StdEncoding.EncodeToString(wire),
		map[string]any{
			"encoding":               "base64",
			"commitment":             "confirmed",
			"sigVerify":              false,
			"replaceRecentBlockhash": false,
		},
	}, 5*time.Second)
	if err != nil {
		return err
	}
	var wrap struct {
		Value struct {
			Err  any      `json:"err"`
			Logs []string `json:"logs"`
		} `json:"value"`
	}
	if err := json.Unmarshal(raw, &wrap); err != nil {
		return chain.Transport(err)
	}
	if wrap.Value.Err == nil {
		return nil
	}
	return classifyChainErr(wrap.Value.Err, wrap.Value.Logs)
}

func (r *RPC) send(ctx context.Context, wire []byte) (string, error) {
	raw, err := r.call(ctx, "sendTransaction", []any{
		base64.StdEncoding.EncodeToString(wire),
		map[string]any{
			"encoding":            "base64",
			"skipPreflight":       false,
			"preflightCommitment": "confirmed",
			"maxRetries":          0,
		},
	}, 5*time.Second)
	if err != nil {
		return "", err
	}
	var sig string
	if err := json.Unmarshal(raw, &sig); err != nil {
		return "", chain.Transport(err)
	}
	return sig, nil
}

func (r *RPC) signatureStatus(ctx context.Context, sig string) (chain.Status, error) {
	primary, err := r.statusOn(ctx, 0, sig)
	if err != nil && len(r.endpoints) == 1 {
		return chain.Status{}, err
	}
	if err == nil && !primary.Missing {
		return primary, nil
	}
	if len(r.endpoints) < 2 {
		if err != nil {
			return chain.Status{}, err
		}
		return primary, nil
	}
	secondary, err2 := r.statusOn(ctx, 1, sig)
	if err != nil && err2 != nil {
		return chain.Status{}, err
	}
	if err != nil {
		return secondary, err2
	}
	if primary.Missing && err2 == nil {
		return secondary, nil
	}
	return primary, nil
}

func (r *RPC) statusOn(ctx context.Context, idx int, sig string) (chain.Status, error) {
	if idx >= len(r.endpoints) {
		idx = 0
	}
	raw, err := r.callOne(ctx, r.endpoints[idx], "getSignatureStatuses", []any{
		[]string{sig},
		map[string]any{"searchTransactionHistory": true},
	}, 3*time.Second)
	if err != nil {
		obs.ChainRPCErrors.WithLabelValues("getSignatureStatuses", r.endpoints[idx]).Inc()
		if isTimeout(err) {
			return chain.Status{}, chain.Timeout(err)
		}
		return chain.Status{}, chain.Transport(err)
	}
	var wrap struct {
		Value []*struct {
			Slot               uint64  `json:"slot"`
			Err                any     `json:"err"`
			ConfirmationStatus *string `json:"confirmationStatus"`
		} `json:"value"`
	}
	if err := json.Unmarshal(raw, &wrap); err != nil {
		return chain.Status{}, chain.Transport(err)
	}
	if len(wrap.Value) == 0 || wrap.Value[0] == nil {
		return chain.Status{Missing: true}, nil
	}
	st := chain.Status{Slot: wrap.Value[0].Slot}
	if wrap.Value[0].ConfirmationStatus != nil {
		st.ConfirmationStatus = *wrap.Value[0].ConfirmationStatus
	}
	if wrap.Value[0].Err != nil {
		st.Err = fmt.Sprint(wrap.Value[0].Err)
	}
	return st, nil
}

type txMeta struct {
	Slot uint64
	Err  any
	Pre  []tokenBalance
	Post []tokenBalance
}

type tokenBalance struct {
	AccountIndex  int    `json:"accountIndex"`
	Mint          string `json:"mint"`
	Owner         string `json:"owner"`
	UITokenAmount struct {
		Amount string `json:"amount"`
	} `json:"uiTokenAmount"`
}

func (r *RPC) getTransaction(ctx context.Context, sig string) (txMeta, []string, error) {
	raw, err := r.call(ctx, "getTransaction", []any{
		sig,
		map[string]any{
			"encoding":                       "json",
			"commitment":                     "finalized",
			"maxSupportedTransactionVersion": 0,
		},
	}, 5*time.Second)
	if err != nil {
		return txMeta{}, nil, err
	}
	if string(raw) == "null" {
		return txMeta{}, nil, chain.Transport(fmt.Errorf("transaction %s not found", sig))
	}
	var wrap struct {
		Slot        uint64 `json:"slot"`
		Transaction struct {
			Message struct {
				AccountKeys []string `json:"accountKeys"`
			} `json:"message"`
		} `json:"transaction"`
		Meta *struct {
			Err               any            `json:"err"`
			PreTokenBalances  []tokenBalance `json:"preTokenBalances"`
			PostTokenBalances []tokenBalance `json:"postTokenBalances"`
		} `json:"meta"`
	}
	if err := json.Unmarshal(raw, &wrap); err != nil {
		return txMeta{}, nil, chain.Transport(err)
	}
	if wrap.Meta == nil {
		return txMeta{}, nil, chain.Transport(fmt.Errorf("transaction meta missing"))
	}
	return txMeta{
		Slot: wrap.Slot,
		Err:  wrap.Meta.Err,
		Pre:  wrap.Meta.PreTokenBalances,
		Post: wrap.Meta.PostTokenBalances,
	}, wrap.Transaction.Message.AccountKeys, nil
}
