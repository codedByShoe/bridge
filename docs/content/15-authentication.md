---
slug: authentication
title: Authentication & Sessions
section: Digging Deeper
package: auth
order: 15
description: Hash passwords with timing-safe stdlib PBKDF2, mint opaque SHA-256 session tokens, manage HttpOnly cookies, and enforce RBAC before request validation.
---

## Stdlib Cryptography, Zero Schema Lock-In

Cookie-based session authentication in Go often forces an awkward choice: pull in heavy external authentication frameworks that dictate your SQL tables, or ask developers and AI agents to hand-roll ~250 lines of password hashing, constant-time comparisons, token hashing, cookie clearing, and context keys in every project—inviting subtle bugs like unknown-email timing leaks or running `422` body validation before `401` session checks.

`github.com/codedbyshoe/bridge/auth` solves the cryptographic and HTTP transport ceremony in **100% Go standard library code** (`crypto/pbkdf2`, `crypto/rand`, `crypto/sha256`, `crypto/subtle`) while letting your `sqlc` queries own your `users` and `sessions` schema:

- **Single-Column Self-Describing Password Hashes**: Salted `PBKDF2-HMAC-SHA256` (`600,000` OWASP iterations) encoded as `"pbkdf2-sha256$<iterations>$<salt>$<key>"`.
- **Automatic Unknown-User Timing Protection**: Passing `""` as `encodedHash` to `auth.VerifyPassword` automatically runs a full dummy derivation so missing accounts cannot be enumerated by response latency.
- **Opaque Split Session Tokens**: `auth.NewToken()` pairs a 256-bit `Raw` cookie token with its 64-character `Hash` (`SHA-256` hex digest) so raw session credentials never touch your database.
- **Generic `httpx` Session & Role Guards**: `auth.SessionGuard[P]` and `auth.Require[P]` plug straight into any application `User` struct and execute *before* parameter binding and JSON validation.

## Password Hashing & Timing-Safe Verification

Store password hashes in a single `TEXT NOT NULL` column (`password_hash`) using `auth.HashPassword`:

```go title="Hashing a Password on Sign-Up or Seed"
passwordHash, err := auth.HashPassword(in.Body.Password)
if err != nil {
	// Returns auth.ErrInvalidPassword if empty or > 1024 bytes
	return nil, httpx.BadRequest(err.Error())
}
```

### Preventing Email-Enumeration Timing Side Channels

A classic login vulnerability occurs when `GetUserByEmail` returns `sql.ErrNoRows` and the handler returns `401 Unauthorized` immediately (`< 0.5ms`), whereas a valid email runs 600,000 PBKDF2 iterations (`~30ms`). An attacker can probe thousands of addresses and tell which accounts exist purely from response latency.

`auth.VerifyPassword` eliminates this trap by construction: **when `encodedHash` is `""`, `VerifyPassword` automatically performs a full `600,000`-iteration PBKDF2 derivation against a lazily initialized process dummy key and returns `(false, nil)`**:

```go title="Unified Timing-Safe Login Verification"
var encodedHash string
user, err := h.queries.GetUserByEmail(ctx, email)
if err != nil && !db.IsNotFound(err) {
	return nil, httpx.InternalError(err)
}
if err == nil {
	encodedHash = user.PasswordHash
}

ok, err := auth.VerifyPassword(encodedHash, in.Body.Password)
if err != nil {
	return nil, httpx.InternalError(err)
}
if !ok {
	return nil, httpx.Unauthorized("invalid email or password")
}
```

> [!TIP]
> Seeding dozens of fixture users inside unit tests? Use `auth.HashPasswordWithIterations(pw, auth.MinPasswordIterations)` (`1,000` iterations) so test setup runs in under a millisecond while `auth.VerifyPassword` verifies both `1,000`-iteration test hashes and `600,000`-iteration production hashes seamlessly. When increasing work factors in future releases, call `auth.NeedsRehash(user.PasswordHash)` after a successful login to upgrade legacy hashes transparently.

## Opaque Session Tokens (`NewToken` & `HashToken`)

Never store raw session cookie values in your `sessions` table—if a database backup or read-only SQL snapshot is ever exposed, raw tokens would allow immediate session hijacking.

Instead, `auth.NewToken()` generates a 32-byte (`256`-bit) cryptographically random URL-safe `Raw` token for the browser cookie alongside its lowercase `SHA-256` hex `Hash` for database storage:

```sql title="internal/db/migrations/00001_create_auth.sql"
-- migrate:up
CREATE TABLE users (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    email TEXT NOT NULL UNIQUE,
    name TEXT NOT NULL,
    role TEXT NOT NULL CHECK (role IN ('operator', 'viewer')),
    password_hash TEXT NOT NULL
);

CREATE TABLE sessions (
    token_hash TEXT PRIMARY KEY,
    user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    expires_at TEXT NOT NULL,
    created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
);

CREATE INDEX idx_sessions_user_id ON sessions (user_id);
```

## Managing HttpOnly Cookies (`SessionCookie`)

Configure an immutable `auth.SessionCookie` once when wiring your routes. Its `Issue` and `Clear` methods return standard `*http.Cookie` values that plug directly into `httpx` `Output` structs—no manual `http.SetCookie` calls or mismatched `Clear` attributes required:

```go title="Login & Logout Handlers"
type LoginOutput struct {
	Session *http.Cookie
	Body    UserDTO
}

type LogoutOutput struct {
	Session *http.Cookie
}

func (h *Handler) login(ctx context.Context, in *LoginInput) (*LoginOutput, error) {
	// ... verify email & password via auth.VerifyPassword ...

	tok, err := auth.NewToken()
	if err != nil {
		return nil, httpx.InternalError(err)
	}

	expiresAt := time.Now().UTC().Add(h.cookie.TTL())
	if err := h.queries.CreateSession(ctx, dbgen.CreateSessionParams{
		TokenHash: tok.Hash, // Persist only the SHA-256 digest
		UserID:    user.ID,
		ExpiresAt: expiresAt.Format(time.RFC3339),
	}); err != nil {
		return nil, httpx.InternalError(err)
	}

	return &LoginOutput{
		Session: h.cookie.Issue(tok.Raw, expiresAt), // Send raw token in HttpOnly cookie
		Body:    toUserDTO(user),
	}, nil
}

func (h *Handler) logout(ctx context.Context, _ *httpx.Empty) (*LogoutOutput, error) {
	if tokenHash, ok := h.cookie.ReadHash(httpx.RequestFromContext(ctx)); ok {
		_ = h.queries.DeleteSession(ctx, tokenHash)
	}
	return &LogoutOutput{
		Session: h.cookie.Clear(), // Matching Name, Path, Domain, Secure, SameSite + MaxAge=-1
	}, nil
}
```

> [!NOTE]
> Running multiple different apps simultaneously on `http://localhost:8081`, `http://localhost:8082`, etc. during local development? Browser cookies are scoped by hostname (`localhost`), **not** by port (RFC 6265 §8.5). Give each app a distinct `CookieConfig.Name` (such as `"gatehouse_session"`) or open apps on `http://app1.localhost:8081` and `http://app2.localhost:8082` so local sessions never overwrite one another.

## Protecting Routes & Roles (`SessionGuard` & `Require`)

Attach `auth.SessionGuard` to a route group to authenticate incoming requests and populate your typed user/principal in `ctx`, and layer `auth.Require` on state-changing routes that demand elevated roles or permissions:

```go title="internal/routes/routes.go"
cookie := auth.NewSessionCookie(auth.CookieConfig{
	Name:   "gatehouse_session",
	TTL:    24 * time.Hour,
	Secure: deps.SecureCookies, // true in production over HTTPS
})

requireAuth := auth.SessionGuard(cookie, func(ctx context.Context, tokenHash string) (UserDTO, error) {
	row, err := deps.Queries.GetActiveSessionUser(ctx, dbgen.GetActiveSessionUserParams{
		TokenHash: tokenHash,
		Now:       time.Now().UTC().Format(time.RFC3339),
	})
	if err != nil {
		// sql.ErrNoRows (or auth.ErrUnauthenticated) -> 401 Unauthorized
		// Unexpected DB errors -> logged via Router slog + safe 500 response
		return UserDTO{}, err
	}
	return toUserDTO(row), nil
})

requireOperator := auth.Require("operator role required", func(u UserDTO) bool {
	return u.Role == RoleOperator
})

api := r.Group("/api/v1")
api.Post("/auth/login", h.login)

authed := api.Group("", requireAuth)
authed.Get("/auth/me", h.me)
authed.Post("/auth/logout", h.logout)
authed.Get("/flags", h.listFlags)
authed.Post("/flags", h.createFlag, httpx.WithMiddleware(requireOperator))
```

Inside any handler mounted behind `requireAuth`, retrieve your typed principal with `auth.MustPrincipal[UserDTO](ctx)` (or `user, ok := auth.PrincipalFromContext[UserDTO](ctx)` on optional-auth routes):

```go title="Reading the Authenticated Principal"
func (h *Handler) me(ctx context.Context, _ *httpx.Empty) (*MeOutput, error) {
	user := auth.MustPrincipal[UserDTO](ctx)
	return &MeOutput{Body: user}, nil
}
```

> [!IMPORTANT]
> Because `SessionGuard` and `Require` build on `httpx.Guard`, authentication (`401`) and authorization (`403`) checks always execute **before** `httpx` reads or validates request bodies—ensuring unauthenticated callers and low-privilege viewers never trigger or observe `400`/`422` schema validation errors on protected mutations.

## Pairing with `middleware.CSRF`

Cookie-authenticated browser sessions should always pair `bridge/auth` with `middleware.CSRF`:

- **Zero-Token Default**: `r.Use(middleware.CSRF())` enforces `Sec-Fetch-Site` and `Origin` checks across all state-changing verbs with zero frontend configuration.
- **Defense-in-Depth Double-Submit Cookie**: Configure `middleware.CSRF(middleware.CSRFConfig{CookieName: "csrf_token", CookieSecure: deps.SecureCookies})` on the router and `createApiClient({ csrfCookie: "csrf_token" })` on the generated `tsgen` client to automatically synchronize `X-CSRF-Token` headers across every `POST`, `PUT`, `PATCH`, and `DELETE` call.
