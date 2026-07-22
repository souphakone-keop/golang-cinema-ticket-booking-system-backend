package handler

import (
	"context"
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

	overlaps, err := h.hallHasOverlap(c.Request.Context(), showtime.HallName, showtime.StartTime, showtime.EndTime)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if overlaps {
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

// hallHasOverlap reports whether hallName already has a showtime whose
// [start_time, end_time) range overlaps [start, end). Two ranges overlap
// iff each starts before the other ends. Checks against any existing
// showtime regardless of status — a showtime doesn't stop occupying the
// hall's schedule just because nobody's booked a seat in it yet.
func (h *Handler) hallHasOverlap(ctx context.Context, hallName string, start, end time.Time) (bool, error) {
	count, err := h.Showtimes.CountDocuments(ctx, bson.M{
		"hall_name":  hallName,
		"start_time": bson.M{"$lt": end},
		"end_time":   bson.M{"$gt": start},
	})
	return count > 0, err
}

// bulkCreateShowtimesRequest is the payload for POST /showtimes/bulk — the
// same showtime (movie, hall, price, seat grid) repeated once per day at
// the same time-of-day, across a date range. Useful for scheduling a
// movie's daily run (e.g. every day at 12:00 from 2026-07-22 to
// 2026-07-25) without calling CreateShowtime once per day by hand.
type bulkCreateShowtimesRequest struct {
	MovieID      string  `json:"movie_id" binding:"required"`
	HallName     string  `json:"hall_name" binding:"required"`
	DailyTime    string  `json:"daily_time" binding:"required"` // "HH:MM", 24h, UTC
	StartDate    string  `json:"start_date" binding:"required"` // "YYYY-MM-DD"
	EndDate      string  `json:"end_date" binding:"required"`   // "YYYY-MM-DD", inclusive
	TotalRows    int     `json:"total_rows"`
	TotalColumns int     `json:"total_columns"`
	Price        float64 `json:"price"`
}

// bulkShowtimeResult reports what happened for one day in the range.
// StartTime/ID are pointers so a skipped day serializes without the
// zero-value placeholders Go's json package would otherwise emit for
// unset time.Time/bson.ObjectID struct fields (omitempty doesn't apply to
// non-pointer struct types).
type bulkShowtimeResult struct {
	Date      string         `json:"date"`
	StartTime *time.Time     `json:"start_time,omitempty"`
	ID        *bson.ObjectID `json:"id,omitempty"`
	Skipped   bool           `json:"skipped"`
	Reason    string         `json:"reason,omitempty"`
}

// CreateShowtimesBulk handles POST /showtimes/bulk — creates one showtime
// per day (at the same time-of-day) across [start_date, end_date]. Each
// day is checked and inserted independently: a day whose slot collides
// with an existing showtime in that hall is skipped (not aborting the
// whole batch), and the response reports created vs skipped per day so
// the caller can see exactly what happened. Admin-only (see RequireRole in
// main.go).
func (h *Handler) CreateShowtimesBulk(c *gin.Context) {
	var req bulkCreateShowtimesRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	movieOID, err := bson.ObjectIDFromHex(req.MovieID)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid movie_id"})
		return
	}
	var movie model.Movie
	if err := h.Movies.FindOne(c.Request.Context(), bson.M{"_id": movieOID}).Decode(&movie); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "movie not found for movie_id"})
		return
	}

	dailyTime, err := time.Parse("15:04", req.DailyTime)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid daily_time (expected HH:MM)"})
		return
	}
	startDate, err := time.Parse("2006-01-02", req.StartDate)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid start_date (expected YYYY-MM-DD)"})
		return
	}
	endDate, err := time.Parse("2006-01-02", req.EndDate)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid end_date (expected YYYY-MM-DD)"})
		return
	}
	if endDate.Before(startDate) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "end_date must not be before start_date"})
		return
	}

	duration := time.Duration(movie.DurationMin) * time.Minute
	results := make([]bulkShowtimeResult, 0)

	for day := startDate; !day.After(endDate); day = day.AddDate(0, 0, 1) {
		dateLabel := day.Format("2006-01-02")
		start := time.Date(day.Year(), day.Month(), day.Day(), dailyTime.Hour(), dailyTime.Minute(), 0, 0, time.UTC)
		end := start.Add(duration)

		overlaps, err := h.hallHasOverlap(c.Request.Context(), req.HallName, start, end)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		if overlaps {
			results = append(results, bulkShowtimeResult{Date: dateLabel, Skipped: true, Reason: "hall already has a showtime scheduled in that time range"})
			continue
		}

		showtime := model.Showtime{
			MovieID:             movieOID,
			HallName:            req.HallName,
			StartTime:           start,
			EndTime:             end,
			TotalRows:           req.TotalRows,
			TotalColumns:        req.TotalColumns,
			Price:               req.Price,
			ShowtimeDurationMin: movie.DurationMin,
			CreatedAt:           time.Now(),
		}
		res, err := h.Showtimes.InsertOne(c.Request.Context(), showtime)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		insertedID := res.InsertedID.(bson.ObjectID)
		results = append(results, bulkShowtimeResult{Date: dateLabel, StartTime: &start, ID: &insertedID})
	}

	c.JSON(http.StatusCreated, gin.H{"results": results})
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
