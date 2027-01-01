// Command bridge scaffolds single-binary Go + sqlc + SvelteKit web applications
// and creates sequential SQL migration files.
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"

	"github.com/codedbyshoe/bridge/internal/scaffold"
)

func main() {
	code := execute(
		context.Background(),
		os.Args[1:],
		os.Stdin,
		os.Stdout,
		os.Stderr,
		isTerminalFile(os.Stdin) && isTerminalFile(os.Stdout),
	)
	if code != 0 {
		os.Exit(code)
	}
}

func execute(
	ctx context.Context,
	args []string,
	stdin io.Reader,
	stdout io.Writer,
	stderr io.Writer,
	interactive bool,
) int {
	if len(args) == 0 {
		printRootUsage(stdout)
		return 0
	}

	switch args[0] {
	case "new":
		if err := runNew(ctx, args[1:], stdin, stdout, stderr, interactive); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return 0
			}
			_, _ = fmt.Fprintln(stderr, "error:", err)
			return 1
		}
		return 0

	case "migrate":
		if err := runMigrate(args[1:], stdout, stderr); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return 0
			}
			_, _ = fmt.Fprintln(stderr, "error:", err)
			return 1
		}
		return 0

	case "version", "--version", "-v":
		_, _ = fmt.Fprintf(stdout, "bridge %s\n", detectBridgeVersion())
		return 0

	case "help", "--help", "-h":
		printRootUsage(stdout)
		return 0

	default:
		_, _ = fmt.Fprintf(stderr, "error: unknown command %q\n\n", args[0])
		printRootUsage(stderr)
		return 1
	}
}

func runNew(
	ctx context.Context,
	rawArgs []string,
	stdin io.Reader,
	stdout io.Writer,
	stderr io.Writer,
	interactive bool,
) error {
	fs := flag.NewFlagSet("bridge new", flag.ContinueOnError)
	fs.SetOutput(stderr)

	var (
		modulePath  string
		database    string
		frontend    string
		targetDir   string
		minimal     bool
		skipInstall bool
		assumeYes   bool
	)

	fs.StringVar(&modulePath, "module", "", "Go module path (defaults to project name)")
	fs.StringVar(&database, "database", scaffold.DatabaseSQLite, "Database engine: sqlite, postgres, mysql, or none")
	fs.StringVar(&frontend, "frontend", scaffold.FrontendSvelte, "Frontend stack: svelte or none")
	fs.StringVar(&targetDir, "dir", "", "Output directory (defaults to ./<name>)")
	fs.BoolVar(&minimal, "minimal", false, "Scaffold a minimal app shell without the starter notes example")
	fs.BoolVar(&skipInstall, "skip-install", false, "Skip post-scaffold git init, go mod tidy, and pnpm install")
	fs.BoolVar(&assumeYes, "yes", false, "Accept defaults without interactive prompts")
	fs.BoolVar(&assumeYes, "y", false, "Shorthand for --yes")

	fs.Usage = func() {
		_, _ = fmt.Fprintln(stderr, `Usage:
  bridge new [name] [flags]

Flags:
  --module <path>       Go module path (default: <name>)
  --database <engine>   sqlite | postgres | mysql | none (default: sqlite)
  --frontend <stack>    svelte | none (default: svelte)
  --dir <path>          Destination directory (default: ./<name>)
  --minimal             Omit starter notes example migration, handlers, and UI
  --skip-install        Skip git init, go mod tidy, and pnpm install
  -y, --yes             Accept defaults without interactive prompts`)
	}

	boolFlags := map[string]bool{
		"minimal":      true,
		"skip-install": true,
		"yes":          true,
		"y":            true,
		"help":         true,
		"h":            true,
	}
	reordered := reorderFlagsFirst(rawArgs, boolFlags)
	if err := fs.Parse(reordered); err != nil {
		return err
	}

	visited := make(map[string]bool)
	fs.Visit(func(f *flag.Flag) {
		visited[f.Name] = true
	})

	posArgs := fs.Args()
	if len(posArgs) > 1 {
		return fmt.Errorf("expected at most 1 project name argument, got %d (%v)", len(posArgs), posArgs)
	}

	var projectName string
	if len(posArgs) == 1 {
		projectName = strings.TrimSpace(posArgs[0])
	}

	usePrompts := interactive && !assumeYes
	if usePrompts {
		reader := bufio.NewReader(stdin)
		_, _ = fmt.Fprint(stdout, "\n  bridge — single-binary Go web application scaffolder\n\n")

		if projectName == "" {
			val, err := promptText(reader, stdout, "Project name", "myapp", scaffold.ValidateProjectName)
			if err != nil {
				return err
			}
			projectName = val
		} else if err := scaffold.ValidateProjectName(projectName); err != nil {
			return err
		}

		if !visited["module"] {
			val, err := promptText(reader, stdout, "Go module path", projectName, scaffold.ValidateModulePath)
			if err != nil {
				return err
			}
			modulePath = val
		}

		if !visited["database"] {
			val, err := promptSelect(reader, stdout, "Database engine", []selectChoice{
				{value: scaffold.DatabaseSQLite, desc: "Embedded SQLite with WAL & production pragmas"},
				{value: scaffold.DatabasePostgres, desc: "PostgreSQL via pgx/v5/stdlib"},
				{value: scaffold.DatabaseMySQL, desc: "MySQL / MariaDB via go-sql-driver/mysql"},
				{value: scaffold.DatabaseNone, desc: "Stateless service (no database layer)"},
			}, scaffold.DatabaseSQLite)
			if err != nil {
				return err
			}
			database = val
		}

		if !visited["frontend"] {
			val, err := promptSelect(reader, stdout, "Frontend stack", []selectChoice{
				{value: scaffold.FrontendSvelte, desc: "Embedded SvelteKit (adapter-static) + Svelte 5 + tsgen"},
				{value: scaffold.FrontendNone, desc: "Go API server only"},
			}, scaffold.FrontendSvelte)
			if err != nil {
				return err
			}
			frontend = val
		}
		_, _ = fmt.Fprintln(stdout)
	}

	if projectName == "" {
		return errors.New("project name is required (usage: bridge new <name> [flags])")
	}

	_, _ = fmt.Fprintf(stdout, "Scaffolding %s (database=%s, frontend=%s)...\n", projectName, database, frontend)

	res, err := scaffold.Generate(ctx, scaffold.Options{
		ProjectName:   projectName,
		ModulePath:    modulePath,
		Database:      database,
		Frontend:      frontend,
		TargetDir:     targetDir,
		BridgeVersion: detectBridgeVersion(),
		Minimal:       minimal,
		SkipInstall:   skipInstall,
		Stdout:        stdout,
		Stderr:        stderr,
	})
	if err != nil {
		return err
	}

	relDir := res.TargetDir
	if cwd, cwdErr := os.Getwd(); cwdErr == nil {
		if rel, relErr := filepath.Rel(cwd, res.TargetDir); relErr == nil && !strings.HasPrefix(rel, "..") {
			relDir = rel
		}
	}

	_, _ = fmt.Fprintf(stdout, "\nCreated %s (%d files).\n\nNext steps:\n", relDir, len(res.FilesWritten))
	_, _ = fmt.Fprintf(stdout, "  cd %s\n", relDir)
	_, _ = fmt.Fprintln(stdout, "  cp .env.example .env")
	if skipInstall {
		_, _ = fmt.Fprintln(stdout, "  go mod tidy")
		if strings.EqualFold(frontend, scaffold.FrontendSvelte) {
			_, _ = fmt.Fprintln(stdout, "  pnpm --dir web install")
		}
	}
	_, _ = fmt.Fprintln(stdout, "  make dev")
	return nil
}

func runMigrate(rawArgs []string, stdout, stderr io.Writer) error {
	if len(rawArgs) == 0 || rawArgs[0] == "help" || rawArgs[0] == "--help" || rawArgs[0] == "-h" {
		_, _ = fmt.Fprintln(stdout, `Usage:
  bridge migrate new <name> [--dir internal/db/migrations]`)
		return nil
	}

	if rawArgs[0] != "new" {
		return fmt.Errorf("unknown migrate subcommand %q (expected: bridge migrate new <name>)", rawArgs[0])
	}

	fs := flag.NewFlagSet("bridge migrate new", flag.ContinueOnError)
	fs.SetOutput(stderr)

	var dir string
	fs.StringVar(&dir, "dir", filepath.Join("internal", "db", "migrations"), "Migrations directory")

	reordered := reorderFlagsFirst(rawArgs[1:], map[string]bool{"help": true, "h": true})
	if err := fs.Parse(reordered); err != nil {
		return err
	}

	pos := fs.Args()
	if len(pos) == 0 {
		return errors.New("migration name is required (usage: bridge migrate new <name>)")
	}
	rawName := strings.Join(pos, "_")

	createdPath, err := scaffold.CreateMigration(dir, rawName)
	if err != nil {
		return err
	}

	_, _ = fmt.Fprintf(stdout, "Created migration %s\n", createdPath)
	return nil
}

func reorderFlagsFirst(args []string, boolFlags map[string]bool) []string {
	var flagsPart, posPart []string

	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			posPart = append(posPart, args[i+1:]...)
			break
		}
		if !strings.HasPrefix(arg, "-") || arg == "-" {
			posPart = append(posPart, arg)
			continue
		}

		flagsPart = append(flagsPart, arg)
		trimmed := strings.TrimLeft(arg, "-")
		if strings.Contains(trimmed, "=") || boolFlags[trimmed] {
			continue
		}
		if i+1 < len(args) {
			i++
			flagsPart = append(flagsPart, args[i])
		}
	}

	return append(flagsPart, posPart...)
}

func detectBridgeVersion() string {
	if info, ok := debug.ReadBuildInfo(); ok {
		v := strings.TrimSpace(info.Main.Version)
		if v != "" && v != "(devel)" {
			return v
		}
	}
	return scaffold.DefaultBridgeVersion
}

func printRootUsage(w io.Writer) {
	_, _ = fmt.Fprintln(w, `bridge — single-binary Go web toolkit & project scaffolder

Usage:
  bridge <command> [arguments]

Commands:
  new [name]            Scaffold a new single-binary bridge web application
  migrate new <name>    Create the next sequential zero-padded SQL migration
  version               Print the bridge CLI version
  help                  Show command usage

Run "bridge new --help" for project scaffolding options.`)
}
