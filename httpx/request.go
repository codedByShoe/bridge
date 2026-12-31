package httpx

import (
	"context"
	"net/http"
)

type requestContextKey struct{}

func withRequest(ctx context.Context, req *http.Request) context.Context {
	return context.WithValue(ctx, requestContextKey{}, req)
}

// RequestFromContext retrieves the underlying *http.Request from a handler's context.
// It returns nil if ctx did not originate from an httpx Router.
func RequestFromContext(ctx context.Context) *http.Request {
	if ctx == nil {
		return nil
	}
	req, _ := ctx.Value(requestContextKey{}).(*http.Request)
	return req
}

// Pagination provides reusable 1-based page and per_page query parameters.
// Embed it in any Input struct; in Go 1.27, Page and PerPage can be set directly
// as promoted keys in composite literals.
type Pagination struct {
	Page    int `query:"page" default:"1"`
	PerPage int `query:"per_page" default:"20"`
}

// Validate enforces positive pagination bounds (page >= 1, 1 <= per_page <= 100).
func (p Pagination) Validate(v *Validator) {
	v.Check(p.Page >= 1, "query.page", "must be at least 1")
	v.Check(p.PerPage >= 1 && p.PerPage <= 100, "query.per_page", "must be between 1 and 100")
}

// Limit returns the SQL LIMIT value (defaulting to 20 if PerPage <= 0).
func (p Pagination) Limit() int {
	if p.PerPage <= 0 {
		return 20
	}
	return p.PerPage
}

// Offset returns the 0-based SQL OFFSET value corresponding to Page and PerPage.
func (p Pagination) Offset() int {
	page := max(p.Page, 1)
	return (page - 1) * p.Limit()
}
