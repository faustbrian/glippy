package rulecatalog_test

import (
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

// expectedSimplification is one expected finding of a simplification rule:
// the reported source text, the message, and the fix replacement, which is
// empty when no fix is offered. withheld marks a fix withheld for comments.
type expectedSimplification struct {
	text string
	message string
	replacement string
	withheld bool
}

func assertSimplifications(
	t *testing.T,
	input string,
	result analysis.PackageResult,
	ruleID string,
	fix string,
	want []expectedSimplification,
) {
	t.Helper()
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != len(want) {
		t.Fatalf("%s result = %#v", ruleID, result)
	}
	searchFrom := 0
	for index, diagnostic := range result.Files[0].Diagnostics {
		expected := want[index]
		relative := strings.Index(input[searchFrom:], expected.text)
		if relative < 0 {
			t.Fatalf("missing %s text %q", ruleID, expected.text)
		}
		start := searchFrom + relative
		searchFrom = start + len(expected.text)
		if diagnostic.RuleID != ruleID ||
			diagnostic.MessageKey != ruleID ||
			diagnostic.Message != expected.message ||
			diagnostic.Help == "" ||
			diagnostic.Range.Start != start ||
			diagnostic.Range.End != start + len(expected.text) {
			t.Fatalf("%s diagnostic[%d] = %#v", ruleID, index, diagnostic)
		}
		switch {
		case expected.withheld:
			if len(diagnostic.Fixes) != 0 ||
				len(diagnostic.WithheldFixes) != 1 ||
				diagnostic.WithheldFixes[0].Name != fix ||
				diagnostic.WithheldFixes[0].Reason != rules.FixWithheldComments {
				t.Fatalf(
					"%s withheld diagnostic[%d] = %#v",
					ruleID,
					index,
					diagnostic,
				)
			}
		case expected.replacement == "":
			if len(diagnostic.Fixes) != 0 || len(diagnostic.WithheldFixes) != 0 {
				t.Fatalf(
					"%s unfixed diagnostic[%d] = %#v",
					ruleID,
					index,
					diagnostic,
				)
			}
		default:
			if len(diagnostic.WithheldFixes) != 0 ||
				len(diagnostic.Fixes) != 1 ||
				diagnostic.Fixes[0].Name != fix ||
				diagnostic.Fixes[0].Safety != rules.FixSafe ||
				len(diagnostic.Fixes[0].Edits) != 1 ||
				diagnostic.Fixes[0].Edits[0].NewText != expected.replacement {
				t.Fatalf("%s fixed diagnostic[%d] = %#v", ruleID, index, diagnostic)
			}
		}
	}
}

// assertFixedSourceIsClean applies every offered fix and checks that the
// result type-checks, which runOnePedanticRule requires, and that the rule
// reports nothing fixable in it.
func assertFixedSourceIsClean(
	t *testing.T,
	input string,
	result analysis.PackageResult,
	ruleID string,
	want string,
) {
	t.Helper()
	var edits []rules.Edit
	for _, diagnostic := range result.Files[0].Diagnostics {
		for _, fix := range diagnostic.Fixes {
			edits = append(edits, fix.Edits...)
		}
	}
	sort.Slice(
		edits,
		func(first, second int) bool {
			return edits[first].Range.Start > edits[second].Range.Start
		},
	)
	fixed := input
	for _, edit := range edits {
		fixed = fixed[:edit.Range.Start] + edit.NewText + fixed[edit.Range.End:]
	}
	if fixed != want {
		t.Fatalf("%s fixed source = %s", ruleID, fixed)
	}
	for _, diagnostic := range runOnePedanticRule(t, ruleID, fixed).Files[0].Diagnostics {
		if len(diagnostic.Fixes) != 0 {
			t.Fatalf("%s fixed source still has a fix: %#v", ruleID, diagnostic)
		}
	}
}

func assertSimplificationMetadata(t *testing.T, ruleID string, nodes []rules.NodeKind, fix string) {
	t.Helper()
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	older, err := registry.ResolveOptions(
		rules.ResolveOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{ruleID: rules.SeverityWarn},
			SourceGoVersion: "go1.24",
		},
	)
	if err != nil || len(older) != 0 {
		t.Fatalf("go1.24 %s selection = %#v, %v", ruleID, older, err)
	}
	metadata, found := registry.Metadata(ruleID)
	if !found ||
		metadata.DefaultSeverity != rules.SeverityWarn ||
		!reflect.DeepEqual(metadata.Presets, []rules.Preset{rules.PresetStyle}) ||
		metadata.MinimumGoVersion != "1.25" ||
		metadata.Requirement != rules.RequireTypes ||
		!reflect.DeepEqual(metadata.NodeInterests, nodes) ||
		!reflect.DeepEqual(
			metadata.Categories,
			[]rules.Category{rules.CategoryStyle, rules.CategoryComplexity},
		) ||
		!strings.Contains(metadata.Documentation, "This is Staticcheck's S10") ||
		metadata.RunOnGenerated ||
		metadata.RunDespiteTypeErrors ||
		len(metadata.Fixes) != 1 ||
		metadata.Fixes[0].Name != fix ||
		metadata.Fixes[0].Safety != rules.FixSafe {
		t.Fatalf("%s metadata = %#v, found = %v", ruleID, metadata, found)
	}
}

const indexForContainsInput = `package sample

import (
	"bytes"
	"strings"
	text "strings"
)

func pair() (string, string) { return "", "" }

func run(s, sub string, data, part []byte) []bool {
	return []bool{
		strings.IndexRune(s, 'x') > -1,
		strings.IndexRune(s, 'x') >= 0,
		strings.IndexRune(s, 'x') != -1,
		strings.IndexRune(s, 'x') == -1,
		strings.IndexRune(s, 'x') < 0,
		strings.IndexAny(s, sub) > -1,
		strings.IndexAny(s, sub) == -1,
		strings.Index(s, sub) != -1,
		strings.Index(s, sub) < 0,
		bytes.IndexRune(data, 'x') > -1,
		bytes.IndexAny(data, sub) >= 0,
		bytes.Index(data, part) == -1,
		(strings.Index(s, sub)) >= 0,
		text.Index(s, sub) != -1,
		strings.Index(pair()) >= 0,
		strings.Index(s /* needle */, sub) < 0,
		strings.Index(s, sub) /* found */ != -1,
	}
}

type flag bool

func named(s, sub string) flag {
	return strings.Index(s, sub) >= 0
}
`

func TestIndexForContainsReportsMatchTestsWithSafeFixes(t *testing.T) {
	t.Parallel()

	result := runOnePedanticRule(t, "index-for-contains", indexForContainsInput)
	found := func(text, replacement string) expectedSimplification {
		call := replacement[:strings.Index(replacement, "(")]
		return expectedSimplification{
			text: text,
			message: "use " + call + " to test for a match",
			replacement: replacement,
		}
	}
	assertSimplifications(
		t,
		indexForContainsInput,
		result,
		"index-for-contains",
		"use-contains",
		[]expectedSimplification{
			found("strings.IndexRune(s, 'x') > -1", "strings.ContainsRune(s, 'x')"),
			found("strings.IndexRune(s, 'x') >= 0", "strings.ContainsRune(s, 'x')"),
			found("strings.IndexRune(s, 'x') != -1", "strings.ContainsRune(s, 'x')"),
			found("strings.IndexRune(s, 'x') == -1", "!strings.ContainsRune(s, 'x')"),
			found("strings.IndexRune(s, 'x') < 0", "!strings.ContainsRune(s, 'x')"),
			found("strings.IndexAny(s, sub) > -1", "strings.ContainsAny(s, sub)"),
			found("strings.IndexAny(s, sub) == -1", "!strings.ContainsAny(s, sub)"),
			found("strings.Index(s, sub) != -1", "strings.Contains(s, sub)"),
			found("strings.Index(s, sub) < 0", "!strings.Contains(s, sub)"),
			found("bytes.IndexRune(data, 'x') > -1", "bytes.ContainsRune(data, 'x')"),
			found("bytes.IndexAny(data, sub) >= 0", "bytes.ContainsAny(data, sub)"),
			found("bytes.Index(data, part) == -1", "!bytes.Contains(data, part)"),
			found("(strings.Index(s, sub)) >= 0", "strings.Contains(s, sub)"),
			found("text.Index(s, sub) != -1", "text.Contains(s, sub)"),
			found("strings.Index(pair()) >= 0", "strings.Contains(pair())"),
			found(
				"strings.Index(s /* needle */, sub) < 0",
				"!strings.Contains(s /* needle */, sub)",
			),
			{
				text: "strings.Index(s, sub) /* found */ != -1",
				message: "use strings.Contains to test for a match",
				withheld: true,
			},
			{
				text: "strings.Index(s, sub) >= 0",
				message: "use strings.Contains to test for a match",
			},
		},
	)
	fixed := strings.
		NewReplacer(
			"strings.IndexRune(s, 'x') > -1",
			"strings.ContainsRune(s, 'x')",
			"strings.IndexRune(s, 'x') >= 0",
			"strings.ContainsRune(s, 'x')",
			"strings.IndexRune(s, 'x') != -1",
			"strings.ContainsRune(s, 'x')",
			"strings.IndexRune(s, 'x') == -1",
			"!strings.ContainsRune(s, 'x')",
			"strings.IndexRune(s, 'x') < 0",
			"!strings.ContainsRune(s, 'x')",
			"strings.IndexAny(s, sub) > -1",
			"strings.ContainsAny(s, sub)",
			"strings.IndexAny(s, sub) == -1",
			"!strings.ContainsAny(s, sub)",
			"\t\tstrings.Index(s, sub) != -1",
			"\t\tstrings.Contains(s, sub)",
			"\t\tstrings.Index(s, sub) < 0",
			"\t\t!strings.Contains(s, sub)",
			"bytes.IndexRune(data, 'x') > -1",
			"bytes.ContainsRune(data, 'x')",
			"bytes.IndexAny(data, sub) >= 0",
			"bytes.ContainsAny(data, sub)",
			"bytes.Index(data, part) == -1",
			"!bytes.Contains(data, part)",
			"(strings.Index(s, sub)) >= 0",
			"strings.Contains(s, sub)",
			"text.Index(s, sub) != -1",
			"text.Contains(s, sub)",
			"strings.Index(pair()) >= 0",
			"strings.Contains(pair())",
			"strings.Index(s /* needle */, sub) < 0",
			"!strings.Contains(s /* needle */, sub)",
		).
		Replace(indexForContainsInput)
	assertFixedSourceIsClean(t, indexForContainsInput, result, "index-for-contains", fixed)
}

func TestIndexForContainsIgnoresOtherComparisonsAndCalls(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"strings"
	"unicode/utf8"
	. "bytes"
)

type finder struct{}

func (finder) Index(string, string) int { return 0 }

type holder struct{ inner finder }

func index(string, string) int { return 0 }

func run(s, sub string, data []byte, limit int, f finder, h holder) []bool {
	return []bool{
		strings.IndexRune(s, 'x') > 0,
		strings.IndexRune(s, 'x') >= -1,
		strings.IndexRune(s, 'x') != 0,
		strings.Index(s, sub) == 0,
		strings.Index(s, sub) <= -1,
		strings.Index(s, sub) > -2,
		strings.Index(s, sub) >= limit,
		-1 != strings.Index(s, sub),
		strings.LastIndex(s, sub) >= 0,
		strings.Count(s, sub) >= 0,
		index(s, sub) >= 0,
		f.Index(s, sub) >= 0,
		h.inner.Index(s, sub) >= 0,
		utf8.RuneLen('x') < 0,
		Index(data, data) >= 0,
		len(s) >= 0,
		strings.Index(s, sub) + 1 > 0,
		s+sub == "",
	}
}
`
	result := runOnePedanticRule(t, "index-for-contains", input)
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 0 {
		t.Fatalf("index-for-contains negative result = %#v", result)
	}
}

func TestIndexForContainsMetadata(t *testing.T) {
	t.Parallel()

	assertSimplificationMetadata(
		t,
		"index-for-contains",
		[]rules.NodeKind{rules.NodeBinaryExpr},
		"use-contains",
	)
}

func TestIndexForContainsRejectsMissingTypeInformation(t *testing.T) {
	t.Parallel()

	rule := rules.NewIndexForContainsRule().(rules.TypesRule)
	if findings, err := rule.RunTypes(nil, nil); err == nil || findings != nil {
		t.Fatalf("RunTypes(nil, nil) = %#v, %v", findings, err)
	}
}

func BenchmarkIndexForContainsPackageAnalysis(b *testing.B) {
	benchmarkPedanticExpressionRule(
		b,
		"index-for-contains",
		"package sample\nimport \"strings\"\nfunc run(s string) bool { return strings.Index(s, \"x\") >= 0 }\n",
	)
}
