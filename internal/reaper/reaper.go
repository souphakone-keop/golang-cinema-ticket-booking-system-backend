package reaper

import (
	"context"
	"log"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"

	"github.com/redis/go-redis/v9"

	"go-mongo-demo/internal/lock"
	"go-mongo-demo/internal/model"
	"go-mongo-demo/internal/ws"
)

// pollInterval controls how often we sweep for expired seat locks. 10s
// means a stale LOCKED seat is corrected within roughly 10s of its Redis
// TTL running out — tight enough for the seat map to feel accurate without
// hammering MongoDB with constant queries.
const pollInterval = 10 * time.Second

// Reaper periodically finds seats that are still marked LOCKED in MongoDB
// after their Redis lock has actually expired (i.e. the user never paid
// within the lock's TTL window), reverts them to AVAILABLE, records a
// BOOKING_TIMEOUT audit log entry, and broadcasts the change over
// WebSocket so seat maps update live.
//
// This exists because Redis TTL expiry is silent: nothing tells MongoDB or
// connected clients that a lock is gone. Without this sweep, a seat nobody
// paid for would keep showing as LOCKED until someone happened to try
// locking it again (harmless for booking correctness, since Redis is still
// the real lock, but wrong for what users see on the seat map and for the
// Audit Log requirement).
type Reaper struct {
	Seats    *mongo.Collection
	Users    *mongo.Collection
	Audit    *mongo.Collection
	Redis    *redis.Client
	Hub      *ws.Hub
	AuditHub *ws.AuditHub
}

func New(seats, users, audit *mongo.Collection, redisClient *redis.Client, hub *ws.Hub, auditHub *ws.AuditHub) *Reaper {
	return &Reaper{Seats: seats, Users: users, Audit: audit, Redis: redisClient, Hub: hub, AuditHub: auditHub}
}

// Run blocks, sweeping every pollInterval until ctx is cancelled. Call it
// in its own goroutine from main().
func (r *Reaper) Run(ctx context.Context) {
	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			r.sweep(ctx)
		}
	}
}

// sweep finds every seat that's still LOCKED past its recorded expiry time
// and tries to reclaim each one.
func (r *Reaper) sweep(ctx context.Context) {
	cursor, err := r.Seats.Find(ctx, bson.M{
		"status":          model.SeatLocked,
		"lock_expires_at": bson.M{"$lte": time.Now()},
	})
	if err != nil {
		log.Println("reaper: find failed:", err)
		return
	}
	defer cursor.Close(ctx)

	var seats []model.Seat
	if err := cursor.All(ctx, &seats); err != nil {
		log.Println("reaper: decode failed:", err)
		return
	}

	for _, seat := range seats {
		r.reclaim(ctx, seat)
	}
}

// reclaim reverts a single expired seat back to AVAILABLE, but only after
// double-checking Redis — the actual source of truth for the lock — so we
// never race an in-flight booking that's still legitimately holding it
// (e.g. due to clock skew between this sweep and the TTL).
func (r *Reaper) reclaim(ctx context.Context, seat model.Seat) {
	seatID := seat.ID.Hex()

	stillLocked, err := lock.IsSeatLocked(ctx, r.Redis, seatID)
	if err != nil {
		log.Println("reaper: redis check failed for seat", seatID, err)
		return
	}
	if stillLocked {
		return
	}

	now := time.Now()
	result, err := r.Seats.UpdateOne(ctx,
		bson.M{"_id": seat.ID, "status": model.SeatLocked}, // guard: only revert if still LOCKED
		bson.M{
			"$set":   bson.M{"status": model.SeatAvailable, "updated_at": now},
			"$unset": bson.M{"locked_by": "", "locked_at": "", "lock_expires_at": ""},
		},
	)
	if err != nil {
		log.Println("reaper: failed to revert seat", seatID, err)
		return
	}
	if result.ModifiedCount == 0 {
		// Someone else (another handler, or a concurrent sweep) already
		// changed this seat's status between our Find and this Update —
		// nothing left to do.
		return
	}

	entry := model.AuditLog{
		EventType: model.EventBookingTimeout,
		UserID:    seat.LockedBy,
		SeatID:    &seat.ID,
		SeatCode:  seat.SeatCode,
		Message:   "seat lock expired without payment within 5 minutes; seat released",
		CreatedAt: now,
	}
	if seat.LockedBy != nil {
		var user model.User
		if err := r.Users.FindOne(ctx, bson.M{"_id": *seat.LockedBy}).Decode(&user); err == nil {
			entry.UserName = user.Name
		}
	}
	if _, err := r.Audit.InsertOne(ctx, entry); err == nil && r.AuditHub != nil {
		update := ws.AuditLogUpdate{
			EventType: string(entry.EventType),
			Message:   entry.Message,
			UserName:  entry.UserName,
			SeatID:    seatID,
			SeatCode:  entry.SeatCode,
			CreatedAt: entry.CreatedAt.Format(time.RFC3339),
		}
		if entry.UserID != nil {
			update.UserID = entry.UserID.Hex()
		}
		r.AuditHub.Broadcast(update)
	}

	if r.Hub != nil {
		r.Hub.Broadcast(seat.ShowtimeID.Hex(), ws.SeatUpdate{
			SeatID:    seatID,
			SeatCode:  seat.SeatCode,
			Status:    string(model.SeatAvailable),
			UpdatedAt: now.Format(time.RFC3339),
		})
	}
}
