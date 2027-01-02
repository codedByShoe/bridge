package scaffold_test

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/codedbyshoe/bridge/internal/scaffold"
)

func TestGenerateMatrixCombinationsAndGuardrails(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name       string
		database   string
		frontend   string
		wantFiles  []string
		avoidFiles []string
		wantGoMod  string
		wantSQLC   string
	}{
		{
			name:     "sqlite_svelte_default",
			database: scaffold.DatabaseSQLite,
			frontend: scaffold.FrontendSvelte,
			wantFiles: []string{
				"AGENTS.md",
				"Makefile",
				"sqlc.yaml",
				"internal/db/migrations/00001_create_notes.sql",
				"cmd/tsgen/main.go",
				"web/build/.keep",
				"web/components.json",
				"web/src/lib/utils.ts",
				"web/src/lib/api.gen.ts",
				"web/src/lib/components/ui/button/index.ts",
				"web/src/lib/components/ui/card/index.ts",
				"web/src/lib/components/ui/dialog/index.ts",
				"web/src/lib/components/ui/table/index.ts",
				"web/src/routes/+page.svelte",
				".agents/skills/shadcn-svelte/SKILL.md",
				".agents/skills/shadcn-svelte/rules/styling.md",
			},
			wantGoMod: "modernc.org/sqlite",
			wantSQLC:  `engine: "sqlite"`,
		},
		{
			name:     "postgres_svelte",
			database: scaffold.DatabasePostgres,
			frontend: scaffold.FrontendSvelte,
			wantFiles: []string{
				"sqlc.yaml",
				"internal/db/dbgen/notes.sql.go",
				"web/vite.config.ts",
			},
			wantGoMod: "github.com/jackc/pgx/v5",
			wantSQLC:  `engine: "postgresql"`,
		},
		{
			name:     "mysql_api_only",
			database: scaffold.DatabaseMySQL,
			frontend: scaffold.FrontendNone,
			wantFiles: []string{
				"sqlc.yaml",
				"internal/db/dbgen/notes.sql.go",
			},
			avoidFiles: []string{
				"cmd/tsgen/main.go",
				"web/package.json",
				".agents/skills/shadcn-svelte/SKILL.md",
			},
			wantGoMod: "github.com/go-sql-driver/mysql",
			wantSQLC:  `engine: "mysql"`,
		},
		{
			name:     "stateless_none_none",
			database: scaffold.DatabaseNone,
			frontend: scaffold.FrontendNone,
			wantFiles: []string{
				"AGENTS.md",
				"Makefile",
				"cmd/server/main.go",
				"internal/routes/notes.go",
			},
			avoidFiles: []string{
				"sqlc.yaml",
				"internal/db/migrations.go",
				"web/package.json",
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			target := filepath.Join(t.TempDir(), "sampleapp")
			res, err := scaffold.Generate(t.Context(), scaffold.Options{
				ProjectName: "sampleapp",
				ModulePath:  "example.com/sampleapp",
				Database:    tc.database,
				Frontend:    tc.frontend,
				TargetDir:   target,
				SkipInstall: true,
			})
			if err != nil {
				t.Fatalf("Generate failed: %v", err)
			}
			if len(res.FilesWritten) == 0 {
				t.Fatal("expected FilesWritten to be non-empty")
			}

			for _, wf := range tc.wantFiles {
				if _, statErr := os.Stat(filepath.Join(target, wf)); statErr != nil {
					t.Fatalf("missing expected generated file %q: %v", wf, statErr)
				}
			}
			for _, af := range tc.avoidFiles {
				if _, statErr := os.Stat(filepath.Join(target, af)); statErr == nil {
					t.Fatalf("unexpected file %q generated for stack (%s, %s)", af, tc.database, tc.frontend)
				}
			}

			goModBytes, err := os.ReadFile(filepath.Join(target, "go.mod"))
			if err != nil {
				t.Fatal(err)
			}
			if tc.wantGoMod != "" && !strings.Contains(string(goModBytes), tc.wantGoMod) {
				t.Fatalf("go.mod missing %q:\n%s", tc.wantGoMod, string(goModBytes))
			}

			if tc.wantSQLC != "" {
				sqlcBytes, err := os.ReadFile(filepath.Join(target, "sqlc.yaml"))
				if err != nil {
					t.Fatal(err)
				}
				if !strings.Contains(string(sqlcBytes), tc.wantSQLC) {
					t.Fatalf("sqlc.yaml missing %q:\n%s", tc.wantSQLC, string(sqlcBytes))
				}
			}
		})
	}

	// Non-empty target directory must be rejected to protect existing code.
	nonEmpty := t.TempDir()
	if err := os.WriteFile(filepath.Join(nonEmpty, "existing.txt"), []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := scaffold.Generate(t.Context(), scaffold.Options{
		ProjectName: "demo",
		TargetDir:   nonEmpty,
		SkipInstall: true,
	}); err == nil || !strings.Contains(err.Error(), "not empty") {
		t.Fatalf("expected non-empty directory error, got %v", err)
	}
}

func TestGeneratedProjectCompilesPassesTestsAndMatchesTSGenByteForByte(t *testing.T) {
	t.Parallel()

	repoRoot, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}

	target := filepath.Join(t.TempDir(), "liveapp")
	_, err = scaffold.Generate(t.Context(), scaffold.Options{
		ProjectName: "liveapp",
		ModulePath:  "example.com/liveapp",
		Database:    scaffold.DatabaseNone,
		Frontend:    scaffold.FrontendSvelte,
		TargetDir:   target,
		SkipInstall: true,
	})
	if err != nil {
		t.Fatalf("Generate failed: %v", err)
	}

	// Point generated project's go.mod at the local workspace checkout so
	// verification runs 100% offline inside sandboxes and CI.
	goModPath := filepath.Join(target, "go.mod")
	origMod, err := os.ReadFile(goModPath)
	if err != nil {
		t.Fatal(err)
	}
	replacedMod := string(origMod) + "\nreplace github.com/codedbyshoe/bridge => " + repoRoot + "\n"
	if err := os.WriteFile(goModPath, []byte(replacedMod), 0o600); err != nil {
		t.Fatal(err)
	}

	apiGenPath := filepath.Join(target, "web", "src", "lib", "api.gen.ts")
	preGeneratedTS, err := os.ReadFile(apiGenPath)
	if err != nil {
		t.Fatal(err)
	}

	runGo := func(args ...string) {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "go", args...)
		cmd.Dir = target
		out, runErr := cmd.CombinedOutput()
		if runErr != nil {
			t.Fatalf("go %v failed in scaffolded project: %v\n%s", args, runErr, string(out))
		}
		if args[0] == "fix" && len(bytes.TrimSpace(out)) > 0 {
			t.Fatalf("go fix -diff reported modernizations needed in templates:\n%s", string(out))
		}
	}

	// 1. Zero Go 1.27 modernize diffs, clean go vet, passing generated tests, and single-binary build
	runGo("fix", "-diff", "./...")
	runGo("vet", "./...")
	runGo("test", "./...")
	runGo("build", "-o", filepath.Join(target, "bin", "liveapp"), "./cmd/server")

	// 2. Regenerate web/src/lib/api.gen.ts via cmd/tsgen and verify byte-for-byte parity
	runGo("run", "./cmd/tsgen")
	regeneratedTS, err := os.ReadFile(apiGenPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(preGeneratedTS, regeneratedTS) {
		t.Fatalf(
			"pre-generated api.gen.ts.tmpl drifted from live tsgen output!\n--- EXPECTED (tsgen) ---\n%s",
			string(regeneratedTS),
		)
	}

	// 3. Also compile-check internal packages (appconfig, db, dbgen, routes, cmd/tsgen)
	// across sqlite, postgres, and mysql templates offline!
	for _, dbEngine := range []string{scaffold.DatabaseSQLite, scaffold.DatabasePostgres, scaffold.DatabaseMySQL} {
		dbTarget := filepath.Join(t.TempDir(), "app_"+dbEngine)
		if _, genErr := scaffold.Generate(t.Context(), scaffold.Options{
			ProjectName: "app_" + dbEngine,
			ModulePath:  "example.com/app_" + dbEngine,
			Database:    dbEngine,
			Frontend:    scaffold.FrontendSvelte,
			TargetDir:   dbTarget,
			SkipInstall: true,
		}); genErr != nil {
			t.Fatalf("Generate(%s): %v", dbEngine, genErr)
		}

		// Write an offline go.mod referencing only local bridge so internal packages compile without network.
		offlineMod := "module example.com/app_" + dbEngine + "\n\ngo 1.27\n\nrequire github.com/codedbyshoe/bridge v0.1.0\nreplace github.com/codedbyshoe/bridge => " + repoRoot + "\n"
		if writeErr := os.WriteFile(filepath.Join(dbTarget, "go.mod"), []byte(offlineMod), 0o600); writeErr != nil {
			t.Fatal(writeErr)
		}

		cmd := exec.CommandContext(t.Context(), "go", "build", "./internal/appconfig", "./internal/db/...", "./internal/routes", "./cmd/tsgen", "./web")
		cmd.Dir = dbTarget
		if out, buildErr := cmd.CombinedOutput(); buildErr != nil {
			t.Fatalf("offline go build failed for %s stack: %v\n%s", dbEngine, buildErr, string(out))
		}
	}

	// 4. Verify --minimal mode compiles, passes tests, and matches tsgen byte-for-byte!
	minTarget := filepath.Join(t.TempDir(), "minimalapp")
	if _, genErr := scaffold.Generate(t.Context(), scaffold.Options{
		ProjectName: "minimalapp",
		ModulePath:  "example.com/minimalapp",
		Database:    scaffold.DatabaseNone,
		Frontend:    scaffold.FrontendSvelte,
		TargetDir:   minTarget,
		Minimal:     true,
		SkipInstall: true,
	}); genErr != nil {
		t.Fatalf("Generate(--minimal): %v", genErr)
	}
	if _, statErr := os.Stat(filepath.Join(minTarget, "internal", "routes", "notes.go")); statErr == nil {
		t.Fatal("expected internal/routes/notes.go to be omitted in --minimal mode")
	}

	minGoMod := filepath.Join(minTarget, "go.mod")
	minOrigMod, err := os.ReadFile(minGoMod)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(minGoMod, []byte(string(minOrigMod)+"\nreplace github.com/codedbyshoe/bridge => "+repoRoot+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	minAPIGen := filepath.Join(minTarget, "web", "src", "lib", "api.gen.ts")
	minPreTS, err := os.ReadFile(minAPIGen)
	if err != nil {
		t.Fatal(err)
	}

	for _, args := range [][]string{{"vet", "./..."}, {"test", "./..."}, {"run", "./cmd/tsgen"}} {
		cmd := exec.CommandContext(t.Context(), "go", args...)
		cmd.Dir = minTarget
		if out, cmdErr := cmd.CombinedOutput(); cmdErr != nil {
			t.Fatalf("go %v failed in --minimal project: %v\n%s", args, cmdErr, string(out))
		}
	}
	minPostTS, err := os.ReadFile(minAPIGen)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(minPreTS, minPostTS) {
		t.Fatalf("--minimal api.gen.ts drifted from tsgen output:\n%s", string(minPostTS))
	}
}

func TestCreateMigrationSequentialZeroPaddingAndSlugCleanup(t *testing.T) {
	t.Parallel()

	migDir := filepath.Join(t.TempDir(), "migrations")

	p1, err := scaffold.CreateMigration(migDir, "create users")
	if err != nil {
		t.Fatalf("first CreateMigration: %v", err)
	}
	if filepath.Base(p1) != "00001_create_users.sql" {
		t.Fatalf("got %q, want 00001_create_users.sql", filepath.Base(p1))
	}

	p2, err := scaffold.CreateMigration(migDir, "AddUserOrders-Index")
	if err != nil {
		t.Fatalf("second CreateMigration: %v", err)
	}
	if filepath.Base(p2) != "00002_add_user_orders_index.sql" {
		t.Fatalf("got %q, want 00002_add_user_orders_index.sql", filepath.Base(p2))
	}

	raw, err := os.ReadFile(p2)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "-- migrate:up") || !strings.Contains(string(raw), "-- migrate:down") {
		t.Fatalf("unexpected migration skeleton:\n%s", string(raw))
	}
}
