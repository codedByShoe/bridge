package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// DefaultMigrationsTable is the default table name used to track applied SQL migrations.
const DefaultMigrationsTable = "schema_migrations"

// MigrateConfig customizes [Migrate], [Rollback], and [Status].
type MigrateConfig struct {
	// Dir specifies an optional subdirectory inside the fs.FS containing .sql
	// migration files (for example, "migrations" when embedding with
	// //go:embed migrations/*.sql). Defaults to "." (root of fsys).
	Dir string

	// Table overrides the schema version tracking table name.
	// Defaults to "schema_migrations".
	Table string

	// Logger records applied and rolled-back migrations when non-nil.
	Logger *slog.Logger

	// DisableLock skips session-level advisory locking on Postgres
	// (pg_advisory_lock) and MySQL (GET_LOCK).
	DisableLock bool
}

// MigrationResult summarizes a single applied or rolled-back migration.
type MigrationResult struct {
	Version  int64
	Name     string
	Filename string
	Duration time.Duration
}

// MigrationStatus reports the applied or pending state of a single migration file.
type MigrationStatus struct {
	Version   int64
	Name      string
	Filename  string
	Applied   bool
	AppliedAt time.Time
}

// Migrate discovers all .sql migrations in fsys, verifies their ordering and
// syntax, acquires a session advisory lock when supported, and applies any
// pending "-- migrate:up" migrations in ascending version order.
func Migrate(
	ctx context.Context,
	sqlDB *sql.DB,
	dialect Dialect,
	fsys fs.FS,
	cfg ...MigrateConfig,
) ([]MigrationResult, error) {
	mc, d, err := validateMigrateInputs(sqlDB, dialect, fsys, cfg)
	if err != nil {
		return nil, err
	}

	migrations, err := loadMigrationsFromFS(fsys, mc.Dir)
	if err != nil {
		return nil, err
	}

	conn, unlock, err := acquireMigrationConn(ctx, sqlDB, d, mc)
	if err != nil {
		return nil, err
	}
	defer func() {
		unlock()
		_ = conn.Close()
	}()

	if err := ensureMigrationsTable(ctx, conn, mc.Table); err != nil {
		return nil, err
	}

	applied, err := fetchAppliedMigrations(ctx, conn, mc.Table)
	if err != nil {
		return nil, err
	}

	var results []MigrationResult
	for _, m := range migrations {
		if _, ok := applied[m.version]; ok {
			continue
		}

		start := time.Now()
		if err := applySingleMigration(ctx, conn, d, mc.Table, m, true); err != nil {
			return results, err
		}
		res := MigrationResult{
			Version:  m.version,
			Name:     m.name,
			Filename: m.filename,
			Duration: time.Since(start),
		}
		results = append(results, res)

		if mc.Logger != nil {
			mc.Logger.InfoContext(ctx, "applied database migration",
				"version", m.version,
				"name", m.name,
				"duration_ms", res.Duration.Milliseconds(),
			)
		}
	}

	return results, nil
}

// Rollback reverts the single most recently applied migration using its
// "-- migrate:down" section. If no migrations are currently applied, Rollback
// returns a zero MigrationResult and nil error.
func Rollback(
	ctx context.Context,
	sqlDB *sql.DB,
	dialect Dialect,
	fsys fs.FS,
	cfg ...MigrateConfig,
) (MigrationResult, error) {
	mc, d, err := validateMigrateInputs(sqlDB, dialect, fsys, cfg)
	if err != nil {
		return MigrationResult{}, err
	}

	migrations, err := loadMigrationsFromFS(fsys, mc.Dir)
	if err != nil {
		return MigrationResult{}, err
	}

	conn, unlock, err := acquireMigrationConn(ctx, sqlDB, d, mc)
	if err != nil {
		return MigrationResult{}, err
	}
	defer func() {
		unlock()
		_ = conn.Close()
	}()

	if err := ensureMigrationsTable(ctx, conn, mc.Table); err != nil {
		return MigrationResult{}, err
	}

	applied, err := fetchAppliedMigrations(ctx, conn, mc.Table)
	if err != nil {
		return MigrationResult{}, err
	}
	if len(applied) == 0 {
		return MigrationResult{}, nil
	}

	var highestVersion int64
	for v := range applied {
		if v > highestVersion {
			highestVersion = v
		}
	}

	var target *parsedMigration
	for i := range migrations {
		if migrations[i].version == highestVersion {
			target = &migrations[i]
			break
		}
	}
	if target == nil {
		return MigrationResult{}, fmt.Errorf(
			"db.Rollback: latest applied migration version %d was not found in migration filesystem",
			highestVersion,
		)
	}
	if !target.hasDown || len(target.downStmts) == 0 {
		return MigrationResult{}, fmt.Errorf(
			"db.Rollback: migration %s does not define any SQL statements under \"-- migrate:down\"",
			target.filename,
		)
	}

	start := time.Now()
	if err := applySingleMigration(ctx, conn, d, mc.Table, *target, false); err != nil {
		return MigrationResult{}, err
	}

	res := MigrationResult{
		Version:  target.version,
		Name:     target.name,
		Filename: target.filename,
		Duration: time.Since(start),
	}
	if mc.Logger != nil {
		mc.Logger.InfoContext(ctx, "rolled back database migration",
			"version", target.version,
			"name", target.name,
			"duration_ms", res.Duration.Milliseconds(),
		)
	}
	return res, nil
}

// Status inspects fsys and sqlDB and returns the ordered status of every
// discovered migration file without acquiring a write lock or modifying data.
func Status(
	ctx context.Context,
	sqlDB *sql.DB,
	dialect Dialect,
	fsys fs.FS,
	cfg ...MigrateConfig,
) ([]MigrationStatus, error) {
	mc, _, err := validateMigrateInputs(sqlDB, dialect, fsys, cfg)
	if err != nil {
		return nil, err
	}

	migrations, err := loadMigrationsFromFS(fsys, mc.Dir)
	if err != nil {
		return nil, err
	}

	conn, err := sqlDB.Conn(ctx)
	if err != nil {
		return nil, fmt.Errorf("db.Status: acquire connection: %w", err)
	}
	defer func() { _ = conn.Close() }()

	if err := ensureMigrationsTable(ctx, conn, mc.Table); err != nil {
		return nil, err
	}

	applied, err := fetchAppliedMigrations(ctx, conn, mc.Table)
	if err != nil {
		return nil, err
	}

	statuses := make([]MigrationStatus, 0, len(migrations))
	for _, m := range migrations {
		ts, ok := applied[m.version]
		statuses = append(statuses, MigrationStatus{
			Version:   m.version,
			Name:      m.name,
			Filename:  m.filename,
			Applied:   ok,
			AppliedAt: ts,
		})
	}
	return statuses, nil
}

const postgresAdvisoryLockID int64 = 7482910431928374

type parsedMigration struct {
	version   int64
	name      string
	filename  string
	upTx      bool
	upStmts   []string
	hasDown   bool
	downTx    bool
	downStmts []string
}

func validateMigrateInputs(
	sqlDB *sql.DB,
	dialect Dialect,
	fsys fs.FS,
	cfgs []MigrateConfig,
) (MigrateConfig, Dialect, error) {
	if sqlDB == nil {
		return MigrateConfig{}, "", errors.New("db: sql.DB must not be nil")
	}
	if fsys == nil {
		return MigrateConfig{}, "", errors.New("db: migrations fs.FS must not be nil")
	}
	if len(cfgs) > 1 {
		return MigrateConfig{}, "", errors.New("db: expected at most one MigrateConfig")
	}

	d := normalizeDialect(dialect)
	switch d {
	case SQLite, Postgres, MySQL:
	default:
		return MigrateConfig{}, "", fmt.Errorf("db: unsupported dialect %q (expected sqlite, postgres, or mysql)", dialect)
	}

	var mc MigrateConfig
	if len(cfgs) == 1 {
		mc = cfgs[0]
	}
	mc.Dir = strings.TrimSpace(mc.Dir)
	if mc.Dir == "" {
		mc.Dir = "."
	} else {
		mc.Dir = path.Clean(strings.TrimPrefix(mc.Dir, "/"))
	}

	mc.Table = strings.TrimSpace(mc.Table)
	if mc.Table == "" {
		mc.Table = DefaultMigrationsTable
	}
	if !isValidSQLIdentifier(mc.Table) {
		return MigrateConfig{}, "", fmt.Errorf("db: invalid migrations table name %q", mc.Table)
	}

	return mc, d, nil
}

func loadMigrationsFromFS(fsys fs.FS, dir string) ([]parsedMigration, error) {
	entries, err := fs.ReadDir(fsys, dir)
	if err != nil {
		return nil, fmt.Errorf("db: read migrations directory %q: %w", dir, err)
	}

	var sqlFiles []string
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		if strings.HasSuffix(strings.ToLower(entry.Name()), ".sql") {
			sqlFiles = append(sqlFiles, entry.Name())
		}
	}
	slices.Sort(sqlFiles)

	migrations := make([]parsedMigration, 0, len(sqlFiles))
	seenVersions := make(map[int64]string, len(sqlFiles))

	for _, filename := range sqlFiles {
		ver, name, err := parseMigrationFilename(filename)
		if err != nil {
			return nil, err
		}
		if prev, dup := seenVersions[ver]; dup {
			return nil, fmt.Errorf("db: duplicate migration version %d in %q and %q", ver, prev, filename)
		}
		seenVersions[ver] = filename

		// Ensure alphabetical filename ordering strictly matches numeric version
		// ordering so sqlc's alphabetical schema loader and db.Migrate always agree.
		if len(migrations) > 0 {
			prev := migrations[len(migrations)-1]
			if ver < prev.version {
				return nil, fmt.Errorf(
					"db: migration %q sorts alphabetically after %q despite having a smaller version (%d < %d); zero-pad migration version numbers (e.g. 00001_init.sql)",
					filename, prev.filename, ver, prev.version,
				)
			}
		}

		fullPath := filename
		if dir != "." {
			fullPath = path.Join(dir, filename)
		}
		rawBytes, err := fs.ReadFile(fsys, fullPath)
		if err != nil {
			return nil, fmt.Errorf("db: read migration %q: %w", fullPath, err)
		}

		parsed, err := parseMigrationContent(filename, ver, name, string(rawBytes))
		if err != nil {
			return nil, err
		}
		migrations = append(migrations, parsed)
	}

	return migrations, nil
}

func parseMigrationFilename(filename string) (int64, string, error) {
	base := filename[:len(filename)-len(".sql")]
	versionStr, rest, hasUnderscore := strings.Cut(base, "_")
	if !hasUnderscore || versionStr == "" || strings.TrimSpace(rest) == "" {
		return 0, "", fmt.Errorf(
			"db: invalid migration filename %q (expected <version>_<name>.sql, e.g. 00001_create_users.sql)",
			filename,
		)
	}

	for i := range len(versionStr) {
		if versionStr[i] < '0' || versionStr[i] > '9' {
			return 0, "", fmt.Errorf(
				"db: invalid migration version %q in %q (version prefix must contain only digits)",
				versionStr, filename,
			)
		}
	}

	ver, err := strconv.ParseInt(versionStr, 10, 64)
	if err != nil || ver <= 0 {
		return 0, "", fmt.Errorf("db: migration version in %q must be a positive integer", filename)
	}

	return ver, rest, nil
}

func parseMigrationContent(filename string, version int64, name, content string) (parsedMigration, error) {
	normalized := strings.ReplaceAll(content, "\r\n", "\n")
	normalized = strings.TrimPrefix(normalized, "\ufeff")

	type sectionKind uint8
	const (
		sectionNone sectionKind = iota
		sectionUp
		sectionDown
	)

	current := sectionNone
	seenUp := false
	seenDown := false
	upTx := true
	downTx := true

	var preLines, upLines, downLines []string

	for lineIdx, line := range strings.Split(normalized, "\n") {
		lineNum := lineIdx + 1
		trimmed := strings.TrimSpace(line)

		if dirKind, useTx, isDirective, err := parseMigrateDirective(trimmed); err != nil {
			return parsedMigration{}, fmt.Errorf("db: %s:%d: %w", filename, lineNum, err)
		} else if isDirective {
			if dirKind == "up" {
				if seenUp {
					return parsedMigration{}, fmt.Errorf("db: %s:%d: duplicate \"-- migrate:up\" directive", filename, lineNum)
				}
				seenUp = true
				upTx = useTx
				current = sectionUp
			} else {
				if seenDown {
					return parsedMigration{}, fmt.Errorf("db: %s:%d: duplicate \"-- migrate:down\" directive", filename, lineNum)
				}
				seenDown = true
				downTx = useTx
				current = sectionDown
			}
			continue
		}

		switch current {
		case sectionNone:
			preLines = append(preLines, line)
		case sectionUp:
			upLines = append(upLines, line)
		case sectionDown:
			downLines = append(downLines, line)
		}
	}

	preStmts, err := splitSQLStatements(strings.Join(preLines, "\n"))
	if err != nil {
		return parsedMigration{}, fmt.Errorf("db: %s: %w", filename, err)
	}
	if len(preStmts) > 0 {
		return parsedMigration{}, fmt.Errorf(
			"db: %s: found SQL statement before \"-- migrate:up\" marker",
			filename,
		)
	}

	if !seenUp {
		return parsedMigration{}, fmt.Errorf("db: %s: missing required \"-- migrate:up\" marker", filename)
	}

	upStmts, err := splitSQLStatements(strings.Join(upLines, "\n"))
	if err != nil {
		return parsedMigration{}, fmt.Errorf("db: %s (migrate:up): %w", filename, err)
	}
	if len(upStmts) == 0 {
		return parsedMigration{}, fmt.Errorf("db: %s: \"-- migrate:up\" section contains no SQL statements", filename)
	}

	var downStmts []string
	if seenDown {
		downStmts, err = splitSQLStatements(strings.Join(downLines, "\n"))
		if err != nil {
			return parsedMigration{}, fmt.Errorf("db: %s (migrate:down): %w", filename, err)
		}
	}

	return parsedMigration{
		version:   version,
		name:      name,
		filename:  filename,
		upTx:      upTx,
		upStmts:   upStmts,
		hasDown:   seenDown,
		downTx:    downTx,
		downStmts: downStmts,
	}, nil
}

func parseMigrateDirective(trimmedLine string) (kind string, useTx bool, isDirective bool, err error) {
	if !strings.HasPrefix(trimmedLine, "--") {
		return "", false, false, nil
	}
	commentBody := strings.TrimSpace(trimmedLine[2:])

	var rest string
	switch {
	case commentBody == "migrate:up" || strings.HasPrefix(commentBody, "migrate:up ") || strings.HasPrefix(commentBody, "migrate:up\t"):
		kind = "up"
		rest = strings.TrimSpace(commentBody[len("migrate:up"):])
	case commentBody == "migrate:down" || strings.HasPrefix(commentBody, "migrate:down ") || strings.HasPrefix(commentBody, "migrate:down\t"):
		kind = "down"
		rest = strings.TrimSpace(commentBody[len("migrate:down"):])
	default:
		return "", false, false, nil
	}

	useTx = true
	if rest != "" {
		for token := range strings.FieldsSeq(rest) {
			switch token {
			case "transaction:true":
				useTx = true
			case "transaction:false":
				useTx = false
			default:
				return "", false, true, fmt.Errorf(
					"unknown migrate:%s option %q (supported: transaction:false, transaction:true)",
					kind, token,
				)
			}
		}
	}

	return kind, useTx, true, nil
}

func acquireMigrationConn(
	ctx context.Context,
	sqlDB *sql.DB,
	dialect Dialect,
	mc MigrateConfig,
) (*sql.Conn, func(), error) {
	conn, err := sqlDB.Conn(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("db: acquire migration connection: %w", err)
	}

	noop := func() {}
	if mc.DisableLock || dialect == SQLite {
		return conn, noop, nil
	}

	switch dialect {
	case Postgres:
		if _, err := conn.ExecContext(ctx, fmt.Sprintf("SELECT pg_advisory_lock(%d)", postgresAdvisoryLockID)); err != nil {
			_ = conn.Close()
			return nil, nil, fmt.Errorf("db: acquire postgres migration advisory lock: %w", err)
		}
		unlock := func() {
			unlockCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_, _ = conn.ExecContext(unlockCtx, fmt.Sprintf("SELECT pg_advisory_unlock(%d)", postgresAdvisoryLockID))
		}
		return conn, unlock, nil

	case MySQL:
		lockName := "bridge_" + mc.Table
		var locked sql.NullInt64
		row := conn.QueryRowContext(ctx, "SELECT GET_LOCK(?, 30)", lockName)
		if err := row.Scan(&locked); err != nil {
			_ = conn.Close()
			return nil, nil, fmt.Errorf("db: acquire mysql migration lock %q: %w", lockName, err)
		}
		if !locked.Valid || locked.Int64 != 1 {
			_ = conn.Close()
			return nil, nil, fmt.Errorf("db: timed out acquiring mysql migration lock %q", lockName)
		}
		unlock := func() {
			unlockCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_, _ = conn.ExecContext(unlockCtx, "SELECT RELEASE_LOCK(?)", lockName)
		}
		return conn, unlock, nil

	default:
		return conn, noop, nil
	}
}

func ensureMigrationsTable(ctx context.Context, conn *sql.Conn, table string) error {
	ddl := fmt.Sprintf(
		"CREATE TABLE IF NOT EXISTS %s (version BIGINT PRIMARY KEY, applied_at VARCHAR(64) NOT NULL)",
		table,
	)
	if _, err := conn.ExecContext(ctx, ddl); err != nil {
		return fmt.Errorf("db: ensure %s table: %w", table, err)
	}
	return nil
}

func fetchAppliedMigrations(ctx context.Context, conn *sql.Conn, table string) (map[int64]time.Time, error) {
	query := fmt.Sprintf("SELECT version, applied_at FROM %s ORDER BY version ASC", table)
	rows, err := conn.QueryContext(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("db: query %s: %w", table, err)
	}
	defer func() { _ = rows.Close() }()

	applied := make(map[int64]time.Time)
	for rows.Next() {
		var ver int64
		var rawTime string
		if err := rows.Scan(&ver, &rawTime); err != nil {
			return nil, fmt.Errorf("db: scan %s row: %w", table, err)
		}
		ts, parseErr := time.Parse(time.RFC3339Nano, rawTime)
		if parseErr != nil {
			ts = time.Time{}
		}
		applied[ver] = ts
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("db: iterate %s rows: %w", table, err)
	}
	return applied, nil
}

func applySingleMigration(
	ctx context.Context,
	conn *sql.Conn,
	dialect Dialect,
	table string,
	m parsedMigration,
	directionUp bool,
) error {
	stmts := m.upStmts
	useTx := m.upTx
	dirLabel := "up"
	if !directionUp {
		stmts = m.downStmts
		useTx = m.downTx
		dirLabel = "down"
	}

	nowStr := time.Now().UTC().Format(time.RFC3339Nano)
	insertSQL, deleteSQL := buildVersionTrackingQueries(dialect, table)

	if !useTx {
		for idx, stmt := range stmts {
			if _, err := conn.ExecContext(ctx, stmt); err != nil {
				return fmt.Errorf("db: migration %s (%s statement %d): %w", m.filename, dirLabel, idx+1, err)
			}
		}
		if directionUp {
			if _, err := conn.ExecContext(ctx, insertSQL, m.version, nowStr); err != nil {
				return fmt.Errorf("db: record migration %s in %s: %w", m.filename, table, err)
			}
		} else {
			if _, err := conn.ExecContext(ctx, deleteSQL, m.version); err != nil {
				return fmt.Errorf("db: remove migration %s from %s: %w", m.filename, table, err)
			}
		}
		return nil
	}

	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("db: begin transaction for %s (%s): %w", m.filename, dirLabel, err)
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()

	for idx, stmt := range stmts {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("db: migration %s (%s statement %d): %w", m.filename, dirLabel, idx+1, err)
		}
	}

	if directionUp {
		if _, err := tx.ExecContext(ctx, insertSQL, m.version, nowStr); err != nil {
			return fmt.Errorf("db: record migration %s in %s: %w", m.filename, table, err)
		}
	} else {
		if _, err := tx.ExecContext(ctx, deleteSQL, m.version); err != nil {
			return fmt.Errorf("db: remove migration %s from %s: %w", m.filename, table, err)
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("db: commit migration %s (%s): %w", m.filename, dirLabel, err)
	}
	committed = true
	return nil
}

func buildVersionTrackingQueries(dialect Dialect, table string) (insertSQL, deleteSQL string) {
	if dialect == Postgres {
		return fmt.Sprintf("INSERT INTO %s (version, applied_at) VALUES ($1, $2)", table),
			fmt.Sprintf("DELETE FROM %s WHERE version = $1", table)
	}
	return fmt.Sprintf("INSERT INTO %s (version, applied_at) VALUES (?, ?)", table),
		fmt.Sprintf("DELETE FROM %s WHERE version = ?", table)
}

func isValidSQLIdentifier(s string) bool {
	if s == "" {
		return false
	}
	for i, r := range s {
		if i == 0 {
			if !unicode.IsLetter(r) && r != '_' {
				return false
			}
			continue
		}
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_' {
			return false
		}
	}
	return true
}
