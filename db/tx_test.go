package db_test

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/codedbyshoe/bridge/db"
)

type dbtx interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// fakeQueries mirrors the exact shape sqlc generates when sql_package = "database/sql".
type fakeQueries struct {
	q dbtx
}

func newFakeQueries(d dbtx) *fakeQueries {
	return &fakeQueries{q: d}
}

func (f *fakeQueries) WithTx(tx *sql.Tx) *fakeQueries {
	return &fakeQueries{q: tx}
}

func (f *fakeQueries) InsertRecord(ctx context.Context, value string) error {
	_, err := f.q.ExecContext(ctx, "INSERT INTO records VALUES (?)", value)
	return err
}

func TestWithTxAndWithTxResultCommitRollbackAndPanicSafety(t *testing.T) {
	t.Parallel()

	dsn := "postgres://localhost/tx_suite"
	sqlDB, err := db.Open(t.Context(), db.Config{
		URL:    dsn,
		Driver: "bridgedb_mock",
	})
	if err != nil {
		t.Fatalf("db.Open failed: %v", err)
	}
	defer func() { _ = sqlDB.Close() }()

	queries := newFakeQueries(sqlDB)

	// 1. Successful WithTxResult commits and returns value
	createdID, err := db.WithTxResult(t.Context(), sqlDB, queries, func(ctx context.Context, q *fakeQueries) (string, error) {
		if err := q.InsertRecord(ctx, "rec_1"); err != nil {
			return "", err
		}
		if err := q.InsertRecord(ctx, "rec_2"); err != nil {
			return "", err
		}
		return "rec_2", nil
	})
	if err != nil || createdID != "rec_2" {
		t.Fatalf("WithTxResult = (%q, %v), want (\"rec_2\", nil)", createdID, err)
	}

	// 2. Failing WithTx rolls back staged inserts
	errBoom := errors.New("domain rule violated")
	err = db.WithTx(t.Context(), sqlDB, queries, func(ctx context.Context, q *fakeQueries) error {
		if err := q.InsertRecord(ctx, "should_rollback"); err != nil {
			return err
		}
		return errBoom
	})
	if !errors.Is(err, errBoom) {
		t.Fatalf("expected errBoom, got %v", err)
	}

	// 3. Panicking transaction rolls back staged inserts AND re-raises panic
	func() {
		defer func() {
			r := recover()
			if r == nil || !strings.Contains(r.(string), "unexpected handler panic") {
				t.Fatalf("expected panic to propagate after rollback, got %v", r)
			}
		}()
		_ = db.WithTx(t.Context(), sqlDB, queries, func(ctx context.Context, q *fakeQueries) error {
			_ = q.InsertRecord(ctx, "panic_should_rollback")
			panic("unexpected handler panic")
		})
	}()

	store := getMockStore(dsn)
	store.mu.Lock()
	defer store.mu.Unlock()

	if !slices.Equal(store.records, []string{"rec_1", "rec_2"}) {
		t.Fatalf("committed records = %v, want [rec_1 rec_2]", store.records)
	}
	if store.txCommits != 1 || store.txRollbacks != 2 {
		t.Fatalf("commits=%d rollbacks=%d, want commits=1 rollbacks=2", store.txCommits, store.txRollbacks)
	}
}
