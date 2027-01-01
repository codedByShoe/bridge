package middleware

import (
	"encoding/json/v2"
	"errors"
	"log/slog"
	"net/http"
	"runtime/debug"

	"github.com/codedbyshoe/bridge/httpx"
)

// RecoverConfig configures the Recover panic-handling middleware.
type RecoverConfig struct {
	// Logger records recovered panics. Defaults to slog.Default().
	Logger *slog.Logger

	// DisableStackTrace omits runtime/debug.Stack() from the logged attributes.
	DisableStackTrace bool
}

// Recover intercepts panics in downstream handlers, logs the fault via slog,
// and writes a safe 500 *httpx.Error JSON response if headers have not yet been
// sent. As required by net/http, http.ErrAbortHandler is re-panicked untouched.
func Recover(cfg ...RecoverConfig) func(http.Handler) http.Handler {
	c := resolveOptionalConfig("Recover", cfg)
	logger := c.Logger
	if logger == nil {
		logger = slog.Default()
	}

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			tracker := &recoverResponseWriter{ResponseWriter: w}

			defer func() {
				rec := recover()
				if rec == nil {
					return
				}
				if err, ok := rec.(error); ok && errors.Is(err, http.ErrAbortHandler) {
					panic(rec)
				}

				attrs := []any{
					slog.String("method", req.Method),
					slog.String("path", req.URL.Path),
					slog.Any("panic", rec),
				}
				if reqID := RequestIDFromContext(req.Context()); reqID != "" {
					attrs = append(attrs, slog.String("request_id", reqID))
				}
				if !c.DisableStackTrace {
					attrs = append(attrs, slog.String("stack", string(debug.Stack())))
				}
				logger.ErrorContext(req.Context(), "http panic recovered", attrs...)

				if !tracker.wroteHeader {
					writeHTTPError(w, req, httpx.InternalError(nil))
				}
			}()

			next.ServeHTTP(tracker, req)
		})
	}
}

type recoverResponseWriter struct {
	http.ResponseWriter
	wroteHeader bool
}

func (r *recoverResponseWriter) WriteHeader(code int) {
	r.wroteHeader = true
	r.ResponseWriter.WriteHeader(code)
}

func (r *recoverResponseWriter) Write(b []byte) (int, error) {
	r.wroteHeader = true
	return r.ResponseWriter.Write(b)
}

func (r *recoverResponseWriter) Unwrap() http.ResponseWriter {
	return r.ResponseWriter
}

func writeHTTPError(w http.ResponseWriter, req *http.Request, e *httpx.Error) {
	data, err := json.Marshal(e)
	status := e.Status
	if err != nil || status < 400 || status > 599 {
		data = []byte(`{"title":"Internal Server Error","status":500}`)
		status = http.StatusInternalServerError
	}
	w.Header().Set("Content-Type", httpx.ErrorMediaType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	if req != nil && req.Method == http.MethodHead {
		return
	}
	_, _ = w.Write(data)
}
