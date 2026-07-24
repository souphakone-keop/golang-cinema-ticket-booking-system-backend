# Cinema Ticket Booking System — Backend

A backend API for booking movie tickets, written in Go. It shows a live
seat map (via WebSocket), lets users log in with Google or email/password,
and gives admins a dashboard to manage movies, showtimes, and bookings.

**Tech stack:** Go, [Gin](https://gin-gonic.com/) (HTTP framework), MongoDB
(main database), Redis (seat locking + message queue).

👉 To actually run the project locally or with Docker, see
[`README.Docker.md`](README.Docker.md) — this file focuses on how the
system is designed and why.

(อ่านเวอร์ชันภาษาไทยได้ที่ [`README.th.md`](README.th.md))

## Table of Contents

1. [How booking a seat works, end to end](#how-booking-a-seat-works-end-to-end)
2. [Lock Strategy](#lock-strategy) — the core hard problem this system solves
3. [Message Queue](#message-queue)
4. [Auth](#auth)
5. [Admin Dashboard](#admin-dashboard)
6. [API Endpoints](#api-endpoints) — full route list

## How booking a seat works, end to end

1. User opens a showtime → seat map loads over WebSocket, updates live as
   other people lock/release/book seats.
2. User clicks a seat → `POST /seats/:seatId/lock` reserves it for them for
   5 minutes (see [Lock Strategy](#lock-strategy)).
3. User pays → `POST /bookings/confirm` double-checks the lock is still
   theirs, then permanently marks the seat `BOOKED`.
4. If they never pay, a background job frees the seat automatically after
   5 minutes (see the [reaper](#what-happens-if-nobody-pays-internalreaper)).

## Lock Strategy

This is the core design problem the system has to solve: **when multiple
users try to book the same seat at the same time, exactly one must win —
never zero, never more than one.**

### Why Redis, not a MongoDB transaction

MongoDB could enforce this too (e.g. a unique index on `(showtime_id,
seat_code)` plus a status check), but a seat hold isn't just "who wrote
first" — it's a **temporary claim with a deadline**: a user selects a seat,
gets a fixed window to pay (currently `SeatLockTTL`, 5 minutes), and if they don't, the seat must free up
automatically without anyone having to poll for it. That's exactly what
Redis's `SET key value NX PX <ttl>` gives for free — an atomic
acquire-with-expiry in a single round trip. Reimplementing that TTL
behavior with MongoDB alone would mean a separate expiry sweeper doing all
the work Redis already does natively, for no benefit.

### How a lock is acquired (`internal/lock/lock.go`)

```
AcquireSeatLock(seatID, userID):
    SET lock:seat:{seatID} {userID} NX PX 300000
```

`SET ... NX` is atomic *inside Redis itself* — there's no
"check-then-set" gap for two concurrent requests to both slip through.
Redis processes commands single-threaded, so when two users hit
`POST /seats/:seatId/lock` for the same seat in the same instant, Redis
still serializes them: exactly one `SET NX` succeeds, the other gets `false`
back immediately and the handler returns `409 Conflict`. No double booking
is possible at this layer, full stop — it doesn't depend on application
code getting timing right.

The lock value is the acquiring user's ID (used as the ownership token),
not just a placeholder — this matters for release.

### Releasing a lock safely (the check-and-delete race)

A naive `unlock` (`GET` the key, check it's yours, then `DEL`) has a race:

1. User A's lock expires (TTL runs out) at the exact moment they click "cancel"
2. User B immediately acquires the now-free seat
3. User A's late `DEL` call fires — and deletes **User B's** lock, not
   their own already-gone one

`ReleaseSeatLock` closes this gap with a Lua script (`releaseScript`) that
runs atomically on the Redis server: it only deletes the key if its current
value still matches the caller's token. If someone else already grabbed
the seat in between, the delete becomes a no-op instead of stealing their
lock.

### What happens if nobody pays (`internal/reaper/`)

Redis TTL expiry is silent — nothing tells MongoDB or connected WebSocket
clients that a lock quietly disappeared. So MongoDB is kept as a *mirror*
of lock state (`seats.status = LOCKED`, `locked_by`, `lock_expires_at`),
written right after the Redis lock succeeds, purely for display/query
purposes — Redis remains the actual source of truth for whether a lock is
still held.

A background reaper (`internal/reaper/reaper.go`) polls every 10 seconds
for seats still marked `LOCKED` in MongoDB past their recorded
`lock_expires_at`, and for each one:
1. reverts the seat to `AVAILABLE` in MongoDB
2. writes a `BOOKING_TIMEOUT` audit log entry
3. broadcasts the change over WebSocket so every connected seat map
   updates without a refresh

This means the seat map self-heals within ~10s of a lock expiring, even
though nobody explicitly called unlock.

### Confirming a booking (`internal/handler/booking.go`)

`POST /bookings/confirm` re-validates that the caller *still* holds the
lock on every seat in the request (`IsSeatLockedByUser`) before doing
anything — a lock could have expired or been stolen while the user was on
the payment screen. Only if every seat checks out does it:
1. insert the `Booking` document
2. release each Redis lock
3. flip each seat to `BOOKED` in MongoDB (permanent, no TTL — a booked seat
   never auto-expires, unlike a lock)
4. write a `BOOKING_SUCCESS` audit log per seat
5. broadcast `SeatUpdate(BOOKED)` over WebSocket
6. publish a `booking_confirmed` event to the Redis Streams queue (see
   below) so notification work happens off the request path

If any seat's lock is gone or held by someone else, the whole booking is
rejected (`409`) rather than partially confirmed — booking either all the
requested seats or none of them.

### Summary of the state machine

```
AVAILABLE --(SET NX succeeds)--> LOCKED --(payment confirmed)--> BOOKED
                                    |
                                    +--(TTL expires, reaper sweeps)--> AVAILABLE
                                    |
                                    +--(user cancels, ReleaseSeatLock)--> AVAILABLE
```

## Message Queue

Booking confirmation publishes a `booking_confirmed` event to a Redis
Stream (`internal/mq/`) instead of doing notification work inline on the
request path. A background consumer (started in `main.go`, same pattern as
the reaper) reads the stream via a consumer group (`XREADGROUP`) and
processes each event — currently a mocked notification log, acknowledged
(`XACK`) only after successful processing so a crash mid-event causes
redelivery instead of silently losing it.

Redis Streams was chosen over adding a dedicated broker (RabbitMQ/Kafka)
because Redis is already a hard dependency for the locking system above —
no new infrastructure, and the same consumer-group durability guarantees a
"real" MQ would provide for this use case.

## Auth

- `POST /auth/google` — verifies a Google-issued ID token (signature,
  expiry, audience) and finds-or-creates the user
- `POST /auth/login` / `POST /users` — email+password, bcrypt-hashed
- Both issue a JWT (7-day expiry). Protected routes read `Authorization:
  Bearer <token>` (`internal/auth/middleware.go`) and derive `user_id` from
  the verified token — never trusted from the request body
- `RequireRole(model.RoleAdmin)` gates `/admin/*` routes; self-registration
  always gets `role=USER`, it can never be client-supplied

## Admin Dashboard

- `GET /admin/bookings` — filter by `user_id`, `showtime_id`, `status`,
  `from`/`to` (created_at range)
- `GET /admin/audit-logs` — filter by `user_id`, `event_type`
- `DELETE /admin/reset` — wipes all data (dev/demo only)

All three require an authenticated `ADMIN` JWT.

### Audit log events (`model.EventType`)

Every state change to a seat writes an entry to the `audit_logs`
collection, queryable via `GET /admin/audit-logs`:

| Event | Fires when | Written from |
| --- | --- | --- |
| `BOOKING_SUCCESS` | A booking is confirmed and the seat flips to `BOOKED` | `internal/handler/booking.go` |
| `BOOKING_TIMEOUT` | The reaper reclaims a seat whose lock TTL expired without payment | `internal/reaper/reaper.go` |
| `SEAT_RELEASED` | A user explicitly cancels/unlocks a seat they were holding | `internal/handler/seat.go` |
| `SYSTEM_ERROR` | A lock acquisition attempt fails because another user already holds the seat (Redis `SET NX` lost the race) | `internal/handler/seat.go` (`LockSeat`) |

`SYSTEM_ERROR` is a slightly misleading name inherited from the original
schema — it doesn't indicate an actual server fault, just a lock
conflict between two concurrent users. Each entry is also pushed live to
admins over the audit WebSocket hub (`AuditHub`).

## API Endpoints

🔒 = requires `Authorization: Bearer <jwt>`. 🔒👑 = also requires `role: ADMIN`.

### Auth

| Method | Path | Description |
| --- | --- | --- |
| POST | `/auth/google` | Log in with a Google ID token |
| POST | `/auth/login` | Log in with email + password |

### Users

| Method | Path | Description |
| --- | --- | --- |
| POST | `/users` | Register a new user |
| GET | `/users` | List all users |
| GET | `/users/:id` | Get one user |
| PUT 🔒 | `/users/:id` | Update a user |
| DELETE | `/users/:id` | Delete a user |

### Movies

| Method | Path | Description |
| --- | --- | --- |
| POST 🔒👑 | `/movies` | Create a movie |
| GET | `/movies` | List movies |
| PUT 🔒👑 | `/movies/:id` | Update a movie |
| DELETE 🔒👑 | `/movies/:id` | Delete a movie |

### Showtimes

| Method | Path | Description |
| --- | --- | --- |
| POST 🔒👑 | `/showtimes` | Create a showtime |
| POST 🔒👑 | `/showtimes/bulk` | Create many showtimes at once |
| GET | `/showtimes` | List showtimes |
| DELETE 🔒👑 | `/showtimes/:id` | Delete a showtime |

### Seats & Booking

| Method | Path | Description |
| --- | --- | --- |
| POST | `/seats` | Create a single seat |
| POST 🔒👑 | `/showtimes/:showtimeId/seats/generate` | Auto-generate the seat map for a showtime |
| GET | `/showtimes/:showtimeId/seats` | List seats for a showtime |
| POST 🔒 | `/seats/:seatId/lock` | Reserve a seat for 5 minutes |
| POST 🔒 | `/seats/:seatId/unlock` | Release a seat you're holding |
| POST 🔒 | `/bookings/confirm` | Pay for and confirm all currently-locked seats |
| GET 🔒 | `/bookings/me` | List my own bookings |

### Admin

| Method | Path | Description |
| --- | --- | --- |
| GET 🔒👑 | `/admin/bookings` | List/filter all bookings |
| GET 🔒👑 | `/admin/audit-logs` | List/filter audit log entries |
| PUT 🔒👑 | `/admin/users/:id/role` | Change a user's role |
| DELETE 🔒👑 | `/admin/reset` | Wipe all data (dev/demo only) |

### Real-time (WebSocket)

| Path | Description |
| --- | --- |
| `/ws/showtimes/:showtimeId` | Live seat-map updates for a showtime |
| `/ws/admin/audit-logs` | Live audit log feed (admin dashboard) |
