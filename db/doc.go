// Package db provides a zero-dependency database connection helper, embedded
// SQL migration runner, and generic sqlc transaction helpers unified around
// standard [*database/sql.DB] across SQLite, PostgreSQL, and MySQL.
//
// # Zero External Dependencies
//
// Package db depends only on the Go standard library. Your application imports
// only the single database/sql driver it uses:
//
//   - SQLite (CGO-free): _ "modernc.org/sqlite"
//   - PostgreSQL:        _ "github.com/jackc/pgx/v5/stdlib"
//   - MySQL:             _ "github.com/go-sql-driver/mysql"
//
// # Production-Ready Connections & SQLite Tuning
//
// [Open] configures sensible dialect-aware connection pool defaults, verifies
// connectivity with a bounded startup ping, and—for [SQLite]—automatically
// applies production pragmas (WAL mode, foreign_keys = ON, busy_timeout,
// synchronous = NORMAL, memory temp_store, 64 MiB page cache, 256 MiB mmap, and
// a 64 MiB WAL journal size cap) on every physical connection opened by the
// pool via a standard [database/sql/driver.Connector]:
//
//	sqlDB, err := db.Open(ctx, db.Config{
//		URL: "sqlite:./data/app.db",
//	})
//	if err != nil {
//		log.Fatal(err)
//	}
//	defer db.Close(context.Background(), sqlDB, db.SQLite)
//
// # Embedded Migrations (sqlc-Compatible)
//
// [Migrate], [Rollback], and [Status] execute embedded .sql files marked with
// "-- migrate:up" and "-- migrate:down" comments. Because sqlc natively parses
// "-- migrate:up" and ignores "-- migrate:down", your embedded migrations
// directory serves directly as sqlc's schema input:
//
//	//go:embed migrations/*.sql
//	var migrationsFS embed.FS
//
//	_, err := db.Migrate(ctx, sqlDB, db.SQLite, migrationsFS, db.MigrateConfig{
//		Dir: "migrations",
//	})
//
// # Generic sqlc Transaction Helpers
//
// [Tx], [WithTx], and [WithTxResult] wrap transactions with automatic rollback
// on error or panic and bind directly to any sqlc-generated *Queries type
// implementing WithTx(*sql.Tx):
//
//	user, err := db.WithTxResult(ctx, sqlDB, queries, func(ctx context.Context, q *dbgen.Queries) (dbgen.User, error) {
//		u, err := q.CreateUser(ctx, params)
//		if err != nil {
//			return dbgen.User{}, err
//		}
//		return u, q.InsertAuditEvent(ctx, u.ID)
//	})
package db
