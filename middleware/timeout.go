package middleware

import (
	"context"
	"net/http"
	"time"
)

// Timeout attaches a context deadline of duration d to each incoming request.
// Unlike http.TimeoutHandler, it does not swap out the ResponseWriter, keeping
// http.ResponseController, streaming, and concurrent writes race-free.
func Timeout(d time.Duration) func(http.Handler) http.Handler {
	if d <= 0 {
		panic("middleware.Timeout: duration must be positive")
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			ctx, cancel := context.WithTimeout(req.Context(), d)
			defer cancel()
			next.ServeHTTP(w, req.WithContext(ctx))
		})
	}
}
