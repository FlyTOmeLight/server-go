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
	firstWord, previous := "", ""
	createHeader := false
	routine := false
	bodyStarted := false
	for i := 0; i < len(script); {
		remaining := script[i:]
		if strings.HasPrefix(remaining, delimiter) {
			if hasSQL {
				statements = append(statements, strings.TrimSpace(script[start:i]))
			}
			i += len(delimiter)
			start, hasSQL = i, false
			firstWord, previous = "", ""
			createHeader, routine, bodyStarted = false, false, false
			continue
		}
		const command = "DELIMITER"
		if len(remaining) >= len(command) && strings.EqualFold(remaining[:len(command)], command) &&
			(len(remaining) == len(command) || mysqlSpace(remaining[len(command)])) &&
			strings.TrimSpace(script[strings.LastIndexByte(script[:i], '\n')+1:i]) == "" {
			if hasSQL {
				return nil, errors.New(
					"MySQL DELIMITER encountered before the current statement was terminated",
				)
			}
			line, _, _ := strings.Cut(remaining, "\n")
			next := strings.TrimSpace(line[len(command):])
			if !validMySQLDelimiter(next) {
				return nil, errors.New(
					"unsupported MySQL DELIMITER: use a punctuation token on its own line",
				)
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
			case delimiter == ";" && mysqlWordChar(remaining[0]):
				end := 1
				for end < len(remaining) && mysqlWordChar(remaining[end]) {
					end++
				}
				word := strings.ToUpper(remaining[:end])
				if firstWord == "" {
					createHeader = word == "CREATE" || hasSQL
				} else if createHeader && !routine && (previous == "CREATE" || previous == "REPLACE") {
					// CREATE may have an optional OR REPLACE or DEFINER prefix.
					switch word {
					case "OR", "DEFINER", "PROCEDURE", "FUNCTION", "TRIGGER", "EVENT":
					default:
						createHeader = false
					}
				}
				switch word {
				case "PROCEDURE", "FUNCTION", "TRIGGER", "EVENT":
					routine = routine || createHeader
				case "RETURN", "SELECT", "SET", "INSERT", "UPDATE", "DELETE", "DO", "CALL":
					if routine && !bodyStarted {
						bodyStarted = true
					}
				case "REPLACE":
					if routine && !bodyStarted && !createHeader {
						bodyStarted = true
					}
				case "BEGIN":
					if routine || firstWord == "" && hasSQL {
						return nil, errors.New(
							"MySQL BEGIN ... END body requires a custom DELIMITER",
						)
					}
				case "IF", "CASE", "LOOP", "WHILE", "REPEAT":
					if routine && !bodyStarted && previous != "PROCEDURE" &&
						previous != "FUNCTION" &&
						previous != "TRIGGER" &&
						previous != "EVENT" {
						return nil, errors.New(
							"MySQL compound routine body requires a custom DELIMITER",
						)
					}
				case "NOT":
					if firstWord == "BEGIN" {
						return nil, errors.New(
							"MySQL BEGIN NOT ATOMIC body requires a custom DELIMITER",
						)
					}
				}
				if firstWord == "" {
					firstWord = word
				}
				previous = word
				hasSQL = true
				i += end
			default:
				hasSQL = hasSQL || !mysqlSpace(remaining[0])
				i++
			}
		}
	}
	if hasSQL {
		if delimiter != ";" {
			return nil, errors.New("unterminated MySQL statement with custom DELIMITER")
		}
		statements = append(statements, strings.TrimSpace(script[start:]))
	}
	return statements, nil
}

func validMySQLDelimiter(delimiter string) bool {
	if delimiter == "" || delimiter == "-" || delimiter == "/" ||
		strings.HasPrefix(delimiter, "--") || strings.HasPrefix(delimiter, "/*") {
		return false
	}
	for _, char := range delimiter {
		if char > '~' || char <= ' ' || strings.ContainsRune("\\`'\"#", char) || mysqlWordChar(byte(char)) {
			return false
		}
	}
	return true
}

func mysqlWordChar(char byte) bool {
	return char >= 'A' && char <= 'Z' || char >= 'a' && char <= 'z' ||
		char >= '0' && char <= '9' || char == '_'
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
