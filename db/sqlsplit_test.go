package db

import (
	"strings"
	"testing"
)

func TestSplitSQLStatementsHandlesQuotesCommentsTriggersAndDollarQuotes(t *testing.T) {
	t.Parallel()

	sqlInput := `
-- Leading comment before first statement
CREATE TABLE users (
	id BIGINT PRIMARY KEY,
	note TEXT DEFAULT 'hello; world -- not a comment; ''still string''',
	"weird;col" TEXT,
	` + "`mysql;col`" + ` TEXT
); /* inline block comment; with semicolons */

CREATE TRIGGER trg_users_audit
AFTER INSERT ON users
BEGIN
	INSERT INTO audit_log (msg) VALUES (
		CASE WHEN NEW.id > 0 THEN 'ok;1' ELSE 'no;0' END
	);
	UPDATE stats SET count = count + 1;
END;

CREATE OR REPLACE FUNCTION touch_updated_at() RETURNS trigger AS $fn$
BEGIN
	NEW.updated_at := NOW();
	RETURN NEW;
END;
$fn$ LANGUAGE plpgsql;

-- Trailing comment with ; inside it
`

	stmts, err := splitSQLStatements(sqlInput)
	if err != nil {
		t.Fatalf("splitSQLStatements failed: %v", err)
	}
	if len(stmts) != 3 {
		t.Fatalf("got %d statements, want 3:\n%#v", len(stmts), stmts)
	}
	if !strings.Contains(stmts[0], "CREATE TABLE users") {
		t.Fatalf("unexpected stmt[0]: %s", stmts[0])
	}
	if !strings.HasPrefix(stmts[1], "CREATE TRIGGER trg_users_audit") || !strings.HasSuffix(stmts[1], "END") {
		t.Fatalf("unexpected trigger stmt[1]: %s", stmts[1])
	}
	if !strings.Contains(stmts[2], "$fn$") || !strings.HasSuffix(stmts[2], "LANGUAGE plpgsql") {
		t.Fatalf("unexpected function stmt[2]: %s", stmts[2])
	}
}

func TestSplitSQLStatementsRejectsUnterminatedConstructs(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		sql  string
	}{
		{name: "unterminated single quote", sql: "INSERT INTO t VALUES ('unclosed);"},
		{name: "unterminated block comment", sql: "SELECT 1; /* never closed"},
		{name: "unterminated dollar quote", sql: "CREATE FUNCTION f() AS $$ BEGIN END;"},
		{name: "unterminated trigger block", sql: "CREATE TRIGGER t AFTER INSERT ON u BEGIN INSERT INTO a VALUES (1);"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if _, err := splitSQLStatements(tc.sql); err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
		})
	}
}
