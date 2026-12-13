package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"log"
	"sync"
	"time"

	"github.com/coder/websocket"

	"intel-hub/internal/model"
)

type wsClient struct {
	conn        *websocket.Conn
	send        chan []byte
	userID      int64
	sessionHash string
	cancel      context.CancelFunc
}

func hashWSSessionToken(raw string) string {
	if raw == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

// Hub broadcasts realtime events (new alerts, 9+ verifications, bookmark updates) to all connected clients.
type Hub struct {
	mu      sync.RWMutex
	clients map[*wsClient]struct{}
}

func NewHub() *Hub {
	return &Hub{
		clients: make(map[*wsClient]struct{}),
	}
}

func (h *Hub) ActiveCount() int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return len(h.clients)
}

func (h *Hub) Broadcast(msg model.StreamMessage) {
	if msg.SentAt == 0 {
		msg.SentAt = time.Now().Unix()
	}
	data, err := json.Marshal(msg)
	if err != nil {
		return
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	for c := range h.clients {
		select {
		case c.send <- data:
		default:
			// Slow consumer dropped frame; client will backfill on reconnect via after_id.
		}
	}
}

// DisconnectUser evicts all active WebSocket connections belonging to userID.
func (h *Hub) DisconnectUser(userID int64) {
	if userID <= 0 {
		return
	}
	h.disconnectMatching(func(c *wsClient) bool {
		return c.userID == userID
	})
}

// DisconnectSession evicts active WebSocket connections for userID bound to rawToken.
func (h *Hub) DisconnectSession(userID int64, rawToken string) {
	if userID <= 0 {
		return
	}
	tokHash := hashWSSessionToken(rawToken)
	if tokHash == "" {
		h.DisconnectUser(userID)
		return
	}
	h.disconnectMatching(func(c *wsClient) bool {
		return c.userID == userID && c.sessionHash == tokHash
	})
}

// DisconnectOtherSessions evicts active WebSocket connections for userID except keepRawToken.
func (h *Hub) DisconnectOtherSessions(userID int64, keepRawToken string) {
	if userID <= 0 {
		return
	}
	keepHash := hashWSSessionToken(keepRawToken)
	if keepHash == "" {
		h.DisconnectUser(userID)
		return
	}
	h.disconnectMatching(func(c *wsClient) bool {
		return c.userID == userID && c.sessionHash != keepHash
	})
}

func (h *Hub) disconnectMatching(match func(*wsClient) bool) {
	var victims []*wsClient
	h.mu.Lock()
	for c := range h.clients {
		if match(c) {
			victims = append(victims, c)
			delete(h.clients, c)
		}
	}
	h.mu.Unlock()
	for _, c := range victims {
		if c.cancel != nil {
			c.cancel()
		}
		_ = c.conn.Close(websocket.StatusPolicyViolation, "session revoked")
	}
}

func (h *Hub) ServeConn(ctx context.Context, conn *websocket.Conn, userID int64, rawToken string, replay []model.IntelEvent) {
	connCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	c := &wsClient{
		conn:        conn,
		send:        make(chan []byte, 64),
		userID:      userID,
		sessionHash: hashWSSessionToken(rawToken),
		cancel:      cancel,
	}

	h.mu.Lock()
	h.clients[c] = struct{}{}
	h.mu.Unlock()

	defer func() {
		h.mu.Lock()
		delete(h.clients, c)
		h.mu.Unlock()
		_ = conn.Close(websocket.StatusNormalClosure, "bye")
	}()

	// Replay missed events if client reconnected with after_id cursor.
	for i := range replay {
		ev := replay[i]
		frame, _ := json.Marshal(model.StreamMessage{
			Type:   "event.created",
			SeqID:  ev.ID,
			Event:  &ev,
			SentAt: time.Now().Unix(),
		})
		if err := writeWithTimeout(connCtx, conn, frame); err != nil {
			return
		}
	}

	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		for {
			if _, _, err := conn.Read(connCtx); err != nil {
				return
			}
		}
	}()

	pingTicker := time.NewTicker(25 * time.Second)
	defer pingTicker.Stop()

	for {
		select {
		case <-connCtx.Done():
			return
		case <-readDone:
			return
		case data := <-c.send:
			if err := writeWithTimeout(connCtx, conn, data); err != nil {
				return
			}
		case <-pingTicker.C:
			hb, _ := json.Marshal(model.StreamMessage{
				Type:   "heartbeat",
				SentAt: time.Now().Unix(),
			})
			if err := writeWithTimeout(connCtx, conn, hb); err != nil {
				log.Printf("[ws] heartbeat failed: %v", err)
				return
			}
		}
	}
}

func writeWithTimeout(ctx context.Context, conn *websocket.Conn, payload []byte) error {
	wctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	return conn.Write(wctx, websocket.MessageText, payload)
}
