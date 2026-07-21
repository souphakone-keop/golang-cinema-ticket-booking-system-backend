package mq

import (
	"context"
	"log"
)

// NotifyBookingConfirmed is the event handler run for every message on
// BookingStream. It stands in for a real notification integration (email,
// SMS, push) — the point being demonstrated is the async dispatch, not the
// delivery channel, so it's mocked as a log line.
func NotifyBookingConfirmed(_ context.Context, event map[string]interface{}) {
	log.Printf(
		"mq: [MOCK NOTIFICATION] booking %v confirmed for user %v — seats %v, total %v",
		event["booking_id"], event["user_id"], event["seat_ids"], event["total_price"],
	)
}
