package rulecatalog_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/source"
)

func TestIncrementDecrementReportsAssignmentsOfOne(t *testing.T) {
	t.Parallel()

	input := `package sample

func run(counts map[string]int, pointer *int, ratio float64) (int, float64) {
	count := 0
	count += 1
	count -= 1
	counts["key"] += 1
	*pointer -= 1
	for index := 0; index < 3; index += 1 {
		count = index
	}
	ratio += 1
	count += /* one more */ 1
	return count, ratio
}
`
	result := runSyntaxFixture(t, "increment-decrement", "sample.go", input)
	assertSyntaxRanges(
		t,
		input,
		result,
		"increment-decrement",
		"increment-decrement",
		[]string{
			"count += 1",
			"count -= 1",
			`counts["key"] += 1`,
			"*pointer -= 1",
			"index += 1",
			"ratio += 1",
			"count += /* one more */ 1",
		},
	)
	want := []struct {
		message, replacement string
	}{
		{"should replace count += 1 with count++", "count++"},
		{"should replace count -= 1 with count--", "count--"},
		{`should replace counts["key"] += 1 with counts["key"]++`, `counts["key"]++`},
		{"should replace *pointer -= 1 with *pointer--", "*pointer--"},
		{"should replace index += 1 with index++", "index++"},
		{"should replace ratio += 1 with ratio++", "ratio++"},
		{"should replace count += /* one more */ 1 with count++", "count++"},
	}
	for index, diagnostic := range result.Diagnostics {
		if diagnostic.Message != want[index].message ||
			diagnostic.Help != "write " + want[index].replacement {
			t.Fatalf("increment-decrement diagnostic[%d] = %#v", index, diagnostic)
		}
		if index == len(want) - 1 {
			if len(diagnostic.Fixes) != 0 ||
				len(diagnostic.WithheldFixes) != 1 ||
				diagnostic.WithheldFixes[0].Name != "use-increment-decrement" ||
				diagnostic.WithheldFixes[0].Reason != rules.FixWithheldComments {
				t.Fatalf(
					"commented increment-decrement diagnostic = %#v",
					diagnostic,
				)
			}
			continue
		}
		if len(diagnostic.Fixes) != 1 ||
			diagnostic.Fixes[0].Name != "use-increment-decrement" ||
			diagnostic.Fixes[0].Safety != rules.FixSafe ||
			len(diagnostic.Fixes[0].Edits) != 1 ||
			diagnostic.Fixes[0].Edits[0].Range != diagnostic.Range ||
			diagnostic.Fixes[0].Edits[0].NewText != want[index].replacement {
			t.Fatalf("increment-decrement fix[%d] = %#v", index, diagnostic)
		}
	}
}

func TestIncrementDecrementIgnoresOtherAssignments(t *testing.T) {
	t.Parallel()

	input := `package sample

const one = 1

func run(name string, ratio float64) (int, int, string, float64) {
	count, other := 0, 0
	count += 2
	count += 0x1
	count += one
	count *= 1
	count = count + 1
	count, other = count+1, other-1
	count++
	ratio += 1.0
	name += "1"
	return count, other, name, ratio
}
`
	result := runSyntaxFixture(t, "increment-decrement", "sample.go", input)
	if len(result.Diagnostics) != 0 {
		t.Fatalf("increment-decrement negative result = %#v", result)
	}
}

func TestIncrementDecrementMetadata(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	metadata, found := registry.Metadata("increment-decrement")
	if !found ||
		metadata.DefaultSeverity != rules.SeverityWarn ||
		!reflect.DeepEqual(metadata.Presets, []rules.Preset{rules.PresetStyle}) ||
		metadata.MinimumGoVersion != "1.25" ||
		metadata.Requirement != rules.RequireSyntax ||
		!reflect.DeepEqual(
			metadata.NodeInterests,
			[]rules.NodeKind{rules.NodeAssignStmt},
		) ||
		!reflect.DeepEqual(metadata.Categories, []rules.Category{rules.CategoryStyle}) ||
		metadata.RunOnGenerated ||
		len(metadata.Fixes) != 1 ||
		metadata.Fixes[0].Name != "use-increment-decrement" ||
		metadata.Fixes[0].Safety != rules.FixSafe {
		t.Fatalf("increment-decrement metadata = %#v, found = %v", metadata, found)
	}
}

func TestIncrementDecrementRejectsMissingContext(t *testing.T) {
	t.Parallel()

	rule := rules.NewIncrementDecrementRule().(rules.SyntaxRule)
	if findings, err := rule.RunSyntax(nil, nil); err == nil || findings != nil {
		t.Fatalf("RunSyntax(nil, nil) = %#v, %v", findings, err)
	}
}

func BenchmarkIncrementDecrementSyntaxAnalysis(b *testing.B) {
	benchmarkSyntaxRule(
		b,
		"increment-decrement",
		"package sample\nfunc run() int { count := 0; count += 1; return count }\n",
		1,
	)
}

// runSyntaxFixture runs one syntax rule over a single file at the path.
func runSyntaxFixture(t *testing.T, ruleID, path, input string) analysis.Result {
	t.Helper()
	file, err := source.Load(path, []byte(input))
	if err != nil {
		t.Fatal(err)
	}
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	result, err := runFixtureFile(
		t.Context(),
		file,
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{ruleID: rules.SeverityWarn},
			SourceGoVersion: "go1.25",
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

// assertSyntaxRanges checks that the diagnostics cover the wanted source
// texts, in order.
func assertSyntaxRanges(
	t *testing.T,
	input string,
	result analysis.Result,
	ruleID string,
	messageKey string,
	want []string,
) {
	t.Helper()
	if len(result.Diagnostics) != len(want) {
		t.Fatalf("%s result = %#v", ruleID, result)
	}
	searchFrom := 0
	for index, diagnostic := range result.Diagnostics {
		relative := strings.Index(input[searchFrom:], want[index])
		if relative < 0 {
			t.Fatalf("missing diagnostic text %q", want[index])
		}
		start := searchFrom + relative
		if diagnostic.RuleID != ruleID ||
			diagnostic.MessageKey != messageKey ||
			diagnostic.Range.Start != start ||
			diagnostic.Range.End != start + len(want[index]) {
			t.Fatalf("%s diagnostic[%d] = %#v", ruleID, index, diagnostic)
		}
		searchFrom = start + len(want[index])
	}
}

func benchmarkSyntaxRule(b *testing.B, ruleID, input string, want int) {
	b.Helper()
	file, err := source.Load("sample.go", []byte(input))
	if err != nil {
		b.Fatal(err)
	}
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		b.Fatal(err)
	}
	options := analysis.RunOptions{
		Presets: []rules.Preset{},
		Overrides: map[string]rules.Severity{ruleID: rules.SeverityWarn},
		SourceGoVersion: "go1.25",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		result, runErr := runFixtureFile(b.Context(), file, registry, options)
		if runErr != nil {
			b.Fatal(runErr)
		}
		if len(result.Diagnostics) != want {
			b.Fatalf("%s benchmark result = %#v", ruleID, result)
		}
	}
}
