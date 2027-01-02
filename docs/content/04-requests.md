---
slug: requests
title: Requests & Input Binding
section: The Basics
package: httpx
order: 4
description: Bind path wildcards, query strings, headers, cookies, strict JSON v2 bodies, and raw webhook payloads into typed Go structs.
---

## Declarative Input Structs

In `httpx`, a handler never manually calls `req.URL.Query().Get(...)`, `strconv.Atoi(...)`, or `json.NewDecoder(req.Body)`. Instead, every endpoint declares an input struct describing its full HTTP contract in one place:

```go title="Declarative Request Binding"
type SearchArticlesInput struct {
	WorkspaceSlug string        `path:"workspace"`
	Query         string        `query:"q" required:"true"`
	Tags          []string      `query:"tag"`
	PublishedOnly bool          `query:"published" default:"true"`
	Timeout       time.Duration `query:"timeout" default:"3s"`
	IfNoneMatch   *string       `header:"If-None-Match"`
	SessionID     string        `cookie:"sid"`
}
```

All parameter errors across path, query, header, cookie, and JSON body sources are collected in a **single pass**. If a client sends three malformed query values at once, `httpx` reports all three field locations together in a `400 Bad Request` `*httpx.Error` response rather than forcing whack-a-mole retries.

## Supported Parameter Sources

| Struct Tag / Field | HTTP Source | Allowed Shapes |
| :--- | :--- | :--- |
| `path:"name"` | `req.PathValue("name")` | Scalars & `encoding.TextUnmarshaler` (always required) |
| `query:"name"` | URL query parameters | Scalars, optional `*T` pointers, repeated `[]T` slices |
| `header:"Header-Name"` | HTTP request headers | Scalars, optional `*T` pointers, multi-value `[]T` slices |
| `cookie:"name"` | HTTP cookies | Scalars, optional `*T` pointers, or `*http.Cookie` |
| `Body T` | JSON request body (`encoding/json/v2`) | Structs, slices, maps, or optional `*T` pointer |
| `RawBody []byte` | Raw request body bytes | `[]byte` (mutually exclusive with `Body`) |

### Supported Scalar Value Types

Every `path`, `query`, `header`, and `cookie` parameter (as well as `*T` pointer targets and `[]T` slice elements) supports:

- `string` and `bool` (`true`, `false`, `1`, `0`)
- Signed integers: `int`, `int8`, `int16`, `int32`, `int64`
- Unsigned integers: `uint`, `uint8`, `uint16`, `uint32`, `uint64`
- Floating-point numbers: `float32`, `float64`
- `time.Duration` (parsed via `time.ParseDuration`, e.g. `"250ms"`, `"5s"`)
- `time.Time` (RFC 3339 timestamps via `TextUnmarshaler`, e.g. `"2026-12-31T15:00:00Z"`)
- Any custom type implementing `encoding.TextUnmarshaler` (such as `netip.Addr`, `uuid.UUID`, or domain ID types)

```go title="Custom Domain ID with encoding.TextUnmarshaler"
type UserID string

func (id *UserID) UnmarshalText(b []byte) error {
	s := string(b)
	if !strings.HasPrefix(s, "usr_") {
		return errors.New("must begin with usr_")
	}
	*id = UserID(s)
	return nil
}

type GetUserInput struct {
	ID UserID `path:"id"` // Automatically parsed & validated during binding!
}
```

## Defaults, Optional Pointers & Required Tags

### Default Values

Attach a `default:"..."` tag to any `query`, `header`, or `cookie` field to populate a fallback value when the client omits the parameter:

```go title="Precompiled Default Literals"
type ListEventsInput struct {
	Sort   string   `query:"sort" default:"created_at"`
	Limit  int      `query:"limit" default:"25"`
	Levels []string `query:"level" default:"warn,error"` // Comma-separated slice defaults
}
```

> [!TIP]
> Default values are parsed and type-checked **once at route registration time**. Writing `default:"twenty"` on an `int` field panics immediately when your router initializes, never at request time.

### Optional Pointers vs. Zero Values

When you need to distinguish between *"the client omitted `archived`"* and *"the client explicitly passed `?archived=false`"*, use a pointer type (`*bool`, `*int`, `*string`, `*time.Time`):

- Omitted in request → `nil`
- Present in request → non-nil pointer to the parsed value

### Required Parameters

Path parameters (`path:"..."`) are always mandatory. To require a `query`, `header`, or `cookie` parameter before your handler runs, add `required:"true"`:

```go
type ExportReportInput struct {
	Format string `query:"format" required:"true"`
	APIKey string `header:"X-API-Key" required:"true"`
}
```

> [!WARNING]
> Combining `required:"true"` with `default:"..."` on the same field is contradictory and panics at route registration time.

## JSON Request Bodies (`encoding/json/v2`)

Declare a field named `Body` on your input struct to decode JSON payloads automatically using the standard `encoding/json/v2` engine:

```go title="Strict JSON Body Binding"
type UpdateProfileInput struct {
	UserID int64 `path:"id"`
	Body   struct {
		DisplayName string   `json:"display_name"`
		Bio         string   `json:"bio,omitzero"`
		Links       []string `json:"links"`
	}
}
```

`httpx` applies three protective guardrails to every `Body` endpoint out of the box:

1. **Strict Unknown-Field Rejection**: By default, `json.RejectUnknownMembers(true)` is enabled. If an agent or frontend client sends `{"displayName": "Ada"}` instead of `{"display_name": "Ada"}`, `httpx` immediately returns a `400 Bad Request` error pointing straight at `location: "body.displayName"` instead of silently discarding the field. (Use `httpx.WithAllowUnknownFields()` on `httpx.New(...)` if a service requires permissive decoding.)
2. **Media-Type Verification**: When a request includes a `Content-Type` header, it must be `application/json` (or a `+json` structured suffix); sending `text/plain` or `multipart/form-data` returns `415 Unsupported Media Type`. Omitting `Content-Type` entirely is permitted so lightweight `httptest.NewRequest` calls stay ergonomic.
3. **Bounded Memory**: Request bodies are capped by `http.MaxBytesReader` (1 MiB by default, configurable via `WithMaxBodyBytes` or `WithRouteMaxBodyBytes`), returning `413 Request Entity Too Large` if exceeded.

### Optional JSON Bodies

Non-pointer `Body` structs require a non-empty JSON payload. If an endpoint accepts an *optional* JSON body, make `Body` a pointer:

```go title="Optional Pointer Body"
type TriggerSyncInput struct {
	Body *struct {
		ForceFullSync bool `json:"force_full_sync"`
	}
}
```

When the request body is empty, `in.Body` remains `nil`.

### Tri-State `PATCH` Fields (`httpx.Patch[T]`)

In Go, an ordinary pointer field (`ExpiresAt *string`) cannot distinguish between *"the client omitted `expires_at` (`{}` — leave column unchanged)"* and *"the client explicitly sent `{"expires_at": null}` (clear the column)"*—both decode to `nil`.

Use `httpx.Patch[T]` for partial-update (`PATCH`) fields that need all three states without custom `UnmarshalJSON` boilerplate:

```go title="Tri-State Partial Updates with httpx.Patch[T]"
type UpdateFlagInput struct {
	ID   int64 `path:"id"`
	Body struct {
		Description *string             `json:"description,omitzero"`
		ExpiresAt   httpx.Patch[string] `json:"expires_at,omitzero"`
	}
}

func (h *Handler) updateFlag(ctx context.Context, in *UpdateFlagInput) (*UpdateFlagOutput, error) {
	existing, err := h.queries.GetFlag(ctx, in.ID)
	if err != nil {
		return nil, err
	}

	// Merge in one line: omitted keeps existing.ExpiresAt, null returns nil, value returns &Value
	nextExpiresAt := in.Body.ExpiresAt.Apply(existing.ExpiresAt)
	// Or inspect explicitly via in.Body.ExpiresAt.Set, .Null, .HasValue(), and .Value
	// ...
}
```

`tsgen` natively recognizes `httpx.Patch[T]` and emits `expires_at?: string | null` in TypeScript without generating wrapper interfaces.

## Raw Webhook Bodies (`RawBody`)

Webhook endpoints (such as Stripe or GitHub webhook receivers) require the exact, unmodified request bytes to verify HMAC signatures before parsing JSON. Declare `RawBody []byte` (optionally with `required:"true"`):

```go title="Webhook Signature Verification"
type StripeWebhookInput struct {
	Signature string `header:"Stripe-Signature" required:"true"`
	RawBody   []byte `required:"true"`
}

func handleStripeWebhook(ctx context.Context, in *StripeWebhookInput) (*httpx.Empty, error) {
	if !verifyHMAC(in.RawBody, in.Signature) {
		return nil, httpx.Unauthorized("invalid webhook signature")
	}
	// Safely unmarshal in.RawBody after verifying authenticity...
	return nil, nil
}
```

## Reusable Embedded Structs & `Pagination`

Anonymous embedded structs are flattened recursively during precompilation, making it effortless to share common query or header mixins across dozens of endpoints.

`httpx` ships with a built-in `httpx.Pagination` struct (`page` defaulting to `1`, `per_page` defaulting to `20`, validated between `1` and `500` by default or customized via `ValidateMax(v, max)`), complete with `Limit()`, `Limit64()`, `Offset()`, `Offset64()`, and `TotalPages(total)` helpers. Because promoted field keys are supported in composite literals, you can even construct embedded inputs flatly in tests:

```go title="Composing httpx.Pagination"
type ListUsersInput struct {
	httpx.Pagination
	Role string `query:"role" default:"member"`
}

func listUsers(ctx context.Context, in *ListUsersInput) (*ListUsersOutput, error) {
	// Ready for sqlc with zero int64 casts:
	rows, err := queries.ListUsers(ctx, db.ListUsersParams{
		Role:   in.Role,
		Limit:  in.Limit64(),
		Offset: in.Offset64(),
	})
	// ...
	// totalPages := in.TotalPages(totalCount)
}

// Promoted fields Page and PerPage work directly in struct literals:
testInput := &ListUsersInput{Page: 2, PerPage: 50, Role: "admin"}
```

## Accessing Transport Metadata

Whenever a typed handler—or any router, group, or route middleware—needs low-level transport metadata such as `RemoteAddr`, cookies, TLS peer certificates, or the raw `URL`, retrieve the underlying `*http.Request` from `ctx`:

```go
req := httpx.RequestFromContext(ctx)
clientAddr := req.RemoteAddr
```
