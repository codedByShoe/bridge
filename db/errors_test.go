package db_test

import (
	"database/sql"
	"errors"
	"fmt"
	"testing"

	"github.com/codedbyshoe/bridge/db"
)

// MySQLError mirrors go-sql-driver/mysql.MySQLError field layout.
type MySQLError struct {
	Number  uint16
	Message string
}

func (e *MySQLError) Error() string { return e.Message }

func TestIsNotFoundUniqueAndForeignKeyViolations(t *testing.T) {
	t.Parallel()

	if !db.IsNotFound(fmt.Errorf("load user: %w", sql.ErrNoRows)) {
		t.Fatal("expected wrapped sql.ErrNoRows to match IsNotFound")
	}
	if db.IsNotFound(errors.New("other error")) {
		t.Fatal("unexpected IsNotFound match")
	}

	uniqueErrs := []error{
		fmt.Errorf("insert: %w", &fakePgError{state: "23505", msg: "pg unique"}),
		fmt.Errorf("insert: %w", &fakeModerncSQLiteError{code: 2067, msg: "constraint failed"}),
		&fakeModerncSQLiteError{code: 1555, msg: "pk failed"},
		fmt.Errorf("insert: %w", &MySQLError{Number: 1062, Message: "dup"}),
		&fakeMattnSQLiteError{ExtendedCode: 2067, msg: "sqlite3 unique"},
		errors.New("UNIQUE constraint failed: products.sku"),
		errors.New("ERROR: duplicate key value violates unique constraint \"products_sku_key\""),
		errors.New("Error 1062: Duplicate entry 'MCU-1' for key 'products.sku'"),
	}
	for _, err := range uniqueErrs {
		if !db.IsUniqueViolation(err) {
			t.Fatalf("expected IsUniqueViolation(true) for %T (%v)", err, err)
		}
		if db.IsForeignKeyViolation(err) {
			t.Fatalf("unexpected IsForeignKeyViolation(true) for %T (%v)", err, err)
		}
	}

	fkErrs := []error{
		fmt.Errorf("insert: %w", &fakePgError{state: "23503", msg: "pg fk"}),
		fmt.Errorf("insert: %w", &fakeModerncSQLiteError{code: 787, msg: "sqlite fk"}),
		fmt.Errorf("insert: %w", &MySQLError{Number: 1452, Message: "mysql fk"}),
		&fakeMattnSQLiteError{ExtendedCode: 787, msg: "mattn fk"},
		errors.New("FOREIGN KEY constraint failed"),
	}
	for _, err := range fkErrs {
		if !db.IsForeignKeyViolation(err) {
			t.Fatalf("expected IsForeignKeyViolation(true) for %T (%v)", err, err)
		}
		if db.IsUniqueViolation(err) {
			t.Fatalf("unexpected IsUniqueViolation(true) for %T (%v)", err, err)
		}
	}
}

type fakePgError struct {
	state string
	msg   string
}

func (e *fakePgError) Error() string    { return e.msg }
func (e *fakePgError) SQLState() string { return e.state }

type fakeModerncSQLiteError struct {
	code int
	msg  string
}

func (e *fakeModerncSQLiteError) Error() string { return e.msg }
func (e *fakeModerncSQLiteError) Code() int     { return e.code }

type fakeMattnSQLiteError struct {
	ExtendedCode int
	msg          string
}

func (e *fakeMattnSQLiteError) Error() string { return e.msg }
