package rulecatalog_test

import (
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
)

const lastIndexInput = `package sample

import (
	"path/filepath"
	"regexp"
	"strings"
)

var pattern = regexp.MustCompile("(a)(b)")

var other = regexp.MustCompile("(c)")

func reported(rows []string, name string) (string, byte) {
	return rows[len(rows)-1], name[len(name)-2]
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

func appendedOne(rows []string, row string) string {
	rows = append(rows, row)
	return rows[len(rows)-2]
}

func shortLiteral() int {
	values := []int{1}
	return values[len(values)-2]
}

func filtered(values []int) int {
	var positive []int
	for _, value := range values {
		if value > 0 {
			positive = append(positive, value)
		}
	}
	return positive[len(positive)-1]
}

func branchLiteral(rows []string, fallback bool) string {
	if fallback {
		rows = []string{"default"}
	}
	return rows[len(rows)-1]
}

func checkedBeforeReassign(rows, other []string) string {
	if len(rows) == 0 {
		return ""
	}
	rows = other
	return rows[len(rows)-1]
}

func slices(rows []string) []string {
	return rows[:len(rows)-1]
}

func array(values [4]int, pointer *[4]int) (int, int) {
	return values[len(values)-1], pointer[len(pointer)-1]
}

func fields(text string) string {
	words := strings.Fields(text)
	return words[len(words)-1]
}

func pairs(header string) string {
	parts := strings.Split(header, "=")
	return parts[len(parts)-2]
}

func listed(list string) string {
	paths := filepath.SplitList(list)
	return paths[len(paths)-1]
}

func matched(text string) string {
	groups := pattern.FindStringSubmatch(text)
	return groups[len(groups)-1]
}

func matchedChecked(text string) string {
	groups := pattern.FindStringSubmatch(text)
	if groups == nil {
		return ""
	}
	return groups[len(groups)-1]
}

func fieldsChecked(text string) string {
	words := strings.Fields(text)
	if len(words) < 2 {
		return ""
	}
	return words[len(words)-2]
}

func fieldsInBranch(text string, words []string, split bool) string {
	if split {
		words = strings.Fields(text)
	}
	return words[len(words)-1]
}

func splitAfterContains(header string) string {
	if !strings.Contains(header, "=") {
		return ""
	}
	parts := strings.Split(header, "=")
	return parts[len(parts)-2]
}

func fieldsAfterTrim(text string) string {
	if strings.TrimSpace(text) == "" {
		return ""
	}
	words := strings.Fields(text)
	return words[len(words)-1]
}

func matchedAfterMatch(text string) string {
	if !pattern.MatchString(text) {
		return ""
	}
	groups := pattern.FindStringSubmatch(text)
	return groups[len(groups)-1]
}

func checkedBeforeChange(header, other string) string {
	if !strings.Contains(header, "=") {
		return ""
	}
	header = other
	pieces := strings.Split(header, "=")
	return pieces[len(pieces)-2]
}

func otherSeparator(header string) string {
	if !strings.Contains(header, ";") {
		return ""
	}
	sections := strings.Split(header, "=")
	return sections[len(sections)-2]
}

func failingBranch(header string) string {
	if !strings.Contains(header, "=") {
		halves := strings.Split(header, "=")
		return halves[len(halves)-2]
	}
	return ""
}

func thirdFromEnd(header string) string {
	if !strings.Contains(header, "=") {
		return ""
	}
	terms := strings.Split(header, "=")
	return terms[len(terms)-3]
}

func nonEmptyOnly(header string) string {
	if header == "" {
		return ""
	}
	tokens := strings.Split(header, "=")
	return tokens[len(tokens)-2]
}

func otherReceiver(text string) string {
	if !other.MatchString(text) {
		return ""
	}
	captures := pattern.FindStringSubmatch(text)
	return captures[len(captures)-1]
}

func counted(header string) string {
	if strings.Count(header, "=") < 2 {
		return ""
	}
	items := strings.Split(header, "=")
	return items[len(items)-3]
}

func cutSucceeded(header string) string {
	if _, _, ok := strings.Cut(header, "="); ok {
		entries := strings.Split(header, "=")
		return entries[len(entries)-2]
	}
	return ""
}

func indexedByte(header string) string {
	if strings.IndexByte(header, '=') < 0 {
		return ""
	}
	cells := strings.Split(header, "=")
	return cells[len(cells)-2]
}

func listedNonEmpty(list string) string {
	if len(list) == 0 {
		return ""
	}
	entries := filepath.SplitList(list)
	return entries[len(entries)-1]
}

func switchContains(line string) string {
	switch {
	case strings.Contains(line, "="):
		pairs := strings.Split(line, "=")
		return pairs[len(pairs)-2]
	}
	return ""
}

func switchJoined(line string, ok bool) string {
	switch {
	case ok && strings.Contains(line, "="):
		pairs := strings.Split(line, "=")
		return pairs[len(pairs)-2]
	}
	return ""
}

func switchEitherCase(line string, ok bool) string {
	switch {
	case ok, strings.Contains(line, "="):
		either := strings.Split(line, "=")
		return either[len(either)-2]
	}
	return ""
}

func switchFallthrough(line string, ok bool) string {
	switch {
	case ok:
		fallthrough
	case strings.Contains(line, "="):
		fallen := strings.Split(line, "=")
		return fallen[len(fallen)-2]
	}
	return ""
}

func switchAfterEmptyCase(line string, ok bool) string {
	switch {
	case ok:
	case strings.Contains(line, "="):
		halves := strings.Split(line, "=")
		return halves[len(halves)-2]
	}
	return ""
}

func switchInCase(line string) bool {
	keys := strings.Split(line, "=")
	switch {
	case strings.Contains(line, "=") && keys[len(keys)-2] == "key":
		return true
	}
	return false
}

func switchLabeledFallthrough(line string, ok bool) string {
	switch {
	case ok:
		goto next
	next:
		fallthrough
	case strings.Contains(line, "="):
		labeled := strings.Split(line, "=")
		return labeled[len(labeled)-2]
	}
	return ""
}

func switchFallthroughEmpty(line string, ok bool) string {
	switch {
	case ok:
		fallthrough;;
	case strings.Contains(line, "="):
		spaced := strings.Split(line, "=")
		return spaced[len(spaced)-2]
	}
	return ""
}

func switchOtherCase(line string) string {
	switch {
	case strings.Contains(line, "="):
		return ""
	default:
		rest := strings.Split(line, "=")
		return rest[len(rest)-2]
	}
}

func switchTagged(line string) string {
	switch strings.Contains(line, "=") {
	case true:
		tagged := strings.Split(line, "=")
		return tagged[len(tagged)-2]
	}
	return ""
}

func switchTaggedCase(line string, ok bool) string {
	switch ok {
	case strings.Contains(line, "="):
		matched := strings.Split(line, "=")
		return matched[len(matched)-2]
	}
	return ""
}

func runeSeparator(text string) string {
	if !strings.ContainsRune(text, '\u00c3') {
		return ""
	}
	glyphs := strings.Split(text, "\u00c3")
	return glyphs[len(glyphs)-2]
}

func byteNotRune(text string) string {
	if strings.IndexByte(text, 0xC3) < 0 {
		return ""
	}
	letters := strings.Split(text, "\u00c3")
	return letters[len(letters)-2]
}
`

func TestUncheckedLastIndexReportsUncheckedEndIndexes(t *testing.T) {
	t.Parallel()

	result := runOnePedanticRule(t, "unchecked-last-index", lastIndexInput)
	assertRangesAfterDeclarations(
		t,
		lastIndexInput,
		result,
		"unchecked-last-index",
		"unchecked-last-index",
		[]string{
			"rows[len(rows)-1]",
			"name[len(name)-2]",
			"rows[len(rows)-2]",
			"values[len(values)-2]",
			"positive[len(positive)-1]",
			"func branchLiteral",
			"rows[len(rows)-1]",
			"func checkedBeforeReassign",
			"rows[len(rows)-1]",
			"func fieldsInBranch",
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

func TestShortResultLastIndexReportsShortResults(t *testing.T) {
	t.Parallel()

	result := runOnePedanticRule(t, "short-result-last-index", lastIndexInput)
	assertRangesAfterDeclarations(
		t,
		lastIndexInput,
		result,
		"short-result-last-index",
		"short-result-last-index",
		[]string{
			"func fields(",
			"words[len(words)-1]",
			"parts[len(parts)-2]",
			"paths[len(paths)-1]",
			"groups[len(groups)-1]",
			"pieces[len(pieces)-2]",
			"sections[len(sections)-2]",
			"halves[len(halves)-2]",
			"terms[len(terms)-3]",
			"tokens[len(tokens)-2]",
			"captures[len(captures)-1]",
			"func switchEitherCase",
			"either[len(either)-2]",
			"fallen[len(fallen)-2]",
			"labeled[len(labeled)-2]",
			"spaced[len(spaced)-2]",
			"rest[len(rest)-2]",
			"tagged[len(tagged)-2]",
			"matched[len(matched)-2]",
			"letters[len(letters)-2]",
		},
	)
	if result.Files[0].Diagnostics[1].Message !=
		"parts[len(parts) - 2] panics when strings.Split returns fewer than 2 elements, and nothing checks the length of parts first" {
		t.Fatalf(
			"short-result-last-index message = %q",
			result.Files[0].Diagnostics[1].Message,
		)
	}
}

// assertRangesAfterDeclarations checks diagnostics like assertRuleRanges,
// where an entry starting with "func " only moves the search past that
// declaration, so a repeated text can be matched in a later function.
func assertRangesAfterDeclarations(
	t *testing.T,
	input string,
	result analysis.PackageResult,
	ruleID string,
	messageKey string,
	want []string,
) {
	t.Helper()
	searchFrom := 0
	index := 0
	for _, entry := range want {
		relative := strings.Index(input[searchFrom:], entry)
		if relative < 0 {
			t.Fatalf("missing diagnostic text %q", entry)
		}
		start := searchFrom + relative
		searchFrom = start + len(entry)
		if strings.HasPrefix(entry, "func ") {
			continue
		}
		if index >= len(result.Files[0].Diagnostics) {
			t.Fatalf("%s result = %#v", ruleID, result)
		}
		diagnostic := result.Files[0].Diagnostics[index]
		if diagnostic.RuleID != ruleID ||
			diagnostic.MessageKey != messageKey ||
			diagnostic.Range.Start != start ||
			diagnostic.Range.End != start + len(entry) {
			t.Fatalf("%s diagnostic[%d] = %#v", ruleID, index, diagnostic)
		}
		index++
	}
	if index != len(result.Files[0].Diagnostics) {
		t.Fatalf("%s result = %#v", ruleID, result)
	}
}
