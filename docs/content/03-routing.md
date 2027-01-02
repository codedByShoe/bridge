---
slug: routing
title: Routing
section: The Basics
package: httpx
order: 3
description: Register typed handlers, organize prefix groups, layer standard net/http middleware, and inspect route metadata.
---

## Creating a Router

Create a router with `httpx.New()`. Every `*httpx.Router` implements standard `http.Handler`, so it plugs directly into `http.Server`, `httptest.NewServer`, or any standard Go HTTP middleware:

```go title="internal/http/router.go"
package httpapi

import (
	"log/slog"

	"github.com/codedbyshoe/bridge/httpx"
)

func NewRouter(logger *slog.Logger) *httpx.Router {
	r := httpx.New(
		httpx.WithLogger(logger),
		httpx.WithMaxBodyBytes(2 << 20), // 2 MiB default limit
	)

	return r
}
```

### Router Options

| Option | Default | Description |
| :--- | :--- | :--- |
| `WithLogger(*slog.Logger)` | `slog.Default()` | Structured logger used when a handler returns a `5xx` error. |
| `WithMaxBodyBytes(int64)` | `1 MiB` (`DefaultMaxBodyBytes`) | Maximum allowed request body size in bytes (`<= 0` disables limit). |
| `WithErrorMapper(ErrorMapper)` | `nil` | Centralized hook mapping domain/database errors to `*httpx.Error`. |
| `WithAllowUnknownFields()` | Disabled (strict) | Permits unknown JSON object keys when unmarshaling request `Body` fields. |
| `WithJSONOptions(...json.Options)` | `RejectUnknownMembers(true)` | Appends custom `encoding/json/v2` marshal/unmarshal options. |

## Typed Route Methods

`Router` and `Group` expose typed HTTP verb methods directly on the receiver—with full Go compiler type inference for `In` and `Out`:

```go title="Typed Registration"
r := httpx.New()

r.Get("/health", checkHealth)
r.Post("/users", createUser)
r.Get("/users/{id}", getUser)
r.Put("/users/{id}", replaceUser)
r.Patch("/users/{id}", updateUser)
r.Delete("/users/{id}", deleteUser)

// Arbitrary HTTP verbs (e.g., OPTIONS, PROPFIND)
r.Method("OPTIONS", "/users", describeUsersOptions)
```

Every typed handler shares one signature:

```go
type Handler[In, Out any] func(ctx context.Context, in *In) (*Out, error)
```

When an endpoint accepts no parameters or returns no payload, use `httpx.Empty`:

```go title="Zero-Input & Zero-Output Handlers"
type HealthOutput struct {
	Body struct {
		Status string `json:"status"`
	}
}

func checkHealth(ctx context.Context, _ *httpx.Empty) (*HealthOutput, error) {
	out := &HealthOutput{}
	out.Body.Status = "ok"
	return out, nil
}

func deleteUser(ctx context.Context, in *DeleteUserInput) (*httpx.Empty, error) {
	// Returning (nil, nil) or (&httpx.Empty{}, nil) automatically responds with 204 No Content
	return nil, nil
}
```

> [!NOTE]
> Following `net/http.ServeMux` semantics, registering a `GET` route automatically serves `HEAD` requests as well—preserving status codes and response headers while omitting response body bytes.

## Exact Root Matching & Wildcards

One of the most common footguns in standard `net/http.ServeMux` is registering `"GET /"` expecting an exact match for the homepage, only to discover `"/"` acts as a subtree catch-all matching every unknown URL in your app.

`httpx` eliminates this trap on typed routes:

- `r.Get("/", homeHandler)` automatically normalizes to `"GET /{$}"` on the underlying `ServeMux`, matching **only** `GET /`. Unknown URLs cleanly return an RFC 9457 `404 Not Found` JSON response.
- Within a group such as `users := r.Group("/api/v1/users")`, registering `users.Get("/", listUsers)` or `users.Get("", listUsers)` normalizes cleanly to `GET /api/v1/users` without unintended trailing-slash redirects.
- When you *do* want a multi-segment catch-all wildcard, declare it explicitly using Go's `{name...}` syntax:

```go title="Path Wildcards"
// Single path segment wildcard
r.Get("/projects/{projectID}/issues/{issueNumber}", getIssue)

// Multi-segment remainder wildcard
r.Get("/files/{filepath...}", downloadFile)
```

## Route Groups

Use `Group` to organize endpoints under a shared path prefix and middleware stack. Groups can be nested to any depth:

```go title="Nested Route Groups"
r := httpx.New()

api := r.Group("/api/v1")

// Public auth routes: /api/v1/auth/...
auth := api.Group("/auth")
auth.Post("/login", login)

// Protected routes: /api/v1/projects/...
projects := api.Group("/projects", requireAuthMiddleware)
projects.Get("/", listProjects)          // Matches GET /api/v1/projects
projects.Post("/", createProject)        // Matches POST /api/v1/projects
projects.Get("/{id}", getProject)        // Matches GET /api/v1/projects/{id}
```

Leading and trailing slashes in group prefixes are normalized automatically—`r.Group("api/v1/")` and `r.Group("/api/v1")` behave identically.

## Middleware

`httpx` uses the standard Go middleware signature:

```go
type Middleware func(http.Handler) http.Handler
```

Any third-party or stdlib middleware written for `net/http` works without adapters. You can attach middleware at three levels—router-wide, group-scoped, or per-route—and they execute in natural outer-to-inner order:

```go title="Middleware Execution Order"
r := httpx.New()
r.Use(requestIDMiddleware, accessLogMiddleware) // 1st & 2nd (also runs on 404 / 405)

admin := r.Group("/admin", requireAdminMiddleware) // 3rd
admin.Post(
	"/reindex",
	triggerReindex,
	httpx.WithMiddleware(rateLimitMiddleware), // 4th (closest to handler)
)
```

### Auth & Pre-Condition Guards (`httpx.Guard`)

Standard `net/http` middleware has no return value, which ordinarily forces authentication and role-check middlewares to either write raw JSON errors by hand or move auth checks inside handler bodies (where they execute *after* `400`/`422` body decoding and validation).

`httpx.Guard` adapts an error-returning `(context.Context, error)` function directly into a standard `httpx.Middleware` that runs **before** parameter binding and JSON decoding—while honoring your router's `WithErrorMapper`, `WithLogger` (for `5xx` faults), and RFC 9457 error formatting:

```go title="Session & RBAC Guards"
requireAuth := httpx.Guard(func(ctx context.Context, req *http.Request) (context.Context, error) {
	user, err := authSvc.Authenticate(ctx, req)
	if err != nil {
		return nil, httpx.Unauthorized("sign in required")
	}
	return WithUser(ctx, user), nil
})

requireOperator := httpx.Guard(func(ctx context.Context, req *http.Request) (context.Context, error) {
	if UserFromContext(ctx).Role != RoleOperator {
		return nil, httpx.Forbidden("operator role required")
	}
	return ctx, nil
})

api := r.Group("/api/v1", requireAuth)
api.Get("/flags", h.listFlags)
api.Post("/flags", h.createFlag, httpx.WithMiddleware(requireOperator))
```

### Per-Route Options

In addition to `WithMiddleware`, individual routes can customize limits, status codes, and codegen operation IDs:

```go title="Per-Route Configuration"
api.Post(
	"/imports",
	uploadDataset,
	httpx.WithRouteMaxBodyBytes(25 << 20),       // 25 MiB limit for this route only
	httpx.WithDefaultStatus(http.StatusAccepted), // 202 Accepted default status
	httpx.WithOperationID("importDataset"),       // Explicit name for tsgen client
)
```

## Raw `net/http` Escape Hatches

When you need direct access to `http.ResponseWriter` and `*http.Request`—for example, mounting a legacy `http.Handler`, WebSocket upgrader, or `http.FileServer`—use `Handle` or `HandleFunc` on either `*Router` or `*Group`:

```go title="Mounting Standard net/http Handlers"
api := r.Group("/api/v1", authMiddleware)

// Inherits the "/api/v1" prefix and authMiddleware!
api.HandleFunc("GET /metrics", func(w http.ResponseWriter, req *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("ok\n"))
})
```

> [!IMPORTANT]
> Unlike typed methods, `Handle` and `HandleFunc` preserve trailing slashes as-is so subtree handlers like `r.Handle("/static/", http.StripPrefix("/static/", fileServer))` retain exact `http.ServeMux` behavior.

## Route Introspection

Every typed route registered on a `Router` (or any of its `Group`s) is recorded in registration order and accessible via `r.Routes() []httpx.RouteInfo`.

Each `RouteInfo` includes the HTTP method, normalized pattern, `OperationID`, parameter descriptors (`[]ParamInfo`), `InputType`, `OutputType`, `RequestBody`, `ResponseBody`, and `DefaultStatus`.

```go title="Inspecting Registered Routes"
for _, route := range r.Routes() {
	fmt.Printf("%-6s %-28s op=%s status=%d\n",
		route.Method, route.Pattern, route.OperationID, route.DefaultStatus)
}
```

When `WithOperationID` is omitted, `httpx` automatically derives a clean `lowerCamelCase` `OperationID` from named handler functions or method values (for example, `(*UserHandler).GetByID` becomes `"getByID"`), falling back to method + path (such as `"getApiV1UsersById"`) for anonymous inline functions. This metadata directly powers Phase 5's zero-dependency TypeScript generator (`tsgen`).
