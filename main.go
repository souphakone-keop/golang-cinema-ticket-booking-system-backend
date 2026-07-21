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
	"go-mongo-demo/internal/reaper"
	"go-mongo-demo/internal/ws"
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

	// ----- WebSocket hub -----
	hub := ws.NewHub()

	h := handler.New(mongoClient.Database("cinema"), redisClient, hub)

	// ----- Lock-expiry reaper -----
	// Runs in the background for the lifetime of the process, reclaiming
	// seats whose Redis lock expired without payment (see
	// internal/reaper for why this is needed).
	reaperCtx, stopReaper := context.WithCancel(context.Background())
	defer stopReaper()
	rp := reaper.New(h.Seats, h.Audit, redisClient, hub)
	go rp.Run(reaperCtx)

	// ----- Routes -----
	r := gin.Default()

	// CORS: the Vite dev server runs on a different origin/port than the
	// API, so without this every fetch() from the frontend would be
	// blocked by the browser. Wide open ("*") is fine for this take-home;
	// lock it down to the real frontend origin before any real deployment.
	r.Use(func(c *gin.Context) {
		c.Header("Access-Control-Allow-Origin", "*")
		c.Header("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
		c.Header("Access-Control-Allow-Headers", "Content-Type")
		if c.Request.Method == http.MethodOptions {
			c.AbortWithStatus(http.StatusNoContent)
			return
		}
		c.Next()
	})

	r.GET("/", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"message": "Welcome to the Cinema Ticket Booking System API"})
	})

	r.POST("/users", h.CreateUser)
	r.GET("/users", h.ListUsers)
	r.GET("/users/:id", h.GetUser)
	r.DELETE("/users/:id", h.DeleteUser)

	r.POST("/movies", h.CreateMovie)
	r.GET("/movies", h.ListMovies)
	r.DELETE("/movies/:id", h.DeleteMovie)

	r.POST("/showtimes", h.CreateShowtime)
	r.GET("/showtimes", h.ListShowtimes)

	r.POST("/seats", h.CreateSeat)
	r.GET("/showtimes/:showtimeId/seats", h.ListSeats)
	r.POST("/seats/:seatId/lock", h.LockSeat)
	r.POST("/seats/:seatId/unlock", h.UnlockSeat)

	r.POST("/bookings/confirm", h.ConfirmBooking)

	// Dev/demo-only: wipes all Mongo collections and flushes Redis.
	r.DELETE("/admin/reset", h.ResetAll)

	// Real-time seat map: clients connect here per showtime and receive a
	// SeatUpdate message every time a seat's status changes.
	r.GET("/ws/showtimes/:showtimeId", h.WatchSeats)

	// Start the server last, since it blocks and never returns
	r.Run()
} 
 