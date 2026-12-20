package solana

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

// SlotSub receives slot notifications. The indexer still reads finalized
// height over HTTP before writing a checkpoint.
type SlotSub struct {
	url    string
	conn   *websocket.Conn
	mu     sync.Mutex
	closed bool
}

func DialSlots(ctx context.Context, wsURL string) (*SlotSub, error) {
	dialer := websocket.Dialer{HandshakeTimeout: 8 * time.Second}
	conn, _, err := dialer.DialContext(ctx, wsURL, http.Header{})
	if err != nil {
		return nil, err
	}
	sub := &SlotSub{url: wsURL, conn: conn}
	req := map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "slotSubscribe",
	}
	if err := conn.WriteJSON(req); err != nil {
		_ = conn.Close()
		return nil, err
	}
	_ = conn.SetReadDeadline(time.Now().Add(8 * time.Second))
	_, _, err = conn.ReadMessage()
	if err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("slotSubscribe: %w", err)
	}
	_ = conn.SetReadDeadline(time.Time{})
	return sub, nil
}

type slotNotice struct {
	Method string `json:"method"`
	Params struct {
		Result struct {
			Slot uint64 `json:"slot"`
			Root uint64 `json:"root"`
		} `json:"result"`
	} `json:"params"`
}

// Recv waits for the next slot notification. Root is the current finalized slot
// reported by the node and may be zero on some providers.
func (s *SlotSub) Recv(ctx context.Context) (slot, root uint64, err error) {
	for {
		if err := ctx.Err(); err != nil {
			return 0, 0, err
		}
		_ = s.conn.SetReadDeadline(time.Now().Add(30 * time.Second))
		_, payload, err := s.conn.ReadMessage()
		if err != nil {
			return 0, 0, err
		}
		var notice slotNotice
		if err := json.Unmarshal(payload, &notice); err != nil {
			continue
		}
		if notice.Method != "slotNotification" {
			continue
		}
		return notice.Params.Result.Slot, notice.Params.Result.Root, nil
	}
}

func (s *SlotSub) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	s.closed = true
	_ = s.conn.Close()
}
