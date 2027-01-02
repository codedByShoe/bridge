---
slug: database
title: Database & Migrations
section: The Basics
package: db
order: 13
description: Connect to SQLite, PostgreSQL, or MySQL through one unified *sql.DB layer with production SQLite tuning, zero-dependency embedded SQL migrations, and generic sqlc transactions.
---

## Unified `*sql.DB`, Zero Library Dependencies

Data layers in Go projects often splinter into incompatible worlds: ORMs with implicit lazy-loading queries that AI agents mispredict, external migration CLIs that break single-binary deployments, and separate connection pool APIs between local SQLite and production PostgreSQL.

`github.com/codedbyshoe/bridge/db` unifies **SQLite**, **PostgreSQL**, and **MySQL** around Go's standard `*sql.DB`—with **zero external dependencies** inside `bridge` itself:

- **Bring Only Your Driver**: Your application imports only the single `database/sql` driver it actually uses, keeping `go.mod` lean and CGO-free.
- **Production-Ready SQLite Out of the Box**: Every physical connection in a SQLite pool is initialized automatically with WAL mode, foreign-key enforcement, a 5-second busy timeout, a 64 MiB page cache, 256 MiB memory-mapped I/O, and a 64 MiB WAL size cap.
- **Embedded Migrations That Double as `sqlc` Schema**: Migration `.sql` files use clean `-- migrate:up` / `-- migrate:down` markers compiled straight into your Go binary via `embed.FS`—and understood natively by `sqlc` so you never maintain a duplicate `schema.sql` file.
- **Generic `sqlc` Transactions**: `db.WithTx` and `db.WithTxResult` bind directly to any `sqlc`-generated `*Queries` type with automatic rollback on error or panic.

## Choosing & Importing a Driver

Add the standard `database/sql` driver for your target database and register it with a blank `_` import in `main.go`:

| Dialect | Recommended Driver Package | `Config.URL` Example |
| :--- | :--- | :--- |
| `db.SQLite` | `_ "modernc.org/sqlite"` *(100% pure Go, zero CGO)* | `"sqlite:./data/app.db"` or `":memory:"` |
| `db.Postgres` | `_ "github.com/jackc/pgx/v5/stdlib"` | `"postgres://user:pass@localhost:5432/myapp?sslmode=disable"` |
| `db.MySQL` | `_ "github.com/go-sql-driver/mysql"` | `"user:pass@tcp(127.0.0.1:3306)/myapp?parseTime=true"` |

Open the pool at startup with `db.Open` and register `db.Close` inside `server.Config.OnShutdown`:

```go title="cmd/server/main.go"
package main

import (
	"context"
	"embed"
	"log/slog"
	"os"

	_ "modernc.org/sqlite"

	"github.com/codedbyshoe/bridge/db"
	"github.com/codedbyshoe/bridge/httpx"
	"github.com/codedbyshoe/bridge/server"
)

//go:embed migrations/*.sql
var migrationsFS embed.FS

func main() {
	ctx := context.Background()
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))

	sqlDB, err := db.Open(ctx, db.Config{
		URL: "sqlite:./data/app.db",
	})
	if err != nil {
		logger.Error("failed to open database", "err", err)
		os.Exit(1)
	}

	if _, err := db.Migrate(ctx, sqlDB, db.SQLite, migrationsFS, db.MigrateConfig{
		Dir:    "migrations",
		Logger: logger,
	}); err != nil {
		logger.Error("failed to run migrations", "err", err)
		os.Exit(1)
	}

	r := httpx.New(httpx.WithLogger(logger))
	// Register typed routes using your sqlc *Queries...

	srv := server.New(r, server.Config{
		Addr:   ":8080",
		Logger: logger,
		OnShutdown: []func(context.Context) error{
			func(shutdownCtx context.Context) error {
				return db.Close(shutdownCtx, sqlDB, db.SQLite)
			},
		},
	})

	if err := srv.Run(ctx); err != nil {
		logger.Error("server exited with error", "err", err)
		os.Exit(1)
	}
}
```

When `Config.Dialect` is omitted, `db.Open` infers the dialect automatically from `Config.URL` (`postgres://`, `mysql://`, `@tcp(`, `sqlite:`, `file:`, `:memory:`, or `.db`/`.sqlite` file suffixes) and verifies connectivity using a bounded 5-second `PingContext`.

## Production SQLite Configuration

Out of the box, raw SQLite connections disable `FOREIGN KEY` constraints, fail immediately with `SQLITE_BUSY` on lock contention, use rollback-journal locking that blocks readers during writes, and allocate only a 2 MiB page cache. Worse, in Go's `database/sql`, pragmas like `foreign_keys` and `busy_timeout` are **per-connection**—meaning running `sqlDB.Exec("PRAGMA foreign_keys = ON")` once after `sql.Open` leaves future pooled connections completely unprotected!

`db.Open` solves this cleanly using a standard library `database/sql/driver.Connector` wrapper. Every physical SQLite connection opened by the pool executes the following production pragmas before it is handed to your queries:

| Pragma | Default Value | Why It Matters in Production |
| :--- | :--- | :--- |
| `journal_mode` | `WAL` | Write-Ahead Logging: readers never block writers and writers never block readers. |
| `synchronous` | `NORMAL` | Crash-safe durability in WAL mode while avoiding an extra `fsync` on every commit. |
| `foreign_keys` | `ON` | Enforces `REFERENCES`, `ON DELETE CASCADE`, and `ON DELETE RESTRICT` integrity on every connection. |
| `busy_timeout` | `5000` (`5s`) | Queues contending locks cleanly for up to 5 seconds instead of failing immediately with `SQLITE_BUSY`. |
| `temp_store` | `MEMORY` | Keeps temporary B-trees and sort tables in RAM rather than writing scratch files to disk. |
| `cache_size` | `-64000` (`64 MiB`) | Expands the per-connection page cache from 2 MiB to 64 MiB for hot working sets. |
| `mmap_size` | `268435456` (`256 MiB`) | Reads database pages directly from the OS page cache via memory-mapped I/O. |
| `journal_size_limit` | `67108864` (`64 MiB`) | Truncates the `.db-wal` file back to 64 MiB on checkpoints so disk usage stays bounded after write bursts. |

In addition:
1. **Automatic Directory Creation**: For local file paths like `"sqlite:./data/app.db"`, `db.Open` creates `./data` (`0o755`) automatically if missing so first-boot single-binary deployments don't crash on an empty directory.
2. **Planner Statistics on Shutdown**: Calling `db.Close(ctx, sqlDB, db.SQLite)` runs `PRAGMA optimize` before closing the pool so SQLite keeps index histogram statistics accurate over long server uptimes.
3. **Zero Write-Upgrade Deadlocks (`MaxOpenConns: 1`)**: For unified read/write SQLite pools, `db.Open` defaults `MaxOpenConns` to `1` (`25` for Postgres and MySQL). Serializing writers through Go's pool mutex completely eliminates SQLite's `DEFERRED`-to-write transaction upgrade `SQLITE_BUSY` error while still delivering tens of thousands of queries per second from SSD/mmap.

> [!TIP]
> Running a read-heavy SQLite workload that saturates a single CPU core? Open two pools pointing at the same WAL database file: one writer pool (`db.Open(ctx, db.Config{URL: path})` — `MaxOpenConns: 1`) for mutations and migrations, and one concurrent reader pool (`db.Open(ctx, db.Config{URL: path, MaxOpenConns: runtime.NumCPU(), SQLite: db.SQLiteConfig{ReadOnly: true}})`) which enforces `PRAGMA query_only = ON` across parallel readers!

## Embedded SQL Migrations

Migrations live as numbered `<version>_<name>.sql` files using `-- migrate:up` and `-- migrate:down` section markers:

```sql title="internal/db/migrations/00001_create_users.sql"
-- migrate:up
CREATE TABLE users (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    email TEXT NOT NULL UNIQUE,
    name TEXT NOT NULL,
    created_at TEXT NOT NULL DEFAULT (datetime('now'))
);

CREATE INDEX idx_users_created_at ON users (created_at);

-- migrate:down
DROP INDEX IF EXISTS idx_users_created_at;
DROP TABLE IF EXISTS users;
```

### Why Zero-Padded Filenames & `-- migrate:up`?

- **Zero-Padded Prefixes (`00001_...`, `00002_...`)**: `sqlc` loads schema files in alphabetical order. `db.Migrate` enforces at startup that alphabetical filename order matches numeric version order—catching unpadded mistakes like `2_users.sql` vs `10_orders.sql` immediately in `go test`.
- **No Magic Block Annotations**: `bridge/db`'s lexical SQL statement splitter automatically respects semicolons inside quoted strings, comments, `CREATE TRIGGER ... BEGIN ... END;` blocks, and PostgreSQL `$$ ... $$` / `$fn$ ... $fn$` dollar-quoted functions.
- **Non-Transactional Migrations (`transaction:false`)**: By default, each migration and its `schema_migrations` version record execute atomically inside a transaction. For DDL statements that cannot run inside a transaction—such as PostgreSQL `CREATE INDEX CONCURRENTLY`, or SQLite table-rebuild migrations that toggle `PRAGMA foreign_keys = OFF` (which SQLite ignores inside an active transaction)—add `transaction:false` to the directive line:

```sql title="internal/db/migrations/00002_concurrent_email_idx.sql"
-- migrate:up transaction:false
CREATE INDEX CONCURRENTLY idx_users_email_lower ON users (LOWER(email));

-- migrate:down transaction:false
DROP INDEX CONCURRENTLY IF EXISTS idx_users_email_lower;
```

- **Backfilling Existing Rows on Schema Evolution**: When a later `0000N_*.sql` migration adds a new column whose business rule applies to rows already present in deployed databases, include an explicit `UPDATE ...` backfill inside `-- migrate:up` rather than relying solely on initial seed scripts that skip existing records.

### Running `Migrate`, `Status`, and `Rollback`

- **`db.Migrate(ctx, sqlDB, dialect, fsys, cfg...)`**: Acquires a session-level advisory lock (`pg_advisory_lock` on PostgreSQL, `GET_LOCK` on MySQL) so multi-container deployments never race, ensures the `schema_migrations` table exists, and applies every pending migration in ascending order.
- **`db.Status(ctx, sqlDB, dialect, fsys, cfg...)`**: Returns `[]db.MigrationStatus` showing each migration's `Version`, `Name`, `Applied` boolean, and `AppliedAt` timestamp.
- **`db.Rollback(ctx, sqlDB, dialect, fsys, cfg...)`**: Reverts the single most recently applied migration using its `-- migrate:down` section.

## `sqlc` Integration

Because `sqlc` natively understands `-- migrate:up` and strips everything under `-- migrate:down`, point `schema` in `sqlc.yaml` straight at your embedded migrations directory—making your migrations the **single source of truth** for both runtime schema upgrades and compile-time Go code generation:

```yaml title="sqlc.yaml"
version: "2"
sql:
  - engine: "sqlite" # or "postgresql" / "mysql"
    schema: "internal/db/migrations"
    queries: "internal/db/queries"
    gen:
      go:
        package: "dbgen"
        out: "internal/db/dbgen"
        sql_package: "database/sql"
        emit_json_tags: true
        emit_empty_slices: true
        emit_pointers_for_null_types: true
```

> [!IMPORTANT]
> Setting `sql_package: "database/sql"` across SQLite, PostgreSQL, and MySQL means `sqlc` always generates the exact same `func (q *Queries) WithTx(tx *sql.Tx) *Queries` method—allowing `db.WithTx` and `db.WithTxResult` to work identically on every database.

## Transactions with `WithTx` & `WithTxResult`

Multi-step writes should never require 15 lines of manual `BeginTx`, `defer tx.Rollback()`, and `tx.Commit()` boilerplate in every handler.

- Use **`db.WithTx`** when executing multiple `sqlc` mutations that only return an `error`.
- Use **`db.WithTxResult`** when a transaction creates or loads a typed value that you want to return directly from an `httpx` handler.
- Use **`db.Tx`** when executing raw `*sql.Tx` statements without a `sqlc` `*Queries` wrapper.

```go title="internal/users/handler.go"
func (h *Handler) createUser(ctx context.Context, in *CreateUserInput) (*CreateUserOutput, error) {
	user, err := db.WithTxResult(ctx, h.sqlDB, h.queries, func(ctx context.Context, q *dbgen.Queries) (dbgen.User, error) {
		u, err := q.CreateUser(ctx, dbgen.CreateUserParams{
			Email: in.Body.Email,
			Name:  in.Body.Name,
		})
		if err != nil {
			return dbgen.User{}, err
		}

		err = q.InsertAuditLog(ctx, dbgen.InsertAuditLogParams{
			UserID: u.ID,
			Action: "user.created",
		})
		if err != nil {
			return dbgen.User{}, err
		}

		return u, nil
	})
	if err != nil {
		return nil, err
	}

	return &CreateUserOutput{
		Status: http.StatusCreated,
		Body:   toUserDTO(user),
	}, nil
}
```

If the callback returns a non-nil error—or panics—`db.Tx` rolls back the transaction automatically before returning the error (or re-raising the panic so `middleware.Recover` can log the stack trace and return a safe `500` `*httpx.Error`).

## Driver-Agnostic Constraint & Not-Found Helpers

Translating database errors into clean HTTP status codes (`404 Not Found` or `409 Conflict`) ordinarily forces HTTP handlers to import driver-specific error types (`*sqlite.Error`, `*pgconn.PgError`, `*mysql.MySQLError`) or match brittle strings by hand.

`bridge/db` provides three zero-dependency classification helpers that inspect structured error codes across **SQLite**, **PostgreSQL**, and **MySQL**:

| Helper | Matches | Typical `httpx` Mapping |
| :--- | :--- | :--- |
| `db.IsNotFound(err)` | `sql.ErrNoRows` (including wrapped errors) | `httpx.NotFound("item not found")` |
| `db.IsUniqueViolation(err)` | SQLite `2067`/`1555`, PostgreSQL `23505`, MySQL `1062` | `httpx.Conflict("email is already registered")` |
| `db.IsForeignKeyViolation(err)` | SQLite `787`, PostgreSQL `23503`, MySQL `1451`/`1452` | `httpx.Conflict("referenced record does not exist")` |

```go title="Clean Error Mapping Without Driver Imports"
item, err := h.queries.CreateProduct(ctx, params)
if err != nil {
	if db.IsUniqueViolation(err) {
		return nil, httpx.Conflict("a product with this SKU already exists")
	}
	return nil, httpx.InternalError(err)
}
```
