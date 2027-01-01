package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCLIExecuteFlagsAfterPositionalAndMigrateNew(t *testing.T) {
	t.Parallel()

	dir := filepath.Join(t.TempDir(), "cliapp")
	var stdout, stderr bytes.Buffer

	code := execute(
		t.Context(),
		[]string{
			"new", "cliapp",
			"--module", "github.com/example/cliapp",
			"--database", "postgres",
			"--frontend", "none",
			"--minimal",
			"--dir", dir,
			"--skip-install",
		},
		strings.NewReader(""),
		&stdout,
		&stderr,
		false,
	)
	if code != 0 {
		t.Fatalf("bridge new exited %d: stderr=%s", code, stderr.String())
	}

	goMod, err := os.ReadFile(filepath.Join(dir, "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(goMod), "module github.com/example/cliapp") ||
		!strings.Contains(string(goMod), "github.com/jackc/pgx/v5") {
		t.Fatalf("unexpected go.mod:\n%s", string(goMod))
	}

	// Test bridge migrate new inside the generated migrations directory
	migDir := filepath.Join(dir, "internal", "db", "migrations")
	stdout.Reset()
	stderr.Reset()
	code = execute(
		t.Context(),
		[]string{"migrate", "new", "add_sessions", "--dir", migDir},
		strings.NewReader(""),
		&stdout,
		&stderr,
		false,
	)
	if code != 0 {
		t.Fatalf("bridge migrate new exited %d: stderr=%s", code, stderr.String())
	}
	if _, statErr := os.Stat(filepath.Join(migDir, "00002_add_sessions.sql")); statErr != nil {
		t.Fatalf("expected 00002_add_sessions.sql to exist: %v", statErr)
	}
}

func TestCLIInteractiveWizardPromptsForOmittedOptions(t *testing.T) {
	t.Parallel()

	dir := filepath.Join(t.TempDir(), "wizardapp")
	// Simulated TTY answers:
	// 1. Project name: "wizardapp"
	// 2. Go module path: Enter (accept default "wizardapp")
	// 3. Database engine: "3" (mysql)
	// 4. Frontend stack: "svelte"
	userInput := "wizardapp\n\n3\nsvelte\n"

	var stdout, stderr bytes.Buffer
	code := execute(
		t.Context(),
		[]string{"new", "--dir", dir, "--skip-install"},
		strings.NewReader(userInput),
		&stdout,
		&stderr,
		true,
	)
	if code != 0 {
		t.Fatalf("interactive bridge new exited %d\nstdout=%s\nstderr=%s", code, stdout.String(), stderr.String())
	}

	sqlcBytes, err := os.ReadFile(filepath.Join(dir, "sqlc.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(sqlcBytes), `engine: "mysql"`) {
		t.Fatalf("expected mysql engine from interactive prompt choice 3:\n%s", string(sqlcBytes))
	}
	if _, statErr := os.Stat(filepath.Join(dir, "web", "package.json")); statErr != nil {
		t.Fatalf("expected svelte web/package.json to exist: %v", statErr)
	}
}

func TestCLIVersionHelpAndUnknownCommand(t *testing.T) {
	t.Parallel()

	var stdout, stderr bytes.Buffer
	if code := execute(t.Context(), []string{"version"}, strings.NewReader(""), &stdout, &stderr, false); code != 0 {
		t.Fatalf("version exited %d", code)
	}
	if !strings.HasPrefix(stdout.String(), "bridge ") {
		t.Fatalf("unexpected version output %q", stdout.String())
	}

	stdout.Reset()
	if code := execute(t.Context(), []string{"help"}, strings.NewReader(""), &stdout, &stderr, false); code != 0 {
		t.Fatalf("help exited %d", code)
	}

	stderr.Reset()
	if code := execute(t.Context(), []string{"bogus"}, strings.NewReader(""), &stdout, &stderr, false); code == 0 {
		t.Fatal("expected non-zero exit code for unknown command")
	}
}
