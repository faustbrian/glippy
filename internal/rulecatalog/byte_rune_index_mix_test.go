package rulecatalog_test

import (
	"testing"
)

func TestByteRuneIndexMixReportsMixedCounts(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"bytes"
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

func moreOffsets(name, sep string) ([]rune, []rune, []rune, []rune, []rune) {
	runes := []rune(name)
	return runes[:strings.LastIndex(name, ".")],
		runes[strings.IndexByte(name, '@')+1:],
		runes[0:1:len(name)],
		runes[strings.Index(name, sep)+len(sep):],
		runes[:1+strings.Index(name, " ")]
}

func rangeAssigned(name string) rune {
	runes := []rune(name)
	last := len(name) - 1
	for last = range runes {
	}
	return runes[last]
}

func byteSearch(name string, data, sep []byte) []rune {
	runes := []rune(name)
	return runes[:bytes.Index(data, sep)]
}

func parallel(name string) []rune {
	runes := []rune(name)
	first, second := 0, strings.Index(name, " ")
	_ = second
	return runes[:first]
}

func comparedCount(label string) string {
	if utf8.RuneCountInString(label) > 10 {
		return label[:10]
	}
	return label
}

func otherCount(name, other string) string {
	return other[:utf8.RuneCountInString(name)]
}

func countTwice(label string, limit int) string {
	count := utf8.RuneCountInString(label)
	count = limit
	return label[:count]
}

func shadowed(label, other string) string {
	count := utf8.RuneCountInString(label)
	{
		label := other
		return label[:count]
	}
}

func addressed(label string, adjust func(*int)) string {
	count := utf8.RuneCountInString(label)
	adjust(&count)
	return label[:count]
}

func closure(label string) string {
	count := utf8.RuneCountInString(label)
	reset := func() {
		count = 0
	}
	reset()
	return label[:count]
}

func underline(title string) string {
	count := utf8.RuneCountInString(title)
	title = strings.Repeat("=", count)
	return title[:count]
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
			`strings.LastIndex(name, ".")`,
			"strings.IndexByte(name, '@')+1",
			"len(name)",
			"strings.Index(name, sep)+len(sep)",
			`1+strings.Index(name, " ")`,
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
