package rulecatalog_test

import (
	"testing"
)

func TestUncheckedLastIndexReportsUncheckedEndIndexes(t *testing.T) {
	t.Parallel()

	input := `package sample

import "strings"

func reported(rows []string, name string, array *[4]int) (string, byte, int) {
	return rows[len(rows)-1], name[len(name)-2], array[len(array)-1]
}

func checked(rows []string) string {
	if len(rows) == 0 {
		return ""
	}
	return rows[len(rows)-1]
}

func looped(rows []string) string {
	last := ""
	for range rows {
		last = rows[len(rows)-1]
	}
	return last
}

func appended(rows []string, row string) string {
	rows = append(rows, row)
	return rows[len(rows)-1]
}

func split(header string) string {
	parts := strings.Split(header, ",")
	return parts[len(parts)-1]
}

func literal() string {
	rows := []string{"only"}
	return rows[len(rows)-1]
}

func zeroOffset(rows []string, index int) string {
	return rows[len(rows)-index]
}

type holder struct{ rows []string }

func field(h holder) string {
	return h.rows[len(h.rows)-1]
}

func emptyString(value string) bool {
	return value == "" || value[len(value)-1] == ' '
}

func convertedLength(messages []string, limit int64) string {
	if int64(len(messages)) == limit {
		return messages[len(messages)-1]
	}
	return ""
}

func fields(text string) string {
	words := strings.Fields(text)
	return words[len(words)-1]
}
`
	result := runOnePedanticRule(t, "unchecked-last-index", input)
	assertRuleRanges(
		t,
		input,
		result,
		"unchecked-last-index",
		"unchecked-last-index",
		[]string{
			"rows[len(rows)-1]",
			"name[len(name)-2]",
			"array[len(array)-1]",
			"words[len(words)-1]",
		},
	)
	if result.Files[0].Diagnostics[0].Message !=
		"rows[len(rows) - 1] panics when rows is empty, and nothing checks its length first" {
		t.Fatalf(
			"unchecked-last-index message = %q",
			result.Files[0].Diagnostics[0].Message,
		)
	}
}
