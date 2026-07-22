package handler

import (
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/v2/bson"

	"go-mongo-demo/internal/lock"
	"go-mongo-demo/internal/model"
	"go-mongo-demo/internal/mq"
)

// ListMyBookings handles GET /bookings/me — returns the caller's own
// bookings (enriched with showtime/seat/user info, same shape as
// /admin/bookings). Unlike the admin endpoint, the user_id filter is
// always the caller's own JWT user_id — never client-supplied — so a
// regular USER can only ever see their own booking history.
func (h *Handler) ListMyBookings(c *gin.Context) {
	userOID, err := bson.ObjectIDFromHex(c.GetString("user_id"))
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "invalid user in token"})
		return
	}

	cursor, err := h.Bookings.Find(c.Request.Context(), bson.M{"user_id": userOID})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	defer cursor.Close(c.Request.Context())

	var bookings []model.Booking
	if err := cursor.All(c.Request.Context(), &bookings); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	enriched, err := h.enrichBookings(c.Request.Context(), bookings)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"bookings": enriched})
}

// ConfirmBooking handles POST /bookings/confirm — step 4 (success case) of
// the Booking Flow: simulate a successful payment, then permanently change
// the seat(s) from LOCKED to BOOKED and create a booking record.
//
// Requires auth.RequireAuth(): the caller's identity comes from their JWT
// (set in context by the middleware), never from the request body.
func (h *Handler) ConfirmBooking(c *gin.Context) {
	var input struct {
		ShowtimeID string   `json:"showtime_id" binding:"required"`
		SeatIDs    []string `json:"seat_ids" binding:"required"`
	}
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	userID := c.GetString("user_id")
	userOID, err := bson.ObjectIDFromHex(userID)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "invalid user in token"})
		return
	}
	showtimeOID, err := bson.ObjectIDFromHex(input.ShowtimeID)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid showtime_id"})
		return
	}

	seatOIDs := make([]bson.ObjectID, 0, len(input.SeatIDs))
	for _, s := range input.SeatIDs {
		oid, err := bson.ObjectIDFromHex(s)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid seat id: " + s})
			return
		}
		seatOIDs = append(seatOIDs, oid)
	}

	// Verify every seat id actually exists AND belongs to the requested
	// showtime (guards against mixing seats from different showtimes into a
	// single booking).
	var seats []model.Seat
	seatCursor, err := h.Seats.Find(c.Request.Context(), bson.M{"_id": bson.M{"$in": seatOIDs}})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if err := seatCursor.All(c.Request.Context(), &seats); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if len(seats) != len(seatOIDs) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "one or more seat ids do not exist"})
		return
	}
	seatByID := make(map[bson.ObjectID]model.Seat, len(seats))
	for _, s := range seats {
		if s.ShowtimeID != showtimeOID {
			c.JSON(http.StatusBadRequest, gin.H{"error": "seat " + s.ID.Hex() + " does not belong to this showtime"})
			return
		}
		seatByID[s.ID] = s
	}

	// Verify we still hold the lock on EVERY seat, and that it's held by
	// THIS user specifically (not someone else). If any lock expired (TTL
	// ran out) or belongs to another user while this user was on the
	// payment screen, reject the whole booking rather than partially
	// confirm it.
	for _, seatID := range input.SeatIDs {
		ownedByMe, err := lock.IsSeatLockedByUser(c.Request.Context(), h.Redis, seatID, userID)
		if err != nil || !ownedByMe {
			c.JSON(http.StatusConflict, gin.H{"error": "seat lock expired or not held by you for seat " + seatID + ", please select again"})
			return
		}
	}

	// Look up the showtime to calculate the real total price instead of
	// trusting a client-supplied amount.
	var showtime model.Showtime
	if err := h.Showtimes.FindOne(c.Request.Context(), bson.M{"_id": showtimeOID}).Decode(&showtime); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "showtime not found"})
		return
	}
	totalPrice := showtime.Price * float64(len(seatOIDs))

	now := time.Now()
	booking := model.Booking{
		UserID:      userOID,
		ShowtimeID:  showtimeOID,
		SeatIDs:     seatOIDs,
		Status:      model.BookingConfirmed,
		TotalPrice:  totalPrice,
		CreatedAt:   now,
		ConfirmedAt: &now,
		ExpiresAt:   now, // confirmed bookings don't expire; kept for schema consistency
	}
	result, err := h.Bookings.InsertOne(c.Request.Context(), booking)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	bookingOID := result.InsertedID.(bson.ObjectID)
	bookingUserName := h.userName(c.Request.Context(), userOID)

	// Release the Redis lock and mark each seat BOOKED permanently
	for i, seatID := range input.SeatIDs {
		lock.ReleaseSeatLock(c.Request.Context(), h.Redis, seatID, userID)

		seatOID := seatOIDs[i]
		h.Seats.UpdateOne(c.Request.Context(),
			bson.M{"_id": seatOID},
			bson.M{
				"$set":   bson.M{"status": model.SeatBooked, "updated_at": now},
				"$unset": bson.M{"locked_by": "", "locked_at": "", "lock_expires_at": ""},
			},
		)

		h.logAudit(c.Request.Context(), model.AuditLog{
			EventType: model.EventBookingSuccess,
			UserID:    &userOID,
			UserName:  bookingUserName,
			BookingID: &bookingOID,
			SeatID:    &seatOID,
			SeatCode:  seatByID[seatOID].SeatCode,
			Message:   "booking confirmed successfully",
			CreatedAt: now,
		})

		h.broadcastSeatStatus(showtimeOID.Hex(), seatID, seatByID[seatOID].SeatCode, model.SeatBooked)
	}

	// Publish to the booking_events stream so notification/receipt work
	// happens asynchronously in the mq consumer instead of blocking this
	// response. Best-effort: a publish failure shouldn't fail a booking
	// that already succeeded, so just log it.
	if err := mq.PublishBookingConfirmed(c.Request.Context(), h.Redis, mq.BookingConfirmedEvent{
		BookingID:  bookingOID.Hex(),
		UserID:     userID,
		ShowtimeID: showtimeOID.Hex(),
		SeatIDs:    strings.Join(input.SeatIDs, ","),
		TotalPrice: strconv.FormatFloat(totalPrice, 'f', 2, 64),
	}); err != nil {
		log.Println("mq: failed to publish booking_confirmed event:", err)
	}

	c.JSON(http.StatusOK, gin.H{
		"message":     "booking confirmed",
		"booking_id":  bookingOID,
		"total_price": totalPrice,
	})
}
