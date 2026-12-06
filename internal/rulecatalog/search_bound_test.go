package rulecatalog_test

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

const searchBoundInput = `package sample

import (
	"bytes"
	"strings"
)

func direct(header string, body []byte) (string, []byte) {
	return header[:strings.Index(header, ":")], body[bytes.IndexByte(body, '\n'):]
}

func viaVariable(header string) string {
	colon := strings.Index(header, ":")
	return header[:colon]
}

func offsets(path, header string) (string, string) {
	return path[strings.LastIndex(path, "/")+1:], header[:strings.Index(header, ";")+2]
}

func offsetVariable(header string) string {
	colon := strings.IndexRune(header, ':')
	return header[colon+1:]
}

func compared(header string) string {
	colon := strings.Index(header, ":")
	if colon < 0 {
		return ""
	}
	return header[:colon] + header[colon+1:]
}

func switched(header string) string {
	colon := strings.Index(header, ":")
	switch colon {
	case -1:
		return ""
	default:
		return header[:colon]
	}
}

func contained(header string) string {
	if !strings.Contains(header, ":") {
		return ""
	}
	return header[:strings.Index(header, ":")] + header[strings.Index(header, ":")+1:]
}

func prefixed(path string) string {
	if strings.HasPrefix(path, "/") {
		return path[strings.Index(path, "/"):]
	}
	return path
}

func otherArguments(header, other string) string {
	if !strings.Contains(other, ":") {
		return ""
	}
	return header[:strings.Index(header, ":")]
}

func reassigned(header string) string {
	colon := 0
	colon = strings.Index(header, ":")
	return header[:colon]
}

func runeGuard(path string) string {
	if strings.Contains(path, "[") {
		bracket := strings.LastIndexByte(path, '[')
		return path[:bracket]
	}
	return path
}

func comparedCalls(header string) string {
	if strings.Index(header, ":") >= 0 {
		return header[:strings.Index(header, ":")]
	}
	if strings.Index(header, "=") != -1 {
		return header[strings.Index(header, "=")+1:]
	}
	if strings.LastIndex(header, "/") > 0 {
		return header[:strings.LastIndex(header, "/")]
	}
	if strings.Index(header, "#") == 0 {
		return header[strings.Index(header, "#")+1:]
	}
	return header
}

func countedAndCut(header string) string {
	if strings.Count(header, ",") > 0 {
		return header[:strings.Index(header, ",")]
	}
	if _, _, found := strings.Cut(header, ";"); found {
		return header[:strings.Index(header, ";")]
	}
	return header
}

func emptyNeedles(header string, body []byte) (string, []byte) {
	return header[:strings.Index(header, "")], body[bytes.LastIndex(body, nil):]
}

func byteGuards(path string, separator byte) string {
	if strings.Contains(path, "/") {
		return path[:strings.IndexByte(path, '/')]
	}
	if strings.Contains(path, string([]byte{separator})) {
		return path[strings.LastIndexByte(path, separator)+1:]
	}
	return path
}

func indexed(header string) byte {
	return header[strings.Index(header, ":")]
}
`

func TestNegativeSearchBoundReportsBareSearchBounds(t *testing.T) {
	t.Parallel()

	result := runOnePedanticRule(t, "negative-search-bound", searchBoundInput)
	assertAnchoredRanges(
		t,
		searchBoundInput,
		result,
		"negative-search-bound",
		"negative-search-bound",
		[]string{
			"strings.Index(header, \":\")",
			"bytes.IndexByte(body, '\\n')",
			"func otherArguments",
			"header[:strings.Index(header, \":\")",
		},
	)
	if result.Files[0].Diagnostics[0].Message !=
		"slice bound strings.Index(header, \":\") panics when strings.Index finds nothing, because it is then -1" {
		t.Fatalf(
			"negative-search-bound message = %q",
			result.Files[0].Diagnostics[0].Message,
		)
	}
}

func TestUncheckedIndexBoundReportsOffsetSearchBounds(t *testing.T) {
	t.Parallel()

	result := runOnePedanticRule(t, "unchecked-index-bound", searchBoundInput)
	assertAnchoredRanges(
		t,
		searchBoundInput,
		result,
		"unchecked-index-bound",
		"unchecked-index-bound",
		[]string{
			"return header[:colon",
			"strings.LastIndex(path, \"/\")+1",
			"strings.Index(header, \";\")+2",
			"colon+1",
		},
	)
	if result.Files[0].Diagnostics[1].Message !=
		"slice bound strings.LastIndex(path, \"/\") + 1 uses strings.LastIndex, which is -1 when nothing is found" {
		t.Fatalf(
			"unchecked-index-bound message = %q",
			result.Files[0].Diagnostics[0].Message,
		)
	}
}

// assertAnchoredRanges checks diagnostics like assertRuleRanges, where an
// entry that ends with a bound's text after a "[:" anchor, such as
// "return header[:colon", matches only that bound, and an entry starting with
// "func " only moves the search past that declaration.
func assertAnchoredRanges(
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
		if strings.HasPrefix(entry, "func ") {
			searchFrom = start + len(entry)
			continue
		}
		text := entry
		if _, bound, anchored := strings.Cut(entry, "[:"); anchored {
			start += len(entry) - len(bound)
			text = bound
		}
		if index >= len(result.Files[0].Diagnostics) {
			t.Fatalf("%s result = %#v", ruleID, result)
		}
		diagnostic := result.Files[0].Diagnostics[index]
		if diagnostic.RuleID != ruleID ||
			diagnostic.MessageKey != messageKey ||
			diagnostic.Range.Start != start ||
			diagnostic.Range.End != start + len(text) {
			t.Fatalf("%s diagnostic[%d] = %#v", ruleID, index, diagnostic)
		}
		searchFrom = start + len(text)
		index++
	}
	if index != len(result.Files[0].Diagnostics) {
		t.Fatalf("%s result = %#v", ruleID, result)
	}
}

func TestSearchBoundRulesInTestFiles(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/searchtests\n\ngo 1.25.0\n",
	)
	writeFixture(t, filepath.Join(root, "sample.go"), "package sample\n")
	writeFixture(
		t,
		filepath.Join(root, "sample_test.go"),
		`package sample

import (
	"strings"
	"testing"
)

func TestHeader(t *testing.T) {
	header := "name: value"
	_ = header[:strings.Index(header, ":")]
}
`,
	)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	result, err := analysis.RunPackages(
		context.Background(),
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{
				"negative-search-bound": rules.SeverityWarn,
				"unchecked-index-bound": rules.SeverityWarn,
			},
			SourceGoVersion: "go1.25",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			ModuleMode: analysis.ModuleReadonly,
			Tests: true,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	var reported []string
	for _, file := range result.Files {
		for _, diagnostic := range file.Diagnostics {
			reported = append(
				reported,
				filepath.Base(file.Path) + ": " + diagnostic.RuleID,
			)
		}
	}
	want := []string{"sample_test.go: unchecked-index-bound"}
	if !slices.Equal(reported, want) {
		t.Fatalf("test-file diagnostics = %q, want %q", reported, want)
	}
}
