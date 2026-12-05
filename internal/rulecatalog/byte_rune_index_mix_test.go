package rulecatalog_test

import (
	"testing"
)

func TestByteRuneIndexMixReportsMixedCounts(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"strings"
	"unicode/utf8"
)

func reported(name, label, title string) ([]rune, string, []rune, string) {
	runes := []rune(name)
	count := utf8.RuneCountInString(label)
	return runes[:strings.Index(name, " ")],
		label[:count-1],
		[]rune(title)[len(title)-1:],
		title[:len([]rune(title))]
}

func reportedRuneSlice(text string) string {
	characters := []rune(text)
	return text[:len(characters)]
}

func consistent(name string) ([]rune, string, string) {
	runes := []rune(name)
	space := strings.Index(name, " ")
	return runes[:len(runes)-1], name[:space], name[:len(name)-1]
}

func otherString(name, other string) []rune {
	runes := []rune(name)
	return runes[:strings.Index(other, " ")]
}

func reassigned(name string, offset int) []rune {
	runes := []rune(name)
	space := strings.Index(name, " ")
	space = offset
	return runes[:space]
}
`
	result := runOnePedanticRule(t, "byte-rune-index-mix", input)
	assertRuleRanges(
		t,
		input,
		result,
		"byte-rune-index-mix",
		"byte-rune-index-mix",
		[]string{
			`strings.Index(name, " ")`,
			"count-1",
			"len(title)-1",
			"len([]rune(title))",
			"len(characters)",
		},
	)
	messages := []string{
		`strings.Index(name, " ") indexes a rune slice of name with a byte offset into name`,
		"count - 1 indexes the bytes of label with a count of its characters",
	}
	for index, message := range messages {
		if result.Files[0].Diagnostics[index].Message != message {
			t.Fatalf(
				"byte-rune-index-mix message[%d] = %q",
				index,
				result.Files[0].Diagnostics[index].Message,
			)
		}
	}
}
