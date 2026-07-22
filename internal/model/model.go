package model

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// SeatStatus represents the lifecycle of a single seat for a showtime.
type SeatStatus string

const (
	SeatAvailable SeatStatus = "AVAILABLE"
	SeatLocked    SeatStatus = "LOCKED"
	SeatBooked    SeatStatus = "BOOKED"
)

type BookingStatus string

const (
	BookingPending   BookingStatus = "PENDING"
	BookingConfirmed BookingStatus = "CONFIRMED"
	BookingExpired   BookingStatus = "EXPIRED"
	BookingCancelled BookingStatus = "CANCELLED"
)

type EventType string

const (
	EventBookingSuccess EventType = "BOOKING_SUCCESS"
	EventBookingTimeout EventType = "BOOKING_TIMEOUT"
	EventSeatReleased   EventType = "SEAT_RELEASED"
	EventSystemError    EventType = "SYSTEM_ERROR"
)

type Role string

const (
	RoleUser  Role = "USER"
	RoleAdmin Role = "ADMIN"
)

type User struct {
	ID           bson.ObjectID `bson:"_id,omitempty" json:"id"`
	Email        string        `bson:"email" json:"email"`
	Name         string        `bson:"name" json:"name"`
	AvatarURL    string        `bson:"avatar_url" json:"avatar_url"`
	Provider     string        `bson:"provider" json:"provider"`
	ProviderID   string        `bson:"provider_id" json:"-"`
	PasswordHash string        `bson:"password_hash" json:"-"`
	Role         Role          `bson:"role" json:"role"`
	CreatedAt    time.Time     `bson:"created_at" json:"created_at"`
}

type Movie struct {
	ID          bson.ObjectID `bson:"_id,omitempty" json:"id"`
	Title       string        `bson:"title" json:"title"`
	Description string        `bson:"description" json:"description"`
	PosterURL   string        `bson:"poster_url" json:"poster_url"`
	DurationMin int           `bson:"duration_min" json:"duration_min"`
	Genre       string        `bson:"genre" json:"genre"`
	CreatedAt   time.Time     `bson:"created_at" json:"created_at"`
}

type Showtime struct {
	ID           bson.ObjectID `bson:"_id,omitempty" json:"id"`
	MovieID      bson.ObjectID `bson:"movie_id" json:"movie_id"`
	HallName     string        `bson:"hall_name" json:"hall_name"`
	StartTime    time.Time     `bson:"start_time" json:"start_time"`
	EndTime      time.Time     `bson:"end_time" json:"end_time"`
	TotalRows    int           `bson:"total_rows" json:"total_rows"`
	TotalColumns int           `bson:"total_columns" json:"total_columns"`
	Price        float64       `bson:"price" json:"price"`
	// ShowtimeDurationMin is copied from the movie's DurationMin when the
	// showtime is created (see CreateShowtime) — kept on the showtime
	// itself so the runtime doesn't change retroactively if the movie's
	// duration is edited later.
	ShowtimeDurationMin int       `bson:"showtime_duration_min" json:"showtime_duration_min"`
	CreatedAt           time.Time `bson:"created_at" json:"created_at"`
}

type Seat struct {
	ID            bson.ObjectID  `bson:"_id,omitempty" json:"id"`
	ShowtimeID    bson.ObjectID  `bson:"showtime_id" json:"showtime_id"`
	SeatCode      string         `bson:"seat_code" json:"seat_code"`
	Status        SeatStatus     `bson:"status" json:"status"`
	LockedBy      *bson.ObjectID `bson:"locked_by,omitempty" json:"locked_by,omitempty"`
	LockedAt      *time.Time     `bson:"locked_at,omitempty" json:"locked_at,omitempty"`
	LockExpiresAt *time.Time     `bson:"lock_expires_at,omitempty" json:"lock_expires_at,omitempty"`
	UpdatedAt     time.Time      `bson:"updated_at" json:"updated_at"`
}

type Booking struct {
	ID          bson.ObjectID   `bson:"_id,omitempty" json:"id"`
	UserID      bson.ObjectID   `bson:"user_id" json:"user_id"`
	ShowtimeID  bson.ObjectID   `bson:"showtime_id" json:"showtime_id"`
	SeatIDs     []bson.ObjectID `bson:"seat_ids" json:"seat_ids"`
	Status      BookingStatus   `bson:"status" json:"status"`
	TotalPrice  float64         `bson:"total_price" json:"total_price"`
	CreatedAt   time.Time       `bson:"created_at" json:"created_at"`
	ConfirmedAt *time.Time      `bson:"confirmed_at,omitempty" json:"confirmed_at,omitempty"`
	ExpiresAt   time.Time       `bson:"expires_at" json:"expires_at"`
}

type AuditLog struct {
	ID        bson.ObjectID  `bson:"_id,omitempty" json:"id"`
	EventType EventType      `bson:"event_type" json:"event_type"`
	UserID    *bson.ObjectID `bson:"user_id,omitempty" json:"user_id,omitempty"`
	// UserName is denormalized (copied in at write time, not joined at read
	// time) so it's still available for events like BOOKING_TIMEOUT and
	// SEAT_RELEASED that never produce a Booking record to join against.
	UserName  string         `bson:"user_name,omitempty" json:"user_name,omitempty"`
	BookingID *bson.ObjectID `bson:"booking_id,omitempty" json:"booking_id,omitempty"`
	SeatID    *bson.ObjectID `bson:"seat_id,omitempty" json:"seat_id,omitempty"`
	// SeatCode is denormalized the same way as UserName, for the same reason.
	SeatCode  string    `bson:"seat_code,omitempty" json:"seat_code,omitempty"`
	Message   string    `bson:"message" json:"message"`
	CreatedAt time.Time `bson:"created_at" json:"created_at"`
}
