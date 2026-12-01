package app

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestSpanRoute(t *testing.T) {
	assert.Equal(t, "/api/v1/orders", spanRoute("/api/v1/orders"))
	assert.Equal(t, "/api/v1/orders/{order_uuid}/pay",
		spanRoute("/api/v1/orders/b00c3b63-994c-4f51-8381-31bf8537fe82/pay"))
	assert.Equal(t, "/api/v1/orders/not-a-uuid", spanRoute("/api/v1/orders/not-a-uuid"))
}

func TestRateLimitFromEnv(t *testing.T) {
	limit, err := rateLimitFromEnv()
	assert.NoError(t, err)
	assert.Equal(t, 50.0, limit.Rate)
	assert.Equal(t, 50, limit.Burst)

	t.Setenv("RATE_LIMIT_RPS", "12.5")
	t.Setenv("RATE_LIMIT_BURST", "7")

	limit, err = rateLimitFromEnv()
	assert.NoError(t, err)
	assert.Equal(t, 12.5, limit.Rate)
	assert.Equal(t, 7, limit.Burst)

	t.Setenv("RATE_LIMIT_BURST", "0")

	_, err = rateLimitFromEnv()
	assert.Error(t, err)
}
