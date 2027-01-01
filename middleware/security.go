package middleware

import (
	"fmt"
	"net/http"
	"strings"
	"time"
)

// SecureHeadersConfig configures defensive HTTP response headers.
type SecureHeadersConfig struct {
	// FrameOptions sets X-Frame-Options. Defaults to "DENY" (pass "-" to omit).
	FrameOptions string

	// ReferrerPolicy sets Referrer-Policy. Defaults to "strict-origin-when-cross-origin" (pass "-" to omit).
	ReferrerPolicy string

	// CrossOriginOpenerPolicy sets Cross-Origin-Opener-Policy. Defaults to "same-origin" (pass "-" to omit).
	CrossOriginOpenerPolicy string

	// ContentSecurityPolicy sets Content-Security-Policy when non-empty.
	ContentSecurityPolicy string

	// HSTSMaxAge sets Strict-Transport-Security max-age when > 0.
	HSTSMaxAge time.Duration

	// HSTSIncludeSubDomains appends "; includeSubDomains" when HSTSMaxAge > 0.
	HSTSIncludeSubDomains bool

	// DisableNosniff disables setting X-Content-Type-Options: nosniff.
	DisableNosniff bool
}

// SecureHeaders sets defensive browser security headers on every HTTP response.
func SecureHeaders(cfg ...SecureHeadersConfig) func(http.Handler) http.Handler {
	c := resolveOptionalConfig("SecureHeaders", cfg)
	pairs := buildSecurityHeaderPairs(c)

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			hdr := w.Header()
			for _, kv := range pairs {
				if hdr.Get(kv.key) == "" {
					hdr.Set(kv.key, kv.val)
				}
			}
			next.ServeHTTP(w, req)
		})
	}
}

type headerPair struct {
	key string
	val string
}

func buildSecurityHeaderPairs(c SecureHeadersConfig) []headerPair {
	var pairs []headerPair

	if !c.DisableNosniff {
		pairs = append(pairs, headerPair{"X-Content-Type-Options", "nosniff"})
	}

	frame := resolveDefaultHeader(c.FrameOptions, "DENY")
	if frame != "" {
		pairs = append(pairs, headerPair{"X-Frame-Options", frame})
	}

	referrer := resolveDefaultHeader(c.ReferrerPolicy, "strict-origin-when-cross-origin")
	if referrer != "" {
		pairs = append(pairs, headerPair{"Referrer-Policy", referrer})
	}

	coop := resolveDefaultHeader(c.CrossOriginOpenerPolicy, "same-origin")
	if coop != "" {
		pairs = append(pairs, headerPair{"Cross-Origin-Opener-Policy", coop})
	}

	if csp := strings.TrimSpace(c.ContentSecurityPolicy); csp != "" {
		pairs = append(pairs, headerPair{"Content-Security-Policy", csp})
	}

	if c.HSTSMaxAge > 0 {
		secs := int64(c.HSTSMaxAge.Seconds())
		hsts := fmt.Sprintf("max-age=%d", secs)
		if c.HSTSIncludeSubDomains {
			hsts += "; includeSubDomains"
		}
		pairs = append(pairs, headerPair{"Strict-Transport-Security", hsts})
	}

	return pairs
}

func resolveDefaultHeader(val, fallback string) string {
	trimmed := strings.TrimSpace(val)
	if trimmed == "-" {
		return ""
	}
	if trimmed == "" {
		return fallback
	}
	return trimmed
}
