// Package ratelimit implements a distributed rate limiter: the GCRA (generic
// cell rate algorithm) evaluated atomically inside Redis, so every instance of
// a service shares one budget per key.
package ratelimit

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
)

// Limit allows Rate requests per second on average, with bursts of up to
// Burst requests at once.
type Limit struct {
	Rate  float64
	Burst int
}

// Result is the outcome of one Allow call.
type Result struct {
	// Allowed reports whether the request may proceed.
	Allowed bool
	// Remaining is how many more requests would be allowed right now.
	Remaining int
	// RetryAfter is how long to wait before the next request is allowed
	// (zero when Allowed).
	RetryAfter time.Duration
	// ResetAfter is how long until the full burst is available again.
	ResetAfter time.Duration
}

// gcra is one GCRA step, atomic because Redis runs scripts one at a time.
// State is a single key holding the TAT (theoretical arrival time, µs).
// "now" comes from Redis TIME, so all instances use the same clock and
// clock skew between them can't widen the limit.
//
// KEYS[1] — limiter key
// ARGV[1] — emission interval T (µs): 1/rate
// ARGV[2] — delay tolerance τ (µs): T·burst
// Returns {allowed (0|1), remaining, retry_after_µs, reset_after_µs}.
var gcra = redis.NewScript(`
local t = redis.call("TIME")
local now = tonumber(t[1]) * 1000000 + tonumber(t[2])
local interval = tonumber(ARGV[1])
local tolerance = tonumber(ARGV[2])

local tat = tonumber(redis.call("GET", KEYS[1])) or now
if tat < now then
  tat = now
end

local new_tat = tat + interval
local allow_at = new_tat - tolerance

if allow_at > now then
  return {0, 0, allow_at - now, tat - now}
end

local reset_after = new_tat - now
redis.call("SET", KEYS[1], string.format("%.0f", new_tat), "PX", math.max(1, math.ceil(reset_after / 1000)))

return {1, math.floor((now + tolerance - new_tat) / interval), 0, reset_after}
`)

// Limiter checks requests against limits stored in Redis.
type Limiter struct {
	client redis.Scripter
	prefix string
}

// New creates a Limiter whose keys are namespaced "ratelimit:<prefix>:".
func New(client redis.Scripter, prefix string) *Limiter {
	return &Limiter{client: client, prefix: "ratelimit:" + prefix + ":"}
}

// ErrInvalidLimit is returned for a non-positive rate or burst.
var ErrInvalidLimit = errors.New("rate and burst must be positive")

// Allow records one request for key and reports whether it fits the limit.
// Every Limiter using the same Redis and prefix shares the same budget per key.
func (l *Limiter) Allow(ctx context.Context, key string, limit Limit) (Result, error) {
	if limit.Rate <= 0 || limit.Burst <= 0 {
		return Result{}, ErrInvalidLimit
	}

	interval := int64(float64(time.Second/time.Microsecond) / limit.Rate)
	if interval < 1 {
		interval = 1
	}

	values, err := gcra.Run(ctx, l.client, []string{l.prefix + key}, interval, interval*int64(limit.Burst)).Int64Slice()
	if err != nil {
		return Result{}, fmt.Errorf("rate limit: %w", err)
	}

	if len(values) != 4 {
		return Result{}, fmt.Errorf("rate limit: unexpected script result %v", values)
	}

	return Result{
		Allowed:    values[0] == 1,
		Remaining:  int(values[1]),
		RetryAfter: time.Duration(values[2]) * time.Microsecond,
		ResetAfter: time.Duration(values[3]) * time.Microsecond,
	}, nil
}
