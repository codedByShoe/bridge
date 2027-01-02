package httpx

import (
	"context"
	"net/http"
)

// RequestFromContext retrieves the underlying *http.Request from a handler's
// or middleware's context. It returns nil if ctx did not originate from an httpx Router.
func RequestFromContext(ctx context.Context) *http.Request {
	if ctx == nil {
		return nil
	}
	if holder, ok := ctx.Value(requestContextKey{}).(*requestHolder); ok && holder != nil {
		return holder.req
	}
	return nil
}

// Default pagination limits applied by [Pagination].
const (
	DefaultPerPage    = 20
	DefaultMaxPerPage = 500
	MaxPage           = 1_000_000
)

// Pagination provides reusable 1-based page and per_page query parameters.
// Embed it in any Input struct; Page and PerPage can be set directly as promoted
// keys in composite literals.
type Pagination struct {
	Page    int `query:"page" default:"1"`
	PerPage int `query:"per_page" default:"20"`
}

// Validate enforces positive pagination bounds (1 <= page <= MaxPage,
// 1 <= per_page <= DefaultMaxPerPage). It is a no-op if [Pagination.ValidateMax]
// has already validated pagination on v.
func (p Pagination) Validate(v *Validator) {
	if v != nil && v.paginationValidated {
		return
	}
	p.ValidateMax(v, DefaultMaxPerPage)
}

// ValidateMax enforces pagination bounds using a custom upper bound for per_page.
func (p Pagination) ValidateMax(v *Validator, maxPerPage int) {
	if v == nil {
		return
	}
	v.paginationValidated = true
	if maxPerPage <= 0 {
		maxPerPage = DefaultMaxPerPage
	}
	v.Checkf(p.Page >= 1 && p.Page <= MaxPage, "query.page", "must be between 1 and %d", MaxPage)
	v.Checkf(p.PerPage >= 1 && p.PerPage <= maxPerPage, "query.per_page", "must be between 1 and %d", maxPerPage)
}

// Limit returns the SQL LIMIT value (defaulting to DefaultPerPage if PerPage <= 0).
func (p Pagination) Limit() int {
	if p.PerPage <= 0 {
		return DefaultPerPage
	}
	return p.PerPage
}

// Limit64 returns [Pagination.Limit] as an int64 for direct use with sqlc parameter structs.
func (p Pagination) Limit64() int64 {
	return int64(p.Limit())
}

// Offset returns the 0-based SQL OFFSET value corresponding to Page and PerPage.
func (p Pagination) Offset() int {
	page := min(max(p.Page, 1), MaxPage)
	return (page - 1) * p.Limit()
}

// Offset64 returns [Pagination.Offset] as an int64 for direct use with sqlc parameter structs.
func (p Pagination) Offset64() int64 {
	page := int64(min(max(p.Page, 1), MaxPage))
	return (page - 1) * p.Limit64()
}

// TotalPages computes the total number of pages for total matching items
// (returning 0 when total <= 0).
func (p Pagination) TotalPages(total int64) int {
	if total <= 0 {
		return 0
	}
	limit := p.Limit64()
	return int((total + limit - 1) / limit)
}

type requestContextKey struct{}

type requestHolder struct {
	req *http.Request
}

func attachRequest(req *http.Request) *http.Request {
	if RequestFromContext(req.Context()) == req {
		return req
	}
	holder := &requestHolder{}
	cloned := req.WithContext(context.WithValue(req.Context(), requestContextKey{}, holder))
	holder.req = cloned
	return cloned
}

func attachRequestAndRouter(req *http.Request, r *Router) *http.Request {
	holder := &requestHolder{}
	ctx := withRouter(context.WithValue(req.Context(), requestContextKey{}, holder), r)
	cloned := req.WithContext(ctx)
	holder.req = cloned
	return cloned
}
