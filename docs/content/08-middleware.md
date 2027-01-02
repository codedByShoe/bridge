---
slug: middleware
title: Middleware
section: The Basics
package: middleware
order: 8
description: Add correlation IDs, trusted-proxy client IPs, structured access logs, panic recovery, CSRF, CORS, security headers, timeouts, and rate limiting.
---

## Overview & Stack Ordering

Every middleware in `github.com/codedbyshoe/bridge/middleware` returns a standard `func(http.Handler) http.Handler`, making it directly compatible with `httpx.Router.Use`, `httpx.Group`, `httpx.WithMiddleware`, and any standard `net/http` server—with **zero third-party dependencies**.

Middlewares that provide sensible production defaults accept an optional variadic config struct (zero or one argument). You can start with zero ceremony and add typed struct fields only when customizing behavior:

```go title="Recommended Production Middleware Stack"
package httpapi

import (
	"log/slog"

	"github.com/codedbyshoe/bridge/httpx"
	"github.com/codedbyshoe/bridge/middleware"
)

func NewRouter(logger *slog.Logger) *httpx.Router {
	r := httpx.New(httpx.WithLogger(logger))

	r.Use(
		middleware.RequestID(),
		middleware.RealIP(middleware.RealIPConfig{
			TrustedProxies: []string{"127.0.0.1", "::1", "10.0.0.0/8"},
		}),
		middleware.Logger(middleware.LoggerConfig{
			Logger:       logger,
			SkipPaths:    []string{"/health"},
			SkipPrefixes: []string{"/_app/immutable/"},
		}),
		middleware.Recover(middleware.RecoverConfig{Logger: logger}),
		middleware.SecureHeaders(),
		middleware.CSRF(),
	)

	return r
}
```

> [!TIP]
> Ordering matters! Placing `RequestID` and `RealIP` outermost ensures both `Logger` and `Recover` automatically include the true `remote_ip` and `request_id` on every log entry—even if a downstream handler panics.

## Request Correlation IDs (`RequestID`)

`middleware.RequestID` assigns a correlation identifier to every incoming request, echoes it on the response header (`X-Request-Id` by default), and stores it in `req.Context()`.

By default, an incoming `X-Request-Id` header is preserved if it consists of 1 to 128 safe printable ASCII characters (preventing log-injection or oversized header attacks); otherwise a fresh 128-bit cryptographic hex ID is generated via `crypto/rand`.

```go title="Reading the Request ID in Handlers"
reqID := middleware.RequestIDFromContext(ctx)
```

To ignore caller-supplied IDs and always mint fresh identifiers at your edge:

```go
r.Use(middleware.RequestID(middleware.RequestIDConfig{
	Header:       "X-Correlation-Id",
	DisableTrust: true,
}))
```

## Trusted-Proxy Client IPs (`RealIP`)

Naively reading the leftmost IP in `X-Forwarded-For` allows any external attacker to spoof their IP address (bypassing IP rate limits and polluting audit logs) simply by sending `X-Forwarded-For: 1.2.3.4`.

`middleware.RealIP` enforces a strict trust boundary:

1. Forwarding headers are **ignored completely** unless the immediate TCP peer (`req.RemoteAddr`) belongs to `TrustedProxies` (or `TrustAllProxies: true` is explicitly set behind an isolated ingress).
2. When evaluating `X-Forwarded-For`, `RealIP` walks the hop list **right-to-left**, skipping trusted proxy addresses and selecting the first untrusted address—the actual client that entered your infrastructure.
3. Dual-stack IPv4-in-IPv6 peer addresses (such as `[::ffff:127.0.0.1]:8080`) are automatically unmapped so IPv4 CIDR rules match cleanly.

```go title="Configuring Trusted Reverse Proxies"
r.Use(middleware.RealIP(middleware.RealIPConfig{
	TrustedProxies: []string{"127.0.0.1", "::1", "10.0.0.0/8", "172.16.0.0/12"},
}))

// Inside any downstream handler or middleware:
clientIP := middleware.ClientIPFromContext(ctx)
```

> [!WARNING]
> Invalid IP or CIDR entries in `TrustedProxies` panic immediately at startup so misconfigured trust boundaries never fail silently in production.

## Structured Access Logging (`Logger`)

`middleware.Logger` emits one `log/slog` record per HTTP request with severity matched to the response status (`INFO` for `1xx–3xx`, `WARN` for `4xx`, and `ERROR` for `5xx`):

- `method`, `path`, `status`, `duration`, `bytes`, `remote_ip`, and `request_id` (when present)
- Implements `Unwrap() http.ResponseWriter` so `http.NewResponseController(w)` (`Flush()`, SSE streaming, and connection hijacking) continues working transparently.

```go title="Skipping Health Checks & Static Assets"
r.Use(middleware.Logger(middleware.LoggerConfig{
	Logger:       logger,
	SkipPaths:    []string{"/healthz", "/readyz"},
	SkipPrefixes: []string{"/_app/immutable/"},
}))
```

## Panic Recovery (`Recover`)

`middleware.Recover` catches unexpected panics in downstream handlers, logs the panic value, `request_id`, and stack trace via `slog.ErrorContext`, and—if response headers have not yet been committed—writes a clean `500 Internal Server Error` `*httpx.Error` JSON payload without leaking stack traces to clients.

> [!IMPORTANT]
> Per Go's `net/http` contract, `Recover` never swallows `http.ErrAbortHandler`—re-panicking it untouched so streaming handlers can abort connections cleanly when required.

## Cross-Origin Request Forgery Protection (`CSRF`)

Modern browsers attach `Sec-Fetch-Site` and `Origin` headers to state-changing requests. `middleware.CSRF` wraps Go's standard `net/http.CrossOriginProtection` to reject cross-origin `POST`, `PUT`, `PATCH`, and `DELETE` browser requests with a `403 Forbidden` `*httpx.Error` JSON response—**requiring zero synchronizer cookies or frontend CSRF tokens for same-origin SvelteKit SPAs!**

```go title="Trusted Subdomains & Webhook Bypasses"
r.Use(middleware.CSRF(middleware.CSRFConfig{
	TrustedOrigins: []string{"https://app.example.com"},
	BypassPatterns: []string{"POST /api/v1/webhooks/"},
}))
```

When an application also requires defense-in-depth **double-submit cookie** verification alongside `Sec-Fetch-Site` / `Origin`, set `CookieName` on `middleware.CSRFConfig` and pass `csrfCookie` to `createApiClient` in `tsgen`:

```go title="Optional Double-Submit Cookie Mode"
r.Use(middleware.CSRF(middleware.CSRFConfig{
	CookieName:     "csrf_token",      // Mints readable SameSite=Lax cookie & checks X-CSRF-Token
	CookieSecure:   cfg.SecureCookies, // true over HTTPS in production
	BypassPatterns: []string{"POST /api/v1/webhooks/"},
}))
```

## Cross-Origin Resource Sharing (`CORS`)

When your frontend is hosted on a separate origin from your Go API, configure `middleware.CORS`:

```go title="Configuring CORS"
r.Use(middleware.CORS(middleware.CORSConfig{
	AllowedOrigins:   []string{"https://app.example.com"},
	ExposedHeaders:   []string{"X-Total-Count", "X-Request-Id"},
	AllowCredentials: true,
	MaxAge:           12 * time.Hour,
}))
```

- Automatically adds `Vary: Origin` (and `Vary: Access-Control-Request-Method` / `Access-Control-Request-Headers` on `OPTIONS` preflights) to prevent CDN cache poisoning.
- Panics immediately at startup if `AllowCredentials: true` is paired with a wildcard `"*"` origin.

## Defensive Security Headers (`SecureHeaders`)

Calling `middleware.SecureHeaders()` with zero arguments applies safe browser defaults on every response:

- `X-Content-Type-Options: nosniff`
- `X-Frame-Options: DENY`
- `Referrer-Policy: strict-origin-when-cross-origin`
- `Cross-Origin-Opener-Policy: same-origin`

Pass `"-"` to omit any individual default, or configure `ContentSecurityPolicy` and `HSTSMaxAge`:

```go title="Custom CSP & HSTS"
r.Use(middleware.SecureHeaders(middleware.SecureHeadersConfig{
	ContentSecurityPolicy: "default-src 'self'; img-src 'self' data:",
	HSTSMaxAge:            365 * 24 * time.Hour,
	HSTSIncludeSubDomains: true,
}))
```

## Timeouts & Token-Bucket Rate Limiting

### Context Timeouts (`Timeout`)

Unlike `http.TimeoutHandler`—which swaps out `http.ResponseWriter` with an internal mutex buffer that breaks SSE flushing—`middleware.Timeout` attaches a `context.WithTimeout` deadline directly to `req.Context()`, propagating cancellation cleanly to downstream `sqlc` database queries and outbound HTTP calls:

```go
api := r.Group("/api/v1", middleware.Timeout(10*time.Second))
```

### In-Memory Rate Limiting (`RateLimit`)

`middleware.RateLimit` enforces a concurrency-safe token-bucket limit per client key (defaulting to client IP), evicting idle buckets lazily without spawning background goroutines. Exceeded limits set `Retry-After` and return a `429 Too Many Requests` `*httpx.Error` JSON response:

```go title="Per-IP Rate Limiting on Auth Routes"
auth := api.Group("/auth", middleware.RateLimit(middleware.RateLimitConfig{
	Rate:  5,  // 5 requests replenished per second
	Burst: 10, // burst capacity of 10 requests
}))
```
