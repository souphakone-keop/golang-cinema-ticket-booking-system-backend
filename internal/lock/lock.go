package lock

import (
	"context"
	"errors"
	"time"

	"github.com/redis/go-redis/v9"
)

var ErrSeatAlreadyLocked = errors.New("seat is currently locked by another user")

// SeatLockTTL is how long a seat lock is held before it expires automatically.
// Exported (was a private const in the original single-file version) so the
// handler package can reuse the same value instead of hardcoding "5 minutes"
// in two places.
const SeatLockTTL = 5 * time.Minute

// releaseScript runs atomically on Redis: only delete the key if its value
// still matches our token. This prevents a subtle bug where:
//  1. Our lock expires naturally (TTL runs out)
//  2. Someone else acquires the lock on the same seat
//  3. We call Release() late, thinking we still own it, and accidentally
//     delete THEIR lock instead of a no-op
var releaseScript = redis.NewScript(`
if redis.call("GET", KEYS[1]) == ARGV[1] then
    return redis.call("DEL", KEYS[1])
else
    return 0
end
`)

func seatLockKey(seatID string) string {
	return "lock:seat:" + seatID
}

// AcquireSeatLock tries to lock a seat using SET NX PX, which is atomic in
// Redis itself (no separate GET-then-SET, which would race under concurrent
// requests). token should be unique per requester (we use user_id) so we can
// verify ownership later when releasing.
func AcquireSeatLock(ctx context.Context, rdb *redis.Client, seatID, token string) error {
	ok, err := rdb.SetNX(ctx, seatLockKey(seatID), token, SeatLockTTL).Result()
	if err != nil {
		return err
	}
	if !ok {
		return ErrSeatAlreadyLocked
	}
	return nil
}

// ReleaseSeatLock releases a lock only if the caller still owns it.
func ReleaseSeatLock(ctx context.Context, rdb *redis.Client, seatID, token string) error {
	_, err := releaseScript.Run(ctx, rdb, []string{seatLockKey(seatID)}, token).Result()
	return err
}

// IsSeatLocked checks whether a seat currently has an active lock.
func IsSeatLocked(ctx context.Context, rdb *redis.Client, seatID string) (bool, error) {
	n, err := rdb.Exists(ctx, seatLockKey(seatID)).Result()
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

func IsSeatLockedByUser(ctx context.Context, rdb *redis.Client, seatID, token string) (bool, error) {
	val, err := rdb.Get(ctx, seatLockKey(seatID)).Result()
	if err == redis.Nil {
		return false, nil // no lock at all
	}
	if err != nil {
		return false, err
	}
	return val == token, nil
}
