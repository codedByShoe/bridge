package config

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"strings"
	"unicode"
)

// ParseDotEnv parses KEY=VALUE pairs from an io.Reader in standard .env format.
// It supports blank lines, # comments, optional "export " prefixes, single-quoted
// literal values, double-quoted values with escape sequences (\n, \r, \t, \", \\),
// and inline comments on unquoted values.
func ParseDotEnv(r io.Reader) (map[string]string, error) {
	if r == nil {
		return map[string]string{}, nil
	}

	values := make(map[string]string)
	scanner := bufio.NewScanner(r)
	lineNum := 0

	for scanner.Scan() {
		lineNum++
		line := strings.TrimSpace(scanner.Text())
		if lineNum == 1 {
			line = strings.TrimPrefix(line, "\ufeff")
			line = strings.TrimSpace(line)
		}
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}

		if after, ok := strings.CutPrefix(line, "export"); ok && len(after) > 0 && unicode.IsSpace(rune(after[0])) {
			line = strings.TrimSpace(after)
		}

		eqIdx := strings.IndexByte(line, '=')
		if eqIdx <= 0 {
			return nil, fmt.Errorf("config: dotenv line %d: expected KEY=VALUE", lineNum)
		}

		key := strings.TrimSpace(line[:eqIdx])
		if !isValidEnvKey(key) {
			return nil, fmt.Errorf("config: dotenv line %d: invalid variable name %q", lineNum, key)
		}

		rawVal := strings.TrimSpace(line[eqIdx+1:])
		val, err := parseDotEnvValue(rawVal, lineNum)
		if err != nil {
			return nil, err
		}
		values[key] = val
	}

	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("config: read dotenv: %w", err)
	}
	return values, nil
}

func loadDotEnvFiles(paths []string, requireFiles bool) (map[string]string, error) {
	merged := make(map[string]string)
	for _, p := range paths {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		f, err := os.Open(p)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) && !requireFiles {
				continue
			}
			return nil, fmt.Errorf("config: open env file %q: %w", p, err)
		}

		parsed, parseErr := ParseDotEnv(f)
		_ = f.Close()
		if parseErr != nil {
			return nil, fmt.Errorf("%s: %w", p, parseErr)
		}
		maps.Copy(merged, parsed)
	}
	return merged, nil
}

func parseDotEnvValue(raw string, lineNum int) (string, error) {
	if raw == "" {
		return "", nil
	}

	switch raw[0] {
	case '\'':
		end := strings.IndexByte(raw[1:], '\'')
		if end < 0 {
			return "", fmt.Errorf("config: dotenv line %d: unterminated single-quoted value", lineNum)
		}
		trailing := strings.TrimSpace(raw[1+end+1:])
		if trailing != "" && !strings.HasPrefix(trailing, "#") {
			return "", fmt.Errorf("config: dotenv line %d: unexpected characters after closing quote", lineNum)
		}
		return raw[1 : 1+end], nil

	case '"':
		return parseDoubleQuotedValue(raw, lineNum)

	default:
		return stripInlineComment(raw), nil
	}
}

func parseDoubleQuotedValue(raw string, lineNum int) (string, error) {
	var b strings.Builder
	escaped := false

	for i := 1; i < len(raw); i++ {
		ch := raw[i]
		if escaped {
			switch ch {
			case 'n':
				b.WriteByte('\n')
			case 'r':
				b.WriteByte('\r')
			case 't':
				b.WriteByte('\t')
			case '"', '\\', '$':
				b.WriteByte(ch)
			default:
				b.WriteByte('\\')
				b.WriteByte(ch)
			}
			escaped = false
			continue
		}

		if ch == '\\' {
			escaped = true
			continue
		}
		if ch == '"' {
			trailing := strings.TrimSpace(raw[i+1:])
			if trailing != "" && !strings.HasPrefix(trailing, "#") {
				return "", fmt.Errorf("config: dotenv line %d: unexpected characters after closing quote", lineNum)
			}
			return b.String(), nil
		}
		b.WriteByte(ch)
	}

	return "", fmt.Errorf("config: dotenv line %d: unterminated double-quoted value", lineNum)
}

func stripInlineComment(raw string) string {
	for i := range len(raw) {
		if raw[i] == '#' && i > 0 && unicode.IsSpace(rune(raw[i-1])) {
			return strings.TrimSpace(raw[:i])
		}
	}
	return strings.TrimSpace(raw)
}

func isValidEnvKey(key string) bool {
	if key == "" {
		return false
	}
	for i, r := range key {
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
