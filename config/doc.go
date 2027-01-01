// Package config provides a zero-dependency, struct-tag-driven environment and
// .env configuration loader with single-pass error aggregation.
//
// # Overview
//
// Define application configuration as a plain Go struct using the same
// default and required tag conventions as [github.com/codedbyshoe/bridge/httpx]:
//
//	type AppConfig struct {
//		Env      string        `env:"APP_ENV" default:"development"`
//		HTTPAddr string        `env:"HTTP_ADDR" default:":8080"`
//		LogLevel slog.Level    `env:"LOG_LEVEL" default:"info"`
//		Timeout  time.Duration `env:"SHUTDOWN_TIMEOUT" default:"10s"`
//		Database DBConfig      `prefix:"DB_"`
//	}
//
//	type DBConfig struct {
//		URL      string `env:"URL" required:"true"` // reads DB_URL
//		MaxConns int    `env:"MAX_CONNS" default:"25"`
//	}
//
//	cfg, err := config.Load[AppConfig]()
//
// By default, [Load] reads a local ".env" file when present without overriding
// existing process environment variables, parses every tagged field, collects
// all missing or malformed variables into a single [*Error], and invokes
// [Validatable.Validate] if implemented.
package config
