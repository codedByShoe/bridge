package config_test

import (
	"errors"
	"log/slog"
	"net/netip"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/codedbyshoe/bridge/config"
)

type sharedMeta struct {
	ServiceName string `env:"SERVICE_NAME" default:"bridge-api"`
}

type dbSettings struct {
	URL          string        `env:"URL" required:"true"`
	MaxOpenConns int           `env:"MAX_OPEN_CONNS" default:"25"`
	ConnLifetime time.Duration `env:"CONN_LIFETIME" default:"5m"`
}

type appSettings struct {
	sharedMeta
	Env            string      `env:"ENV" default:"development"`
	Port           uint16      `env:"PORT" default:"8080"`
	Debug          bool        `env:"DEBUG" default:"false"`
	SampleRate     float64     `env:"SAMPLE_RATE" default:"0.25"`
	LogLevel       slog.Level  `env:"LOG_LEVEL" default:"info"`
	BindIP         netip.Addr  `env:"BIND_IP" default:"127.0.0.1"`
	PublicURL      *url.URL    `env:"PUBLIC_URL" default:"https://example.com"`
	OptionalSecret *string     `env:"OPTIONAL_SECRET"`
	AllowedOrigins []string    `env:"ALLOWED_ORIGINS" default:"https://a.example,https://b.example"`
	RetryBackoffs  []int       `env:"RETRY_BACKOFFS" default:"100,250,500"`
	DB             dbSettings  `prefix:"DB_"`
}

func (c *appSettings) Validate() error {
	if c.Env == "production" && c.Debug {
		return errors.New("DEBUG cannot be enabled in production")
	}
	return nil
}

func TestLoadAllSupportedTypesPrefixesAndDefaults(t *testing.T) {
	t.Parallel()

	cfg, err := config.Load[appSettings](config.Options{
		DisableDotEnv: true,
		Prefix:        "APP_",
		Lookup: config.MapLookup(map[string]string{
			"APP_ENV":             "staging",
			"APP_PORT":            "9090",
			"APP_LOG_LEVEL":       "WARN",
			"APP_PUBLIC_URL":      "https://api.bridge.dev/v1",
			"APP_OPTIONAL_SECRET": "top-secret",
			"APP_DB_URL":          "postgres://localhost:5432/bridge",
		}),
	})
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}

	if cfg.ServiceName != "bridge-api" ||
		cfg.Env != "staging" ||
		cfg.Port != 9090 ||
		cfg.LogLevel != slog.LevelWarn ||
		cfg.BindIP != netip.MustParseAddr("127.0.0.1") ||
		cfg.PublicURL.Host != "api.bridge.dev" ||
		cfg.OptionalSecret == nil || *cfg.OptionalSecret != "top-secret" ||
		len(cfg.AllowedOrigins) != 2 ||
		len(cfg.RetryBackoffs) != 3 || cfg.RetryBackoffs[2] != 500 ||
		cfg.DB.URL != "postgres://localhost:5432/bridge" ||
		cfg.DB.MaxOpenConns != 25 ||
		cfg.DB.ConnLifetime != 5*time.Minute {
		t.Fatalf("unexpected parsed config: %+v", cfg)
	}
}

func TestLoadAggregatesAllMissingAndInvalidFieldsInSinglePass(t *testing.T) {
	t.Parallel()

	_, err := config.Load[appSettings](config.Options{
		DisableDotEnv: true,
		Lookup: config.MapLookup(map[string]string{
			"PORT":        "not-a-port",
			"SAMPLE_RATE": "not-a-float",
			"PUBLIC_URL":  "://bad-url",
			// DB_URL intentionally omitted (required:"true")
		}),
	})
	if err == nil {
		t.Fatalf("expected error, got nil")
	}

	cfgErr, ok := errors.AsType[*config.Error](err)
	if !ok {
		t.Fatalf("expected *config.Error, got %T: %v", err, err)
	}
	if len(cfgErr.Errors) != 4 {
		t.Fatalf("got %d field errors (%+v), want 4", len(cfgErr.Errors), cfgErr.Errors)
	}
	msg := cfgErr.Error()
	for _, expectedKey := range []string{"PORT", "SAMPLE_RATE", "PUBLIC_URL", "DB_URL"} {
		if !strings.Contains(msg, expectedKey) {
			t.Fatalf("expected error string to mention %s, got %q", expectedKey, msg)
		}
	}
}

func TestLoadRunsCustomValidateAndMustLoadPanicsOnError(t *testing.T) {
	t.Parallel()

	_, err := config.Load[appSettings](config.Options{
		DisableDotEnv: true,
		Lookup: config.MapLookup(map[string]string{
			"ENV":    "production",
			"DEBUG":  "true",
			"DB_URL": "sqlite://app.db",
		}),
	})
	if err == nil || !strings.Contains(err.Error(), "DEBUG cannot be enabled in production") {
		t.Fatalf("expected custom Validate error, got %v", err)
	}

	defer func() {
		if recover() == nil {
			t.Fatalf("expected MustLoad to panic when required env is missing")
		}
	}()
	_ = config.MustLoad[appSettings](config.Options{
		DisableDotEnv: true,
		Lookup:        config.MapLookup(nil),
	})
}
