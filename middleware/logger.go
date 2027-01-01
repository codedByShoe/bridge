package middleware

import (
	"log/slog"
	"net/http"
	"strings"
	"time"
)

// LoggerConfig configures structured slog access logging.
type LoggerConfig struct {
	// Logger receives access log records. Defaults to slog.Default().
	Logger *slog.Logger

	// SkipPaths lists exact URL paths to exclude from access logging (for example, "/health").
	SkipPaths []string

	// SkipPrefixes lists URL path prefixes to exclude from access logging
	// (for example, "/_app/immutable/").
	SkipPrefixes []string

	// SkipFunc dynamically excludes requests from access logging when it returns true.
	SkipFunc func(req *http.Request) bool
}

// Logger logs structured HTTP access records via slog, choosing INFO for 1xx-3xx,
// WARN for 4xx, and ERROR for 5xx responses while preserving http.ResponseController
// streaming and flushing capabilities.
func Logger(cfg ...LoggerConfig) func(http.Handler) http.Handler {
	c := resolveOptionalConfig("Logger", cfg)
	logger := c.Logger
	if logger == nil {
		logger = slog.Default()
	}

	skipExact := make(map[string]struct{}, len(c.SkipPaths))
	for _, p := range c.SkipPaths {
		if p != "" {
			skipExact[p] = struct{}{}
		}
	}
	var skipPrefixes []string
	for _, p := range c.SkipPrefixes {
		if p != "" {
			skipPrefixes = append(skipPrefixes, p)
		}
	}

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			path := req.URL.Path
			if shouldSkipLog(req, path, skipExact, skipPrefixes, c.SkipFunc) {
				next.ServeHTTP(w, req)
				return
			}

			start := time.Now()
			rec := &accessLogWriter{ResponseWriter: w}
			next.ServeHTTP(rec, req)

			status := rec.status
			if status == 0 {
				status = http.StatusOK
			}
			duration := time.Since(start)

			level := slog.LevelInfo
			if status >= 500 {
				level = slog.LevelError
			} else if status >= 400 {
				level = slog.LevelWarn
			}

			attrs := []slog.Attr{
				slog.String("method", req.Method),
				slog.String("path", path),
				slog.Int("status", status),
				slog.Duration("duration", duration),
				slog.Int64("bytes", rec.bytes),
				slog.String("remote_ip", resolveClientIP(req)),
			}
			if reqID := RequestIDFromContext(req.Context()); reqID != "" {
				attrs = append(attrs, slog.String("request_id", reqID))
			}

			logger.LogAttrs(req.Context(), level, "http request", attrs...)
		})
	}
}

type accessLogWriter struct {
	http.ResponseWriter
	status      int
	bytes       int64
	wroteHeader bool
}

func (a *accessLogWriter) WriteHeader(code int) {
	if !a.wroteHeader {
		a.status = code
		a.wroteHeader = true
	}
	a.ResponseWriter.WriteHeader(code)
}

func (a *accessLogWriter) Write(b []byte) (int, error) {
	if !a.wroteHeader {
		a.status = http.StatusOK
		a.wroteHeader = true
	}
	n, err := a.ResponseWriter.Write(b)
	a.bytes += int64(n)
	return n, err
}

func (a *accessLogWriter) Unwrap() http.ResponseWriter {
	return a.ResponseWriter
}

func shouldSkipLog(
	req *http.Request,
	path string,
	skipExact map[string]struct{},
	skipPrefixes []string,
	skipFunc func(*http.Request) bool,
) bool {
	if _, ok := skipExact[path]; ok {
		return true
	}
	for _, prefix := range skipPrefixes {
		if strings.HasPrefix(path, prefix) {
			return true
		}
	}
	return skipFunc != nil && skipFunc(req)
}
