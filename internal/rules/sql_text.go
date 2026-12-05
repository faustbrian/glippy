package rules

import "strings"

// sqlWords splits constant SQL text into lowercase words. Comments, string
// literals and punctuation other than the dots and underscores inside
// names are dropped; double-quoted identifiers keep their contents.
func sqlWords(text string) []string {
	words := make([]string, 0)
	var word strings.Builder
	flush := func() {
		if word.Len() != 0 {
			words = append(words, strings.ToLower(word.String()))
			word.Reset()
		}
	}
	for index := 0; index < len(text); index++ {
		character := text[index]
		switch {
		case strings.HasPrefix(text[index:], "--"):
			flush()
			index = skipUntil(text, index, "\n")
		case strings.HasPrefix(text[index:], "/*"):
			flush()
			index = skipUntil(text, index + 2, "*/") + 1
		case character == '\'':
			flush()
			index = skipUntil(text, index + 1, "'")
		case character == '"':
			end := skipUntil(text, index + 1, "\"")
			word.WriteString(text[index + 1:min(end, len(text))])
			index = end
		case character == '_' ||
			character == '.' ||
			character == '$' ||
			'a' <= character && character <= 'z' ||
			'A' <= character && character <= 'Z' ||
			'0' <= character && character <= '9':
			word.WriteByte(character)
		default:
			flush()
		}
	}
	flush()
	return words
}

// skipUntil returns the index of the first occurrence of marker at or after
// start, or the last index of text when the marker is absent.
func skipUntil(text string, start int, marker string) int {
	offset := strings.Index(text[min(start, len(text)):], marker)
	if offset < 0 {
		return len(text) - 1
	}
	return min(start, len(text)) + offset
}

// sqlSelectTable returns the first table named after FROM in a SELECT
// statement.
func sqlSelectTable(words []string) (string, bool) {
	if len(words) == 0 || words[0] != "select" {
		return "", false
	}
	return wordAfter(words, "from")
}

// sqlInsertTable returns the table of an INSERT INTO statement that has no
// ON CONFLICT clause.
func sqlInsertTable(words []string) (string, bool) {
	if len(words) < 3 || words[0] != "insert" || words[1] != "into" {
		return "", false
	}
	for index := 0; index + 1 < len(words); index++ {
		if words[index] == "on" && words[index + 1] == "conflict" {
			return "", false
		}
	}
	return words[2], true
}

func wordAfter(words []string, keyword string) (string, bool) {
	for index := 0; index + 1 < len(words); index++ {
		if words[index] == keyword {
			return words[index + 1], true
		}
	}
	return "", false
}

// sameSQLTable reports whether two table names refer to the same table,
// treating an unqualified name as matching any schema.
func sameSQLTable(first, second string) bool {
	return first == second ||
		first[strings.LastIndexByte(first, '.') + 1:] ==
			second[strings.LastIndexByte(second, '.') + 1:] &&
			(!strings.Contains(first, ".") || !strings.Contains(second, "."))
}
