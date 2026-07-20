package handler

import (
	"github.com/redis/go-redis/v9"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

// Handler holds the shared dependencies (MongoDB collections and the Redis
// client) that every HTTP handler needs. Grouping them here means each
// handler method just reaches into h.* instead of every route closure
// re-declaring its own set of dependencies, like the original main.go did.
type Handler struct {
	Movies    *mongo.Collection
	Showtimes *mongo.Collection
	Seats     *mongo.Collection
	Bookings  *mongo.Collection
	Audit     *mongo.Collection
	Redis     *redis.Client
}

// New wires up a Handler from the "cinema" MongoDB database and the Redis
// client, matching the collection names used in the original main.go.
func New(cinemaDB *mongo.Database, redisClient *redis.Client) *Handler {
	return &Handler{
		Movies:    cinemaDB.Collection("movies"),
		Showtimes: cinemaDB.Collection("showtimes"),
		Seats:     cinemaDB.Collection("seats"),
		Bookings:  cinemaDB.Collection("bookings"),
		Audit:     cinemaDB.Collection("audit_logs"),
		Redis:     redisClient,
	}
}
