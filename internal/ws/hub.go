package ws

import (
	"encoding/json"
	"log"
	"sync"

	"github.com/gorilla/websocket"
)

// SeatUpdate is the message broadcast to clients watching a showtime's seat
// map whenever a seat's status changes (locked / released / booked).
type SeatUpdate struct {
	SeatID    string `json:"seat_id"`
	SeatCode  string `json:"seat_code,omitempty"`
	Status    string `json:"status"`
	UpdatedAt string `json:"updated_at"`
}

// Hub keeps track of which websocket connections are watching which
// showtime, and fans seat updates out to all of them. One Hub is shared
// across the whole app (created once in main, passed into Handler).
type Hub struct {
	mu      sync.RWMutex
	clients map[string]map[*websocket.Conn]struct{} // showtimeID -> set of conns
}

func NewHub() *Hub {
	return &Hub{clients: make(map[string]map[*websocket.Conn]struct{})}
}

// Register adds a connection to the set watching showtimeID.
func (h *Hub) Register(showtimeID string, conn *websocket.Conn) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.clients[showtimeID] == nil {
		h.clients[showtimeID] = make(map[*websocket.Conn]struct{})
	}
	h.clients[showtimeID][conn] = struct{}{}
}

// Unregister removes a connection, e.g. once it disconnects.
func (h *Hub) Unregister(showtimeID string, conn *websocket.Conn) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.clients[showtimeID], conn)
	if len(h.clients[showtimeID]) == 0 {
		delete(h.clients, showtimeID)
	}
}

// Broadcast sends a SeatUpdate to every connection currently watching
// showtimeID. A connection that fails to write is assumed dead and gets
// dropped from the hub — this is what actually catches disconnects that
// happened without a clean close handshake.
func (h *Hub) Broadcast(showtimeID string, update SeatUpdate) {
	h.mu.RLock()
	conns := make([]*websocket.Conn, 0, len(h.clients[showtimeID]))
	for c := range h.clients[showtimeID] {
		conns = append(conns, c)
	}
	h.mu.RUnlock()

	payload, err := json.Marshal(update)
	if err != nil {
		log.Println("ws: failed to marshal seat update:", err)
		return
	}

	for _, c := range conns {
		if err := c.WriteMessage(websocket.TextMessage, payload); err != nil {
			h.Unregister(showtimeID, c)
			c.Close()
		}
	}
}
