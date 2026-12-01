package api_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/omaigo88/order/pkg/api"
	"github.com/omaigo88/order/pkg/api/mocks"
	"github.com/omaigo88/shared/pkg/ratelimit"
)

var testLimit = ratelimit.Limit{Rate: 50, Burst: 50}

// limited runs one request through RateLimitMiddleware and reports whether
// the wrapped handler was reached.
func limited(t *testing.T, limiter api.RateLimiter, configure func(*http.Request)) (*httptest.ResponseRecorder, bool) {
	t.Helper()

	reached := false
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		reached = true
		w.WriteHeader(http.StatusNoContent)
	})

	req := httptest.NewRequest(http.MethodGet, "/api/v1/orders/x", nil)
	req.RemoteAddr = "192.0.2.10:54321"

	if configure != nil {
		configure(req)
	}

	rec := httptest.NewRecorder()
	api.RateLimitMiddleware(limiter, testLimit)(next).ServeHTTP(rec, req)

	return rec, reached
}

func TestRateLimitMiddleware_Allowed(t *testing.T) {
	limiter := mocks.NewMockRateLimiter(t)
	limiter.EXPECT().Allow(mock.Anything, "192.0.2.10", testLimit).
		Return(ratelimit.Result{Allowed: true, Remaining: 49}, nil)

	rec, reached := limited(t, limiter, nil)
	assert.True(t, reached)
	assert.Equal(t, http.StatusNoContent, rec.Code)
	assert.Equal(t, "49", rec.Header().Get("X-RateLimit-Remaining"))
}

func TestRateLimitMiddleware_KeyFromXRealIP(t *testing.T) {
	limiter := mocks.NewMockRateLimiter(t)
	limiter.EXPECT().Allow(mock.Anything, "203.0.113.7", testLimit).
		Return(ratelimit.Result{Allowed: true}, nil)

	_, reached := limited(t, limiter, func(r *http.Request) { r.Header.Set("X-Real-IP", "203.0.113.7") })
	assert.True(t, reached, "behind Nginx the client IP comes from X-Real-IP, not the proxy's address")
}

func TestRateLimitMiddleware_Denied(t *testing.T) {
	limiter := mocks.NewMockRateLimiter(t)
	limiter.EXPECT().Allow(mock.Anything, mock.Anything, testLimit).
		Return(ratelimit.Result{Allowed: false, RetryAfter: 1500 * time.Millisecond}, nil)

	rec, reached := limited(t, limiter, nil)
	assert.False(t, reached)
	assertErrorBody(t, rec, http.StatusTooManyRequests)
	assert.Equal(t, "2", rec.Header().Get("Retry-After"), "rounded up to whole seconds")
	assert.Equal(t, "0", rec.Header().Get("X-RateLimit-Remaining"))
}

func TestRateLimitMiddleware_LimiterDownFailsOpen(t *testing.T) {
	limiter := mocks.NewMockRateLimiter(t)
	limiter.EXPECT().Allow(mock.Anything, mock.Anything, testLimit).
		Return(ratelimit.Result{}, errors.New("redis: connection refused"))

	rec, reached := limited(t, limiter, nil)
	require.True(t, reached)
	assert.Equal(t, http.StatusNoContent, rec.Code)
}
