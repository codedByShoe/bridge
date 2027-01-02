package middleware_test

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/codedbyshoe/bridge/httpx"
	"github.com/codedbyshoe/bridge/middleware"
)

func TestRequestIDTrustGenerationAndContext(t *testing.T) {
	t.Parallel()

	var capturedID string
	h := middleware.RequestID()(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		capturedID = middleware.RequestIDFromContext(req.Context())
		w.WriteHeader(http.StatusNoContent)
	}))

	// 1. Auto-generated when absent
	rec1 := httptest.NewRecorder()
	h.ServeHTTP(rec1, httptest.NewRequest(http.MethodGet, "/", nil))
	hdrID := rec1.Header().Get(middleware.DefaultRequestIDHeader)
	if len(hdrID) != 32 || capturedID != hdrID {
		t.Fatalf("expected 32-char hex request ID in header and context, got hdr=%q ctx=%q", hdrID, capturedID)
	}

	// 2. Trusts valid incoming ID
	req2 := httptest.NewRequest(http.MethodGet, "/", nil)
	req2.Header.Set(middleware.DefaultRequestIDHeader, "req-abc-123")
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, req2)
	if rec2.Header().Get(middleware.DefaultRequestIDHeader) != "req-abc-123" || capturedID != "req-abc-123" {
		t.Fatalf("expected incoming request ID to be preserved, got %q", capturedID)
	}

	// 3. Rejects control-character / space injection in incoming header
	reqBad := httptest.NewRequest(http.MethodGet, "/", nil)
	reqBad.Header.Set(middleware.DefaultRequestIDHeader, "bad id\nwith-newline")
	recBad := httptest.NewRecorder()
	h.ServeHTTP(recBad, reqBad)
	if capturedID == "bad id\nwith-newline" || len(capturedID) != 32 {
		t.Fatalf("expected unsafe incoming ID to be replaced, got %q", capturedID)
	}

	// 4. DisableTrust + custom Generator
	untrusted := middleware.RequestID(middleware.RequestIDConfig{
		Header:       "X-Correlation-Id",
		DisableTrust: true,
		Generator:    func() string { return "custom-id-1" },
	})(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	reqUntrusted := httptest.NewRequest(http.MethodGet, "/", nil)
	reqUntrusted.Header.Set("X-Correlation-Id", "caller-supplied")
	recUntrusted := httptest.NewRecorder()
	untrusted.ServeHTTP(recUntrusted, reqUntrusted)
	if got := recUntrusted.Header().Get("X-Correlation-Id"); got != "custom-id-1" {
		t.Fatalf("got %q, want custom-id-1", got)
	}
}

func TestRealIPTrustedProxyBoundaryPreventsSpoofing(t *testing.T) {
	t.Parallel()

	var gotCtxIP, gotRemoteAddr string
	h := middleware.RealIP(middleware.RealIPConfig{
		TrustedProxies: []string{"10.0.0.0/8", "127.0.0.1", "::1"},
	})(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		gotCtxIP = middleware.ClientIPFromContext(req.Context())
		gotRemoteAddr = req.RemoteAddr
		w.WriteHeader(http.StatusNoContent)
	}))

	// 1. Direct untrusted client trying to spoof X-Forwarded-For is ignored
	reqDirect := httptest.NewRequest(http.MethodGet, "/", nil)
	reqDirect.RemoteAddr = "198.51.100.44:54321"
	reqDirect.Header.Set("X-Forwarded-For", "1.2.3.4")
	h.ServeHTTP(httptest.NewRecorder(), reqDirect)
	if gotCtxIP != "198.51.100.44" || gotRemoteAddr != "198.51.100.44:54321" {
		t.Fatalf("untrusted peer spoofed IP: ctx=%q remote=%q", gotCtxIP, gotRemoteAddr)
	}

	// 2. Request via trusted proxy (10.1.2.3) with spoofed leftmost XFF entry:
	// X-Forwarded-For: 1.1.1.1 (attacker spoofed), 203.0.113.50 (real client), 10.0.0.9 (edge LB)
	reqProxied := httptest.NewRequest(http.MethodGet, "/", nil)
	reqProxied.RemoteAddr = "10.1.2.3:40000"
	reqProxied.Header.Set("X-Forwarded-For", "1.1.1.1, 203.0.113.50, 10.0.0.9")
	h.ServeHTTP(httptest.NewRecorder(), reqProxied)
	if gotCtxIP != "203.0.113.50" || gotRemoteAddr != "203.0.113.50" {
		t.Fatalf("right-to-left XFF extraction failed: ctx=%q remote=%q, want 203.0.113.50", gotCtxIP, gotRemoteAddr)
	}

	// 3. IPv4-mapped IPv6 loopback peer (::ffff:127.0.0.1) matches 127.0.0.1 trusted proxy
	reqDualStack := httptest.NewRequest(http.MethodGet, "/", nil)
	reqDualStack.RemoteAddr = "[::ffff:127.0.0.1]:8080"
	reqDualStack.Header.Set("X-Real-IP", "203.0.113.77")
	h.ServeHTTP(httptest.NewRecorder(), reqDualStack)
	if gotCtxIP != "203.0.113.77" {
		t.Fatalf("expected dual-stack loopback to match trusted 127.0.0.1, got %q", gotCtxIP)
	}
}

func TestRecoverHandlesPanicsAndPreservesErrAbortHandler(t *testing.T) {
	t.Parallel()

	var logBuf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logBuf, nil))

	r := httpx.New()
	r.Use(
		middleware.RequestID(),
		middleware.Recover(middleware.RecoverConfig{Logger: logger}),
	)
	r.Get("/panic", func(ctx context.Context, _ *httpx.Empty) (*httpx.Empty, error) {
		panic("nil pointer dereference in service")
	})
	r.HandleFunc("GET /abort", func(w http.ResponseWriter, req *http.Request) {
		panic(http.ErrAbortHandler)
	})

	// 1. Normal panic becomes safe 500 *httpx.Error JSON and logs stack + request_id
	req := httptest.NewRequest(http.MethodGet, "/panic", nil)
	req.Header.Set(middleware.DefaultRequestIDHeader, "req-panic-1")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	if rec.Code != http.StatusInternalServerError || rec.Header().Get("Content-Type") != httpx.ErrorMediaType {
		t.Fatalf("got status=%d ct=%q, want 500 %s", rec.Code, rec.Header().Get("Content-Type"), httpx.ErrorMediaType)
	}
	if strings.Contains(rec.Body.String(), "nil pointer") {
		t.Fatalf("panic details leaked into client response: %s", rec.Body.String())
	}
	if !strings.Contains(logBuf.String(), "req-panic-1") || !strings.Contains(logBuf.String(), "nil pointer dereference") {
		t.Fatalf("expected slog entry with request_id and panic message, got %s", logBuf.String())
	}

	// 2. http.ErrAbortHandler MUST re-panic per net/http specification
	defer func() {
		recovered := recover()
		err, ok := recovered.(error)
		if !ok || !errors.Is(err, http.ErrAbortHandler) {
			t.Fatalf("expected http.ErrAbortHandler to re-panic, got %v", recovered)
		}
	}()
	r.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/abort", nil))
}

func TestLoggerLevelsSkipsAndResponseControllerFlush(t *testing.T) {
	t.Parallel()

	var logBuf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logBuf, nil))

	r := httpx.New(httpx.WithLogger(slog.New(slog.DiscardHandler)))
	r.Use(
		middleware.RequestID(),
		middleware.Logger(middleware.LoggerConfig{
			Logger:       logger,
			SkipPaths:    []string{"/health"},
			SkipPrefixes: []string{"/_app/"},
		}),
	)
	r.HandleFunc("GET /health", func(w http.ResponseWriter, req *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	r.HandleFunc("GET /_app/chunk.js", func(w http.ResponseWriter, req *http.Request) {
		_, _ = io.WriteString(w, "console.log(1)")
	})
	r.HandleFunc("GET /stream", func(w http.ResponseWriter, req *http.Request) {
		ctrl := http.NewResponseController(w)
		_, _ = io.WriteString(w, "hello")
		if err := ctrl.Flush(); err != nil {
			t.Errorf("ResponseController.Flush failed through Logger wrapper: %v", err)
		}
	})

	// Skipped paths produce zero log output
	r.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/health", nil))
	r.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/_app/chunk.js", nil))
	if logBuf.Len() != 0 {
		t.Fatalf("expected skipped paths not to log, got %s", logBuf.String())
	}

	// Streamed 200 logs INFO with bytes=5 and preserves Flush
	recStream := httptest.NewRecorder()
	r.ServeHTTP(recStream, httptest.NewRequest(http.MethodGet, "/stream", nil))
	if !recStream.Flushed || !strings.Contains(logBuf.String(), `"level":"INFO"`) || !strings.Contains(logBuf.String(), `"bytes":5`) {
		t.Fatalf("unexpected access log for /stream: flushed=%v log=%s", recStream.Flushed, logBuf.String())
	}

	// 404 logs WARN
	logBuf.Reset()
	r.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/missing", nil))
	if !strings.Contains(logBuf.String(), `"level":"WARN"`) || !strings.Contains(logBuf.String(), `"status":404`) {
		t.Fatalf("expected WARN log on 404, got %s", logBuf.String())
	}
}

func TestSecureHeadersDefaultsAndOverrides(t *testing.T) {
	t.Parallel()

	defaultHandler := middleware.SecureHeaders()(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	rec := httptest.NewRecorder()
	defaultHandler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" ||
		rec.Header().Get("X-Frame-Options") != "DENY" ||
		rec.Header().Get("Referrer-Policy") != "strict-origin-when-cross-origin" ||
		rec.Header().Get("Cross-Origin-Opener-Policy") != "same-origin" {
		t.Fatalf("unexpected default security headers: %v", rec.Header())
	}

	customHandler := middleware.SecureHeaders(middleware.SecureHeadersConfig{
		FrameOptions:          "-",
		ContentSecurityPolicy: "default-src 'self'",
		HSTSMaxAge:            365 * 24 * time.Hour,
		HSTSIncludeSubDomains: true,
	})(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	recCustom := httptest.NewRecorder()
	customHandler.ServeHTTP(recCustom, httptest.NewRequest(http.MethodGet, "/", nil))
	if recCustom.Header().Get("X-Frame-Options") != "" {
		t.Fatalf("expected X-Frame-Options omitted with '-', got %q", recCustom.Header().Get("X-Frame-Options"))
	}
	if recCustom.Header().Get("Content-Security-Policy") != "default-src 'self'" {
		t.Fatalf("missing CSP header: %v", recCustom.Header())
	}
	if !strings.Contains(recCustom.Header().Get("Strict-Transport-Security"), "includeSubDomains") {
		t.Fatalf("missing HSTS header: %v", recCustom.Header())
	}
}

func TestCSRFProtectionTrustedOriginsAndBypass(t *testing.T) {
	t.Parallel()

	r := httpx.New()
	r.Use(middleware.CSRF(middleware.CSRFConfig{
		TrustedOrigins: []string{"https://app.example.com"},
		BypassPatterns: []string{"POST /api/webhooks/stripe"},
	}))
	r.Post("/api/transfer", func(ctx context.Context, _ *httpx.Empty) (*httpx.Empty, error) {
		return nil, nil
	})
	r.Post("/api/webhooks/stripe", func(ctx context.Context, _ *httpx.Empty) (*httpx.Empty, error) {
		return nil, nil
	})

	// 1. Cross-site browser POST blocked with 403 *httpx.Error JSON
	reqCross := httptest.NewRequest(http.MethodPost, "/api/transfer", nil)
	reqCross.Header.Set("Sec-Fetch-Site", "cross-site")
	reqCross.Header.Set("Origin", "https://evil.example")
	recCross := httptest.NewRecorder()
	r.ServeHTTP(recCross, reqCross)
	if recCross.Code != http.StatusForbidden || recCross.Header().Get("Content-Type") != httpx.ErrorMediaType {
		t.Fatalf("expected 403 JSON Error on cross-site POST, got status=%d ct=%q", recCross.Code, recCross.Header().Get("Content-Type"))
	}

	// 2. TrustedOrigin allowed
	reqTrusted := httptest.NewRequest(http.MethodPost, "/api/transfer", nil)
	reqTrusted.Header.Set("Sec-Fetch-Site", "cross-site")
	reqTrusted.Header.Set("Origin", "https://app.example.com")
	recTrusted := httptest.NewRecorder()
	r.ServeHTTP(recTrusted, reqTrusted)
	if recTrusted.Code != http.StatusNoContent {
		t.Fatalf("expected trusted origin POST to succeed, got %d", recTrusted.Code)
	}

	// 3. BypassPattern allowed even from cross-site
	reqWebhook := httptest.NewRequest(http.MethodPost, "/api/webhooks/stripe", nil)
	reqWebhook.Header.Set("Sec-Fetch-Site", "cross-site")
	recWebhook := httptest.NewRecorder()
	r.ServeHTTP(recWebhook, reqWebhook)
	if recWebhook.Code != http.StatusNoContent {
		t.Fatalf("expected bypassed webhook route to succeed, got %d", recWebhook.Code)
	}
}

func TestCSRFDoubleSubmitCookieMode(t *testing.T) {
	t.Parallel()

	r := httpx.New()
	r.Use(middleware.CSRF(middleware.CSRFConfig{
		CookieName:     "csrf_token",
		CookieSecure:   true,
		BypassPatterns: []string{"POST /api/webhooks/stripe"},
	}))
	r.Get("/api/me", func(ctx context.Context, _ *httpx.Empty) (*httpx.Empty, error) {
		return nil, nil
	})
	r.Post("/api/flags", func(ctx context.Context, _ *httpx.Empty) (*httpx.Empty, error) {
		return nil, nil
	})
	r.Post("/api/webhooks/stripe", func(ctx context.Context, _ *httpx.Empty) (*httpx.Empty, error) {
		return nil, nil
	})

	// 1. Safe GET mints a readable SameSite=Lax Secure csrf_token cookie
	recGet := httptest.NewRecorder()
	r.ServeHTTP(recGet, httptest.NewRequest(http.MethodGet, "/api/me", nil))
	if recGet.Code != http.StatusNoContent {
		t.Fatalf("GET /api/me got %d, want 204", recGet.Code)
	}
	var csrfCookie *http.Cookie
	for _, ck := range recGet.Result().Cookies() {
		if ck.Name == "csrf_token" {
			csrfCookie = ck
		}
	}
	if csrfCookie == nil || len(csrfCookie.Value) != 64 || csrfCookie.HttpOnly || !csrfCookie.Secure || csrfCookie.SameSite != http.SameSiteLaxMode {
		t.Fatalf("unexpected minted CSRF cookie: %+v", csrfCookie)
	}

	// 2. Subsequent GET with valid cookie does not rotate/overwrite it
	reqGet2 := httptest.NewRequest(http.MethodGet, "/api/me", nil)
	reqGet2.AddCookie(csrfCookie)
	recGet2 := httptest.NewRecorder()
	r.ServeHTTP(recGet2, reqGet2)
	if len(recGet2.Result().Cookies()) != 0 {
		t.Fatalf("expected existing valid CSRF cookie not to be rotated on GET")
	}

	// 3. POST without cookie or header fails with 403 and mints a fresh cookie
	recMissing := httptest.NewRecorder()
	r.ServeHTTP(recMissing, httptest.NewRequest(http.MethodPost, "/api/flags", nil))
	if recMissing.Code != http.StatusForbidden {
		t.Fatalf("expected 403 on missing CSRF cookie, got %d", recMissing.Code)
	}

	// 4. POST with cookie but wrong header fails with 403
	reqMismatch := httptest.NewRequest(http.MethodPost, "/api/flags", nil)
	reqMismatch.AddCookie(csrfCookie)
	reqMismatch.Header.Set(middleware.DefaultCSRFHeader, strings.Repeat("a", 64))
	recMismatch := httptest.NewRecorder()
	r.ServeHTTP(recMismatch, reqMismatch)
	if recMismatch.Code != http.StatusForbidden {
		t.Fatalf("expected 403 on mismatched CSRF header, got %d", recMismatch.Code)
	}

	// 5. POST with matching cookie + X-CSRF-Token header succeeds
	reqValid := httptest.NewRequest(http.MethodPost, "/api/flags", nil)
	reqValid.AddCookie(csrfCookie)
	reqValid.Header.Set(middleware.DefaultCSRFHeader, csrfCookie.Value)
	recValid := httptest.NewRecorder()
	r.ServeHTTP(recValid, reqValid)
	if recValid.Code != http.StatusNoContent {
		t.Fatalf("expected 204 on valid double-submit POST, got %d: %s", recValid.Code, recValid.Body.String())
	}

	// 6. BypassPatterns skips double-submit check as well
	recBypass := httptest.NewRecorder()
	r.ServeHTTP(recBypass, httptest.NewRequest(http.MethodPost, "/api/webhooks/stripe", nil))
	if recBypass.Code != http.StatusNoContent {
		t.Fatalf("expected bypassed webhook to succeed without CSRF token, got %d", recBypass.Code)
	}
}

func TestCORSPreflightActualAndWildcardCredentialPanic(t *testing.T) {
	t.Parallel()

	// Wildcard "*" + AllowCredentials: true must panic at startup
	func() {
		defer func() {
			if recover() == nil {
				t.Fatalf("expected panic when combining AllowedOrigins '*' with AllowCredentials")
			}
		}()
		_ = middleware.CORS(middleware.CORSConfig{
			AllowedOrigins:   []string{"*"},
			AllowCredentials: true,
		})
	}()

	h := middleware.CORS(middleware.CORSConfig{
		AllowedOrigins:   []string{"https://ui.example.com"},
		ExposedHeaders:   []string{"X-Total-Count"},
		AllowCredentials: true,
		MaxAge:           time.Hour,
	})(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	// Preflight OPTIONS
	reqPre := httptest.NewRequest(http.MethodOptions, "/api/items", nil)
	reqPre.Header.Set("Origin", "https://ui.example.com")
	reqPre.Header.Set("Access-Control-Request-Method", "POST")
	recPre := httptest.NewRecorder()
	h.ServeHTTP(recPre, reqPre)
	if recPre.Code != http.StatusNoContent ||
		recPre.Header().Get("Access-Control-Allow-Origin") != "https://ui.example.com" ||
		recPre.Header().Get("Access-Control-Allow-Credentials") != "true" ||
		recPre.Header().Get("Access-Control-Max-Age") != "3600" {
		t.Fatalf("unexpected preflight headers: status=%d hdr=%v", recPre.Code, recPre.Header())
	}

	// Actual GET from allowed origin
	reqGet := httptest.NewRequest(http.MethodGet, "/api/items", nil)
	reqGet.Header.Set("Origin", "https://ui.example.com")
	recGet := httptest.NewRecorder()
	h.ServeHTTP(recGet, reqGet)
	if recGet.Header().Get("Access-Control-Expose-Headers") != "X-Total-Count" {
		t.Fatalf("missing exposed headers: %v", recGet.Header())
	}

	// Disallowed origin receives no Access-Control-Allow-Origin
	reqDenied := httptest.NewRequest(http.MethodGet, "/api/items", nil)
	reqDenied.Header.Set("Origin", "https://other.example")
	recDenied := httptest.NewRecorder()
	h.ServeHTTP(recDenied, reqDenied)
	if recDenied.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatalf("unexpected ACAO header for disallowed origin: %v", recDenied.Header())
	}
}

func TestTimeoutAttachesContextDeadline(t *testing.T) {
	t.Parallel()

	h := middleware.Timeout(20 * time.Millisecond)(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		<-req.Context().Done()
		if !errors.Is(req.Context().Err(), context.DeadlineExceeded) {
			t.Errorf("expected DeadlineExceeded, got %v", req.Context().Err())
		}
		w.WriteHeader(http.StatusGatewayTimeout)
	}))

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/slow", nil))
	if rec.Code != http.StatusGatewayTimeout {
		t.Fatalf("got %d, want 504", rec.Code)
	}
}

func TestRateLimitBurstRetryAfterAndConcurrency(t *testing.T) {
	t.Parallel()

	h := middleware.RateLimit(middleware.RateLimitConfig{
		Rate:  2,
		Burst: 3,
	})(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))

	for i := range 3 {
		req := httptest.NewRequest(http.MethodGet, "/api/ping", nil)
		req.RemoteAddr = "203.0.113.10:1234"
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusNoContent {
			t.Fatalf("request %d within burst got %d, want 204", i, rec.Code)
		}
	}

	// 4th immediate request exceeds burst -> 429 JSON Error + Retry-After
	reqLimited := httptest.NewRequest(http.MethodGet, "/api/ping", nil)
	reqLimited.RemoteAddr = "203.0.113.10:1234"
	recLimited := httptest.NewRecorder()
	h.ServeHTTP(recLimited, reqLimited)
	if recLimited.Code != http.StatusTooManyRequests || recLimited.Header().Get("Retry-After") == "" {
		t.Fatalf("expected 429 with Retry-After, got status=%d hdr=%v", recLimited.Code, recLimited.Header())
	}
	var errPayload httpx.Error
	if err := json.Unmarshal(recLimited.Body.Bytes(), &errPayload); err != nil || errPayload.Status != 429 {
		t.Fatalf("expected 429 httpx.Error JSON, got err=%v body=%s", err, recLimited.Body.String())
	}

	// Concurrent hammer across multiple client IPs for -race verification
	var wg sync.WaitGroup
	for g := range 16 {
		wg.Go(func() {
			req := httptest.NewRequest(http.MethodGet, "/api/ping", nil)
			req.RemoteAddr = "192.0.2." + string(rune('1'+(g%4))) + ":9000"
			h.ServeHTTP(httptest.NewRecorder(), req)
		})
	}
	wg.Wait()
}
