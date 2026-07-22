package main

import (
	"context"
	"log"
	"net/http"
	"os"

	"github.com/gin-gonic/gin"
	"github.com/joho/godotenv"

	"go-mongo-demo/internal/auth"
	"go-mongo-demo/internal/db"
	"go-mongo-demo/internal/handler"
	"go-mongo-demo/internal/model"
	"go-mongo-demo/internal/mq"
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

	// ----- WebSocket hubs -----
	hub := ws.NewHub()
	auditHub := ws.NewAuditHub()

	h := handler.New(mongoClient.Database("cinema"), redisClient, hub, auditHub)

	// ----- Lock-expiry reaper -----
	// Runs in the background for the lifetime of the process, reclaiming
	// seats whose Redis lock expired without payment (see
	// internal/reaper for why this is needed).
	reaperCtx, stopReaper := context.WithCancel(context.Background())
	defer stopReaper()
	rp := reaper.New(h.Seats, h.Users, h.Audit, redisClient, hub, auditHub)
	go rp.Run(reaperCtx)

	// ----- Booking events consumer (Message Queue) -----
	// Booking confirmation publishes to a Redis Stream instead of doing
	// notification work inline; this consumer processes those events in
	// the background. See internal/mq for why Redis Streams over adding a
	// new broker.
	if err := mq.EnsureConsumerGroup(context.Background(), redisClient); err != nil {
		log.Fatal("failed to set up booking_events consumer group: ", err)
	}
	mqCtx, stopMQ := context.WithCancel(context.Background())
	defer stopMQ()
	consumer := &mq.Consumer{Redis: redisClient, Name: "worker-1"}
	go consumer.Run(mqCtx, mq.NotifyBookingConfirmed)

	// ----- Routes -----
	r := gin.Default()

	// CORS: the Vite dev server runs on a different origin/port than the
	// API, so without this every fetch() from the frontend would be
	// blocked by the browser. Wide open ("*") is fine for this take-home;
	// lock it down to the real frontend origin before any real deployment.
	r.Use(func(c *gin.Context) {
		c.Header("Access-Control-Allow-Origin", "*")
		c.Header("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
		c.Header("Access-Control-Allow-Headers", "Content-Type, Authorization")
		if c.Request.Method == http.MethodOptions {
			c.AbortWithStatus(http.StatusNoContent)
			return
		}
		c.Next()
	})

	r.GET("/", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"message": "Welcome to the Cinema Ticket Booking System API"})
	})

	r.POST("/auth/google", h.GoogleLogin)
	r.POST("/auth/login", h.Login)

	r.POST("/users", h.CreateUser)
	r.GET("/users", h.ListUsers)
	r.GET("/users/:id", h.GetUser)
	r.PUT("/users/:id", auth.RequireAuth(), h.UpdateUser)
	r.DELETE("/users/:id", h.DeleteUser)

	r.POST("/movies", auth.RequireAuth(), auth.RequireRole(model.RoleAdmin), h.CreateMovie)
	r.GET("/movies", h.ListMovies)
	r.PUT("/movies/:id", auth.RequireAuth(), auth.RequireRole(model.RoleAdmin), h.UpdateMovie)
	r.DELETE("/movies/:id", auth.RequireAuth(), auth.RequireRole(model.RoleAdmin), h.DeleteMovie)

	r.POST("/showtimes", auth.RequireAuth(), auth.RequireRole(model.RoleAdmin), h.CreateShowtime)
	r.POST("/showtimes/bulk", auth.RequireAuth(), auth.RequireRole(model.RoleAdmin), h.CreateShowtimesBulk)
	r.GET("/showtimes", h.ListShowtimes)
	r.DELETE("/showtimes/:id", auth.RequireAuth(), auth.RequireRole(model.RoleAdmin), h.DeleteShowtime)

	r.POST("/seats", h.CreateSeat)
	r.POST("/showtimes/:showtimeId/seats/generate", auth.RequireAuth(), auth.RequireRole(model.RoleAdmin), h.GenerateSeats)
	r.GET("/showtimes/:showtimeId/seats", h.ListSeats)
	r.POST("/seats/:seatId/lock", auth.RequireAuth(), h.LockSeat)
	r.POST("/seats/:seatId/unlock", auth.RequireAuth(), h.UnlockSeat)

	r.POST("/bookings/confirm", auth.RequireAuth(), h.ConfirmBooking)
	r.GET("/bookings/me", auth.RequireAuth(), h.ListMyBookings)

	// Admin Dashboard
	r.GET("/admin/bookings", auth.RequireAuth(), auth.RequireRole(model.RoleAdmin), h.ListBookings)
	r.GET("/admin/audit-logs", auth.RequireAuth(), auth.RequireRole(model.RoleAdmin), h.ListAuditLogs)
	r.PUT("/admin/users/:id/role", auth.RequireAuth(), auth.RequireRole(model.RoleAdmin), h.UpdateUserRole)

	// Dev/demo-only: wipes all Mongo collections and flushes Redis.
	r.DELETE("/admin/reset", auth.RequireAuth(), auth.RequireRole(model.RoleAdmin), h.ResetAll)

	// Real-time seat map: clients connect here per showtime and receive a
	// SeatUpdate message every time a seat's status changes.
	r.GET("/ws/showtimes/:showtimeId", h.WatchSeats)

	// Real-time admin audit log stream. Auth is verified manually inside
	// the handler via ?token= (see WatchAuditLogs) since browsers can't
	// set the Authorization header on a WebSocket upgrade request — no
	// RequireAuth/RequireRole middleware here on purpose.
	r.GET("/ws/admin/audit-logs", h.WatchAuditLogs)

	// Start the server last, since it blocks and never returns
	r.Run()
} 
 