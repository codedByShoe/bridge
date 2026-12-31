---
slug: introduction
title: Introduction
section: Prologue
order: 1
description: Why bridge exists, how it unifies human readability with AI-agent velocity, and how to build your first Go 1.27+ endpoint.
---

## Why Bridge?

Modern software development increasingly happens as a collaboration between human engineers and AI coding agents. While agents dramatically accelerate implementation, Go web projects frequently suffer from **architectural drift**: one endpoint parses JSON with `json.NewDecoder`, the next forgets to return after `http.Error`, a third invents a bespoke `{"error": "..."}` envelope, and a fourth leaks raw SQL errors straight to the browser.

**bridge** (`github.com/codedbyshoe/bridge`) closes that gap. It provides a cohesive set of stdlib-first **Go 1.27+** packages and a project scaffolder designed around a simple premise: **when there is one clear, explicit, compiler-checked way to write each layer of a web application, AI agents generate remarkably consistent features—and humans remain completely at home maintaining the codebase years later.**

> [!IMPORTANT]
> Bridge is deliberately **not** an opaque framework that hides `net/http` behind proprietary context objects. Every router is an `http.Handler`, every middleware uses `func(http.Handler) http.Handler`, and every handler receives a standard `context.Context`.

## Design Pillars

### Built Exclusively for Go 1.27+

By targeting **Go 1.27 and newer** without legacy compatibility shims, `bridge` takes advantage of language and standard library capabilities that fundamentally improve ergonomics:

- **Generic Methods on Receivers**: Go 1.27 allows methods to declare their own type parameters. Instead of passing a router as the first argument to package-level functions (`huma.Get(api, "/users", fn)`), you register typed handlers directly on `*httpx.Router` and `*httpx.Group`: `api.Get("/users/{id}", getUser)`.
- **Promoted Embedded Keys in Struct Literals**: Reusable parameter mixins like `httpx.Pagination` embed into request structs and can be initialized flatly in composite literals (`ListUsersInput{Page: 2, PerPage: 25}`).
- **Standard `encoding/json/v2`**: Nil slices—such as empty `sqlc` query results—marshal to `[]` instead of `null` out of the box, `omitzero` works natively, and unknown JSON fields are rejected strictly by default.

### Single-Binary Deployments

Whenever an application's architecture permits, operational simplicity wins. `bridge` treats single-binary packaging as a first-class priority:

- Database schema migrations embed directly into the Go binary using `goose` and `embed.FS`.
- Frontend assets and SEO-prerendered HTML pages built with **SvelteKit (`adapter-static`)** embed into the exact same Go executable—requiring zero Node.js runtime in production.
- SQLite is supported out of the box as the default scaffold database alongside PostgreSQL and MySQL.

### Token-Efficient Determinism for AI Agents

Cryptic reflection struct-tag DSLs (`validate:"omitempty,dive,gte=1,alphanum"`) invite hallucinated tags and runtime surprises. In `bridge`, input contracts are plain Go structs, validation is plain compiler-checked Go code, and route metadata drives zero-dependency TypeScript client generation (`tsgen`)—giving agents the entire API contract in minimal tokens.

## Installation

Add `bridge` to any Go 1.27+ module with `go get`:

```bash title="Terminal"
go get github.com/codedbyshoe/bridge
```

The core `httpx` package has **zero third-party dependencies**—only the Go 1.27 standard library.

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

When a client sends an invalid payload, `httpx` short-circuits before `createUser` ever runs and responds with a standardized **RFC 9457 Problem Details** (`application/problem+json`) payload listing every failing field.

## Ecosystem Roadmap

`bridge` is organized into focused packages layered cleanly atop one another:

| Package | Responsibility | Status |
| :--- | :--- | :--- |
| `httpx` | Typed `net/http` router, struct binding, validation, RFC 9457 errors, route metadata | **Available** |
| `middleware` & `server` | Graceful server lifecycle, `slog` logging, recovery, request IDs, stdlib CSRF, CORS | Planned (Phase 2) |
| `config` | Zero-dependency typed environment configuration | Planned (Phase 3) |
| `db` | SQLite, PostgreSQL, and MySQL connections, embedded `goose` migrations, `sqlc` tx helpers | Planned (Phase 4) |
| `tsgen` | Zero-dependency TypeScript interfaces and typed `fetch` client from `httpx.Router` | Planned (Phase 5) |
| `spa` | Single-binary `embed.FS` handler for static + SEO-prerendered SvelteKit builds | Planned (Phase 6) |
| `cmd/bridge` | Project scaffolder CLI (`bridge new`) with `AGENTS.md` playbooks | Planned (Phase 7) |

> [!TIP]
> Building with an AI coding agent? Point your agent to `/llms-full.txt` on this documentation site for a single-file Markdown feed of every `bridge` convention and API.
