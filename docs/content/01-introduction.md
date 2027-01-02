---
slug: introduction
title: Introduction
section: Prologue
order: 1
description: Why bridge exists, how it unifies human readability with AI-agent velocity, and how to build your first endpoint.
---

## Why Bridge?

Modern software development increasingly happens as a collaboration between human engineers and AI coding agents. While agents dramatically accelerate implementation, Go web projects frequently suffer from **architectural drift**: one endpoint parses JSON with `json.NewDecoder`, the next forgets to return after `http.Error`, a third invents a bespoke `{"error": "..."}` envelope, and a fourth leaks raw SQL errors straight to the browser.

**bridge** (`github.com/codedbyshoe/bridge`) closes that gap. It provides a cohesive set of stdlib-first Go packages and a project scaffolder designed around a simple premise: **when there is one clear, explicit, compiler-checked way to write each layer of a web application, AI agents generate remarkably consistent features—and humans remain completely at home maintaining the codebase years later.**

> [!IMPORTANT]
> Bridge is deliberately **not** an opaque framework that hides `net/http` behind proprietary context objects. Every router is an `http.Handler`, every middleware uses `func(http.Handler) http.Handler`, and every handler receives a standard `context.Context`.

## Design Pillars

### Modern Standard Library Foundation

Without legacy compatibility shims, `bridge` builds directly on modern Go language and standard library capabilities:

- **Generic Methods on Receivers**: Instead of passing a router as the first argument to package-level functions (`huma.Get(api, "/users", fn)`), you register typed handlers directly on `*httpx.Router` and `*httpx.Group`: `api.Get("/users/{id}", getUser)`.
- **Promoted Embedded Keys in Struct Literals**: Reusable parameter mixins like `httpx.Pagination` embed into request structs and can be initialized flatly in composite literals (`ListUsersInput{Page: 2, PerPage: 25}`).
- **Standard `encoding/json/v2`**: Nil slices—such as empty `sqlc` query results—marshal to `[]` instead of `null` out of the box, `omitzero` works natively, and unknown JSON fields are rejected strictly by default.

### Single-Binary Deployments

Whenever an application's architecture permits, operational simplicity wins. `bridge` treats single-binary packaging as a first-class priority:

- Database schema migrations embed directly into the Go binary via `bridge/db` and `embed.FS`—with zero external migration dependencies—and double directly as your `sqlc` schema.
- Frontend assets and SEO-prerendered HTML pages built with **SvelteKit (`adapter-static`)** embed into the exact same Go executable—requiring zero Node.js runtime in production.
- SQLite is supported out of the box as the default scaffold database alongside PostgreSQL and MySQL.

### Token-Efficient Determinism for AI Agents

Cryptic reflection struct-tag DSLs (`validate:"omitempty,dive,gte=1,alphanum"`) invite hallucinated tags and runtime surprises. In `bridge`, input contracts are plain Go structs, validation is plain compiler-checked Go code, and route metadata drives zero-dependency TypeScript client generation (`tsgen`)—giving agents the entire API contract in minimal tokens.

## Installation

`bridge` requires **Go 1.27 or newer**. Add it to your module with `go get`:

```bash title="Terminal"
go get github.com/codedbyshoe/bridge
```

The core `httpx` package has **zero third-party dependencies**—only the Go standard library.

## Your First Endpoint

Let's build a complete, runnable HTTP service using `httpx`. Notice how request parameters, validation rules, HTTP status codes, and JSON payloads are all expressed through plain Go structs:

```go title="cmd/server/main.go"
package main

import (
	"context"
	"log"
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
	Status   int    `json:"-"`
	Location string `header:"Location"`
	Body     User
}

func createUser(ctx context.Context, in *CreateUserInput) (*CreateUserOutput, error) {
	user := User{
		ID:    42,
		Email: in.Body.Email,
		Name:  in.Body.Name,
	}

	return &CreateUserOutput{
		Status:   http.StatusCreated,
		Location: "/api/v1/users/42",
		Body:     user,
	}, nil
}

func main() {
	r := httpx.New()

	api := r.Group("/api/v1")
	api.Post("/users", createUser)

	log.Fatal(http.ListenAndServe(":8080", r))
}
```

When a client sends an invalid payload, `httpx` short-circuits before `createUser` ever runs and responds with a structured `*httpx.Error` (`application/problem+json`) payload listing every failing field.

## Ecosystem Roadmap

`bridge` is organized into focused packages layered cleanly atop one another:

| Package | Responsibility | Status |
| :--- | :--- | :--- |
| `httpx` | Typed `net/http` router, struct binding, validation, structured HTTP errors, route metadata | **Available** |
| `middleware` | Request IDs, trusted `RealIP`, `slog` access logs, recovery, CSRF, CORS, rate limiting, static/SPA serving | **Available** |
| `server` | Graceful `http.Server` lifecycle, Slowloris-safe timeouts, `SIGINT`/`SIGTERM` draining | **Available** |
| `config` | Zero-dependency typed environment and `.env` configuration loader | **Available** |
| `tsgen` | Zero-dependency TypeScript interfaces and typed `fetch` client from `httpx.Router` | **Available** |
| `db` | SQLite, PostgreSQL, and MySQL connections, production SQLite tuning, embedded SQL migrations, `sqlc` tx helpers | **Available** |
| `auth` | Zero-dependency `crypto/pbkdf2` password hashing (with timing-safe dummy guard), opaque SHA-256 session tokens, `SessionCookie`, and typed `SessionGuard` / `Require` middlewares | **Available** |
| `cmd/bridge` | Interactive & flag-driven project scaffolder CLI (`bridge new`, `bridge migrate new`) with `Makefile` & `AGENTS.md` | **Available** |

> [!TIP]
> Building with an AI coding agent? Point your agent to `/llms-full.txt` on this documentation site for a single-file Markdown feed of every `bridge` convention and API.
