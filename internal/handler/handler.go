package handler

import (
	"time"

	"github.com/redis/go-redis/v9"
	"go.mongodb.org/mongo-driver/v2/mongo"

	"go-mongo-demo/internal/model"
	"go-mongo-demo/internal/ws"
)

// Handler holds the shared dependencies (MongoDB collections, the Redis
// client, and the WebSocket hub) that every HTTP handler needs. Grouping
// them here means each handler method just reaches into h.* instead of
// every route closure re-declaring its own set of dependencies.
type Handler struct {
	Users     *mongo.Collection
	Movies    *mongo.Collection
	Showtimes *mongo.Collection
	Seats     *mongo.Collection
	Bookings  *mongo.Collection
	Audit     *mongo.Collection
	Redis     *redis.Client
	Hub       *ws.Hub
}

// New wires up a Handler from the "cinema" MongoDB database, the Redis
// client, and the WebSocket hub used to push live seat updates.
func New(cinemaDB *mongo.Database, redisClient *redis.Client, hub *ws.Hub) *Handler {
	return &Handler{
		Users:     cinemaDB.Collection("users"),
		Movies:    cinemaDB.Collection("movies"),
		Showtimes: cinemaDB.Collection("showtimes"),
		Seats:     cinemaDB.Collection("seats"),
		Bookings:  cinemaDB.Collection("bookings"),
		Audit:     cinemaDB.Collection("audit_logs"),
		Redis:     redisClient,
		Hub:       hub,
	}
}

// broadcastSeatStatus notifies every WebSocket client watching showtimeID
// that a seat's status changed, so connected seat maps update live instead
// of needing a page refresh or poll.
func (h *Handler) broadcastSeatStatus(showtimeID, seatID, seatCode string, status model.SeatStatus) {
	h.Hub.Broadcast(showtimeID, ws.SeatUpdate{
		SeatID:    seatID,
		SeatCode:  seatCode,
		Status:    string(status),
		UpdatedAt: time.Now().Format(time.RFC3339),
	})
}
