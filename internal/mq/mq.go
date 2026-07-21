 // Package mq implements a minimal message queue on top of Redis Streams.
// It exists so booking confirmation doesn't have to do notification/audit
// work inline on the request path — the handler publishes one event and
// returns immediately; a background consumer processes it asynchronously.
package mq

import (
	"context"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

// BookingStream is the Redis Stream every booking-confirmed event is
// published to.
const BookingStream = "booking_events"

// consumerGroup is the Redis Streams consumer group name. Using a
// consumer group (rather than a plain XREAD) means events are only
// delivered once and acknowledged (XACK) after successful processing —
// if the consumer crashes mid-event, XREADGROUP redelivers it instead of
// silently losing it.
const consumerGroup = "booking_workers"

// BookingConfirmedEvent is the payload published when a booking completes
// successfully.
type BookingConfirmedEvent struct {
	BookingID  string
	UserID     string
	ShowtimeID string
	SeatIDs    string // comma-joined; Redis Stream fields are flat strings
	TotalPrice string
}

// PublishBookingConfirmed adds a booking-confirmed event to the stream.
// Called synchronously from the booking handler — XADD is a fast local
// append, not a network round-trip to an external broker, so this doesn't
// meaningfully slow the response.
func PublishBookingConfirmed(ctx context.Context, rdb *redis.Client, event BookingConfirmedEvent) error {
	return rdb.XAdd(ctx, &redis.XAddArgs{
		Stream: BookingStream,
		Values: map[string]interface{}{
			"booking_id":  event.BookingID,
			"user_id":     event.UserID,
			"showtime_id": event.ShowtimeID,
			"seat_ids":    event.SeatIDs,
			"total_price": event.TotalPrice,
		},
	}).Err()
}

// EnsureConsumerGroup creates the consumer group if it doesn't already
// exist. Safe to call every startup.
func EnsureConsumerGroup(ctx context.Context, rdb *redis.Client) error {
	err := rdb.XGroupCreateMkStream(ctx, BookingStream, consumerGroup, "$").Err()
	if err != nil && !strings.HasPrefix(err.Error(), "BUSYGROUP") {
		return err
	}
	return nil
}

// Handler processes one booking-confirmed event.
type Handler func(ctx context.Context, event map[string]interface{})

// Consumer reads BookingConfirmedEvents off the stream via the shared
// consumer group and hands each one to Handler, acknowledging it only
// after Handler returns.
type Consumer struct {
	Redis *redis.Client
	Name  string // unique consumer name within the group
}

// Run blocks, polling the stream until ctx is cancelled.
func (c *Consumer) Run(ctx context.Context, handle Handler) {
	for {
		select {
		case <-ctx.Done():
			return
		default:
		}

		streams, err := c.Redis.XReadGroup(ctx, &redis.XReadGroupArgs{
			Group:    consumerGroup,
			Consumer: c.Name,
			Streams:  []string{BookingStream, ">"},
			Count:    10,
			Block:    5 * time.Second,
		}).Result()
		if err != nil {
			// redis.Nil just means "nothing new within the block window" —
			// expected, not an error worth logging.
			if err != redis.Nil {
				time.Sleep(time.Second)
			}
			continue
		}

		for _, stream := range streams {
			for _, msg := range stream.Messages {
				handle(ctx, msg.Values)
				c.Redis.XAck(ctx, BookingStream, consumerGroup, msg.ID)
			}
		}
	}
}
