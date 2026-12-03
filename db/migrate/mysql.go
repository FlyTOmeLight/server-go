package migrate

import (
	"errors"
	"slices"
	"strings"
)

// splitMySQLStatements keeps each statement intact, including quoted text and
// executable comments. DELIMITER is handled locally as a MySQL client command.
func splitMySQLStatements(script, sqlMode string) ([]string, error) {
	modes := strings.Split(sqlMode, ",")
	backslashEscapes := !slices.Contains(modes, "NO_BACKSLASH_ESCAPES")
	ansiQuotes := slices.Contains(modes, "ANSI_QUOTES")
	var statements []string
	delimiter := ";"
	start := 0
	hasSQL := false
	for i := 0; i < len(script); {
		remaining := script[i:]
		if strings.HasPrefix(remaining, delimiter) {
			if hasSQL {
				statements = append(statements, strings.TrimSpace(script[start:i]))
			}
			i += len(delimiter)
			start, hasSQL = i, false
			continue
		}
		const command = "DELIMITER"
		if !hasSQL && len(remaining) > len(command) &&
			strings.EqualFold(remaining[:len(command)], command) && mysqlSpace(remaining[len(command)]) {
			line, _, _ := strings.Cut(remaining, "\n")
			next := strings.TrimSpace(line[len(command):])
			if next == "" || strings.ContainsAny(next, " \t\r") {
				return nil, errors.New("invalid MySQL DELIMITER")
			}
			delimiter = next
			i += len(line)
			start = i
			continue
		}
		switch remaining[0] {
		case '\'', '"', '`':
			quote := remaining[0]
			escapes := backslashEscapes && (quote == '\'' || quote == '"' && !ansiQuotes)
			end, err := mysqlQuoteEnd(remaining, quote, escapes)
			if err != nil {
				return nil, err
			}
			hasSQL = true
			i += end
		default:
			switch {
			case remaining[0] == '#' ||
				(strings.HasPrefix(remaining, "--") && (len(remaining) == 2 || mysqlSpace(remaining[2]))):
				line, _, _ := strings.Cut(remaining, "\n")
				i += len(line)
			case strings.HasPrefix(remaining, "/*"):
				end := strings.Index(remaining[2:], "*/")
				if end == -1 {
					return nil, errors.New("unterminated MySQL block comment")
				}
				hasSQL = hasSQL || strings.HasPrefix(remaining, "/*!") ||
					strings.HasPrefix(remaining, "/*M!")
				i += end + 4
			default:
				hasSQL = hasSQL || !mysqlSpace(remaining[0])
				i++
			}
		}
	}
	if hasSQL {
		statements = append(statements, strings.TrimSpace(script[start:]))
	}
	return statements, nil
}

func mysqlSpace(char byte) bool {
	return char <= ' '
}

func mysqlQuoteEnd(text string, quote byte, escapes bool) (int, error) {
	for i := 1; i < len(text); i++ {
		switch {
		case escapes && text[i] == '\\':
			i++
		case text[i] == quote:
			if i+1 < len(text) && text[i+1] == quote {
				i++
				continue
			}
			return i + 1, nil
		}
	}
	return 0, errors.New("unterminated MySQL quoted value or identifier")
}
