package handler

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
)

var upgrader = websocket.Upgrader{
	// Allow any origin for this take-home. In a real deployment this
	// should check r.Header.Get("Origin") against an allowlist.
	CheckOrigin: func(r *http.Request) bool { return true },
}

// WatchSeats handles GET /ws/showtimes/:showtimeId — upgrades the HTTP
// connection to a WebSocket and streams that showtime's seat status
// changes in real time. See internal/ws.Hub for the fan-out logic; this
// handler just registers/unregisters the connection with it.
func (h *Handler) WatchSeats(c *gin.Context) {
	showtimeID := c.Param("showtimeId")

	conn, err := upgrader.Upgrade(c.Writer, c.Request, nil)
	if err != nil {
		return // upgrader already wrote the HTTP error response
	}
	defer conn.Close()

	h.Hub.Register(showtimeID, conn)
	defer h.Hub.Unregister(showtimeID, conn)

	// This connection is push-only — we don't expect messages from the
	// client. Reading in a loop is the standard gorilla/websocket idiom
	// for detecting disconnects: ReadMessage blocks until the client sends
	// something or the connection closes, and returns an error either way
	// we don't otherwise care about here.
	for {
		if _, _, err := conn.ReadMessage(); err != nil {
			break
		}
	}
}
