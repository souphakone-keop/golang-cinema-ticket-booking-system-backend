package handler

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/v2/bson"

	"go-mongo-demo/internal/model"
)

// CreateShowtime handles POST /showtimes — creates a new showtime document
// (helper for manual testing/seeding, same pattern as CreateMovie /
// CreateSeat).
func (h *Handler) CreateShowtime(c *gin.Context) {
	var showtime model.Showtime
	if err := c.ShouldBindJSON(&showtime); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	result, err := h.Showtimes.InsertOne(c.Request.Context(), showtime)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusCreated, gin.H{"message": "showtime created successfully", "inserted_id": result.InsertedID})
}

// ListShowtimes handles GET /showtimes — returns all showtimes, or only
// those for one movie when called as GET /showtimes?movie_id=<id>. Used by
// the frontend's showtime picker page.
func (h *Handler) ListShowtimes(c *gin.Context) {
	filter := bson.M{}
	if movieIDParam := c.Query("movie_id"); movieIDParam != "" {
		movieOID, err := bson.ObjectIDFromHex(movieIDParam)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid movie_id"})
			return
		}
		filter["movie_id"] = movieOID
	}

	cursor, err := h.Showtimes.Find(c.Request.Context(), filter)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	defer cursor.Close(c.Request.Context())

	var showtimes []model.Showtime
	if err := cursor.All(c.Request.Context(), &showtimes); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"showtimes": showtimes})
}
