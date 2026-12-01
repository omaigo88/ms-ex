package ratelimit_test

import (
	"context"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omaigo88/shared/pkg/ratelimit"
)

// start is the frozen clock miniredis reports to the script's TIME call.
var start = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

// newRedis starts a miniredis whose clock is frozen at start.
func newRedis(t *testing.T) (*miniredis.Miniredis, *redis.Client) {
	t.Helper()

	mr := miniredis.RunT(t)
	mr.SetTime(start)

	client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })

	return mr, client
}

func allowN(t *testing.T, l *ratelimit.Limiter, key string, limit ratelimit.Limit, n int) (allowed int, last ratelimit.Result) {
	t.Helper()

	for range n {
		res, err := l.Allow(context.Background(), key, limit)
		require.NoError(t, err)

		if res.Allowed {
			allowed++
		}

		last = res
	}

	return allowed, last
}

func TestAllow_BurstThenDenied(t *testing.T) {
	_, client := newRedis(t)
	l := ratelimit.New(client, "test")
	limit := ratelimit.Limit{Rate: 10, Burst: 5}

	res, err := l.Allow(context.Background(), "ip", limit)
	require.NoError(t, err)
	assert.True(t, res.Allowed)
	assert.Equal(t, 4, res.Remaining)

	allowed, last := allowN(t, l, "ip", limit, 10)
	assert.Equal(t, 4, allowed, "the rest of the burst")
	assert.False(t, last.Allowed)
	assert.Equal(t, 0, last.Remaining)
	assert.Equal(t, 100*time.Millisecond, last.RetryAfter, "one emission interval at 10 rps")
	assert.Equal(t, 500*time.Millisecond, last.ResetAfter, "full burst back after burst/rate")
}

func TestAllow_RefillsAtRate(t *testing.T) {
	mr, client := newRedis(t)
	l := ratelimit.New(client, "test")
	limit := ratelimit.Limit{Rate: 10, Burst: 5}

	allowed, _ := allowN(t, l, "ip", limit, 5)
	require.Equal(t, 5, allowed)

	mr.SetTime(start.Add(100 * time.Millisecond))

	allowed, _ = allowN(t, l, "ip", limit, 3)
	assert.Equal(t, 1, allowed, "one request per 1/rate")

	mr.SetTime(start.Add(1100 * time.Millisecond))

	allowed, _ = allowN(t, l, "ip", limit, 10)
	assert.Equal(t, 5, allowed, "never more than the burst, however long the pause")
}

func TestAllow_KeysAreIndependentAndExpire(t *testing.T) {
	mr, client := newRedis(t)
	l := ratelimit.New(client, "order")
	limit := ratelimit.Limit{Rate: 1, Burst: 1}

	allowed, _ := allowN(t, l, "10.0.0.1", limit, 2)
	assert.Equal(t, 1, allowed)

	allowed, _ = allowN(t, l, "10.0.0.2", limit, 2)
	assert.Equal(t, 1, allowed, "another key has its own budget")

	assert.True(t, mr.Exists("ratelimit:order:10.0.0.1"))
	assert.Positive(t, mr.TTL("ratelimit:order:10.0.0.1"), "keys clean themselves up")
}

func TestAllow_InstancesShareOneBudget(t *testing.T) {
	_, client := newRedis(t)
	limit := ratelimit.Limit{Rate: 10, Burst: 6}

	// Three service instances, each with its own Limiter, one Redis.
	instances := []*ratelimit.Limiter{
		ratelimit.New(client, "order"),
		ratelimit.New(client, "order"),
		ratelimit.New(client, "order"),
	}

	allowed := 0

	for i := range 30 {
		res, err := instances[i%3].Allow(context.Background(), "ip", limit)
		require.NoError(t, err)

		if res.Allowed {
			allowed++
		}
	}

	assert.Equal(t, 6, allowed, "the burst is shared, not multiplied by the instance count")
}

func TestAllow_InvalidLimit(t *testing.T) {
	_, client := newRedis(t)
	l := ratelimit.New(client, "test")

	_, err := l.Allow(context.Background(), "ip", ratelimit.Limit{Rate: 0, Burst: 1})
	require.ErrorIs(t, err, ratelimit.ErrInvalidLimit)

	_, err = l.Allow(context.Background(), "ip", ratelimit.Limit{Rate: 1, Burst: 0})
	require.ErrorIs(t, err, ratelimit.ErrInvalidLimit)
}

func TestAllow_RedisDown(t *testing.T) {
	mr, client := newRedis(t)
	mr.Close()

	_, err := ratelimit.New(client, "test").Allow(context.Background(), "ip", ratelimit.Limit{Rate: 1, Burst: 1})
	require.Error(t, err)
}
