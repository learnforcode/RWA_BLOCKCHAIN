package signer

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"

	"github.com/google/uuid"
)

// Client calls signer over mutual TLS. This process never loads a settlement key.
type Client struct {
	base    string
	http    *http.Client
	timeout time.Duration
}

type signRequest struct {
	SettlementID      string `json:"settlement_id"`
	SignedPayloadHash string `json:"signed_payload_hash"`
	UnsignedTx        string `json:"unsigned_tx"`
}

type signResponse struct {
	Signature string `json:"signature"`
	SignedTx  string `json:"signed_tx"`
}

func New(baseURL, certPath, keyPath, caPath string, timeout time.Duration) (*Client, error) {
	cert, err := tls.LoadX509KeyPair(certPath, keyPath)
	if err != nil {
		return nil, fmt.Errorf("client certificate: %w", err)
	}
	caPEM, err := os.ReadFile(caPath)
	if err != nil {
		return nil, fmt.Errorf("signer ca: %w", err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(caPEM) {
		return nil, fmt.Errorf("signer ca: no certificates")
	}
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	return &Client{
		base:    baseURL,
		timeout: timeout,
		http: &http.Client{
			Timeout: timeout,
			Transport: &http.Transport{
				TLSClientConfig: &tls.Config{
					MinVersion:   tls.VersionTLS12,
					Certificates: []tls.Certificate{cert},
					RootCAs:      pool,
				},
			},
		},
	}, nil
}

func (c *Client) Sign(ctx context.Context, settlementID uuid.UUID, hashHex string, unsigned []byte) (signature string, signed []byte, err error) {
	body, err := json.Marshal(signRequest{
		SettlementID:      settlementID.String(),
		SignedPayloadHash: hashHex,
		UnsignedTx:        base64.StdEncoding.EncodeToString(unsigned),
	})
	if err != nil {
		return "", nil, err
	}
	cctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(cctx, http.MethodPost, c.base+"/v1/sign", bytes.NewReader(body))
	if err != nil {
		return "", nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return "", nil, err
	}
	defer resp.Body.Close()
	payload, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return "", nil, fmt.Errorf("signer rejected: %s", bytes.TrimSpace(payload))
	}
	var out signResponse
	if err := json.Unmarshal(payload, &out); err != nil {
		return "", nil, err
	}
	signed, err = base64.StdEncoding.DecodeString(out.SignedTx)
	if err != nil {
		return "", nil, err
	}
	return out.Signature, signed, nil
}
