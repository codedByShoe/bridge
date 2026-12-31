// Package httpx provides a typed, zero-dependency wrapper around Go 1.27's
// standard [net/http] router, designed for human readability and consistent
// AI-agent code generation.
//
// # Overview
//
// Every typed endpoint in httpx uses a single canonical signature:
//
//	func(ctx context.Context, in *Input) (*Output, error)
//
// Using Go 1.27 generic methods, routes are registered directly on [*Router]
// and [*Group] without router-adapter wrappers or passing the router as a
// function argument:
//
//	r := httpx.New()
//	r.Get("/users/{id}", getUser)
//
//	api := r.Group("/api/v1", authMiddleware)
//	api.Post("/users", createUser)
//
// # Input Structs
//
// Input structs declaratively bind parameters from the incoming [*http.Request]
// using struct tags and special fields:
//
//   - path:"name"     — bound from {name} or {name...} path wildcards (verified at startup)
//   - query:"name"    — bound from URL query values (scalars, *T pointers, []T slices)
//   - header:"Name"   — bound from HTTP request headers (scalars, *T pointers, []T slices)
//   - cookie:"name"   — bound from HTTP cookies (string, *string, *http.Cookie, TextUnmarshaler)
//   - default:"val"   — fallback value when query, header, or cookie is omitted (checked at startup)
//   - required:"true" — marks a query, header, or cookie parameter as mandatory
//   - Body T          — JSON request body decoded via encoding/json/v2 (optional when *T)
//   - RawBody []byte  — raw bounded request body bytes (for webhook HMAC verification)
//
// All reflection work is precompiled once when routes are registered. Invalid
// tags, type mismatches, or path tags that do not match route wildcards panic
// immediately at startup.
//
// # Validation
//
// Instead of reflection struct-tag DSLs, input structs (or Body structs)
// implement [Validatable] using plain, compiler-checked Go expressions:
//
//	func (in *CreateUserInput) Validate(v *httpx.Validator) {
//		v.Check(in.Body.Email != "", "body.email", "email is required")
//		v.Check(strings.Contains(in.Body.Email, "@"), "body.email", "must be a valid email")
//	}
//
// Failed validation short-circuits before the handler runs and writes a 422
// Unprocessable Entity response in RFC 9457 Problem Details format.
//
// # Output Structs
//
// Output structs declaratively describe HTTP responses:
//
//   - Status int                      — overrides the HTTP status code (defaults to 200 with Body, 204 without)
//   - header:"Header-Name"            — sets response header(s)
//   - Cookie *http.Cookie             — writes a Set-Cookie header via [http.SetCookie]
//   - Cookies []*http.Cookie          — writes multiple Set-Cookie headers
//   - Body T                          — serialized via encoding/json/v2 (or raw []byte, string, io.Reader)
//   - Stream func(http.ResponseWriter) error — streaming escape hatch (e.g., SSE)
//
// Use [Empty] for handlers that take no input or return no response body.
//
// # Errors
//
// All errors render as RFC 9457 Problem Details (application/problem+json).
// Return typed problems with constructors such as [BadRequest], [Unauthorized],
// [Forbidden], [NotFound], [Conflict], or [UnprocessableEntity]. Unexpected
// non-Problem errors are logged with [log/slog] and returned as safe 500
// responses without leaking internal error details to clients.
package httpx
