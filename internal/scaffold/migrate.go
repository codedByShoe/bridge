package scaffold

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"
)

// CreateMigration creates the next sequential zero-padded "<version>_<name>.sql"
// migration file inside dir, pre-populated with "-- migrate:up" and
// "-- migrate:down" markers. It returns the path to the created file.
func CreateMigration(dir, rawName string) (string, error) {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		dir = filepath.Join("internal", "db", "migrations")
	}

	cleanName := sanitizeMigrationSlug(rawName)
	if cleanName == "" {
		return "", errors.New("scaffold: migration name must contain at least one letter or digit")
	}

	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("scaffold: create migrations directory %q: %w", dir, err)
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", fmt.Errorf("scaffold: read migrations directory %q: %w", dir, err)
	}

	var maxVersion int64
	padWidth := 5

	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(strings.ToLower(entry.Name()), ".sql") {
			continue
		}
		prefix, _, ok := strings.Cut(entry.Name(), "_")
		if !ok || prefix == "" {
			continue
		}
		ver, parseErr := strconv.ParseInt(prefix, 10, 64)
		if parseErr != nil || ver <= 0 {
			continue
		}
		if ver > maxVersion {
			maxVersion = ver
		}
		if len(prefix) > padWidth {
			padWidth = len(prefix)
		}
	}

	nextVersion := maxVersion + 1
	filename := fmt.Sprintf("%0*d_%s.sql", padWidth, nextVersion, cleanName)
	fullPath := filepath.Join(dir, filename)

	if _, err := os.Stat(fullPath); err == nil {
		return "", fmt.Errorf("scaffold: migration file %q already exists", fullPath)
	}

	skeleton := fmt.Sprintf(`-- migrate:up
-- Write your forward schema changes for %s here.


-- migrate:down
-- Write the corresponding rollback statements here.
`, cleanName)

	if err := os.WriteFile(fullPath, []byte(skeleton), 0o644); err != nil {
		return "", fmt.Errorf("scaffold: write migration %q: %w", fullPath, err)
	}

	return fullPath, nil
}

func sanitizeMigrationSlug(raw string) string {
	var b strings.Builder
	prevUnderscore := false

	for _, r := range strings.TrimSpace(raw) {
		switch {
		case unicode.IsUpper(r):
			if b.Len() > 0 && !prevUnderscore {
				b.WriteByte('_')
			}
			b.WriteRune(unicode.ToLower(r))
			prevUnderscore = false

		case unicode.IsLower(r) || unicode.IsDigit(r):
			b.WriteRune(r)
			prevUnderscore = false

		default:
			if b.Len() > 0 && !prevUnderscore {
				b.WriteByte('_')
				prevUnderscore = true
			}
		}
	}

	return strings.Trim(b.String(), "_")
}
