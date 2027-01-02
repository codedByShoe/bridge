---
slug: responses
title: Responses
section: The Basics
package: httpx
order: 6
description: Return typed JSON payloads, custom HTTP status codes, headers, cookies, binary downloads, and Server-Sent Events streams.
---

## Declarative Output Structs

Just as input structs eliminate manual request parsing, output structs describe your entire HTTP response—status code, headers, cookies, and body—as a plain Go value returned from your handler:

```go title="Declarative HTTP Output"
type GetInvoiceOutput struct {
	CacheControl string `header:"Cache-Control"`
	ETag         string `header:"ETag"`
	Body         InvoiceDTO
}

func getInvoice(ctx context.Context, in *GetInvoiceInput) (*GetInvoiceOutput, error) {
	inv, err := service.LoadInvoice(ctx, in.ID)
	if err != nil {
		return nil, err
	}

	return &GetInvoiceOutput{
		CacheControl: "private, max-age=60",
		ETag:         fmt.Sprintf(`"%s"`, inv.VersionHash),
		Body:         inv,
	}, nil
}
```

Output encoders are precompiled **once at route registration time**, so writing headers, cookies, and bodies avoids per-request struct-tag scanning.

## Status Codes & Empty Responses

`httpx` selects predictable HTTP status codes automatically:

- **`200 OK`**: Default whenever the output struct declares a `Body` or `Stream` field.
- **`204 No Content`**: Default whenever the output struct has neither `Body` nor `Stream` (such as `httpx.Empty`, or a headers/cookies-only output), or when a handler returns `(nil, nil)`.

To control the HTTP status dynamically per response, add an untagged `Status int` field to your output struct. When `Status` is non-zero, it overrides the route's default status:

```go title="Dynamic Status Codes"
type UpsertWebhookOutput struct {
	Status int
	Body   Webhook
}

func upsertWebhook(ctx context.Context, in *UpsertWebhookInput) (*UpsertWebhookOutput, error) {
	hook, created, err := repo.Upsert(ctx, in.Body)
	if err != nil {
		return nil, err
	}

	status := http.StatusOK
	if created {
		status = http.StatusCreated // 201 Created
	}

	return &UpsertWebhookOutput{
		Status: status,
		Body:   hook,
	}, nil
}
```

If a route *always* returns a fixed non-200 status code (such as `201 Created` or `202 Accepted`), you can also declare it at registration time with `httpx.WithDefaultStatus(http.StatusCreated)`—which simultaneously records `DefaultStatus: 201` on `RouteInfo`.

## JSON Serialization with `encoding/json/v2`

Any `Body` field whose type is not `[]byte`, `string`, or `io.Reader` is serialized as `Content-Type: application/json` using the standard `encoding/json/v2` package.

This solves two classic pain points in Go web services automatically:

1. **Nil Slices Marshal as `[]` Instead of `null`**: In legacy `encoding/json`, returning an empty `sqlc` slice (`var users []db.User = nil`) produced `"users": null`, breaking frontend `.map()` calls unless every handler allocated `make([]db.User, 0)`. With `encoding/json/v2`, nil slices serialize cleanly as `[]` by default.
2. **Buffered Marshal Safety**: `httpx` marshals JSON into memory *before* writing response headers or calling `w.WriteHeader(status)`. If marshaling ever encounters an unserializable value (such as `math.NaN()`), `httpx` logs the failure via `slog` and sends a clean `500 Internal Server Error` `*httpx.Error` response instead of a truncated `200 OK` stream.

## Response Headers & Cookies

### Typed Response Headers

Tag any exported field on your output struct with `header:"Header-Name"`:

```go title="Typed Response Headers"
type ListRecordsOutput struct {
	TotalCount   int        `header:"X-Total-Count"`   // Always written ("0" when 0)
	RetryAfter   *int       `header:"Retry-After"`     // Omitted when nil
	CacheTags    []string   `header:"Cache-Tag"`       // Emits multiple Cache-Tag headers
	LastModified time.Time  `header:"Last-Modified"`   // Formatted in RFC 1123 http.TimeFormat
	RequestID    string     `header:"X-Request-Id"`    // Omitted when ""
	Body         []Record   `json:"items"`
}
```

Supported `header:"..."` types include `string`, `[]string`, `bool`, signed and unsigned integers, `time.Time` (omitted when zero, formatted in UTC `http.TimeFormat`), any `encoding.TextMarshaler` or `fmt.Stringer`, and pointers `*T` to any scalar header type.

### Setting Cookies

Any exported field of type `*http.Cookie` or `[]*http.Cookie` writes `Set-Cookie` headers automatically via `http.SetCookie` (ignoring `nil` entries):

```go title="Setting Session Cookies"
type LoginOutput struct {
	SessionCookie *http.Cookie
	Body          SessionInfo
}

func login(ctx context.Context, in *LoginInput) (*LoginOutput, error) {
	// ...
	return &LoginOutput{
		SessionCookie: &http.Cookie{
			Name:     "sid",
			Value:    token,
			Path:     "/",
			HttpOnly: true,
			Secure:   true,
			SameSite: http.SameSiteLaxMode,
		},
		Body: info,
	}, nil
}
```

## Raw Bytes, Plain Text & File Downloads

When `Body` is `[]byte`, `string`, or implements `io.Reader` (including `io.ReadCloser`), `httpx` bypasses JSON encoding and writes the payload directly:

| `Body` Field Type | Default `Content-Type` | Lifecycle Behavior |
| :--- | :--- | :--- |
| `string` | `text/plain; charset=utf-8` | Writes UTF-8 string bytes. |
| `[]byte` | `application/octet-stream` | Writes raw byte slice. |
| `io.Reader` / `io.ReadCloser` | `application/octet-stream` | Streams via `io.Copy` and automatically closes `io.Closer`. |

Override `Content-Type` (or set `Content-Disposition`) using standard `header:"..."` fields:

```go title="Streaming a CSV Export"
type ExportCSVOutput struct {
	ContentType        string `header:"Content-Type"`
	ContentDisposition string `header:"Content-Disposition"`
	Body               io.ReadCloser
}

func exportCSV(ctx context.Context, in *ExportCSVInput) (*ExportCSVOutput, error) {
	rc, err := reports.GenerateCSVStream(ctx, in.Month)
	if err != nil {
		return nil, err
	}

	return &ExportCSVOutput{
		ContentType:        "text/csv; charset=utf-8",
		ContentDisposition: `attachment; filename="report.csv"`,
		Body:               rc, // Closed automatically after streaming completes
	}, nil
}
```

## Server-Sent Events & Streaming (`Stream`)

When an endpoint needs full streaming control—such as **Server-Sent Events (SSE)** or chunked NDJSON progress updates—while still taking advantage of typed `Input` binding, validation, and output headers, declare `Stream func(http.ResponseWriter) error`:

```go title="Server-Sent Events Endpoint"
type EventsOutput struct {
	ContentType  string `header:"Content-Type"`
	CacheControl string `header:"Cache-Control"`
	Stream       func(w http.ResponseWriter) error
}

func streamBuildLogs(ctx context.Context, in *StreamBuildInput) (*EventsOutput, error) {
	events, err := builds.Subscribe(ctx, in.BuildID)
	if err != nil {
		return nil, err
	}

	return &EventsOutput{
		ContentType:  "text/event-stream",
		CacheControl: "no-cache",
		Stream: func(w http.ResponseWriter) error {
			rc := http.NewResponseController(w)
			for {
				select {
				case <-ctx.Done():
					return nil
				case <-server.DrainDone(ctx):
					return nil
				case line, ok := <-events:
					if !ok {
						return nil
					}
					if _, err := fmt.Fprintf(w, "data: %s\n\n", line); err != nil {
						return err
					}
					if err := rc.Flush(); err != nil {
						return err
					}
				}
			}
		},
	}, nil
}
```

> [!TIP]
> Before invoking `Stream`, `httpx` automatically clears the server's per-request `WriteTimeout` via `http.NewResponseController(w).SetWriteDeadline(time.Time{})` so long-lived SSE streams aren't severed after 30 seconds (you can still set per-frame deadlines inside `Stream` via `rc.SetWriteDeadline`). Pair `<-ctx.Done()` with `<-server.DrainDone(ctx)` so open streams exit immediately during graceful server shutdown. If `Stream` returns an error *before* writing any bytes or headers, `httpx` cleanly converts it into an RFC 9457 error response; if bytes were already flushed, the error is logged via `slog`.
