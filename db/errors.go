package db

import (
	"database/sql"
	"errors"
	"reflect"
	"strings"
)

// IsNotFound reports whether err is (or wraps) [sql.ErrNoRows].
func IsNotFound(err error) bool {
	return errors.Is(err, sql.ErrNoRows)
}

// IsUniqueViolation reports whether err was caused by a UNIQUE or PRIMARY KEY
// constraint violation across SQLite (modernc.org/sqlite, mattn/go-sqlite3),
// PostgreSQL (pgx/v5, lib/pq SQLSTATE 23505), or MySQL (Error 1062) without
// requiring callers to import database driver packages.
func IsUniqueViolation(err error) bool {
	return walkErrorTree(err, matchUniqueViolation)
}

// IsForeignKeyViolation reports whether err was caused by a FOREIGN KEY
// constraint violation across SQLite (extended code 787), PostgreSQL
// (SQLSTATE 23503), or MySQL (Errors 1451 / 1452).
func IsForeignKeyViolation(err error) bool {
	return walkErrorTree(err, matchForeignKeyViolation)
}

const (
	sqliteConstraintForeignKey = 787
	sqliteConstraintPrimaryKey = 1555
	sqliteConstraintUnique     = 2067

	postgresForeignKeyViolation = "23503"
	postgresUniqueViolation     = "23505"

	mysqlDupEntry          = 1062
	mysqlRowIsReferenced2  = 1451
	mysqlNoReferencedRow2  = 1452
)

type sqlStater interface {
	SQLState() string
}

type intCoder interface {
	Code() int
}

func walkErrorTree(err error, pred func(error) bool) bool {
	if err == nil {
		return false
	}
	if pred(err) {
		return true
	}

	switch u := err.(type) {
	case interface{ Unwrap() error }:
		return walkErrorTree(u.Unwrap(), pred)
	case interface{ Unwrap() []error }:
		for _, child := range u.Unwrap() {
			if walkErrorTree(child, pred) {
				return true
			}
		}
	}
	return false
}

func matchUniqueViolation(err error) bool {
	if st, ok := err.(sqlStater); ok && st.SQLState() == postgresUniqueViolation {
		return true
	}
	if c, ok := err.(intCoder); ok {
		code := c.Code()
		if code == sqliteConstraintUnique || code == sqliteConstraintPrimaryKey {
			return true
		}
	}
	if code, ok := extractMySQLNumber(err); ok && code == mysqlDupEntry {
		return true
	}
	if ext, ok := extractSQLiteExtendedCode(err); ok && (ext == sqliteConstraintUnique || ext == sqliteConstraintPrimaryKey) {
		return true
	}

	lower := strings.ToLower(err.Error())
	return strings.Contains(lower, "unique constraint failed") ||
		strings.Contains(lower, "duplicate key value violates unique constraint") ||
		(strings.Contains(lower, "duplicate entry ") && strings.Contains(lower, " for key "))
}

func matchForeignKeyViolation(err error) bool {
	if st, ok := err.(sqlStater); ok && st.SQLState() == postgresForeignKeyViolation {
		return true
	}
	if c, ok := err.(intCoder); ok && c.Code() == sqliteConstraintForeignKey {
		return true
	}
	if code, ok := extractMySQLNumber(err); ok && (code == mysqlRowIsReferenced2 || code == mysqlNoReferencedRow2) {
		return true
	}
	if ext, ok := extractSQLiteExtendedCode(err); ok && ext == sqliteConstraintForeignKey {
		return true
	}

	lower := strings.ToLower(err.Error())
	return strings.Contains(lower, "foreign key constraint failed") ||
		strings.Contains(lower, "violates foreign key constraint") ||
		strings.Contains(lower, "a foreign key constraint fails")
}

func extractMySQLNumber(err error) (uint16, bool) {
	v := reflect.ValueOf(err)
	if v.Kind() == reflect.Pointer {
		if v.IsNil() {
			return 0, false
		}
		v = v.Elem()
	}
	if v.Kind() != reflect.Struct || v.Type().Name() != "MySQLError" {
		return 0, false
	}
	f := v.FieldByName("Number")
	if !f.IsValid() || f.Kind() != reflect.Uint16 {
		return 0, false
	}
	return uint16(f.Uint()), true
}

func extractSQLiteExtendedCode(err error) (int, bool) {
	v := reflect.ValueOf(err)
	if v.Kind() == reflect.Pointer {
		if v.IsNil() {
			return 0, false
		}
		v = v.Elem()
	}
	if v.Kind() != reflect.Struct {
		return 0, false
	}
	f := v.FieldByName("ExtendedCode")
	if !f.IsValid() || !f.CanInt() {
		return 0, false
	}
	return int(f.Int()), true
}
