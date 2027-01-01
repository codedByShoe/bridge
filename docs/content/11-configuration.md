---
slug: configuration
title: Configuration
section: The Basics
package: config
order: 11
description: Load typed environment variables and layered .env files into plain Go structs with single-pass error aggregation and zero dependencies.
---

## Typed Environment Configuration

Scattering `os.Getenv` calls across handlers, database setup, and middleware makes it hard for both humans and AI agents to answer a simple question: *what environment variables does this binary actually need to boot?* Worse, failing on the first missing variable forces operators through an annoying fix-redeploy-crash loop one variable at a time.

`github.com/codedbyshoe/bridge/config` solves both problems with zero external dependencies. You declare your application's entire runtime configuration in one Go struct—reusing the exact same `default` and `required` tag vocabulary as `httpx`—and `config.Load[T]` parses every field in a single pass:

```go title="internal/appconfig/config.go"
package appconfig

import (
	"errors"
	"log/slog"
	"net/url"
	"time"

	"github.com/codedbyshoe/bridge/config"
)

type Config struct {
	Env             string        `env:"APP_ENV" default:"development"`
	HTTPAddr        string        `env:"HTTP_ADDR" default:":8080"`
	LogLevel        slog.Level    `env:"LOG_LEVEL" default:"info"`
	PublicURL       *url.URL      `env:"PUBLIC_URL" default:"http://localhost:8080"`
	ShutdownTimeout time.Duration `env:"SHUTDOWN_TIMEOUT" default:"10s"`
	AllowedOrigins  []string      `env:"ALLOWED_ORIGINS" default:"http://localhost:5173"`
	Database        Database      `prefix:"DB_"`
}

type Database struct {
	URL          string        `env:"URL" required:"true"` // reads DB_URL
	MaxOpenConns int           `env:"MAX_OPEN_CONNS" default:"25"`
	ConnLifetime time.Duration `env:"CONN_LIFETIME" default:"5m"`
}

func (c *Config) Validate() error {
	if c.Env == "production" && c.PublicURL.Scheme != "https" {
		return errors.New("PUBLIC_URL must use https in production")
	}
	return nil
}

func Load() (Config, error) {
	return config.Load[Config]()
}
```

In `cmd/server/main.go`, load the struct before constructing your logger, database pool, or HTTP server—or call `config.MustLoad[Config]()` when failing fast with a startup panic is appropriate:

```go title="cmd/server/main.go"
cfg, err := appconfig.Load()
if err != nil {
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}
```

## Struct Tags & Nested Prefixes

Every exported field participating in configuration uses up to four straightforward struct tags:

| Tag | Example | Behavior |
| :--- | :--- | :--- |
| `env` | `env:"HTTP_ADDR"` | Environment variable key to read (combined with any enclosing `prefix`). Fields without an `env` tag are ignored unless they are nested structs. |
| `default` | `default:":8080"` | Fallback string parsed when the variable is unset or empty (`""`). |
| `required` | `required:"true"` | Marks the variable mandatory. An unset or empty (`""`) value records a `FieldError`. Cannot be combined with `default`. |
| `prefix` | `prefix:"DB_"` | Applied on nested struct fields to prepend a namespace (`DB_`) to every `env` tag inside that struct. Prefixes compose across arbitrary nesting depths. |

> [!IMPORTANT]
> Just like `encoding/json`, embedded structs—including unexported shared structs within your package—automatically promote their exported tagged fields into the parent configuration struct.

## Supported Field Types

`config.Load[T]` parses environment strings into standard Go types without reflection magic or custom registration:

| Go Type | Accepted Format | Example Value |
| :--- | :--- | :--- |
| `string` | Raw string value | `"production"` |
| `bool` | `strconv.ParseBool` (`true`, `false`, `1`, `0`) | `"true"` |
| `int` .. `int64`, `uint` .. `uint64` | Base-10 integer checked against bit width | `"8080"` |
| `float32`, `float64` | Floating-point number | `"0.25"` |
| `time.Duration` | `time.ParseDuration` (`ms`, `s`, `m`, `h`) | `"15s"` |
| `*url.URL`, `url.URL` | Absolute URL with non-empty scheme | `"https://api.example.com"` |
| `slog.Level`, `netip.Addr`, `netip.AddrPort`, `time.Time` | Any type implementing `encoding.TextUnmarshaler` | `"warn"`, `"127.0.0.1"` |
| `*T` (pointer to any scalar) | Remains `nil` when unset; allocated when set | `"optional-webhook-secret"` |
| `[]T` (slice of any scalar) | Comma-separated values with trimmed elements | `"https://a.com, https://b.com"` |

## `.env` Layering & Precedence

During local development, teams commonly store non-production defaults in a `.env` file while overriding individual values in their shell or CI environment.

By default, `config.Load[T]()` checks for a `.env` file in the working directory:

1. **Missing `.env` is silently ignored** (unless `RequireEnvFiles: true` is set), so single-binary production deployments never need a `.env` file on disk.
2. **Real OS environment variables always win**: values present in `os.LookupEnv` take highest precedence and are never overwritten by `.env` files.
3. **Layered `.env` files**: when multiple files are listed in `Options.EnvFiles` (such as `[]string{".env", ".env.local"}`), later files override earlier `.env` files while still yielding to real process environment variables.

```go title="Customizing Loader Options"
cfg, err := config.Load[Config](config.Options{
	EnvFiles: []string{".env", ".env.local"},
	Prefix:   "BRIDGE_", // prepends BRIDGE_ to every key
})
```

The built-in `.env` parser (`config.ParseDotEnv`) handles `#` comments, inline comments on unquoted values, optional `export ` prefixes, single-quoted literal values, and double-quoted strings with `\n`, `\r`, `\t`, `\"`, and `\\` escapes—without mutating global `os.Environ()` state.

To skip `.env` file lookup completely in containerized environments, set `DisableDotEnv: true`.

## Single-Pass Error Aggregation & Validation

When multiple required variables are missing or malformed, `config.Load[T]` collects **every** problem into a single `*config.Error` rather than stopping at the first field:

```go title="Inspecting Structured Configuration Errors"
cfg, err := config.Load[Config]()
if cfgErr, ok := errors.AsType[*config.Error](err); ok {
	for _, fe := range cfgErr.Errors {
		slog.Error("invalid config variable",
			"key", fe.Key,
			"field", fe.Field,
			"problem", fe.Message,
		)
	}
	os.Exit(1)
}
```

Once all fields parse cleanly, `config.Load[T]` checks whether `T` (or `*T`) implements `config.Validatable`:

```go title="config.Validatable Interface"
type Validatable interface {
	Validate() error
}
```

Use `Validate() error` for cross-field invariants—such as requiring TLS paths when `HTTPS_ENABLED=true`, or ensuring `DB_MIN_CONNS <= DB_MAX_CONNS`.

## Parallel Unit Testing with `MapLookup`

Mutating process-wide environment variables with `os.Setenv` or `t.Setenv` prevents Go tests from running concurrently with `t.Parallel()`.

Because `config.Load` reads environment variables through `Options.Lookup` (and never mutates global process state when reading `.env` files), you can test every configuration scenario in parallel using `config.MapLookup`:

```go title="internal/appconfig/config_test.go"
func TestProductionRequiresHTTPS(t *testing.T) {
	t.Parallel()

	_, err := config.Load[Config](config.Options{
		DisableDotEnv: true,
		Lookup: config.MapLookup(map[string]string{
			"APP_ENV":    "production",
			"PUBLIC_URL": "http://insecure.example.com",
			"DB_URL":     "sqlite://app.db",
		}),
	})
	if err == nil {
		t.Fatal("expected HTTPS validation error in production")
	}
}
```
