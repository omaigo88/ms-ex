package api

import (
	"context"
	"log/slog"
	"math"
	"net"
	"net/http"
	"strconv"

	"github.com/omaigo88/shared/pkg/ratelimit"
)

// RateLimiter is the subset of *ratelimit.Limiter used by RateLimitMiddleware.
type RateLimiter interface {
	Allow(ctx context.Context, key string, limit ratelimit.Limit) (ratelimit.Result, error)
}

// clientIP identifies the caller for rate limiting. Nginx, the only way in,
// overwrites X-Real-IP with the peer address it saw, so the header can't be
// spoofed by clients; RemoteAddr is the fallback for direct (test) access.
func clientIP(r *http.Request) string {
	if ip := r.Header.Get("X-Real-IP"); ip != "" {
		return ip
	}

	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}

	return host
}

// RateLimitMiddleware enforces limit per client IP, shared by every instance
// through the limiter's Redis. It runs before authentication, so a flood is
// rejected without reaching IAM. Over the limit → 429 with Retry-After. If
// the limiter itself fails (Redis down) the request is let through: losing
// rate limiting must not take the API down.
func RateLimitMiddleware(limiter RateLimiter, limit ratelimit.Limit) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			res, err := limiter.Allow(r.Context(), clientIP(r), limit)
			if err != nil {
				slog.WarnContext(r.Context(), "rate limiter unavailable, letting request through", "error", err)
				next.ServeHTTP(w, r)

				return
			}

			w.Header().Set("X-RateLimit-Remaining", strconv.Itoa(res.Remaining))

			if !res.Allowed {
				w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(res.RetryAfter.Seconds()))))
				writeError(w, http.StatusTooManyRequests, "too many requests")

				return
			}

			next.ServeHTTP(w, r)
		})
	}
}
