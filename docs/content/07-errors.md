---
slug: errors
title: Error Handling
section: The Basics
package: httpx
order: 7
description: Return consistent structured HTTP errors across every endpoint while keeping internal server causes safely masked and logged.
---

## Structured HTTP Errors

Inconsistent error payloads are one of the fastest ways a web API becomes painful for both frontend engineers and AI coding agents. `httpx` standardizes **every** error response—from `400` parameter errors and `422` validation failures to `404` missing routes, `405` method mismatches, and `500` unexpected faults—around `*httpx.Error`, serialized in the standard RFC 9457 JSON wire format (`Content-Type: application/problem+json`):

```json title="HTTP/1.1 409 Conflict (application/problem+json)"
{
  "title": "Conflict",
  "status": 409,
  "detail": "a workspace with slug \"acme\" already exists"
}
```

Every `*httpx.Error` implements Go's `error` interface and `Unwrap() error`:

```go title="httpx.Error Structure"
type Error struct {
	Type     string       `json:"type,omitzero"`
	Title    string       `json:"title"`
	Status   int          `json:"status"`
	Detail   string       `json:"detail,omitzero"`
	Instance string       `json:"instance,omitzero"`
	Errors   []FieldError `json:"errors,omitzero"`
	Cause    error        `json:"-"` // Logged server-side, NEVER serialized to JSON
}
```

## Built-In Error Constructors

Inside any typed handler, return a `*httpx.Error` directly as your `error` value:

```go title="Returning Typed HTTP Errors"
func getProject(ctx context.Context, in *GetProjectInput) (*GetProjectOutput, error) {
	project, err := queries.GetProject(ctx, in.ID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, httpx.NotFound("project not found")
	}
	if err != nil {
		return nil, err
	}

	if !project.VisibleTo(ctx) {
		return nil, httpx.Forbidden("you do not have access to this project")
	}

	return &GetProjectOutput{Body: project}, nil
}
```

`httpx` provides constructors for common HTTP error statuses:

| Constructor | Status | Typical Use Case |
| :--- | :--- | :--- |
| `httpx.BadRequest(detail)` | `400` | Malformed parameters, invalid cursors, unreadable payloads |
| `httpx.Unauthorized(detail)` | `401` | Missing, expired, or invalid authentication credentials |
| `httpx.Forbidden(detail)` | `403` | Authenticated caller lacks permission for the resource |
| `httpx.NotFound(detail)` | `404` | Requested entity or route does not exist |
| `httpx.MethodNotAllowed(detail)` | `405` | HTTP verb not supported for the matched URL |
| `httpx.Conflict(detail)` | `409` | Unique constraint conflict or optimistic-lock mismatch |
| `httpx.ContentTooLarge(detail)` | `413` | Request payload exceeds `MaxBytesReader` limit |
| `httpx.UnsupportedMediaType(detail)` | `415` | Non-JSON `Content-Type` sent to a JSON `Body` endpoint |
| `httpx.UnprocessableEntity(detail, errs...)` | `422` | Semantic domain validation failures with `FieldError` items |
| `httpx.TooManyRequests(detail)` | `429` | Rate limit or quota exceeded |
| `httpx.InternalError(cause)` | `500` | Unexpected fault (preserves `cause` for logs, hides detail in JSON) |
| `httpx.NewError(status, detail)` | `400..599` | Any other HTTP error status code |

## Immutable Fluent Enrichment

You can attach internal error causes, custom type URIs, instance identifiers, or field errors using fluent builder methods:

```go title="Concurrency-Safe Sentinel Errors"
var ErrQuotaExceeded = httpx.TooManyRequests("monthly API quota exceeded").
	WithType("https://docs.example.com/errors/quota-exceeded")

func runJob(ctx context.Context, in *RunJobInput) (*RunJobOutput, error) {
	if err := limiter.Allow(ctx); err != nil {
		// Safe: WithCause clones ErrQuotaExceeded without mutating the shared package variable!
		return nil, ErrQuotaExceeded.WithCause(err).WithInstance("/jobs")
	}
	// ...
}
```

> [!IMPORTANT]
> `WithCause`, `WithErrors`, `WithType`, and `WithInstance` always return a **shallow copy** of the receiver. Declaring package-level sentinel `*httpx.Error` variables and enriching them concurrently across goroutines is 100% race-free.

## Centralized Domain Error Mapping

Repeating `if errors.Is(err, sql.ErrNoRows)` in every single handler adds unnecessary noise. Configure `httpx.WithErrorMapper` once when constructing your router to translate repository and domain errors across your entire application:

```go title="Centralized Domain-to-HTTP Error Mapper"
r := httpx.New(
	httpx.WithErrorMapper(func(ctx context.Context, err error) *httpx.Error {
		switch {
		case errors.Is(err, sql.ErrNoRows):
			return httpx.NotFound("requested record was not found")
		case errors.Is(err, domain.ErrEmailTaken):
			return httpx.Conflict("that email address is already in use")
		case errors.Is(err, domain.ErrPermissionDenied):
			return httpx.Forbidden("insufficient permissions")
		default:
			return nil // Fall back to errors.AsType[*httpx.Error] or safe 500 InternalError
		}
	}),
)
```

With an `ErrorMapper` in place, handlers become remarkably concise:

```go
func getUser(ctx context.Context, in *GetUserInput) (*GetUserOutput, error) {
	user, err := queries.GetUser(ctx, in.ID)
	if err != nil {
		return nil, err // sql.ErrNoRows -> 404, unexpected DB fault -> logged 500!
	}
	return &GetUserOutput{Body: user}, nil
}
```

## Safe `500` Masking & `slog` Logging

Whenever a handler returns an unmapped non-`*httpx.Error` error (or an `*httpx.Error` with status `500..599`):

1. `httpx` logs the underlying `Cause` using `logger.ErrorContext(ctx, "http server error", ...)` including `method`, `path`, `status`, and `err`.
2. When an unmapped error is converted via `InternalError(err)`, the JSON response sent to the client contains **only** `{"title":"Internal Server Error","status":500}`—guaranteeing database connection strings, SQL constraint names, and internal file paths never leak to external callers.
3. Client errors (`400..499`) are **not** logged as server errors, keeping error logs focused on actionable server faults.

## Writing Errors from Raw Middleware (`httpx.WriteError`)

For authentication and RBAC middlewares, prefer `httpx.Guard(...)` so returned errors automatically flow through your router's `ErrorMapper` and `slog` logger. When writing a low-level `func(http.Handler) http.Handler` or raw `http.Handler` directly, call `httpx.WriteError(w, req, err)` to render any `*httpx.Error` (or mask unexpected errors as a safe `500`) in exact RFC 9457 `application/problem+json` format without duplicating JSON error serializers:

```go
httpx.WriteError(w, req, httpx.Unauthorized("invalid API key"))
```

## Automatic `404` & `405` JSON Error Responses

Standard `net/http.ServeMux` writes plain-text `"404 page not found\n"` and `"Method Not Allowed\n"` responses, forcing API clients and frontend `fetch` wrappers to special-case non-JSON error responses.

`httpx.Router` intercepts unmatched routes and method mismatches automatically:

- **Unmatched paths** respond with a `404 Not Found` `*httpx.Error` JSON payload (`httpx.ErrorMediaType`).
- **Disallowed HTTP methods** on a valid route respond with a `405 Method Not Allowed` `*httpx.Error` JSON payload **while preserving `ServeMux`'s exact `Allow` response header** (for example, `Allow: DELETE, GET, HEAD`).
- Router-level middleware registered via `r.Use(...)` still executes on both `404` and `405` responses, so CORS, request IDs, and access logs behave uniformly across every HTTP request.
