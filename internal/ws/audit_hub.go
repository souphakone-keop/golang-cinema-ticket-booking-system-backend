package ws

import (
	"encoding/json"
	"log"
	"sync"

	"github.com/gorilla/websocket"
)

// AuditLogUpdate is the message broadcast to admin clients watching the
// audit log stream, one per audit log entry written. Field shape mirrors
// what GET /admin/audit-logs already returns, so the frontend can reuse
// the same rendering code for both the initial fetch and live updates.
type AuditLogUpdate struct {
	EventType string `json:"event_type"`
	Message   string `json:"message"`
	UserID    string `json:"user_id,omitempty"`
	UserName  string `json:"user_name,omitempty"`
	BookingID string `json:"booking_id,omitempty"`
	SeatID    string `json:"seat_id,omitempty"`
	SeatCode  string `json:"seat_code,omitempty"`
	CreatedAt string `json:"created_at"`
}

// AuditHub fans out audit log entries to every connected admin client.
// Unlike the seat-map Hub (which rooms by showtime), every admin sees
// every log entry, so there's just one flat set of connections — no room
// key needed.
type AuditHub struct {
	mu      sync.RWMutex
	clients map[*websocket.Conn]struct{}
}

func NewAuditHub() *AuditHub {
	return &AuditHub{clients: make(map[*websocket.Conn]struct{})}
}

// Register adds a connection to the set of admins watching the audit log
// stream.
func (h *AuditHub) Register(conn *websocket.Conn) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.clients[conn] = struct{}{}
}

// Unregister removes a connection, e.g. once it disconnects.
func (h *AuditHub) Unregister(conn *websocket.Conn) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.clients, conn)
}

// Broadcast sends an AuditLogUpdate to every connected admin client. A
// connection that fails to write is assumed dead and gets dropped.
func (h *AuditHub) Broadcast(update AuditLogUpdate) {
	h.mu.RLock()
	conns := make([]*websocket.Conn, 0, len(h.clients))
	for c := range h.clients {
		conns = append(conns, c)
	}
	h.mu.RUnlock()

	payload, err := json.Marshal(update)
	if err != nil {
		log.Println("ws: failed to marshal audit log update:", err)
		return
	}

	for _, c := range conns {
		if err := c.WriteMessage(websocket.TextMessage, payload); err != nil {
			h.Unregister(c)
			c.Close()
		}
	}
}
