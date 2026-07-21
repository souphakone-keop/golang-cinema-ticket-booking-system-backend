package handler

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/v2/bson"

	"go-mongo-demo/internal/model"
)

// CreateMovie handles POST /movies — creates a new movie document in
// MongoDB.
func (h *Handler) CreateMovie(c *gin.Context) {
	var movie model.Movie
	if err := c.ShouldBindJSON(&movie); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	result, err := h.Movies.InsertOne(c.Request.Context(), movie)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusCreated, gin.H{"message": "movie created successfully", "inserted_id": result.InsertedID})
}

// ListMovies handles GET /movies — returns all movie documents from
// MongoDB.
func (h *Handler) ListMovies(c *gin.Context) {
	cursor, err := h.Movies.Find(c.Request.Context(), bson.M{})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	defer cursor.Close(c.Request.Context())

	var movies []model.Movie
	if err := cursor.All(c.Request.Context(), &movies); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"movies": movies})
}

// updateMovieRequest is the payload for PUT /movies/:id. Every field is
// optional so callers can send a partial update (e.g. just poster_url)
// without needing to resend the whole movie.
type updateMovieRequest struct {
	Title       *string `json:"title"`
	Description *string `json:"description"`
	PosterURL   *string `json:"poster_url"`
	DurationMin *int    `json:"duration_min"`
	Genre       *string `json:"genre"`
}

// UpdateMovie handles PUT /movies/:id — partially updates a movie
// document.
func (h *Handler) UpdateMovie(c *gin.Context) {
	id, err := bson.ObjectIDFromHex(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid movie id"})
		return
	}

	var req updateMovieRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	set := bson.M{}
	if req.Title != nil {
		set["title"] = *req.Title
	}
	if req.Description != nil {
		set["description"] = *req.Description
	}
	if req.PosterURL != nil {
		set["poster_url"] = *req.PosterURL
	}
	if req.DurationMin != nil {
		set["duration_min"] = *req.DurationMin
	}
	if req.Genre != nil {
		set["genre"] = *req.Genre
	}
	if len(set) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "no fields to update"})
		return
	}

	result, err := h.Movies.UpdateOne(c.Request.Context(), bson.M{"_id": id}, bson.M{"$set": set})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if result.MatchedCount == 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "movie not found"})
		return
	}

	var movie model.Movie
	if err := h.Movies.FindOne(c.Request.Context(), bson.M{"_id": id}).Decode(&movie); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"movie": movie})
}

// DeleteMovie handles DELETE /movies/:id — removes a movie document by its
// ID.
func (h *Handler) DeleteMovie(c *gin.Context) {
	id, err := bson.ObjectIDFromHex(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid movie id"})
		return
	}

	result, err := h.Movies.DeleteOne(c.Request.Context(), bson.M{"_id": id})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if result.DeletedCount == 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "movie not found"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "movie deleted successfully"})
}
