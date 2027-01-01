package db

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Dialect identifies one of the supported SQL database engines.
type Dialect string

const (
	// SQLite selects SQLite (typically via modernc.org/sqlite).
	SQLite Dialect = "sqlite"

	// Postgres selects PostgreSQL (typically via github.com/jackc/pgx/v5/stdlib).
	Postgres Dialect = "postgres"

	// MySQL selects MySQL / MariaDB (typically via github.com/go-sql-driver/mysql).
	MySQL Dialect = "mysql"
)

// Default connection pool and production SQLite tuning constants.
const (
	DefaultNetworkMaxOpenConns = 25
	DefaultNetworkMaxIdleConns = 5
	DefaultSQLiteMaxOpenConns  = 1
	DefaultConnMaxLifetime     = 30 * time.Minute
	DefaultConnMaxIdleTime     = 5 * time.Minute
	DefaultPingTimeout         = 5 * time.Second

	DefaultSQLiteBusyTimeout      = 5 * time.Second
	DefaultSQLiteCacheSizeKB      = 64000             // 64 MiB (emitted as -64000)
	DefaultSQLiteMmapSizeBytes    = 256 * 1024 * 1024 // 256 MiB
	DefaultSQLiteJournalSizeLimit = 64 * 1024 * 1024  // 64 MiB
)

// SQLiteConfig customizes per-connection production tuning pragmas applied to
// every physical SQLite connection opened by the database/sql pool.
type SQLiteConfig struct {
	// BusyTimeout sets PRAGMA busy_timeout so concurrent operations wait for
	// locks instead of immediately failing with SQLITE_BUSY.
	// Defaults to 5s when 0; set < 0 to skip.
	BusyTimeout time.Duration

	// CacheSizeKB sets the per-connection page cache size in KiB
	// (PRAGMA cache_size = -CacheSizeKB).
	// Defaults to 64000 (64 MiB) when 0; set < 0 to skip.
	CacheSizeKB int

	// MmapSizeBytes sets PRAGMA mmap_size in bytes for memory-mapped reads.
	// Defaults to 256 MiB when 0; set < 0 to skip.
	MmapSizeBytes int64

	// JournalSizeLimitBytes caps on-disk WAL growth after checkpoints
	// (PRAGMA journal_size_limit).
	// Defaults to 64 MiB when 0; set < 0 to skip.
	JournalSizeLimitBytes int64

	// ReadOnly configures the pool for read-only access by setting
	// PRAGMA query_only = ON on every connection (useful if running a separate
	// multi-connection reader pool alongside a single-connection writer pool).
	ReadOnly bool

	// ExtraPragmas appends additional PRAGMA expressions (for example,
	// "auto_vacuum = INCREMENTAL" or "PRAGMA trusted_schema = OFF") after the
	// standard production pragmas.
	ExtraPragmas []string
}

// Config configures [Open] across SQLite, PostgreSQL, and MySQL.
type Config struct {
	// URL is the database connection URL or driver DSN (required).
	// For SQLite, an optional "sqlite:" or "sqlite://" prefix is stripped
	// automatically before passing the path/URI to the SQLite driver, and any
	// missing parent directories for local file paths are created automatically.
	URL string

	// Dialect selects "sqlite", "postgres", or "mysql".
	// When empty, Open infers Dialect from URL via [InferDialect].
	Dialect Dialect

	// Driver overrides the registered database/sql driver name.
	// When empty, Open resolves a registered driver matching Dialect
	// ("sqlite" or "sqlite3", "pgx" or "postgres", "mysql").
	Driver string

	// MaxOpenConns sets the maximum number of open connections in the pool.
	// Defaults to 1 for SQLite (eliminating SQLITE_BUSY write-upgrade deadlocks
	// on unified read/write pools; defaults to 4 when SQLite.ReadOnly is true
	// on file-backed databases) and 25 for Postgres and MySQL.
	MaxOpenConns int

	// MaxIdleConns sets the maximum number of idle connections in the pool
	// (capped automatically to MaxOpenConns). Defaults to 5 for network
	// databases and MaxOpenConns for SQLite.
	MaxIdleConns int

	// ConnMaxLifetime sets the maximum amount of time a connection may be
	// reused. Defaults to 30m for Postgres/MySQL (0/unlimited for SQLite).
	// Set < 0 to disable.
	ConnMaxLifetime time.Duration

	// ConnMaxIdleTime sets the maximum amount of time a connection may remain
	// idle. Defaults to 5m for Postgres/MySQL (0/unlimited for SQLite).
	// Set < 0 to disable.
	ConnMaxIdleTime time.Duration

	// PingTimeout bounds the startup PingContext check.
	// Defaults to 5s when 0; set < 0 to skip the startup ping.
	PingTimeout time.Duration

	// DisableSQLitePragmas disables all automatic SQLite production pragmas.
	DisableSQLitePragmas bool

	// SQLite customizes SQLite production pragmas when Dialect is SQLite.
	SQLite SQLiteConfig
}

// Open opens, configures, and pings a [*sql.DB] connection pool according to cfg.
func Open(ctx context.Context, cfg Config) (*sql.DB, error) {
	rawURL := strings.TrimSpace(cfg.URL)
	if rawURL == "" {
		return nil, errors.New("db.Open: Config.URL is required")
	}

	dialect, err := resolveDialect(cfg.Dialect, rawURL)
	if err != nil {
		return nil, err
	}

	driverName, err := resolveDriverName(dialect, cfg.Driver)
	if err != nil {
		return nil, err
	}

	dsn := rawURL
	if dialect == SQLite {
		var prepErr error
		dsn, prepErr = prepareSQLiteDSN(rawURL, cfg.SQLite.ReadOnly)
		if prepErr != nil {
			return nil, prepErr
		}
	}

	var initStmts []string
	if dialect == SQLite && !cfg.DisableSQLitePragmas {
		initStmts = buildSQLitePragmaStatements(dsn, cfg.SQLite)
	}

	sqlDB, err := openPool(driverName, dsn, initStmts)
	if err != nil {
		return nil, err
	}

	applyPoolLimits(sqlDB, dialect, dsn, cfg)

	if cfg.PingTimeout >= 0 {
		timeout := cfg.PingTimeout
		if timeout == 0 {
			timeout = DefaultPingTimeout
		}
		pingCtx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()

		if err := sqlDB.PingContext(pingCtx); err != nil {
			_ = sqlDB.Close()
			return nil, fmt.Errorf("db.Open: ping %s database: %w", dialect, err)
		}
	}

	return sqlDB, nil
}

// Close runs dialect-appropriate shutdown maintenance (such as PRAGMA optimize
// on SQLite to refresh query-planner index statistics) before closing sqlDB.
// It is designed to plug directly into server.Config.OnShutdown.
func Close(ctx context.Context, sqlDB *sql.DB, dialect Dialect) error {
	if sqlDB == nil {
		return nil
	}
	if normalizeDialect(dialect) == SQLite {
		if ctx == nil {
			ctx = context.Background()
		}
		_, _ = sqlDB.ExecContext(ctx, "PRAGMA optimize")
	}
	return sqlDB.Close()
}

// InferDialect inspects a database URL or DSN and returns its [Dialect] when
// unambiguous.
func InferDialect(rawURL string) (Dialect, bool) {
	u := strings.TrimSpace(rawURL)
	if u == "" {
		return "", false
	}
	lower := strings.ToLower(u)

	switch {
	case strings.HasPrefix(lower, "postgres://"),
		strings.HasPrefix(lower, "postgresql://"),
		strings.Contains(lower, "host=") && strings.Contains(lower, "dbname="):
		return Postgres, true

	case strings.HasPrefix(lower, "mysql://"),
		strings.Contains(lower, "@tcp("),
		strings.Contains(lower, "@unix("):
		return MySQL, true

	case strings.HasPrefix(lower, "sqlite:"),
		strings.HasPrefix(lower, "sqlite3:"),
		strings.HasPrefix(lower, "file:"),
		strings.HasPrefix(lower, ":memory:"),
		strings.Contains(lower, "mode=memory"),
		hasSQLiteFileExt(lower):
		return SQLite, true

	default:
		return "", false
	}
}

func normalizeDialect(d Dialect) Dialect {
	switch strings.ToLower(strings.TrimSpace(string(d))) {
	case "sqlite", "sqlite3":
		return SQLite
	case "postgres", "postgresql", "pgx":
		return Postgres
	case "mysql", "mariadb":
		return MySQL
	default:
		return Dialect(strings.ToLower(strings.TrimSpace(string(d))))
	}
}

func resolveDialect(explicit Dialect, rawURL string) (Dialect, error) {
	if strings.TrimSpace(string(explicit)) != "" {
		d := normalizeDialect(explicit)
		switch d {
		case SQLite, Postgres, MySQL:
			return d, nil
		default:
			return "", fmt.Errorf("db.Open: unsupported dialect %q (expected sqlite, postgres, or mysql)", explicit)
		}
	}

	if inferred, ok := InferDialect(rawURL); ok {
		return inferred, nil
	}
	return "", errors.New("db.Open: unable to infer Dialect from Config.URL; set Config.Dialect explicitly")
}

func resolveDriverName(dialect Dialect, explicit string) (string, error) {
	registered := sql.Drivers()
	if name := strings.TrimSpace(explicit); name != "" {
		if !slices.Contains(registered, name) {
			return "", fmt.Errorf("db.Open: sql driver %q is not registered (missing blank _ driver import?)", name)
		}
		return name, nil
	}

	var candidates []string
	var importHint string
	switch dialect {
	case SQLite:
		candidates = []string{"sqlite", "sqlite3"}
		importHint = `_ "modernc.org/sqlite"`
	case Postgres:
		candidates = []string{"pgx", "postgres"}
		importHint = `_ "github.com/jackc/pgx/v5/stdlib"`
	case MySQL:
		candidates = []string{"mysql"}
		importHint = `_ "github.com/go-sql-driver/mysql"`
	}

	for _, c := range candidates {
		if slices.Contains(registered, c) {
			return c, nil
		}
	}

	return "", fmt.Errorf(
		"db.Open: no registered database/sql driver found for %s (checked %v; add %s to your main package)",
		dialect, candidates, importHint,
	)
}

func prepareSQLiteDSN(raw string, readOnly bool) (string, error) {
	dsn := strings.TrimSpace(raw)
	lower := strings.ToLower(dsn)
	switch {
	case strings.HasPrefix(lower, "sqlite3://"):
		dsn = dsn[len("sqlite3://"):]
	case strings.HasPrefix(lower, "sqlite://"):
		dsn = dsn[len("sqlite://"):]
	case strings.HasPrefix(lower, "sqlite3:"):
		dsn = dsn[len("sqlite3:"):]
	case strings.HasPrefix(lower, "sqlite:"):
		dsn = dsn[len("sqlite:"):]
	}

	dsn = strings.TrimSpace(dsn)
	if dsn == "" {
		return "", errors.New("db.Open: empty SQLite path after scheme prefix")
	}

	if !readOnly && !isSQLiteMemoryDSN(dsn) && !strings.HasPrefix(strings.ToLower(dsn), "file:") {
		pathOnly, _, _ := strings.Cut(dsn, "?")
		dir := filepath.Dir(pathOnly)
		if dir != "" && dir != "." {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return "", fmt.Errorf("db.Open: create SQLite directory %q: %w", dir, err)
			}
		}
	}

	return dsn, nil
}

func isSQLiteMemoryDSN(dsn string) bool {
	lower := strings.ToLower(strings.TrimSpace(dsn))
	return strings.HasPrefix(lower, ":memory:") || strings.Contains(lower, "mode=memory")
}

func hasSQLiteFileExt(lowerURL string) bool {
	pathPart, _, _ := strings.Cut(lowerURL, "?")
	return strings.HasSuffix(pathPart, ".db") ||
		strings.HasSuffix(pathPart, ".sqlite") ||
		strings.HasSuffix(pathPart, ".sqlite3")
}

func buildSQLitePragmaStatements(dsn string, cfg SQLiteConfig) []string {
	inMemory := isSQLiteMemoryDSN(dsn)
	var stmts []string

	if !inMemory && !cfg.ReadOnly {
		stmts = append(stmts, "PRAGMA journal_mode = WAL")
	}
	if !cfg.ReadOnly {
		stmts = append(stmts, "PRAGMA synchronous = NORMAL")
	}

	if cfg.BusyTimeout >= 0 {
		bt := cfg.BusyTimeout
		if bt == 0 {
			bt = DefaultSQLiteBusyTimeout
		}
		stmts = append(stmts, fmt.Sprintf("PRAGMA busy_timeout = %d", bt.Milliseconds()))
	}

	stmts = append(stmts,
		"PRAGMA foreign_keys = ON",
		"PRAGMA temp_store = MEMORY",
	)

	if cfg.CacheSizeKB >= 0 {
		kb := cfg.CacheSizeKB
		if kb == 0 {
			kb = DefaultSQLiteCacheSizeKB
		}
		stmts = append(stmts, fmt.Sprintf("PRAGMA cache_size = -%d", kb))
	}

	if !inMemory && cfg.MmapSizeBytes >= 0 {
		mmap := cfg.MmapSizeBytes
		if mmap == 0 {
			mmap = DefaultSQLiteMmapSizeBytes
		}
		stmts = append(stmts, fmt.Sprintf("PRAGMA mmap_size = %d", mmap))
	}

	if !inMemory && !cfg.ReadOnly && cfg.JournalSizeLimitBytes >= 0 {
		limit := cfg.JournalSizeLimitBytes
		if limit == 0 {
			limit = DefaultSQLiteJournalSizeLimit
		}
		stmts = append(stmts, fmt.Sprintf("PRAGMA journal_size_limit = %d", limit))
	}

	if cfg.ReadOnly {
		stmts = append(stmts, "PRAGMA query_only = ON")
	}

	for _, extra := range cfg.ExtraPragmas {
		trimmed := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(extra), ";"))
		if trimmed == "" {
			continue
		}
		if !strings.HasPrefix(strings.ToUpper(trimmed), "PRAGMA ") {
			trimmed = "PRAGMA " + trimmed
		}
		stmts = append(stmts, trimmed)
	}

	return stmts
}

func applyPoolLimits(sqlDB *sql.DB, dialect Dialect, dsn string, cfg Config) {
	maxOpen := cfg.MaxOpenConns
	if maxOpen <= 0 {
		if dialect == SQLite {
			if cfg.SQLite.ReadOnly && !isSQLiteMemoryDSN(dsn) {
				maxOpen = 4
			} else {
				maxOpen = DefaultSQLiteMaxOpenConns
			}
		} else {
			maxOpen = DefaultNetworkMaxOpenConns
		}
	}
	sqlDB.SetMaxOpenConns(maxOpen)

	maxIdle := cfg.MaxIdleConns
	if maxIdle <= 0 {
		if dialect == SQLite {
			maxIdle = maxOpen
		} else {
			maxIdle = DefaultNetworkMaxIdleConns
		}
	}
	if maxIdle > maxOpen {
		maxIdle = maxOpen
	}
	sqlDB.SetMaxIdleConns(maxIdle)

	switch {
	case cfg.ConnMaxLifetime < 0:
		sqlDB.SetConnMaxLifetime(0)
	case cfg.ConnMaxLifetime > 0:
		sqlDB.SetConnMaxLifetime(cfg.ConnMaxLifetime)
	case dialect != SQLite:
		sqlDB.SetConnMaxLifetime(DefaultConnMaxLifetime)
	}

	switch {
	case cfg.ConnMaxIdleTime < 0:
		sqlDB.SetConnMaxIdleTime(0)
	case cfg.ConnMaxIdleTime > 0:
		sqlDB.SetConnMaxIdleTime(cfg.ConnMaxIdleTime)
	case dialect != SQLite:
		sqlDB.SetConnMaxIdleTime(DefaultConnMaxIdleTime)
	}
}

func openPool(driverName, dsn string, initStmts []string) (*sql.DB, error) {
	baseDB, err := sql.Open(driverName, dsn)
	if err != nil {
		return nil, fmt.Errorf("db.Open: open %s: %w", driverName, err)
	}
	if len(initStmts) == 0 {
		return baseDB, nil
	}

	drv := baseDB.Driver()
	_ = baseDB.Close()

	var baseConnector driver.Connector
	if dc, ok := drv.(driver.DriverContext); ok {
		c, connErr := dc.OpenConnector(dsn)
		if connErr != nil {
			return nil, fmt.Errorf("db.Open: open connector %s: %w", driverName, connErr)
		}
		baseConnector = c
	} else {
		baseConnector = dsnConnector{drv: drv, dsn: dsn}
	}

	return sql.OpenDB(&initConnector{
		base:      baseConnector,
		initStmts: initStmts,
	}), nil
}

type dsnConnector struct {
	drv driver.Driver
	dsn string
}

func (c dsnConnector) Connect(_ context.Context) (driver.Conn, error) {
	return c.drv.Open(c.dsn)
}

func (c dsnConnector) Driver() driver.Driver {
	return c.drv
}

type initConnector struct {
	base      driver.Connector
	initStmts []string
}

func (c *initConnector) Connect(ctx context.Context) (driver.Conn, error) {
	conn, err := c.base.Connect(ctx)
	if err != nil {
		return nil, err
	}

	for _, stmt := range c.initStmts {
		if err := execDriverConn(ctx, conn, stmt); err != nil {
			_ = conn.Close()
			return nil, fmt.Errorf("db.Open: init statement %q: %w", stmt, err)
		}
	}
	return conn, nil
}

func (c *initConnector) Driver() driver.Driver {
	return c.base.Driver()
}

func execDriverConn(ctx context.Context, conn driver.Conn, query string) error {
	if execerCtx, ok := conn.(driver.ExecerContext); ok {
		_, err := execerCtx.ExecContext(ctx, query, nil)
		if !errors.Is(err, driver.ErrSkip) {
			return err
		}
	}
	if execer, ok := conn.(driver.Execer); ok { //nolint:staticcheck // fallback for older drivers
		_, err := execer.Exec(query, nil)
		if !errors.Is(err, driver.ErrSkip) {
			return err
		}
	}

	var stmt driver.Stmt
	var err error
	if prepCtx, ok := conn.(driver.ConnPrepareContext); ok {
		stmt, err = prepCtx.PrepareContext(ctx, query)
	} else {
		stmt, err = conn.Prepare(query)
	}
	if err != nil {
		return err
	}
	defer func() { _ = stmt.Close() }()

	if stmtExecCtx, ok := stmt.(driver.StmtExecContext); ok {
		_, err = stmtExecCtx.ExecContext(ctx, nil)
		return err
	}
	_, err = stmt.Exec(nil) //nolint:staticcheck // fallback for older drivers
	return err
}
