package db_test

import (
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/codedbyshoe/bridge/db"
)

func TestMigrateStatusIdempotencyAndRollbackAcrossDialects(t *testing.T) {
	t.Parallel()

	fsys := fstest.MapFS{
		"migrations/00001_create_users.sql": &fstest.MapFile{
			Data: []byte(`
-- migrate:up
CREATE TABLE users (
	id BIGINT PRIMARY KEY,
	email TEXT NOT NULL UNIQUE
);

-- migrate:down
DROP TABLE users;
`),
		},
		"migrations/00002_create_sessions.sql": &fstest.MapFile{
			Data: []byte(`
-- migrate:up transaction:false
CREATE INDEX CONCURRENTLY idx_users_email ON users (email);

-- migrate:down transaction:false
DROP INDEX CONCURRENTLY idx_users_email;
`),
		},
	}

	for _, dialect := range []db.Dialect{db.SQLite, db.Postgres, db.MySQL} {
		t.Run(string(dialect), func(t *testing.T) {
			t.Parallel()

			dsn := string(dialect) + "://localhost/migrate_suite_" + string(dialect)
			if dialect == db.SQLite {
				dsn = ":memory:?suite=migrate_" + string(dialect)
			}

			sqlDB, err := db.Open(t.Context(), db.Config{
				URL:     dsn,
				Dialect: dialect,
				Driver:  "bridgedb_mock",
			})
			if err != nil {
				t.Fatalf("db.Open: %v", err)
			}
			defer func() { _ = sqlDB.Close() }()

			cfg := db.MigrateConfig{Dir: "migrations"}

			// 1. Apply both pending migrations
			applied, err := db.Migrate(t.Context(), sqlDB, dialect, fsys, cfg)
			if err != nil {
				t.Fatalf("Migrate failed: %v", err)
			}
			if len(applied) != 2 || applied[0].Version != 1 || applied[1].Version != 2 {
				t.Fatalf("unexpected applied results: %+v", applied)
			}

			// 2. Second Migrate call is a clean no-op
			again, err := db.Migrate(t.Context(), sqlDB, dialect, fsys, cfg)
			if err != nil || len(again) != 0 {
				t.Fatalf("expected second Migrate to apply 0 migrations, got (%+v, %v)", again, err)
			}

			// 3. Status shows both migrations applied
			statuses, err := db.Status(t.Context(), sqlDB, dialect, fsys, cfg)
			if err != nil {
				t.Fatalf("Status failed: %v", err)
			}
			if len(statuses) != 2 || !statuses[0].Applied || !statuses[1].Applied {
				t.Fatalf("unexpected statuses: %+v", statuses)
			}

			// 4. Rollback reverts version 2 (non-transactional down)
			rb, err := db.Rollback(t.Context(), sqlDB, dialect, fsys, cfg)
			if err != nil {
				t.Fatalf("Rollback failed: %v", err)
			}
			if rb.Version != 2 || rb.Name != "create_sessions" {
				t.Fatalf("unexpected rollback result: %+v", rb)
			}

			statusesAfter, err := db.Status(t.Context(), sqlDB, dialect, fsys, cfg)
			if err != nil {
				t.Fatalf("Status after rollback failed: %v", err)
			}
			if !statusesAfter[0].Applied || statusesAfter[1].Applied {
				t.Fatalf("expected version 1 applied and version 2 pending, got %+v", statusesAfter)
			}

			// Verify dialect-specific advisory locks and transaction:false execution
			storeKey := dsn
			store := getMockStore(storeKey)
			store.mu.Lock()
			history := slices.Clone(store.execHistory)
			store.mu.Unlock()

			joined := strings.Join(history, "\n")
			if !strings.Contains(joined, "[tx=false] CREATE INDEX CONCURRENTLY idx_users_email ON users (email)") {
				t.Fatalf("expected migration 00002 to run outside a transaction:\n%s", joined)
			}
			if dialect == db.Postgres {
				if !strings.Contains(joined, "pg_advisory_lock") || !strings.Contains(joined, "VALUES ($1, $2)") {
					t.Fatalf("expected Postgres advisory lock and $1,$2 placeholders:\n%s", joined)
				}
			}
			if dialect == db.MySQL {
				if !strings.Contains(joined, "GET_LOCK(") || !strings.Contains(joined, "RELEASE_LOCK(") {
					t.Fatalf("expected MySQL GET_LOCK / RELEASE_LOCK:\n%s", joined)
				}
			}
		})
	}
}

func TestMigrateRollsBackFailedTransactionalMigration(t *testing.T) {
	t.Parallel()

	dsn := "postgres://localhost/migrate_failure_rollback"
	sqlDB, err := db.Open(t.Context(), db.Config{
		URL:    dsn,
		Driver: "bridgedb_mock",
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sqlDB.Close() }()

	fsys := fstest.MapFS{
		"00001_broken.sql": &fstest.MapFile{
			Data: []byte(`
-- migrate:up
INSERT INTO records VALUES ('partial');
FAIL_SQL;
`),
		},
	}

	if _, err := db.Migrate(t.Context(), sqlDB, db.Postgres, fsys); err == nil {
		t.Fatal("expected migration failure")
	}

	statuses, err := db.Status(t.Context(), sqlDB, db.Postgres, fsys)
	if err != nil {
		t.Fatal(err)
	}
	if statuses[0].Applied {
		t.Fatalf("failed migration must not be marked applied: %+v", statuses)
	}
}

func TestMigrateValidationGuardrails(t *testing.T) {
	t.Parallel()

	sqlDB, err := db.Open(t.Context(), db.Config{
		URL:    ":memory:?suite=guardrails",
		Driver: "bridgedb_mock",
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sqlDB.Close() }()

	cases := []struct {
		name    string
		files   fstest.MapFS
		wantSub string
	}{
		{
			name: "unpadded version mismatch against alphabetical order",
			files: fstest.MapFS{
				"2_first.sql":   {Data: []byte("-- migrate:up\nCREATE TABLE a (id INT);")},
				"10_second.sql": {Data: []byte("-- migrate:up\nCREATE TABLE b (id INT);")},
			},
			wantSub: "zero-pad migration version numbers",
		},
		{
			name: "duplicate version numbers",
			files: fstest.MapFS{
				"00001_a.sql": {Data: []byte("-- migrate:up\nCREATE TABLE a (id INT);")},
				"00001_b.sql": {Data: []byte("-- migrate:up\nCREATE TABLE b (id INT);")},
			},
			wantSub: "duplicate migration version",
		},
		{
			name: "missing migrate:up directive",
			files: fstest.MapFS{
				"00001_no_marker.sql": {Data: []byte("CREATE TABLE a (id INT);")},
			},
			wantSub: "before \"-- migrate:up\"",
		},
		{
			name: "SQL statement before migrate:up directive",
			files: fstest.MapFS{
				"00001_stray.sql": {Data: []byte("CREATE TABLE stray (id INT);\n-- migrate:up\nCREATE TABLE ok (id INT);")},
			},
			wantSub: "before \"-- migrate:up\"",
		},
		{
			name: "unknown directive option",
			files: fstest.MapFS{
				"00001_bad_opt.sql": {Data: []byte("-- migrate:up transactoin:false\nCREATE TABLE a (id INT);")},
			},
			wantSub: "unknown migrate:up option",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, migErr := db.Migrate(t.Context(), sqlDB, db.SQLite, tc.files)
			if migErr == nil || !strings.Contains(migErr.Error(), tc.wantSub) {
				t.Fatalf("expected error containing %q, got %v", tc.wantSub, migErr)
			}
		})
	}
}
