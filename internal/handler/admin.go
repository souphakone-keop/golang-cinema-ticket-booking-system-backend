package handler

import (
	"context"
	"net/http"

	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/v2/mongo"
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
