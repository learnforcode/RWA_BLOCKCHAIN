package client

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/google/uuid"

	"matching-engine/internal/model"
)

// APIError is a trade-api error response.
type APIError struct {
	Status  int
	Code    string
	Message string
}

func (e *APIError) Error() string {
	if e == nil {
		return ""
	}
	return fmt.Sprintf("trade-api %d %s: %s", e.Status, e.Code, e.Message)
}

func (e *APIError) Conflict() bool {
	return e != nil && e.Status == http.StatusConflict
}

// Client talks to trade-api. It never writes the database.
type Client struct {
	base  string
	token string
	http  *http.Client
}

func New(baseURL, token string) *Client {
	return &Client{
		base:  baseURL,
		token: token,
		http:  &http.Client{Timeout: 10 * time.Second},
	}
}

func (c *Client) ListOpen(ctx context.Context) ([]model.OpenOrder, error) {
	var body struct {
		Orders []model.OpenOrder `json:"orders"`
	}
	if err := c.do(ctx, http.MethodGet, "/internal/orders/open", nil, &body); err != nil {
		return nil, err
	}
	if body.Orders == nil {
		return []model.OpenOrder{}, nil
	}
	return body.Orders, nil
}

func (c *Client) MarkWorking(ctx context.Context, id uuid.UUID) error {
	return c.do(ctx, http.MethodPost, "/internal/orders/"+id.String()+"/working", map[string]any{}, nil)
}

func (c *Client) SubmitMatch(ctx context.Context, req model.MatchRequest) (model.MatchResult, error) {
	var out model.MatchResult
	if err := c.do(ctx, http.MethodPost, "/internal/matches", req, &out); err != nil {
		return model.MatchResult{}, err
	}
	return out, nil
}

func (c *Client) do(ctx context.Context, method, path string, payload any, dst any) error {
	var rdr io.Reader
	if payload != nil {
		raw, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		rdr = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, rdr)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode >= 300 {
		var ae struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		}
		_ = json.Unmarshal(body, &ae)
		return &APIError{Status: resp.StatusCode, Code: ae.Code, Message: ae.Message}
	}
	if dst == nil || len(body) == 0 {
		return nil
	}
	return json.Unmarshal(body, dst)
}
