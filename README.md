# bridge

`bridge` (`github.com/codedbyshoe/bridge`) is an opinionated Go web toolkit and project scaffolder built to bridge the gap between human maintainability and consistent, token-efficient AI-agent code generation—while prioritizing **true single-binary deployments**.

## Core Principles

- **One Canonical Way**: Eliminate ambiguity so both humans and AI coding agents write uniform handlers, validation, error responses, database transactions, and frontend data calls.
- **Stdlib-First**: Built directly on `net/http.ServeMux`, generic route methods (`r.Get("/users/{id}", getUser)`), promoted embedded fields in composite literals, `encoding/json/v2` (`nil` slices serialize as `[]` out of the box), and `net/http.CrossOriginProtection`.
- **Single-Binary First**: Embeds database migrations (`bridge/db` + `embed.FS`) and static/prerendered frontend builds (`SvelteKit adapter-static` + `embed.FS`) into one self-contained Go executable.
- **Fail Fast at Startup**: Route parameter bindings and defaults are precompiled at route registration time—mismatched `path:"..."` tags or invalid struct definitions fail immediately in `go test` rather than at runtime.

## Installation

Requires **Go 1.27 or newer**:

```bash
go get github.com/codedbyshoe/bridge
```

## Package Roadmap

1. **`httpx`** *(Implemented)* — Typed `net/http` router, struct-based request binding, plain-Go validation, structured HTTP errors (`*httpx.Error`), catch-all `Fallback`, and route introspection metadata.
2. **`middleware`** *(Implemented)* — Zero-dependency `RequestID`, trusted-proxy `RealIP`, `slog` `Logger`, `Recover`, stdlib `CSRF`, `CORS`, `SecureHeaders`, `Timeout`, token-bucket `RateLimit`, and single-binary `Static` / `StaticHandler` (with prerendered clean URLs & SPA fallback).
3. **`server`** *(Implemented)* — Graceful `http.Server` lifecycle with Slowloris-safe timeout defaults, `SIGINT`/`SIGTERM` handling, in-flight request draining, and shutdown hooks.
4. **`config`** *(Implemented)* — Zero-dependency typed environment and `.env` configuration loader with single-pass error aggregation.
5. **`tsgen`** *(Implemented)* — Zero-dependency TypeScript interfaces and typed `fetch` API client generator driven directly by `httpx.Router.Routes()`.
6. **`db`** *(Implemented)* — Zero-dependency `*sql.DB` connection helper (`sqlite`, `postgres`, `mysql`) with production SQLite tuning, embedded `-- migrate:up` / `-- migrate:down` SQL migration runner, and generic `sqlc` transaction helpers.
7. **`cmd/bridge`** *(Implemented)* — Zero-dependency CLI scaffolder (`bridge new`, `bridge migrate new`) generating single-binary Go + `sqlc` + SvelteKit projects with a unified `Makefile` and stack-tailored `AGENTS.md` guardrails.

## Quickstart: `httpx`

```go
package main

import (
	"context"
	"net/http"
	"strings"

	"github.com/codedbyshoe/bridge/httpx"
)

type User struct {
	ID    int64  `json:"id"`
	Email string `json:"email"`
	Name  string `json:"name"`
}

type CreateUserInput struct {
	Body struct {
		Email string `json:"email"`
		Name  string `json:"name"`
	}
}

func (in *CreateUserInput) Validate(v *httpx.Validator) {
	v.Check(strings.Contains(in.Body.Email, "@"), "body.email", "must be a valid email address")
	v.Check(len(strings.TrimSpace(in.Body.Name)) >= 2, "body.name", "must be at least 2 characters")
}

type CreateUserOutput struct {
	Status int `json:"-"`
	Body   User
}

func createUser(ctx context.Context, in *CreateUserInput) (*CreateUserOutput, error) {
	return &CreateUserOutput{
		Status: http.StatusCreated,
		Body: User{
			ID:    1,
			Email: in.Body.Email,
			Name:  in.Body.Name,
		},
	}, nil
}

func main() {
	r := httpx.New()
	api := r.Group("/api/v1")
	api.Post("/users", createUser)

	_ = http.ListenAndServe(":8080", r)
}
```
