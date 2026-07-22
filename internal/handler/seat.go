package handler

import (
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/v2/bson"

	"go-mongo-demo/internal/lock"
	"go-mongo-demo/internal/model"
)

// CreateSeat handles POST /seats — creates a seat for a showtime (helper
// for manual testing/seeding).
func (h *Handler) CreateSeat(c *gin.Context) {
	var input struct {
		ShowtimeID string `json:"showtime_id" binding:"required"`
		SeatCode   string `json:"seat_code" binding:"required"`
	}
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	showtimeID, err := bson.ObjectIDFromHex(input.ShowtimeID)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid showtime_id"})
		return
	}

	seat := model.Seat{
		ShowtimeID: showtimeID,
		SeatCode:   input.SeatCode,
		Status:     model.SeatAvailable,
		UpdatedAt:  time.Now(),
	}
	result, err := h.Seats.InsertOne(c.Request.Context(), seat)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusCreated, gin.H{"message": "seat created", "inserted_id": result.InsertedID})
}

// GenerateSeats handles POST /showtimes/:showtimeId/seats/generate — bulk
// creates the seat grid for a showtime from its own TotalRows/TotalColumns
// (set when the showtime was created), instead of the caller having to hit
// CreateSeat once per seat. Admin-only (see RequireRole in main.go).
//
// Rows are lettered A, B, C... (capped at 26 — TotalRows > 26 would need
// AA/AB-style double letters, which isn't implemented). Columns are
// numbered 1..TotalColumns. So a 2-row/3-column showtime generates
// A1, A2, A3, B1, B2, B3.
func (h *Handler) GenerateSeats(c *gin.Context) {
	showtimeID, err := bson.ObjectIDFromHex(c.Param("showtimeId"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid showtime id"})
		return
	}

	var showtime model.Showtime
	if err := h.Showtimes.FindOne(c.Request.Context(), bson.M{"_id": showtimeID}).Decode(&showtime); err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "showtime not found"})
		return
	}

	if showtime.TotalRows <= 0 || showtime.TotalColumns <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "showtime has no total_rows/total_columns set"})
		return
	}
	if showtime.TotalRows > 26 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "total_rows > 26 is not supported (single-letter rows only)"})
		return
	}

	existing, err := h.Seats.CountDocuments(c.Request.Context(), bson.M{"showtime_id": showtimeID})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if existing > 0 {
		c.JSON(http.StatusConflict, gin.H{"error": "seats already exist for this showtime"})
		return
	}

	now := time.Now()
	docs := make([]interface{}, 0, showtime.TotalRows*showtime.TotalColumns)
	for row := 0; row < showtime.TotalRows; row++ {
		rowLetter := string(rune('A' + row))
		for col := 1; col <= showtime.TotalColumns; col++ {
			docs = append(docs, model.Seat{
				ShowtimeID: showtimeID,
				SeatCode:   rowLetter + strconv.Itoa(col),
				Status:     model.SeatAvailable,
				UpdatedAt:  now,
			})
		}
	}

	result, err := h.Seats.InsertMany(c.Request.Context(), docs)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusCreated, gin.H{"message": "seats generated", "count": len(result.InsertedIDs)})
}

// ListSeats handles GET /showtimes/:showtimeId/seats — returns the seat map
// for a showtime.
func (h *Handler) ListSeats(c *gin.Context) {
	showtimeID, err := bson.ObjectIDFromHex(c.Param("showtimeId"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid showtime id"})
		return
	}
	cursor, err := h.Seats.Find(c.Request.Context(), bson.M{"showtime_id": showtimeID})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	defer cursor.Close(c.Request.Context())

	var seats []model.Seat
	if err := cursor.All(c.Request.Context(), &seats); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"seats": seats})
}

// LockSeat handles POST /seats/:seatId/lock — the heart of the concurrency
// requirement. If multiple users hit this endpoint for the same seat_id at
// the same time, Redis SET NX guarantees only ONE of them succeeds.
// Everyone else gets a 409 Conflict immediately — no double booking
// possible.
//
// Requires auth.RequireAuth(): the caller's identity comes from their JWT
// (set in context by the middleware), never from the request body.
func (h *Handler) LockSeat(c *gin.Context) {
	seatID := c.Param("seatId")
	seatOID, err := bson.ObjectIDFromHex(seatID)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid seat id"})
		return
	}

	userID := c.GetString("user_id")
	userOID, err := bson.ObjectIDFromHex(userID)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "invalid user in token"})
		return
	}

	// Guard: refuse to lock a seat that's already permanently booked
	var seat model.Seat
	if err := h.Seats.FindOne(c.Request.Context(), bson.M{"_id": seatOID}).Decode(&seat); err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "seat not found"})
		return
	}
	if seat.Status == model.SeatBooked {
		c.JSON(http.StatusConflict, gin.H{"error": "seat is already booked"})
		return
	}

	// Step 1: try to acquire the Redis lock. This is the atomic part that
	// actually prevents double booking under concurrent requests.
	if err := lock.AcquireSeatLock(c.Request.Context(), h.Redis, seatID, userID); err != nil {
		// Log the failed attempt for the Audit Log requirement
		h.logAudit(c.Request.Context(), model.AuditLog{
			EventType: model.EventSystemError,
			UserID:    &userOID,
			UserName:  h.userName(c.Request.Context(), userOID),
			SeatID:    &seatOID,
			SeatCode:  seat.SeatCode,
			Message:   "lock fail: seat already locked by another user",
			CreatedAt: time.Now(),
		})
		c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
		return
	}

	// Step 2: mirror the lock state into MongoDB for display/query
	// purposes. Redis remains the source of truth for the lock itself.
	now := time.Now()
	expiresAt := now.Add(lock.SeatLockTTL)
	_, err = h.Seats.UpdateOne(c.Request.Context(),
		bson.M{"_id": seatOID},
		bson.M{"$set": bson.M{
			"status":          model.SeatLocked,
			"locked_by":       userOID,
			"locked_at":       now,
			"lock_expires_at": expiresAt,
			"updated_at":      now,
		}},
	)
	if err != nil {
		// roll back the redis lock if mongo update failed, so the seat
		// doesn't get stuck showing as locked with nothing behind it
		lock.ReleaseSeatLock(c.Request.Context(), h.Redis, seatID, userID)
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	// Tell everyone else watching this showtime's seat map that this seat
	// just went LOCKED, in real time.
	h.broadcastSeatStatus(seat.ShowtimeID.Hex(), seatID, seat.SeatCode, model.SeatLocked)

	c.JSON(http.StatusOK, gin.H{
		"message":    "seat locked for 5 minutes",
		"seat_id":    seatID,
		"expires_at": expiresAt,
	})
}

// UnlockSeat handles POST /seats/:seatId/unlock — releases a lock early
// (e.g. user changes their mind before the SeatLockTTL runs out).
func (h *Handler) UnlockSeat(c *gin.Context) {
	seatID := c.Param("seatId")
	seatOID, err := bson.ObjectIDFromHex(seatID)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid seat id"})
		return
	}

	userID := c.GetString("user_id")

	// Fetch the seat first so we know which showtime's WebSocket room to
	// broadcast to, and can log a proper audit entry below.
	var seat model.Seat
	if err := h.Seats.FindOne(c.Request.Context(), bson.M{"_id": seatOID}).Decode(&seat); err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "seat not found"})
		return
	}

	if err := lock.ReleaseSeatLock(c.Request.Context(), h.Redis, seatID, userID); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	now := time.Now()
	h.Seats.UpdateOne(c.Request.Context(),
		bson.M{"_id": seatOID},
		bson.M{
			"$set":   bson.M{"status": model.SeatAvailable, "updated_at": now},
			"$unset": bson.M{"locked_by": "", "locked_at": "", "lock_expires_at": ""},
		},
	)

	// Audit Log requirement: record that this seat was released. This was
	// previously missing even though EventSeatReleased was already defined
	// in the model.
	userOID, uidErr := bson.ObjectIDFromHex(userID)
	auditEntry := model.AuditLog{
		EventType: model.EventSeatReleased,
		SeatID:    &seatOID,
		SeatCode:  seat.SeatCode,
		Message:   "seat released by user before payment",
		CreatedAt: now,
	}
	if uidErr == nil {
		auditEntry.UserID = &userOID
		auditEntry.UserName = h.userName(c.Request.Context(), userOID)
	}
	h.logAudit(c.Request.Context(), auditEntry)

	h.broadcastSeatStatus(seat.ShowtimeID.Hex(), seatID, seat.SeatCode, model.SeatAvailable)

	c.JSON(http.StatusOK, gin.H{"message": "seat released"})
}
