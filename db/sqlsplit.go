package db

import (
	"fmt"
	"strings"
	"unicode"
)

func splitSQLStatements(input string) ([]string, error) {
	var stmts []string
	n := len(input)
	stmtStart := 0

	hasCode := false
	seenCreate := false
	isTrigger := false
	blockDepth := 0

	i := 0
	for i < n {
		ch := input[i]

		// 1. Whitespace
		if unicode.IsSpace(rune(ch)) {
			i++
			if !hasCode {
				stmtStart = i
			}
			continue
		}

		// 2. Line comment: -- ... \n
		if ch == '-' && i+1 < n && input[i+1] == '-' {
			i += 2
			for i < n && input[i] != '\n' {
				i++
			}
			if !hasCode {
				stmtStart = i
			}
			continue
		}

		// 3. Block comment: /* ... */
		if ch == '/' && i+1 < n && input[i+1] == '*' {
			end := strings.Index(input[i+2:], "*/")
			if end < 0 {
				return nil, fmt.Errorf("db: unterminated SQL block comment /*")
			}
			i += 2 + end + 2
			if !hasCode {
				stmtStart = i
			}
			continue
		}

		// 4. Single-quoted string literal: '...' (handles '' and \')
		if ch == '\'' {
			hasCode = true
			next, err := skipQuotedLiteral(input, i, '\'', true)
			if err != nil {
				return nil, err
			}
			i = next
			continue
		}

		// 5. Double-quoted identifier: "..."
		if ch == '"' {
			hasCode = true
			next, err := skipQuotedLiteral(input, i, '"', false)
			if err != nil {
				return nil, err
			}
			i = next
			continue
		}

		// 6. Backtick-quoted identifier: `...`
		if ch == '`' {
			hasCode = true
			next, err := skipQuotedLiteral(input, i, '`', false)
			if err != nil {
				return nil, err
			}
			i = next
			continue
		}

		// 7. PostgreSQL dollar-quoted string: $$...$$ or $tag$...$tag$
		if ch == '$' {
			if tag, ok := matchDollarQuoteTag(input[i:]); ok {
				hasCode = true
				closeIdx := strings.Index(input[i+len(tag):], tag)
				if closeIdx < 0 {
					return nil, fmt.Errorf("db: unterminated PostgreSQL dollar-quoted string %s", tag)
				}
				i += len(tag) + closeIdx + len(tag)
				continue
			}
		}

		// 8. Top-level or compound-block semicolon
		if ch == ';' {
			if isTrigger && blockDepth > 0 {
				i++
				continue
			}
			if hasCode {
				piece := strings.TrimSpace(input[stmtStart:i])
				if piece != "" {
					stmts = append(stmts, piece)
				}
			}
			i++
			stmtStart = i
			hasCode = false
			seenCreate = false
			isTrigger = false
			blockDepth = 0
			continue
		}

		// 9. Identifier / keyword token (tracks CREATE ... TRIGGER ... BEGIN ... END;)
		if isSQLIdentStart(ch) {
			wordStart := i
			i++
			for i < n && isSQLIdentContinue(input[i]) {
				i++
			}
			hasCode = true
			wordUpper := strings.ToUpper(input[wordStart:i])

			switch wordUpper {
			case "CREATE":
				if blockDepth == 0 {
					seenCreate = true
				}
			case "TRIGGER":
				if seenCreate && blockDepth == 0 {
					isTrigger = true
				}
			case "BEGIN":
				if isTrigger {
					blockDepth++
				}
			case "CASE":
				if isTrigger && blockDepth > 0 {
					blockDepth++
				}
			case "END":
				if isTrigger && blockDepth > 0 {
					blockDepth--
				}
			}
			continue
		}

		hasCode = true
		i++
	}

	if isTrigger && blockDepth > 0 {
		return nil, fmt.Errorf("db: unterminated BEGIN ... END block in TRIGGER statement")
	}

	if hasCode {
		piece := strings.TrimSpace(input[stmtStart:])
		if piece != "" {
			stmts = append(stmts, piece)
		}
	}

	return stmts, nil
}

func skipQuotedLiteral(s string, start int, quote byte, allowBackslashEscape bool) (int, error) {
	n := len(s)
	i := start + 1
	for i < n {
		if allowBackslashEscape && s[i] == '\\' {
			i += 2
			continue
		}
		if s[i] == quote {
			if i+1 < n && s[i+1] == quote {
				i += 2
				continue
			}
			return i + 1, nil
		}
		i++
	}
	return n, fmt.Errorf("db: unterminated %c-quoted SQL literal", quote)
}

func matchDollarQuoteTag(s string) (string, bool) {
	if len(s) < 2 || s[0] != '$' {
		return "", false
	}
	if s[1] == '$' {
		return "$$", true
	}
	// Positional parameters like $1, $2 are NOT dollar-quote tags.
	if !unicode.IsLetter(rune(s[1])) && s[1] != '_' {
		return "", false
	}
	for i := 2; i < len(s); i++ {
		if s[i] == '$' {
			return s[:i+1], true
		}
		r := rune(s[i])
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) && s[i] != '_' {
			return "", false
		}
	}
	return "", false
}

func isSQLIdentStart(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || b == '_'
}

func isSQLIdentContinue(b byte) bool {
	return isSQLIdentStart(b) || (b >= '0' && b <= '9')
}
