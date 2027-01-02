package httpx

import (
	"context"
	"net/http"
)

// GuardFunc inspects an incoming request before parameter binding or JSON body decoding.
// It returns an updated context (for example, carrying an authenticated user or session)
// or an error (such as Unauthorized or Forbidden) to short-circuit the request.
type GuardFunc func(ctx context.Context, req *http.Request) (context.Context, error)

// Guard adapts fn into a standard Middleware. When executed inside a Router,
// returned errors automatically honor WithErrorMapper, log 5xx causes via WithLogger,
// and serialize with the router's JSON options; outside a Router, it falls back to WriteError.
func Guard(fn GuardFunc) Middleware {
	if fn == nil {
		panic("httpx.Guard: nil GuardFunc")
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			req = attachRequest(req)
			ctx := req.Context()
			nextCtx, err := fn(ctx, req)
			if err != nil {
				if r := routerFromContext(ctx); r != nil {
					r.handleError(ctx, w, req, err)
					return
				}
				WriteError(w, req, err)
				return
			}
			if nextCtx != nil && nextCtx != ctx {
				req = attachRequest(req.WithContext(nextCtx))
			}
			next.ServeHTTP(w, req)
		})
	}
}

type routerContextKey struct{}

func withRouter(ctx context.Context, r *Router) context.Context {
	return context.WithValue(ctx, routerContextKey{}, r)
}

func routerFromContext(ctx context.Context) *Router {
	if ctx == nil {
		return nil
	}
	r, _ := ctx.Value(routerContextKey{}).(*Router)
	return r
}
