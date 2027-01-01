package middleware

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"strings"
)

// DefaultRequestIDHeader is the default HTTP header used to read and echo request IDs.
const DefaultRequestIDHeader = "X-Request-Id"

// RequestIDConfig configures the RequestID middleware.
type RequestIDConfig struct {
	// Header is the HTTP header name used to read and write the request ID.
	// Defaults to DefaultRequestIDHeader ("X-Request-Id").
	Header string

	// DisableTrust ignores any incoming request ID header and always generates
	// a fresh server-side identifier.
	DisableTrust bool

	// Generator produces a new request ID when an incoming ID is absent,
	// untrusted, or invalid. Defaults to a 128-bit crypto/rand hex string.
	Generator func() string
}

// RequestID attaches a correlation identifier to every request context and
// echoes it on the response header.
func RequestID(cfg ...RequestIDConfig) func(http.Handler) http.Handler {
	c := resolveOptionalConfig("RequestID", cfg)
	header := strings.TrimSpace(c.Header)
	if header == "" {
		header = DefaultRequestIDHeader
	}
	gen := c.Generator
	if gen == nil {
		gen = generateRequestID
	}

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			var id string
			if !c.DisableTrust {
				incoming := strings.TrimSpace(req.Header.Get(header))
				if isValidIncomingRequestID(incoming) {
					id = incoming
				}
			}
			if id == "" {
				id = gen()
			}

			w.Header().Set(header, id)
			ctx := context.WithValue(req.Context(), requestIDContextKey{}, id)
			next.ServeHTTP(w, req.WithContext(ctx))
		})
	}
}

// RequestIDFromContext returns the request ID stored in ctx by RequestID,
// or an empty string if none is present.
func RequestIDFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	id, _ := ctx.Value(requestIDContextKey{}).(string)
	return id
}

type requestIDContextKey struct{}

func generateRequestID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func isValidIncomingRequestID(s string) bool {
	if len(s) == 0 || len(s) > 128 {
		return false
	}
	for i := range len(s) {
		ch := s[i]
		if ch < 0x21 || ch > 0x7e {
			return false
		}
	}
	return true
}

func resolveOptionalConfig[T any](name string, cfgs []T) T {
	if len(cfgs) > 1 {
		panic("middleware." + name + ": expected at most one config struct")
	}
	var zero T
	if len(cfgs) == 1 {
		return cfgs[0]
	}
	return zero
}
