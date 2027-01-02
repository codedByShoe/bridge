---
slug: scaffolder
title: Project Scaffolder & AI Agents
section: Digging Deeper
package: cmd/bridge
order: 14
description: Scaffold a complete single-binary Go + sqlc + SvelteKit application in seconds with a unified Makefile and a tailored AGENTS.md playbook.
---

## Installing the `bridge` CLI

Install the `bridge` CLI into your `$GOPATH/bin` (`PATH`) with `go install`:

```bash title="Terminal"
go install github.com/codedbyshoe/bridge/cmd/bridge@latest
```

Verify the installation with `bridge version`:

```bash title="Terminal"
bridge version
```

Like the rest of `github.com/codedbyshoe/bridge`, `cmd/bridge` has **zero third-party dependencies**.

## Creating a New Project (`bridge new`)

Run `bridge new` in an interactive terminal to launch the guided setup prompt—or pass flags directly for one-line scripting and CI workflows:

```bash title="Interactive Setup"
bridge new
```

```bash title="Flag-Driven Setup"
# Default stack: SQLite (WAL + production pragmas) + embedded SvelteKit (Svelte 5)
bridge new acme -y

# PostgreSQL + SvelteKit with an explicit Go module path
bridge new acme --module github.com/acme/cloud --database postgres --frontend svelte

# Pure Go API service backed by MySQL (no frontend)
bridge new billing-api --database mysql --frontend none
```

### `bridge new` Flags

| Flag | Default | Options / Purpose |
| :--- | :--- | :--- |
| `--module <path>` | `<name>` | Go module path written to `go.mod` (e.g. `github.com/you/myapp`). |
| `--database <engine>` | `sqlite` | `sqlite`, `postgres`, `mysql`, or `none`. |
| `--frontend <stack>` | `svelte` | `svelte` (embedded SvelteKit `adapter-static` + Svelte 5 + `tsgen`) or `none`. |
| `--dir <path>` | `./<name>` | Destination directory (must not exist or must be empty). |
| `--minimal` | `false` | Scaffolds a minimal app shell (`/api/v1/health` + UI shell) without the starter `notes` example. |
| `--skip-install` | `false` | Skips post-scaffold `git init`, `go mod tidy`, and `pnpm --dir web install`. |
| `-y`, `--yes` | `false` | Non-interactive mode; accepts defaults for any omitted flags without prompting. |

Unless `--skip-install` is passed, `bridge new` automatically initializes a Git repository, resolves `go.mod` dependencies with `go mod tidy`, and installs frontend packages with `pnpm --dir web install`.

## Generated Project Structure

Every scaffolded application is structured around clear package boundaries and compiles out of the box—even before running `sqlc` or `pnpm build` for the first time:

```text title="Directory Layout (sqlite + svelte)"
myapp/
├── .agents/
│   └── skills/shadcn-svelte/        # Official vendored shadcn-svelte AI agent skill & rules
├── AGENTS.md                        # Stack-specific AI coding agent playbook
├── Makefile                         # Unified command hub (dev, generate, migrate-*, build, test)
├── .env.example                     # Documented environment variables
├── go.mod                           # Selected SQL driver + `tool` directive for sqlc
├── sqlc.yaml                        # Points schema directly at internal/db/migrations
├── cmd/
│   ├── server/main.go               # Server entrypoint + migrate/rollback/status subcommands
│   └── tsgen/main.go                # Writes web/src/lib/api.gen.ts from routes.New()
├── internal/
│   ├── appconfig/config.go          # Typed config.Load[Config]() struct
│   ├── db/
│   │   ├── migrations.go            # //go:embed migrations/*.sql
│   │   ├── migrations/              # Zero-padded -- migrate:up / -- migrate:down SQL files
│   │   ├── queries/                 # Plain SQL queries for sqlc
│   │   └── dbgen/                   # Pre-generated type-safe sqlc Go methods
│   └── routes/
│       ├── routes.go                # Single New(Deps) *httpx.Router shared by server & tsgen
│       ├── notes.go                 # Starter resource handlers + validation + WithTxResult
│       └── routes_test.go           # Ready-to-run httptest suite
└── web/
    ├── components.json              # Official shadcn-svelte configuration (vega + zinc + lucide)
    ├── embed.go                     # //go:embed all:build (with tracked build/.keep)
    ├── vite.config.ts               # Tailwind v4 + adapter-static (200.html) + /api proxy
    └── src/
        ├── app.css                  # Tailwind v4 + shadcn-svelte semantic OKLCH light/dark tokens
        ├── lib/
        │   ├── api.gen.ts           # Pre-generated TypeScript models, ApiError, & createApiClient
        │   ├── utils.ts             # cn() + shadcn-svelte Svelte 5 element ref helper types
        │   └── components/ui/       # Official shadcn-svelte starter components (button, card, table, dialog, ...)
        └── routes/
            ├── +layout.svelte       # ModeWatcher dark/light theme provider & top shell
            └── +page.svelte         # Starter view composed with shadcn-svelte Card, Table, & Dialog
```

## Official `shadcn-svelte` UI System & Vendored Agent Skill

Every `--frontend svelte` project comes pre-configured with **[`shadcn-svelte`](https://shadcn-svelte.com)** (`vega` style, `zinc` OKLCH semantic tokens), **Tailwind CSS v4 (`@tailwindcss/vite`)**, **`mode-watcher`** dark/light theme support, and **`@lucide/svelte`** icons:

- **Starter Components Out of the Box**: `button`, `card`, `badge`, `input`, `label`, `table`, and `dialog` are pre-installed in `web/src/lib/components/ui/` alongside `web/components.json` so offline builds and tests compile immediately.
- **Full 50+ Component Registry On Demand**: Install any additional official `shadcn-svelte` components directly into `web/src/lib/components/ui/`:
  ```bash title="Adding Components"
  pnpm --dir web exec shadcn-svelte add select sheet textarea tabs field empty alert pagination -y -o
  ```
- **Vendored Official Agent Skill (`.agents/skills/shadcn-svelte/`)**: The official `huntabyte/shadcn-svelte` AI agent skill (`SKILL.md`, `cli.md`, `customization.md`, and `rules/{composition,forms,icons,styling}.md`) is scaffolded directly into `.agents/skills/shadcn-svelte/` and referenced in `AGENTS.md`. AI coding agents automatically follow semantic CSS variable tokens (`bg-background`, `bg-card`, `text-muted-foreground`, `hover:bg-muted/50`) and multi-part `Bits UI` accessibility rules without inventing bespoke stylesheets or manual dark-mode hover overrides.

## Unified `Makefile` Workflow

Rather than splitting commands across external migration binaries, shell scripts, and separate READMEs, every scaffolded project centralizes its workflow in one extensible `Makefile`:

| Command | Action |
| :--- | :--- |
| `make help` | Lists all targets in the project's `Makefile`. |
| `make dev` | Starts the Go API server (`:8080`) and Vite dev server (`:5173`, proxying `/api` to `:8080`). |
| `make generate` | Runs `go tool sqlc generate` and `go run ./cmd/tsgen` to keep Go queries and TypeScript types synchronized. |
| `make migrate-new name=create_orders` | Calls `bridge migrate new` to create the next zero-padded SQL migration file. |
| `make migrate` | Applies all pending embedded SQL migrations via `go run ./cmd/server migrate`. |
| `make migrate-status` | Prints applied and pending migrations with timestamps. |
| `make migrate-down` | Rolls back the single most recently applied migration. |
| `make test` | Runs `go vet ./...`, `go test -race ./...`, and `pnpm --dir web run check`. |
| `make build` | Builds `web/build/` via SvelteKit and compiles a single self-contained executable at `bin/<app>`. |

> [!TIP]
> As your project grows, add custom project tasks (seed scripts, container builds, deployment hooks) directly to the `Makefile` so both human developers and AI agents discover them via `make help`.

## Creating Migrations (`bridge migrate new`)

Use `make migrate-new name=<slug>` (or run `bridge migrate new <slug>` directly) whenever you evolve your database schema:

```bash title="Terminal"
bridge migrate new add_user_sessions
# Created migration internal/db/migrations/00002_add_user_sessions.sql
```

`bridge migrate new` inspects `internal/db/migrations/` (customizable via `--dir`), finds the highest existing numeric version, increments it with 5-digit zero-padding (`00002_...`), normalizes CamelCase or hyphenated names into `snake_case`, and writes a ready-to-edit `-- migrate:up` / `-- migrate:down` template.

Because `sqlc.yaml` points `schema` directly at `internal/db/migrations`, running `make generate` immediately exposes your new tables and columns as type-safe Go structs in `internal/db/dbgen`.

## Keeping AI Agents Aligned (`AGENTS.md`)

Every scaffolded project includes a stack-tailored `AGENTS.md` at the repository root—automatically omitting database sections when `--database none` is chosen or frontend rules when `--frontend none` is chosen.

Out of the box, `AGENTS.md` instructs AI coding agents (Claude Code, Antigravity, OpenCode, Cursor, Copilot) on:
1. **Command Discipline**: Using `make generate`, `make migrate-new`, and `make test` as the single source of verification.
2. **Go File Layout**: Keeping exported types and functions at the top of every `.go` file and unexported helpers at the bottom.
3. **One Canonical Handler Shape**: Registering typed routes inside `internal/routes`, validating inputs via `Validate(v *httpx.Validator)`, returning structured `*httpx.Error` responses, and wrapping multi-step writes in `db.WithTx` / `db.WithTxResult`.
4. **Zero-Drift Frontend Updates**: Running `make generate` after any backend route change instead of hand-editing TypeScript DTOs, consuming `createApiClient({ fetch })`, and writing pure Svelte 5 Runes compatible with single-binary `adapter-static` builds.
