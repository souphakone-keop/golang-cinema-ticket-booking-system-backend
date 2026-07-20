package main

import (
	"context"
	"log"
	"net/http"
	"os"

	"github.com/gin-gonic/gin"
	"github.com/joho/godotenv"

	"go-mongo-demo/internal/db"
	"go-mongo-demo/internal/handler"
)

func main() {
	// Load environment variables from .env (falls back to system env if not found)
	if err := godotenv.Load(); err != nil {
		log.Println("no .env file found, using system environment variables instead")
	}

	// ----- MongoDB -----
	mongoURI := os.Getenv("MONGODB_URI")
	if mongoURI == "" {
		log.Fatal("MONGODB_URI is not set, please configure it in .env")
	}
	mongoClient, err := db.ConnectMongo(mongoURI)
	if err != nil {
		log.Fatal("failed to connect to MongoDB: ", err)
	}
	defer mongoClient.Disconnect(context.Background())
	log.Println("connected to MongoDB")

	// ----- Redis -----
	redisAddr := os.Getenv("REDIS_ADDR")
	if redisAddr == "" {
		redisAddr = "localhost:6379"
	}
	redisClient, err := db.ConnectRedis(redisAddr)
	if err != nil {
		log.Fatal("failed to connect to Redis: ", err)
	}
	defer redisClient.Close()
	log.Println("connected to Redis")

	h := handler.New(mongoClient.Database("cinema"), redisClient)

	// ----- Routes -----
	r := gin.Default()

	r.GET("/", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"message": "Welcome to the Cinema Ticket Booking System API"})
	})

	r.POST("/movies", h.CreateMovie)
	r.GET("/movies", h.ListMovies)

	r.POST("/seats", h.CreateSeat)
	r.GET("/showtimes/:showtimeId/seats", h.ListSeats)
	r.POST("/seats/:seatId/lock", h.LockSeat)
	r.POST("/seats/:seatId/unlock", h.UnlockSeat)

	r.POST("/bookings/confirm", h.ConfirmBooking)

	// Start the server last, since it blocks and never returns
	r.Run()
}
