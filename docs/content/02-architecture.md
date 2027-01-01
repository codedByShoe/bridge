---
slug: architecture
title: Request Lifecycle & Architecture
section: Prologue
order: 2
description: Understand how a request flows through bridge, why reflection happens once at startup, and how the full-stack pieces connect.
---

## Lifecycle Overview

Knowing the exact sequence of steps that execute on every HTTP request removes guesswork when debugging or reviewing code. Because `httpx.Router` implements standard `http.Handler`, there is no hidden event loop or thread-local state—just a deterministic pipeline built directly on Go's `net/http.ServeMux`.

Every incoming request passes through seven well-defined stages:

1. **Router Middleware (`r.Use`)**: Outer middleware wraps the entire router—running on matched routes as well as `404 Not Found` and `405 Method Not Allowed` responses.
2. **Pattern Dispatch (`http.ServeMux`)**: Go's standard multiplexer matches the HTTP method, host, and wildcard path segments (`{id}`, `{path...}`). Unmatched routes or disallowed methods immediately render structured `*httpx.Error` JSON.
3. **Group & Route Middleware**: Scoped middlewares attached via `r.Group(prefix, mw...)` and `httpx.WithMiddleware(mw...)` execute from outermost to innermost.
4. **Body Size Enforcement**: Before reading a single byte of request payload, `httpx` wraps `req.Body` in `http.MaxBytesReader` (defaulting to `1 MiB`), rejecting oversized payloads with `413 Request Entity Too Large`.
5. **Precompiled Input Binding**: Path parameters, query values, headers, cookies, defaults, and `encoding/json/v2` bodies populate a freshly allocated `*In` struct. Any parse failure returns `400 Bad Request` with aggregated `FieldError` locations.
6. **Compiler-Checked Validation**: If `*In` or `in.Body` implements `httpx.Validatable`, its `Validate(v *httpx.Validator)` method runs. Recorded errors short-circuit with `422 Unprocessable Entity`.
7. **Typed Handler & Output Serialization**: Your `func(ctx, *In) (*Out, error)` executes. Returned errors map to `*httpx.Error` JSON responses (logging `5xx` errors via `log/slog`); successful `*Out` values serialize response headers, cookies, status codes, and buffered JSON or stream bodies.

## Registration-Time Precompilation

Many struct-binding routers scan struct tags via `reflect` on *every incoming HTTP request*, discovering mistyped tags only when a user hits that code path in production.

`httpx` takes the opposite approach: **all struct reflection is compiled once when `r.Get`, `r.Post`, or `group.Method` is called at startup.**

```go title="Fail-Fast Contract Verification"
type GetOrderInput struct {
	// Typo: route pattern uses {id}, not {order_id}
	OrderID int64 `path:"order_id"`
}

r := httpx.New()
// Panics immediately during startup / `go test`!
r.Get("/orders/{id}", getOrder)
```

At route registration time, `httpx` verifies:

- `In` and `Out` are struct value types (catching accidental double-pointer `Handler[*In, *Out]` mistakes).
- Every `path:"..."` tag matches an actual `{wildcard}` segment in the registered route pattern.
- Every `default:"..."` literal parses cleanly into the target field's Go type (`int`, `time.Duration`, `bool`, slices, or `encoding.TextUnmarshaler`).
- Contradictory tags (such as combining `required:"true"` with `default:"..."`, or declaring both `Body` and `RawBody`) are rejected immediately.

> [!TIP]
> Because route registration happens during router construction, a single two-line test that calls your application's `NewRouter()` constructor automatically validates every struct tag, wildcard match, and default literal across your entire API!

## Direct Unit Testing Without HTTP

Because handlers depend only on `context.Context` and a plain `*In` struct—not an `*http.Request` or custom framework context—you can test domain edge cases directly as ordinary Go function calls, or test the full HTTP transport layer with `net/http/httptest`:

```go title="internal/orders/handler_test.go"
// 1. Direct function test — zero HTTP ceremony
out, err := svc.GetOrder(t.Context(), &GetOrderInput{ID: 99})

// 2. Full HTTP transport test — verifies routing, middleware, binding, and JSON
rec := httptest.NewRecorder()
router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/orders/99", nil))
```

## Full-Stack Architecture

As you add database access and a user interface in later phases, `bridge` maintains strict, reviewable boundaries between each layer:

- **Data Layer (`bridge/db` + `sqlc`)**: SQL migrations live in embedded `.sql` files (`-- migrate:up` / `-- migrate:down`) that run via `db.Migrate` and double directly as your `sqlc` schema. Plain SQL queries generate type-safe Go repository methods without ORM magic.
- **Transport Layer (`httpx`)**: Typed handlers translate between HTTP `Input`/`Output` structs and `sqlc` queries, returning domain errors mapped cleanly to `*httpx.Error` responses.
- **Contract Bridge (`tsgen`)**: Because `httpx.Router` retains precompiled `RouteInfo` metadata for every registered endpoint, `tsgen` generates TypeScript interfaces and a typed `fetch` client directly from your Go types—no OpenAPI YAML pipeline required.
- **Frontend Layer (SvelteKit `adapter-static`)**: Public marketing pages prerender to real SEO-friendly `.html` files at build time (`export const prerender = true`), dynamic views run as a fast Svelte 5 SPA consuming the generated `tsgen` client, and the entire `build/` directory embeds into your single Go binary.
