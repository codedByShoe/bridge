package middleware

import (
	"math"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/codedbyshoe/bridge/httpx"
)

// RateLimitConfig configures the in-memory token-bucket rate limiter.
type RateLimitConfig struct {
	// Rate is the number of tokens replenished per second (must be > 0).
	Rate float64

	// Burst is the maximum token capacity per key. Defaults to max(1, ceil(Rate)).
	Burst int

	// KeyFunc extracts the rate-limit bucket key for a request.
	// Defaults to the client IP resolved by RealIP or req.RemoteAddr.
	KeyFunc func(req *http.Request) string

	// SkipFunc bypasses rate limiting when it returns true.
	SkipFunc func(req *http.Request) bool

	// IdleTTL controls how long inactive client buckets are retained before
	// lazy eviction. Defaults to 5 minutes.
	IdleTTL time.Duration
}

// RateLimit enforces an in-memory token-bucket rate limit per key, responding
// with 429 Too Many Requests (*httpx.Error JSON) and a Retry-After header when exceeded.
// Idle entries are swept lazily without spawning background goroutines.
func RateLimit(cfg RateLimitConfig) func(http.Handler) http.Handler {
	if cfg.Rate <= 0 || math.IsNaN(cfg.Rate) || math.IsInf(cfg.Rate, 0) {
		panic("middleware.RateLimit: Rate must be a finite positive number")
	}
	burst := cfg.Burst
	if burst <= 0 {
		burst = max(1, int(math.Ceil(cfg.Rate)))
	}
	idleTTL := cfg.IdleTTL
	if idleTTL <= 0 {
		idleTTL = 5 * time.Minute
	}
	keyFn := cfg.KeyFunc
	if keyFn == nil {
		keyFn = resolveClientIP
	}

	lim := &tokenLimiter{
		rate:      cfg.Rate,
		burst:     float64(burst),
		idleTTL:   idleTTL,
		buckets:   make(map[string]*tokenBucket),
		lastSweep: time.Now(),
	}

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			if cfg.SkipFunc != nil && cfg.SkipFunc(req) {
				next.ServeHTTP(w, req)
				return
			}

			key := keyFn(req)
			allowed, retryAfter := lim.allow(key, time.Now())
			if !allowed {
				w.Header().Set("Retry-After", strconv.Itoa(retryAfter))
				httpx.WriteError(w, req, httpx.TooManyRequests("rate limit exceeded"))
				return
			}

			next.ServeHTTP(w, req)
		})
	}
}

type tokenBucket struct {
	tokens   float64
	lastSeen time.Time
}

type tokenLimiter struct {
	mu        sync.Mutex
	rate      float64
	burst     float64
	idleTTL   time.Duration
	buckets   map[string]*tokenBucket
	lastSweep time.Time
}

func (l *tokenLimiter) allow(key string, now time.Time) (bool, int) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if now.Sub(l.lastSweep) >= l.idleTTL {
		for k, b := range l.buckets {
			if now.Sub(b.lastSeen) >= l.idleTTL {
				delete(l.buckets, k)
			}
		}
		l.lastSweep = now
	}

	b, ok := l.buckets[key]
	if !ok {
		b = &tokenBucket{
			tokens:   l.burst,
			lastSeen: now,
		}
		l.buckets[key] = b
	} else {
		elapsed := now.Sub(b.lastSeen).Seconds()
		if elapsed > 0 {
			b.tokens = min(l.burst, b.tokens+elapsed*l.rate)
		}
		b.lastSeen = now
	}

	if b.tokens >= 1.0 {
		b.tokens -= 1.0
		return true, 0
	}

	deficit := 1.0 - b.tokens
	retrySecs := max(1, int(math.Ceil(deficit/l.rate)))
	return false, retrySecs
}
