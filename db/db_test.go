package db_test

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/codedbyshoe/bridge/db"
)

func init() {
	sql.Register("bridgedb_mock", &mockDriver{
		stores: make(map[string]*mockStore),
	})
}

type migrationRow struct {
	version   int64
	appliedAt string
}

type mockStore struct {
	mu             sync.Mutex
	openCount      int
	connStatements map[int][]string
	execHistory    []string
	txCommits      int
	txRollbacks    int
	migrations     []migrationRow
	records        []string
	failPing       bool
}

type mockDriver struct {
	mu     sync.Mutex
	stores map[string]*mockStore
}

func getMockStore(dsn string) *mockStore {
	drv := mustMockDriver()
	drv.mu.Lock()
	defer drv.mu.Unlock()
	st, ok := drv.stores[dsn]
	if !ok {
		st = &mockStore{
			connStatements: make(map[int][]string),
		}
		drv.stores[dsn] = st
	}
	return st
}

var singletonMockDriver *mockDriver

func mustMockDriver() *mockDriver {
	return singletonMockDriver
}

func (d *mockDriver) Open(name string) (driver.Conn, error) {
	d.mu.Lock()
	if singletonMockDriver == nil {
		singletonMockDriver = d
	}
	st, ok := d.stores[name]
	if !ok {
		st = &mockStore{
			connStatements: make(map[int][]string),
		}
		d.stores[name] = st
	}
	d.mu.Unlock()

	st.mu.Lock()
	st.openCount++
	connID := st.openCount
	if strings.Contains(name, "fail_ping=1") {
		st.failPing = true
	}
	st.mu.Unlock()

	return &mockConn{
		store:  st,
		connID: connID,
	}, nil
}

type mockConn struct {
	store     *mockStore
	connID    int
	inTx      bool
	txPending []func()
}

func (c *mockConn) Ping(_ context.Context) error {
	c.store.mu.Lock()
	defer c.store.mu.Unlock()
	if c.store.failPing {
		return errors.New("simulated ping failure")
	}
	return nil
}

func (c *mockConn) Prepare(query string) (driver.Stmt, error) {
	return &mockStmt{conn: c, query: query}, nil
}

func (c *mockConn) Close() error { return nil }

func (c *mockConn) Begin() (driver.Tx, error) {
	return c.BeginTx(context.Background(), driver.TxOptions{})
}

func (c *mockConn) BeginTx(_ context.Context, _ driver.TxOptions) (driver.Tx, error) {
	c.inTx = true
	c.txPending = nil
	return &mockTx{conn: c}, nil
}

func (c *mockConn) ExecContext(_ context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	q := strings.TrimSpace(query)

	c.store.mu.Lock()
	c.store.connStatements[c.connID] = append(c.store.connStatements[c.connID], q)
	c.store.execHistory = append(c.store.execHistory, fmt.Sprintf("[tx=%v] %s", c.inTx, q))
	c.store.mu.Unlock()

	if strings.Contains(q, "FAIL_SQL") {
		return nil, errors.New("simulated SQL execution error")
	}

	applyMutation := func() {
		c.store.mu.Lock()
		defer c.store.mu.Unlock()

		upper := strings.ToUpper(q)
		switch {
		case strings.HasPrefix(upper, "INSERT INTO RECORDS"):
			if len(args) > 0 {
				c.store.records = append(c.store.records, fmt.Sprint(args[0].Value))
			}
		case strings.HasPrefix(upper, "INSERT INTO ") && strings.Contains(upper, "(VERSION, APPLIED_AT)"):
			if len(args) == 2 {
				ver, _ := args[0].Value.(int64)
				ts, _ := args[1].Value.(string)
				c.store.migrations = append(c.store.migrations, migrationRow{version: ver, appliedAt: ts})
			}
		case strings.HasPrefix(upper, "DELETE FROM ") && strings.Contains(upper, "WHERE VERSION ="):
			if len(args) == 1 {
				ver, _ := args[0].Value.(int64)
				c.store.migrations = slices.DeleteFunc(c.store.migrations, func(r migrationRow) bool {
					return r.version == ver
				})
			}
		}
	}

	if c.inTx {
		c.txPending = append(c.txPending, applyMutation)
	} else {
		applyMutation()
	}

	return driver.RowsAffected(1), nil
}

func (c *mockConn) QueryContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Rows, error) {
	q := strings.TrimSpace(query)

	c.store.mu.Lock()
	c.store.connStatements[c.connID] = append(c.store.connStatements[c.connID], q)
	c.store.execHistory = append(c.store.execHistory, fmt.Sprintf("[tx=%v] %s", c.inTx, q))
	rowsCopy := slices.Clone(c.store.migrations)
	c.store.mu.Unlock()

	upper := strings.ToUpper(q)
	if strings.HasPrefix(upper, "SELECT GET_LOCK(") {
		return &mockRows{
			cols: []string{"locked"},
			data: [][]driver.Value{{int64(1)}},
		}, nil
	}

	if strings.HasPrefix(upper, "SELECT VERSION, APPLIED_AT FROM ") {
		slices.SortFunc(rowsCopy, func(a, b migrationRow) int {
			if a.version < b.version {
				return -1
			}
			if a.version > b.version {
				return 1
			}
			return 0
		})
		data := make([][]driver.Value, 0, len(rowsCopy))
		for _, r := range rowsCopy {
			data = append(data, []driver.Value{r.version, r.appliedAt})
		}
		return &mockRows{
			cols: []string{"version", "applied_at"},
			data: data,
		}, nil
	}

	return &mockRows{cols: []string{"ok"}}, nil
}

type mockTx struct {
	conn *mockConn
}

func (tx *mockTx) Commit() error {
	pending := tx.conn.txPending
	tx.conn.txPending = nil
	tx.conn.inTx = false
	for _, fn := range pending {
		fn()
	}
	tx.conn.store.mu.Lock()
	tx.conn.store.txCommits++
	tx.conn.store.mu.Unlock()
	return nil
}

func (tx *mockTx) Rollback() error {
	if !tx.conn.inTx {
		return nil
	}
	tx.conn.txPending = nil
	tx.conn.inTx = false
	tx.conn.store.mu.Lock()
	tx.conn.store.txRollbacks++
	tx.conn.store.mu.Unlock()
	return nil
}

type mockStmt struct {
	conn  *mockConn
	query string
}

func (s *mockStmt) Close() error  { return nil }
func (s *mockStmt) NumInput() int { return -1 }

func (s *mockStmt) Exec(args []driver.Value) (driver.Result, error) {
	named := make([]driver.NamedValue, len(args))
	for i, v := range args {
		named[i] = driver.NamedValue{Ordinal: i + 1, Value: v}
	}
	return s.conn.ExecContext(context.Background(), s.query, named)
}

func (s *mockStmt) Query(args []driver.Value) (driver.Rows, error) {
	named := make([]driver.NamedValue, len(args))
	for i, v := range args {
		named[i] = driver.NamedValue{Ordinal: i + 1, Value: v}
	}
	return s.conn.QueryContext(context.Background(), s.query, named)
}

type mockRows struct {
	cols []string
	data [][]driver.Value
	idx  int
}

func (r *mockRows) Columns() []string { return r.cols }
func (r *mockRows) Close() error      { return nil }

func (r *mockRows) Next(dest []driver.Value) error {
	if r.idx >= len(r.data) {
		return io.EOF
	}
	copy(dest, r.data[r.idx])
	r.idx++
	return nil
}

func TestInferDialect(t *testing.T) {
	t.Parallel()

	cases := []struct {
		url  string
		want db.Dialect
		ok   bool
	}{
		{"postgres://user:pass@localhost:5432/app", db.Postgres, true},
		{"postgresql://localhost/app", db.Postgres, true},
		{"host=localhost dbname=app sslmode=disable", db.Postgres, true},
		{"mysql://root:secret@localhost:3306/app", db.MySQL, true},
		{"user:pass@tcp(127.0.0.1:3306)/app?parseTime=true", db.MySQL, true},
		{"sqlite:./data/app.db", db.SQLite, true},
		{"file:app.db?cache=shared", db.SQLite, true},
		{":memory:", db.SQLite, true},
		{"./var/production.sqlite3", db.SQLite, true},
		{"unknown-dsn-without-hints", "", false},
	}

	for _, tc := range cases {
		got, ok := db.InferDialect(tc.url)
		if ok != tc.ok || got != tc.want {
			t.Fatalf("InferDialect(%q) = (%q, %v), want (%q, %v)", tc.url, got, ok, tc.want, tc.ok)
		}
	}
}

func TestOpenSQLiteAppliesProductionPragmasPerPooledConnectionAndCreatesDir(t *testing.T) {
	t.Parallel()

	nestedPath := filepath.Join(t.TempDir(), "nested", "dir", "prod.db")
	sqlDB, err := db.Open(t.Context(), db.Config{
		URL:          "sqlite:" + nestedPath,
		Driver:       "bridgedb_mock",
		MaxOpenConns: 3,
		SQLite: db.SQLiteConfig{
			BusyTimeout:  8 * time.Second,
			ExtraPragmas: []string{"trusted_schema = OFF"},
		},
	})
	if err != nil {
		t.Fatalf("db.Open failed: %v", err)
	}

	// Verify parent directory was automatically created for file-backed SQLite.
	if _, statErr := os.Stat(filepath.Dir(nestedPath)); statErr != nil {
		t.Fatalf("expected parent directory to be created: %v", statErr)
	}

	// Hold 2 concurrent connections open simultaneously to force the pool to open
	// multiple physical driver connections, proving pragmas run on EVERY connection.
	conn1, err := sqlDB.Conn(t.Context())
	if err != nil {
		t.Fatalf("acquire conn1: %v", err)
	}
	conn2, err := sqlDB.Conn(t.Context())
	if err != nil {
		t.Fatalf("acquire conn2: %v", err)
	}
	_ = conn1.Close()
	_ = conn2.Close()

	if err := db.Close(t.Context(), sqlDB, db.SQLite); err != nil {
		t.Fatalf("db.Close failed: %v", err)
	}

	store := getMockStore(nestedPath)
	store.mu.Lock()
	defer store.mu.Unlock()

	expectedPragmas := []string{
		"PRAGMA journal_mode = WAL",
		"PRAGMA synchronous = NORMAL",
		"PRAGMA busy_timeout = 8000",
		"PRAGMA foreign_keys = ON",
		"PRAGMA temp_store = MEMORY",
		"PRAGMA cache_size = -64000",
		"PRAGMA mmap_size = 268435456",
		"PRAGMA journal_size_limit = 67108864",
		"PRAGMA trusted_schema = OFF",
	}

	// connID 1 was the short-lived driver discovery handle from sql.Open;
	// connIDs 2 and 3 are the pooled physical connections opened via initConnector.
	verifiedPooledConns := 0
	for connID, stmts := range store.connStatements {
		if len(stmts) == 0 {
			continue
		}
		verifiedPooledConns++
		for _, want := range expectedPragmas {
			if !slices.Contains(stmts, want) {
				t.Fatalf("pooled connection #%d missing pragma %q; got %v", connID, want, stmts)
			}
		}
	}
	if verifiedPooledConns < 2 {
		t.Fatalf("expected at least 2 initialized physical connections, got %d", verifiedPooledConns)
	}

	if !slices.Contains(store.execHistory, "[tx=false] PRAGMA optimize") {
		t.Fatalf("expected db.Close to execute PRAGMA optimize on SQLite; history=%v", store.execHistory)
	}
}

func TestOpenErrorContracts(t *testing.T) {
	t.Parallel()

	if _, err := db.Open(t.Context(), db.Config{}); err == nil {
		t.Fatal("expected error for empty URL")
	}

	if _, err := db.Open(t.Context(), db.Config{
		URL:     "postgres://localhost/test",
		Dialect: db.Postgres,
	}); err == nil || !strings.Contains(err.Error(), "pgx/v5/stdlib") {
		t.Fatalf("expected missing driver error with pgx/v5/stdlib import hint, got %v", err)
	}

	if _, err := db.Open(t.Context(), db.Config{
		URL:    "postgres://localhost/test?fail_ping=1",
		Driver: "bridgedb_mock",
	}); err == nil || !strings.Contains(err.Error(), "simulated ping failure") {
		t.Fatalf("expected startup ping error, got %v", err)
	}
}
