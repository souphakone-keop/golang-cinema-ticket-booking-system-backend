package handler

import (
	"context"
	"time"

	"github.com/redis/go-redis/v9"
	"go.mongodb.org/mongo-driver/v2/bson"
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
	AuditHub  *ws.AuditHub
}

// New wires up a Handler from the "cinema" MongoDB database, the Redis
// client, and the WebSocket hubs used to push live seat/audit-log updates.
func New(cinemaDB *mongo.Database, redisClient *redis.Client, hub *ws.Hub, auditHub *ws.AuditHub) *Handler {
	return &Handler{
		Users:     cinemaDB.Collection("users"),
		Movies:    cinemaDB.Collection("movies"),
		Showtimes: cinemaDB.Collection("showtimes"),
		Seats:     cinemaDB.Collection("seats"),
		Bookings:  cinemaDB.Collection("bookings"),
		Audit:     cinemaDB.Collection("audit_logs"),
		Redis:     redisClient,
		Hub:       hub,
		AuditHub:  auditHub,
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

// userName looks up a user's display name for denormalizing into audit log
// entries at write time. Best-effort: returns "" on any error (unknown
// user, DB hiccup) rather than failing whatever write triggered it — a
// missing name shouldn't block a booking/lock/audit write from happening.
func (h *Handler) userName(ctx context.Context, userID bson.ObjectID) string {
	var user model.User
	if err := h.Users.FindOne(ctx, bson.M{"_id": userID}).Decode(&user); err != nil {
		return ""
	}
	return user.Name
}

// logAudit inserts an audit log entry and, on success, pushes it to every
// admin currently connected to /ws/admin/audit-logs — the single place
// every audit write goes through so the WebSocket stream can never drift
// from what's actually in MongoDB. Errors are swallowed the same way the
// call sites already did before this existed (audit logging is
// best-effort, never worth failing the booking/lock action that
// triggered it).
func (h *Handler) logAudit(ctx context.Context, entry model.AuditLog) {
	if entry.CreatedAt.IsZero() {
		entry.CreatedAt = time.Now()
	}
	if _, err := h.Audit.InsertOne(ctx, entry); err != nil {
		return
	}

	update := ws.AuditLogUpdate{
		EventType: string(entry.EventType),
		Message:   entry.Message,
		UserName:  entry.UserName,
		SeatCode:  entry.SeatCode,
		CreatedAt: entry.CreatedAt.Format(time.RFC3339),
	}
	if entry.UserID != nil {
		update.UserID = entry.UserID.Hex()
	}
	if entry.BookingID != nil {
		update.BookingID = entry.BookingID.Hex()
	}
	if entry.SeatID != nil {
		update.SeatID = entry.SeatID.Hex()
	}
	h.AuditHub.Broadcast(update)
}
