package auth

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strings"

	"github.com/codedbyshoe/bridge/httpx"
)

// ErrUnauthenticated signals from a ResolveSessionFunc that a session token is
// unknown, expired, or revoked (mapped to 401 Unauthorized alongside sql.ErrNoRows).
var ErrUnauthenticated = errors.New("auth: unauthenticated")

// ResolveSessionFunc looks up an active session by its 64-character SHA-256 tokenHash
// and returns the authenticated principal P.
// Returning sql.ErrNoRows or ErrUnauthenticated produces a 401 Unauthorized response;
// returning an *httpx.Error preserves that error; any other error logs a 500 fault.
type ResolveSessionFunc[P any] func(ctx context.Context, tokenHash string) (P, error)

// WithPrincipal returns a derived context carrying the authenticated principal p.
func WithPrincipal[P any](ctx context.Context, p P) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, principalContextKey[P]{}, p)
}

// PrincipalFromContext retrieves the authenticated principal of type P from ctx.
func PrincipalFromContext[P any](ctx context.Context) (P, bool) {
	var zero P
	if ctx == nil {
		return zero, false
	}
	p, ok := ctx.Value(principalContextKey[P]{}).(P)
	return p, ok
}

// MustPrincipal retrieves the authenticated principal of type P from ctx, panicking
// if absent (intended for handlers mounted behind SessionGuard[P]).
func MustPrincipal[P any](ctx context.Context) P {
	p, ok := PrincipalFromContext[P](ctx)
	if !ok {
		panic("auth.MustPrincipal: no authenticated principal present in context")
	}
	return p
}

// SessionGuard returns an httpx.Middleware (built on httpx.Guard) that reads cookie
// from the incoming request, hashes the raw token via SHA-256, resolves the principal P,
// and attaches it to ctx before parameter binding and body validation execute.
func SessionGuard[P any](cookie SessionCookie, resolve ResolveSessionFunc[P]) httpx.Middleware {
	if resolve == nil {
		panic("auth.SessionGuard: nil ResolveSessionFunc")
	}
	return httpx.Guard(func(ctx context.Context, req *http.Request) (context.Context, error) {
		tokenHash, ok := cookie.ReadHash(req)
		if !ok {
			return nil, httpx.Unauthorized("authentication required")
		}
		principal, err := resolve(ctx, tokenHash)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) || errors.Is(err, ErrUnauthenticated) {
				return nil, httpx.Unauthorized("session expired or invalid")
			}
			if httpErr, ok := errors.AsType[*httpx.Error](err); ok && httpErr != nil {
				return nil, httpErr
			}
			return nil, httpx.InternalError(err)
		}
		return WithPrincipal(ctx, principal), nil
	})
}

// Require returns an httpx.Middleware (built on httpx.Guard) that ensures an
// authenticated principal P is present in ctx and satisfies allow(p), returning
// 401 Unauthorized if no principal is in ctx or 403 Forbidden (with detail) when
// allow(p) returns false.
func Require[P any](detail string, allow func(p P) bool) httpx.Middleware {
	if allow == nil {
		panic("auth.Require: nil allow predicate")
	}
	msg := strings.TrimSpace(detail)
	if msg == "" {
		msg = "insufficient permissions"
	}
	return httpx.Guard(func(ctx context.Context, req *http.Request) (context.Context, error) {
		principal, ok := PrincipalFromContext[P](ctx)
		if !ok {
			return nil, httpx.Unauthorized("authentication required")
		}
		if !allow(principal) {
			return nil, httpx.Forbidden(msg)
		}
		return ctx, nil
	})
}

type principalContextKey[P any] struct{}
