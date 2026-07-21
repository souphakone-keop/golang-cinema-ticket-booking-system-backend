package handler

import (
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/v2/bson"

	"go-mongo-demo/internal/model"
)

// CreateShowtime handles POST /showtimes — creates a new showtime document
// (helper for manual testing/seeding, same pattern as CreateMovie /
// CreateSeat).
//
// showtime_duration_min is never taken from the request body: it's looked
// up from the referenced movie's duration_min and copied in server-side.
// end_time is likewise always derived as start_time + duration — any
// end_time in the request body is ignored — so the overlap check below is
// checking against a value that can't be spoofed by the client to dodge
// it. If the resulting [start_time, end_time) window overlaps another
// showtime already scheduled in the same hall, the request is rejected
// with 409 rather than silently double-booking the hall.
func (h *Handler) CreateShowtime(c *gin.Context) {
	var showtime model.Showtime
	if err := c.ShouldBindJSON(&showtime); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if showtime.HallName == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "hall_name is required"})
		return
	}
	if showtime.StartTime.IsZero() {
		c.JSON(http.StatusBadRequest, gin.H{"error": "start_time is required"})
		return
	}

	var movie model.Movie
	if err := h.Movies.FindOne(c.Request.Context(), bson.M{"_id": showtime.MovieID}).Decode(&movie); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "movie not found for movie_id"})
		return
	}
	showtime.ShowtimeDurationMin = movie.DurationMin
	showtime.EndTime = showtime.StartTime.Add(time.Duration(movie.DurationMin) * time.Minute)

	// Two [start, end) ranges overlap iff each starts before the other
	// ends. Same hall, any status — a showtime doesn't get deleted just
	// because nobody booked it yet.
	overlap := bson.M{
		"hall_name":  showtime.HallName,
		"start_time": bson.M{"$lt": showtime.EndTime},
		"end_time":   bson.M{"$gt": showtime.StartTime},
	}
	count, err := h.Showtimes.CountDocuments(c.Request.Context(), overlap)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if count > 0 {
		c.JSON(http.StatusConflict, gin.H{"error": "this hall already has a showtime scheduled in that time range"})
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

// DeleteShowtime handles DELETE /showtimes/:id — removes a showtime
// document by its ID. Admin-only (see RequireRole in main.go).
func (h *Handler) DeleteShowtime(c *gin.Context) {
	id, err := bson.ObjectIDFromHex(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid showtime id"})
		return
	}

	result, err := h.Showtimes.DeleteOne(c.Request.Context(), bson.M{"_id": id})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if result.DeletedCount == 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "showtime not found"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "showtime deleted successfully"})
}
