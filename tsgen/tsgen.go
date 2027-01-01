package tsgen

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"

	"github.com/codedbyshoe/bridge/httpx"
)

// TSType can be implemented by a Go type (such as a string enum type) to emit
// an explicit TypeScript type expression (for example, `"admin" | "member"`).
type TSType interface {
	TSType() string
}

// Config customizes TypeScript type and client generation.
type Config struct {
	// ClientName sets the generated client factory function name.
	// Defaults to "createApiClient".
	ClientName string

	// TypeMappings overrides the TypeScript type used for specific Go reflect.Types.
	TypeMappings map[reflect.Type]string
}

// Generate walks all typed routes registered on r, recursively discovers every
// Go model, parameter struct, request/response body, and [TSType] reachable
// across those routes, and returns the generated TypeScript types and fetch
// client source file.
func Generate(r *httpx.Router, cfg ...Config) ([]byte, error) {
	if r == nil {
		return nil, errors.New("tsgen.Generate: router must not be nil")
	}
	return GenerateRoutes(r.Routes(), cfg...)
}

// GenerateRoutes walks a slice of [httpx.RouteInfo] descriptors, recursively
// emits TypeScript interfaces and type aliases for every referenced Go struct,
// and generates the typed fetch client module.
func GenerateRoutes(routes []httpx.RouteInfo, cfg ...Config) ([]byte, error) {
	c, err := resolveConfig(cfg)
	if err != nil {
		return nil, err
	}

	b := newSchemaBuilder(c)
	ops, err := b.collectRoutes(routes)
	if err != nil {
		return nil, err
	}

	var buf bytes.Buffer
	emitModule(&buf, c.ClientName, b.orderedDecls(), ops)
	return buf.Bytes(), nil
}

// Write walks r to generate end-to-end TypeScript model types and the typed
// fetch client, writing the module to w.
func Write(w io.Writer, r *httpx.Router, cfg ...Config) error {
	if w == nil {
		return errors.New("tsgen.Write: writer must not be nil")
	}
	data, err := Generate(r, cfg...)
	if err != nil {
		return err
	}
	_, err = w.Write(data)
	return err
}

// WriteFile walks r to generate end-to-end TypeScript model types and the typed
// fetch client, writing the module to filename and creating parent directories
// if needed.
func WriteFile(filename string, r *httpx.Router, cfg ...Config) error {
	filename = strings.TrimSpace(filename)
	if filename == "" {
		return errors.New("tsgen.WriteFile: filename must not be empty")
	}
	data, err := Generate(r, cfg...)
	if err != nil {
		return err
	}
	if dir := filepath.Dir(filename); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("tsgen.WriteFile: create directory %q: %w", dir, err)
		}
	}
	if err := os.WriteFile(filename, data, 0o644); err != nil {
		return fmt.Errorf("tsgen.WriteFile: write %q: %w", filename, err)
	}
	return nil
}

func resolveConfig(cfgs []Config) (Config, error) {
	if len(cfgs) > 1 {
		return Config{}, errors.New("tsgen: expected at most one Config struct")
	}
	var c Config
	if len(cfgs) == 1 {
		c = cfgs[0]
	}
	c.ClientName = strings.TrimSpace(c.ClientName)
	if c.ClientName == "" {
		c.ClientName = "createApiClient"
	}
	if !isValidJSIdentifier(c.ClientName) {
		return Config{}, fmt.Errorf("tsgen: invalid ClientName %q", c.ClientName)
	}
	return c, nil
}
