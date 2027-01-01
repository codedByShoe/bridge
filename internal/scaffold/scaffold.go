// Package scaffold generates new single-binary Go + sqlc + SvelteKit projects
// and zero-padded SQL migration files for cmd/bridge.
package scaffold

import (
	"bytes"
	"context"
	"embed"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"text/template"
	"unicode"
)

// Database constants supported by [Options.Database].
const (
	DatabaseSQLite   = "sqlite"
	DatabasePostgres = "postgres"
	DatabaseMySQL    = "mysql"
	DatabaseNone     = "none"
)

// Frontend constants supported by [Options.Frontend].
const (
	FrontendSvelte = "svelte"
	FrontendNone   = "none"
)

// DefaultBridgeVersion is written into generated go.mod files when
// Options.BridgeVersion is unset and build info does not carry a tagged module version.
const DefaultBridgeVersion = "v0.2.0"

// Options configures [Generate] for creating a new bridge application.
type Options struct {
	ProjectName   string
	ModulePath    string
	Database      string
	Frontend      string
	TargetDir     string
	BridgeVersion string
	Minimal       bool
	SkipInstall   bool
	Stdout        io.Writer
	Stderr        io.Writer
}

// Result reports the generated directory, files written, and post-scaffold setup actions.
type Result struct {
	TargetDir    string
	FilesWritten []string
	StepsRun     []string
	Warnings     []string
}

// Generate validates opts, renders the project directory tree into TargetDir,
// and runs post-scaffold setup commands unless SkipInstall is true.
func Generate(ctx context.Context, opts Options) (Result, error) {
	resolved, data, err := normalizeAndValidateOptions(opts)
	if err != nil {
		return Result{}, err
	}

	if err := ensureEmptyTargetDir(resolved.TargetDir); err != nil {
		return Result{}, err
	}

	specs := selectTemplateSpecs(resolved)
	written := make([]string, 0, len(specs))

	for _, spec := range specs {
		content, renderErr := renderTemplateFile(spec.tmplPath, data, spec.literal)
		if renderErr != nil {
			return Result{}, renderErr
		}

		destPath := filepath.Join(resolved.TargetDir, filepath.FromSlash(spec.outPath))
		if err := os.MkdirAll(filepath.Dir(destPath), 0o755); err != nil {
			return Result{}, fmt.Errorf("scaffold: create directory for %q: %w", spec.outPath, err)
		}
		if err := os.WriteFile(destPath, content, 0o644); err != nil {
			return Result{}, fmt.Errorf("scaffold: write %q: %w", spec.outPath, err)
		}
		written = append(written, spec.outPath)
	}

	res := Result{
		TargetDir:    resolved.TargetDir,
		FilesWritten: written,
	}

	if !resolved.SkipInstall {
		runPostSetup(ctx, resolved, &res)
	}

	return res, nil
}

// ValidateProjectName checks that name is a safe directory/binary identifier.
func ValidateProjectName(name string) error {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return errors.New("project name must not be empty")
	}
	for i, r := range trimmed {
		if i == 0 {
			if !unicode.IsLetter(r) {
				return fmt.Errorf("project name %q must start with a letter", trimmed)
			}
			continue
		}
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '-' && r != '_' {
			return fmt.Errorf("project name %q may only contain letters, digits, '-' or '_'", trimmed)
		}
	}
	return nil
}

// ValidateModulePath checks that mod is a valid Go module path token.
func ValidateModulePath(mod string) error {
	trimmed := strings.TrimSpace(mod)
	if trimmed == "" {
		return errors.New("module path must not be empty")
	}
	if strings.ContainsAny(trimmed, " \t\r\n\\") || strings.HasPrefix(trimmed, "/") || strings.HasSuffix(trimmed, "/") {
		return fmt.Errorf("invalid Go module path %q", trimmed)
	}
	return nil
}

//go:embed all:templates
var templatesFS embed.FS

type templateData struct {
	ProjectName       string
	ModulePath        string
	BridgeVersion     string
	Database          string
	Frontend          string
	Minimal           bool
	HasDB             bool
	HasFrontend       bool
	IsSQLite          bool
	IsPostgres        bool
	IsMySQL           bool
	DriverImport      string
	DriverModPath     string
	DriverModVersion  string
	DefaultDBURL      string
	SQLCEngine        string
	BridgeDialectExpr string
}

type templateSpec struct {
	tmplPath string
	outPath  string
	literal  bool
}

func normalizeAndValidateOptions(opts Options) (Options, templateData, error) {
	opts.ProjectName = strings.TrimSpace(opts.ProjectName)
	if err := ValidateProjectName(opts.ProjectName); err != nil {
		return Options{}, templateData{}, fmt.Errorf("scaffold: %w", err)
	}

	opts.ModulePath = strings.TrimSpace(opts.ModulePath)
	if opts.ModulePath == "" {
		opts.ModulePath = opts.ProjectName
	}
	if err := ValidateModulePath(opts.ModulePath); err != nil {
		return Options{}, templateData{}, fmt.Errorf("scaffold: %w", err)
	}

	opts.Database = strings.ToLower(strings.TrimSpace(opts.Database))
	if opts.Database == "" {
		opts.Database = DatabaseSQLite
	}
	switch opts.Database {
	case DatabaseSQLite, DatabasePostgres, DatabaseMySQL, DatabaseNone:
	default:
		return Options{}, templateData{}, fmt.Errorf(
			"scaffold: unsupported --database %q (expected sqlite, postgres, mysql, or none)",
			opts.Database,
		)
	}

	opts.Frontend = strings.ToLower(strings.TrimSpace(opts.Frontend))
	if opts.Frontend == "" {
		opts.Frontend = FrontendSvelte
	}
	switch opts.Frontend {
	case FrontendSvelte, FrontendNone:
	default:
		return Options{}, templateData{}, fmt.Errorf(
			"scaffold: unsupported --frontend %q (expected svelte or none)",
			opts.Frontend,
		)
	}

	opts.TargetDir = strings.TrimSpace(opts.TargetDir)
	if opts.TargetDir == "" {
		opts.TargetDir = opts.ProjectName
	}
	absTarget, err := filepath.Abs(opts.TargetDir)
	if err != nil {
		return Options{}, templateData{}, fmt.Errorf("scaffold: resolve target directory: %w", err)
	}
	opts.TargetDir = absTarget

	opts.BridgeVersion = strings.TrimSpace(opts.BridgeVersion)
	if opts.BridgeVersion == "" || opts.BridgeVersion == "(devel)" {
		opts.BridgeVersion = DefaultBridgeVersion
	}
	if opts.Stdout == nil {
		opts.Stdout = io.Discard
	}
	if opts.Stderr == nil {
		opts.Stderr = io.Discard
	}

	td := templateData{
		ProjectName:   opts.ProjectName,
		ModulePath:    opts.ModulePath,
		BridgeVersion: opts.BridgeVersion,
		Database:      opts.Database,
		Frontend:      opts.Frontend,
		Minimal:       opts.Minimal,
		HasDB:         opts.Database != DatabaseNone,
		HasFrontend:   opts.Frontend == FrontendSvelte,
		IsSQLite:      opts.Database == DatabaseSQLite,
		IsPostgres:    opts.Database == DatabasePostgres,
		IsMySQL:       opts.Database == DatabaseMySQL,
	}

	switch opts.Database {
	case DatabaseSQLite:
		td.DriverImport = "modernc.org/sqlite"
		td.DriverModPath = "modernc.org/sqlite"
		td.DriverModVersion = "v1.37.0"
		td.DefaultDBURL = "sqlite:./data/" + opts.ProjectName + ".db"
		td.SQLCEngine = "sqlite"
		td.BridgeDialectExpr = "db.SQLite"
	case DatabasePostgres:
		td.DriverImport = "github.com/jackc/pgx/v5/stdlib"
		td.DriverModPath = "github.com/jackc/pgx/v5"
		td.DriverModVersion = "v5.7.4"
		td.DefaultDBURL = "postgres://postgres:postgres@localhost:5432/" + strings.ReplaceAll(opts.ProjectName, "-", "_") + "?sslmode=disable"
		td.SQLCEngine = "postgresql"
		td.BridgeDialectExpr = "db.Postgres"
	case DatabaseMySQL:
		td.DriverImport = "github.com/go-sql-driver/mysql"
		td.DriverModPath = "github.com/go-sql-driver/mysql"
		td.DriverModVersion = "v1.9.2"
		td.DefaultDBURL = "root:password@tcp(127.0.0.1:3306)/" + strings.ReplaceAll(opts.ProjectName, "-", "_") + "?parseTime=true"
		td.SQLCEngine = "mysql"
		td.BridgeDialectExpr = "db.MySQL"
	}

	return opts, td, nil
}

func ensureEmptyTargetDir(dir string) error {
	info, err := os.Stat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return os.MkdirAll(dir, 0o755)
	}
	if err != nil {
		return fmt.Errorf("scaffold: inspect target directory %q: %w", dir, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("scaffold: target path %q exists and is not a directory", dir)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return fmt.Errorf("scaffold: read target directory %q: %w", dir, err)
	}
	if len(entries) > 0 {
		return fmt.Errorf("scaffold: target directory %q already exists and is not empty", dir)
	}
	return nil
}

func selectTemplateSpecs(opts Options) []templateSpec {
	specs := []templateSpec{
		{tmplPath: "templates/AGENTS.md.tmpl", outPath: "AGENTS.md"},
		{tmplPath: "templates/Makefile.tmpl", outPath: "Makefile"},
		{tmplPath: "templates/README.md.tmpl", outPath: "README.md"},
		{tmplPath: "templates/_gitignore.tmpl", outPath: ".gitignore"},
		{tmplPath: "templates/_env.example.tmpl", outPath: ".env.example"},
		{tmplPath: "templates/go.mod.tmpl", outPath: "go.mod"},
		{tmplPath: "templates/cmd/server/main.go.tmpl", outPath: "cmd/server/main.go"},
		{tmplPath: "templates/internal/appconfig/config.go.tmpl", outPath: "internal/appconfig/config.go"},
		{tmplPath: "templates/internal/routes/routes.go.tmpl", outPath: "internal/routes/routes.go"},
		{tmplPath: "templates/internal/routes/routes_test.go.tmpl", outPath: "internal/routes/routes_test.go"},
	}

	if !opts.Minimal {
		specs = append(specs,
			templateSpec{tmplPath: "templates/internal/routes/notes.go.tmpl", outPath: "internal/routes/notes.go"},
		)
	}

	if opts.Database != DatabaseNone {
		specs = append(specs,
			templateSpec{tmplPath: "templates/sqlc.yaml.tmpl", outPath: "sqlc.yaml"},
			templateSpec{tmplPath: "templates/internal/db/migrations.go.tmpl", outPath: "internal/db/migrations.go"},
			templateSpec{tmplPath: "templates/internal/db/dbgen/db.go.tmpl", outPath: "internal/db/dbgen/db.go"},
		)
		if opts.Minimal {
			specs = append(specs,
				templateSpec{tmplPath: "templates/internal/db/migrations/00001_init.sql.tmpl", outPath: "internal/db/migrations/00001_init.sql"},
				templateSpec{tmplPath: "templates/internal/db/queries/metadata.sql.tmpl", outPath: "internal/db/queries/metadata.sql"},
				templateSpec{tmplPath: "templates/internal/db/dbgen/metadata.sql.go.tmpl", outPath: "internal/db/dbgen/metadata.sql.go"},
			)
		} else {
			specs = append(specs,
				templateSpec{tmplPath: "templates/internal/db/migrations/00001_create_notes.sql.tmpl", outPath: "internal/db/migrations/00001_create_notes.sql"},
				templateSpec{tmplPath: "templates/internal/db/queries/notes.sql.tmpl", outPath: "internal/db/queries/notes.sql"},
				templateSpec{tmplPath: "templates/internal/db/dbgen/models.go.tmpl", outPath: "internal/db/dbgen/models.go"},
				templateSpec{tmplPath: "templates/internal/db/dbgen/notes.sql.go.tmpl", outPath: "internal/db/dbgen/notes.sql.go"},
			)
		}
	}

	if opts.Frontend == FrontendSvelte {
		specs = append(specs,
			templateSpec{tmplPath: "templates/cmd/tsgen/main.go.tmpl", outPath: "cmd/tsgen/main.go"},
			templateSpec{tmplPath: "templates/web/embed.go.tmpl", outPath: "web/embed.go", literal: true},
			templateSpec{tmplPath: "templates/web/build/_keep.tmpl", outPath: "web/build/.keep", literal: true},
			templateSpec{tmplPath: "templates/web/package.json.tmpl", outPath: "web/package.json"},
			templateSpec{tmplPath: "templates/web/tsconfig.json.tmpl", outPath: "web/tsconfig.json", literal: true},
			templateSpec{tmplPath: "templates/web/vite.config.ts.tmpl", outPath: "web/vite.config.ts", literal: true},
			templateSpec{tmplPath: "templates/web/src/app.html.tmpl", outPath: "web/src/app.html"},
			templateSpec{tmplPath: "templates/web/src/app.css.tmpl", outPath: "web/src/app.css", literal: true},
			templateSpec{tmplPath: "templates/web/src/lib/api.gen.ts.tmpl", outPath: "web/src/lib/api.gen.ts"},
			templateSpec{tmplPath: "templates/web/src/lib/components/ui/index.ts.tmpl", outPath: "web/src/lib/components/ui/index.ts", literal: true},
			templateSpec{tmplPath: "templates/web/src/lib/components/ui/AppShell.svelte.tmpl", outPath: "web/src/lib/components/ui/AppShell.svelte", literal: true},
			templateSpec{tmplPath: "templates/web/src/lib/components/ui/Badge.svelte.tmpl", outPath: "web/src/lib/components/ui/Badge.svelte", literal: true},
			templateSpec{tmplPath: "templates/web/src/lib/components/ui/Button.svelte.tmpl", outPath: "web/src/lib/components/ui/Button.svelte", literal: true},
			templateSpec{tmplPath: "templates/web/src/lib/components/ui/Card.svelte.tmpl", outPath: "web/src/lib/components/ui/Card.svelte", literal: true},
			templateSpec{tmplPath: "templates/web/src/lib/components/ui/DataTable.svelte.tmpl", outPath: "web/src/lib/components/ui/DataTable.svelte", literal: true},
			templateSpec{tmplPath: "templates/web/src/lib/components/ui/Drawer.svelte.tmpl", outPath: "web/src/lib/components/ui/Drawer.svelte", literal: true},
			templateSpec{tmplPath: "templates/web/src/lib/components/ui/EmptyState.svelte.tmpl", outPath: "web/src/lib/components/ui/EmptyState.svelte", literal: true},
			templateSpec{tmplPath: "templates/web/src/lib/components/ui/Field.svelte.tmpl", outPath: "web/src/lib/components/ui/Field.svelte", literal: true},
			templateSpec{tmplPath: "templates/web/src/lib/components/ui/Input.svelte.tmpl", outPath: "web/src/lib/components/ui/Input.svelte", literal: true},
			templateSpec{tmplPath: "templates/web/src/lib/components/ui/Modal.svelte.tmpl", outPath: "web/src/lib/components/ui/Modal.svelte", literal: true},
			templateSpec{tmplPath: "templates/web/src/lib/components/ui/PageHeader.svelte.tmpl", outPath: "web/src/lib/components/ui/PageHeader.svelte", literal: true},
			templateSpec{tmplPath: "templates/web/src/lib/components/ui/Pagination.svelte.tmpl", outPath: "web/src/lib/components/ui/Pagination.svelte", literal: true},
			templateSpec{tmplPath: "templates/web/src/lib/components/ui/Select.svelte.tmpl", outPath: "web/src/lib/components/ui/Select.svelte", literal: true},
			templateSpec{tmplPath: "templates/web/src/lib/components/ui/StatCard.svelte.tmpl", outPath: "web/src/lib/components/ui/StatCard.svelte", literal: true},
			templateSpec{tmplPath: "templates/web/src/lib/components/ui/Textarea.svelte.tmpl", outPath: "web/src/lib/components/ui/Textarea.svelte", literal: true},
			templateSpec{tmplPath: "templates/web/src/routes/+layout.ts.tmpl", outPath: "web/src/routes/+layout.ts", literal: true},
			templateSpec{tmplPath: "templates/web/src/routes/+layout.svelte.tmpl", outPath: "web/src/routes/+layout.svelte"},
			templateSpec{tmplPath: "templates/web/src/routes/+page.svelte.tmpl", outPath: "web/src/routes/+page.svelte"},
		)
	}

	return specs
}

func renderTemplateFile(tmplPath string, data templateData, literal bool) ([]byte, error) {
	raw, err := templatesFS.ReadFile(tmplPath)
	if err != nil {
		return nil, fmt.Errorf("scaffold: read embedded template %q: %w", tmplPath, err)
	}
	if literal {
		return raw, nil
	}

	// Use [[ and ]] delimiters so Svelte {expr} and Go/Makefile syntax never collide.
	t, err := template.New(tmplPath).Delims("[[", "]]").Option("missingkey=error").Parse(string(raw))
	if err != nil {
		return nil, fmt.Errorf("scaffold: parse template %q: %w", tmplPath, err)
	}

	var buf bytes.Buffer
	if err := t.Execute(&buf, data); err != nil {
		return nil, fmt.Errorf("scaffold: render template %q: %w", tmplPath, err)
	}
	return buf.Bytes(), nil
}
