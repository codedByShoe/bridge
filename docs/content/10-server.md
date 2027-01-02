---
slug: server
title: HTTP Server
section: The Basics
package: server
order: 10
description: Run a production-hardened net/http server with Slowloris-safe timeouts, SIGINT/SIGTERM signal handling, and graceful connection draining.
---

## Production Defaults Out of the Box

Go's zero-value `&http.Server{Addr: ":8080", Handler: r}` leaves every socket timeout unlimited (`0`), exposing internet-facing services to Slowloris header-trickle attacks and leaked file descriptors—and requires ~40 lines of boilerplate in every project to wire `signal.NotifyContext`, `http.ErrServerClosed` filtering, and bounded `Shutdown` draining.

`github.com/codedbyshoe/bridge/server` wraps `*http.Server` with safe defaults and a single `Run(ctx)` lifecycle call:

```go title="cmd/app/main.go"
package main

import (
	"context"
	"log/slog"
	"os"
	"time"

	"github.com/codedbyshoe/bridge/httpx"
	"github.com/codedbyshoe/bridge/middleware"
	"github.com/codedbyshoe/bridge/server"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))

	r := httpx.New(httpx.WithLogger(logger))
	r.Use(
		middleware.RequestID(),
		middleware.Logger(middleware.LoggerConfig{Logger: logger}),
		middleware.Recover(middleware.RecoverConfig{Logger: logger}),
	)

	srv := server.New(r, server.Config{
		Addr:            ":8080",
		Logger:          logger,
		ShutdownTimeout: 10 * time.Second,
	})

	if err := srv.Run(context.Background()); err != nil {
		logger.Error("server terminated with error", "err", err)
		os.Exit(1)
	}
}
```

## Timeout & Header Defaults

When `server.Config` fields are left at their zero values, `server.New` applies the following defaults:

| Field | Default | Purpose |
| :--- | :--- | :--- |
| `Addr` | `":8080"` | TCP bind address. |
| `ReadHeaderTimeout` | `5s` | Defends against Slowloris attacks during header reads (`< 0` disables). |
| `ReadTimeout` | `15s` | Maximum duration for reading the entire request (`< 0` disables). |
| `WriteTimeout` | `30s` | Maximum duration for writing the response (`< 0` disables). |
| `IdleTimeout` | `60s` | Keep-alive connection idle timeout between requests (`< 0` disables). |
| `ShutdownTimeout` | `10s` | Grace period for draining active requests and running `OnShutdown` hooks. |
| `MaxHeaderBytes` | `1 MiB` | Maximum size of incoming HTTP request headers. |

> [!TIP]
> Serving long-lived **Server-Sent Events (`httpx` `Output.Stream`)** endpoints? `httpx` automatically clears the per-request write deadline when entering `Output.Stream`, while keeping `WriteTimeout` (`30s`) active for ordinary JSON and static endpoints. Inside your streaming loop, select on `<-server.DrainDone(ctx)` alongside `<-ctx.Done()` (or close your event broker in `server.Config.OnDrain`) so active streams close immediately when shutdown begins.

## Graceful Shutdown, `OnDrain` & `OnShutdown` Hooks

Calling `srv.Run(ctx)` listens for `os.Interrupt` (`SIGINT`) and `syscall.SIGTERM` (as well as parent `ctx` cancellation). When a termination signal arrives:

1. **Stops Accepting New Connections & Signals Streams (`DrainDone` + `OnDrain`)**: The listening socket closes, `server.DrainDone(req.Context())` closes immediately for all active requests, and any `Config.OnDrain` callbacks run *before* `http.Server.Shutdown` starts waiting—allowing long-lived SSE brokers and WebSocket hubs to close open streams in milliseconds instead of stalling shutdown.
2. **Preserves In-Flight Request Contexts**: `server.Server` configures `http.Server.BaseContext` using `context.WithoutCancel(ctx)`. That means active short-lived `sqlc` database queries and outbound API calls are **not** abruptly aborted the millisecond `SIGTERM` arrives—they are given up to `ShutdownTimeout` to finish cleanly and commit their transactions!
3. **Runs `OnShutdown` Hooks with a Fresh Budget**: Once HTTP connections finish draining (or `ShutdownTimeout` elapses), registered `OnShutdown` functions execute sequentially with a **fresh** `ShutdownTimeout` context budget—guaranteeing background worker flushes and `db.Close` calls never receive an already-expired context if a slow HTTP client took time to drain.
4. **Clean Return Value**: `http.ErrServerClosed` is filtered automatically so `srv.Run` returns `nil` on a clean graceful shutdown, returning a non-nil error only if port binding failed, active requests exceeded `ShutdownTimeout`, or an `OnShutdown` hook returned an error.

```go title="Registering Stream Drain, Worker & Database Hooks"
srv := server.New(r, server.Config{
	Addr:            ":8080",
	Logger:          logger,
	ShutdownTimeout: 15 * time.Second,
	OnDrain: []func(){
		eventsBroker.Close, // Unblocks active SSE connections before HTTP drain waits
	},
	OnShutdown: []func(context.Context) error{
		telemetryWorker.Stop, // Always receives a fresh 15s context to flush pending writes
		func(ctx context.Context) error {
			return dbPool.Close()
		},
	},
})
```

## Integration Testing with Ephemeral Ports (`Serve`)

When writing end-to-end integration tests that exercise a real TCP socket rather than `httptest.ResponseRecorder`, pass an ephemeral `127.0.0.1:0` `net.Listener` to `srv.Serve(ctx, ln)`:

```go title="Ephemeral Port Integration Test"
ln, err := net.Listen("tcp", "127.0.0.1:0")
if err != nil {
	t.Fatal(err)
}

ctx, cancel := context.WithCancel(t.Context())
defer cancel()

srv := server.New(router)
go func() {
	_ = srv.Serve(ctx, ln)
}()

// srv.Addr() returns the actual bound "127.0.0.1:<port>" address
resp, err := http.Get("http://" + srv.Addr() + "/api/v1/health")
```

If you ever need low-level access to a `net/http.Server` field not exposed on `server.Config` (such as `ConnState` or `TLSNextProto`), call `srv.HTTPServer()` before calling `Run` or `Serve`.
