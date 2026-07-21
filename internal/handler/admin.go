package handler

import (
	"context"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"

	"go-mongo-demo/internal/model"
)

// ResetAll wipes every document from every Mongo collection and flushes
// Redis, restoring the system to an empty state. Intended for local/dev use
// (e.g. resetting the demo between test runs) — do not expose this in a
// production deployment.
func (h *Handler) ResetAll(c *gin.Context) {
	ctx := context.Background()

	for _, coll := range []*mongo.Collection{h.Users, h.Movies, h.Showtimes, h.Seats, h.Bookings, h.Audit} {
		if err := coll.Drop(ctx); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
	}

	if err := h.Redis.FlushDB(ctx).Err(); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "all data deleted"})
}

// ListBookings handles GET /admin/bookings — the Admin Dashboard's booking
// list, with optional filters: user_id, showtime_id, status, and a
// created_at range (from/to, RFC3339). Admin-only (see RequireRole in
// main.go).
func (h *Handler) ListBookings(c *gin.Context) {
	filter := bson.M{}

	if userID := c.Query("user_id"); userID != "" {
		oid, err := bson.ObjectIDFromHex(userID)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid user_id"})
			return
		}
		filter["user_id"] = oid
	}

	if showtimeID := c.Query("showtime_id"); showtimeID != "" {
		oid, err := bson.ObjectIDFromHex(showtimeID)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid showtime_id"})
			return
		}
		filter["showtime_id"] = oid
	}

	if status := c.Query("status"); status != "" {
		filter["status"] = model.BookingStatus(status)
	}

	createdAt := bson.M{}
	if from := c.Query("from"); from != "" {
		t, err := time.Parse(time.RFC3339, from)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid from (expected RFC3339)"})
			return
		}
		createdAt["$gte"] = t
	}
	if to := c.Query("to"); to != "" {
		t, err := time.Parse(time.RFC3339, to)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid to (expected RFC3339)"})
			return
		}
		createdAt["$lte"] = t
	}
	if len(createdAt) > 0 {
		filter["created_at"] = createdAt
	}

	cursor, err := h.Bookings.Find(c.Request.Context(), filter)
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
	c.JSON(http.StatusOK, gin.H{"bookings": bookings})
}

// ListAuditLogs handles GET /admin/audit-logs — read access for the audit
// trail that handlers/reaper/mq already write. Optional filters: user_id,
// event_type. Admin-only.
func (h *Handler) ListAuditLogs(c *gin.Context) {
	filter := bson.M{}

	if userID := c.Query("user_id"); userID != "" {
		oid, err := bson.ObjectIDFromHex(userID)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid user_id"})
			return
		}
		filter["user_id"] = oid
	}

	if eventType := c.Query("event_type"); eventType != "" {
		filter["event_type"] = model.EventType(eventType)
	}

	cursor, err := h.Audit.Find(c.Request.Context(), filter)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	defer cursor.Close(c.Request.Context())

	var logs []model.AuditLog
	if err := cursor.All(c.Request.Context(), &logs); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"audit_logs": logs})
}

// updateUserRoleRequest is the payload for PUT /admin/users/:id/role.
type updateUserRoleRequest struct {
	Role model.Role `json:"role" binding:"required,oneof=USER ADMIN"`
}

// UpdateUserRole handles PUT /admin/users/:id/role — promotes or demotes a
// user's role. Admin-only (RequireRole in main.go), which means the very
// first admin account can't be created through the API at all: it has to
// be set directly in MongoDB once, and every admin after that can be
// granted through this endpoint instead of touching the database again.
func (h *Handler) UpdateUserRole(c *gin.Context) {
	id, err := bson.ObjectIDFromHex(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid user id"})
		return
	}

	var req updateUserRoleRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	result, err := h.Users.UpdateOne(c.Request.Context(),
		bson.M{"_id": id},
		bson.M{"$set": bson.M{"role": req.Role}},
	)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if result.MatchedCount == 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "user not found"})
		return
	}

	var user model.User
	if err := h.Users.FindOne(c.Request.Context(), bson.M{"_id": id}).Decode(&user); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"user": user})
}
