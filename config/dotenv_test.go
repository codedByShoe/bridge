package config_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/codedbyshoe/bridge/config"
)

func TestParseDotEnvQuotesEscapesCommentsAndExports(t *testing.T) {
	t.Parallel()

	sample := `
# Database & server settings
export APP_ENV=production # inline comment stripped
SINGLE_QUOTED='literal # hash and \n stay raw'
DOUBLE_QUOTED="line1\nline2 # hash preserved with \"quote\""
EMPTY_VAL=
SPACED_KEY =  value_with_spaces  
`
	got, err := config.ParseDotEnv(strings.NewReader(sample))
	if err != nil {
		t.Fatalf("ParseDotEnv failed: %v", err)
	}

	if got["APP_ENV"] != "production" {
		t.Fatalf("APP_ENV = %q, want production", got["APP_ENV"])
	}
	if got["SINGLE_QUOTED"] != `literal # hash and \n stay raw` {
		t.Fatalf("SINGLE_QUOTED = %q", got["SINGLE_QUOTED"])
	}
	if got["DOUBLE_QUOTED"] != "line1\nline2 # hash preserved with \"quote\"" {
		t.Fatalf("DOUBLE_QUOTED = %q", got["DOUBLE_QUOTED"])
	}
	if got["EMPTY_VAL"] != "" {
		t.Fatalf("EMPTY_VAL = %q, want empty", got["EMPTY_VAL"])
	}
	if got["SPACED_KEY"] != "value_with_spaces" {
		t.Fatalf("SPACED_KEY = %q, want value_with_spaces", got["SPACED_KEY"])
	}
}

func TestParseDotEnvRejectsMalformedLines(t *testing.T) {
	t.Parallel()

	badInputs := []string{
		`MISSING_EQUALS`,
		`123_INVALID_KEY=val`,
		`UNTERMINATED="hello`,
		`UNTERMINATED_SINGLE='hello`,
		`TRAILING_GARBAGE="ok" extra`,
	}

	for _, input := range badInputs {
		if _, err := config.ParseDotEnv(strings.NewReader(input)); err == nil {
			t.Fatalf("expected error for malformed dotenv input %q", input)
		}
	}
}

func TestLoadDotEnvLayeringAndOSEnvPrecedence(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	baseEnv := filepath.Join(dir, ".env")
	localEnv := filepath.Join(dir, ".env.local")

	if err := os.WriteFile(baseEnv, []byte("HOST=base.local\nPORT=3000\nONLY_BASE=yes\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(localEnv, []byte("PORT=4000\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	type sampleCfg struct {
		Host     string `env:"HOST"`
		Port     int    `env:"PORT"`
		OnlyBase string `env:"ONLY_BASE"`
	}

	cfg, err := config.Load[sampleCfg](config.Options{
		EnvFiles: []string{baseEnv, localEnv},
		// Simulate HOST set in real OS environment — must beat both .env files!
		Lookup: config.MapLookup(map[string]string{
			"HOST": "os-override.internal",
		}),
	})
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}

	if cfg.Host != "os-override.internal" || cfg.Port != 4000 || cfg.OnlyBase != "yes" {
		t.Fatalf("unexpected layered config: %+v", cfg)
	}
}
