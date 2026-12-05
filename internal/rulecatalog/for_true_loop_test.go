package rulecatalog_test

import (
	"go/ast"
	"reflect"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	fixengine "github.com/faustbrian/glippy/internal/fix"
	glippyformat "github.com/faustbrian/glippy/internal/format"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

func TestForTrueLoopReportsTrueConstantConditionsWithSafeFixes(t *testing.T) {
	t.Parallel()

	input := `package sample

const forever = true

const typed bool = true

func run(work func() bool) {
	for true {
		if work() {
			break
		}
	}
	for ; true; {
		if work() {
			break
		}
	}
	for true /* spin */ {
		if work() {
			break
		}
	}
	for forever {
		if work() {
			break
		}
	}
	for typed {
		if work() {
			break
		}
	}
}
`
	result := runOnePedanticRule(t, "for-true-loop", input)
	want := []struct {
		header string
		name string
		fixed bool
		withheld bool
	}{
		{header: "for true", name: "true", fixed: true},
		{header: "for ; true", name: "true", fixed: true},
		{header: "for true", name: "true", withheld: true},
		{header: "for forever", name: "forever"},
		{header: "for typed", name: "typed"},
	}
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != len(want) {
		t.Fatalf("for-true-loop result = %#v", result)
	}
	searchFrom := 0
	for index, diagnostic := range result.Files[0].Diagnostics {
		expected := want[index]
		start := searchFrom + strings.Index(input[searchFrom:], expected.header)
		searchFrom = start + len(expected.header)
		if diagnostic.RuleID != "for-true-loop" ||
			diagnostic.MessageKey != "for-true-loop" ||
			diagnostic.Message !=
				"for " +
					expected.name +
					" loops forever; the condition is redundant" ||
			diagnostic.Help != "write for { ... } without the condition" ||
			diagnostic.Range.Start != start ||
			diagnostic.Range.End != start + len(expected.header) {
			t.Fatalf("for-true-loop diagnostic[%d] = %#v", index, diagnostic)
		}
		if expected.fixed != (len(diagnostic.Fixes) == 1) ||
			expected.fixed &&
				(diagnostic.Fixes[0].Name != "remove-true-condition" ||
					diagnostic.Fixes[0].Safety != rules.FixSafe ||
					diagnostic.Fixes[0].Edits[0].NewText != " ") ||
			expected.withheld != (len(diagnostic.WithheldFixes) == 1) ||
			expected.withheld &&
				(diagnostic.WithheldFixes[0].Name != "remove-true-condition" ||
					diagnostic.WithheldFixes[0].Reason !=
						rules.FixWithheldComments) {
			t.Fatalf("for-true-loop fixes[%d] = %#v", index, diagnostic)
		}
	}
	fixed := applySafeFixes(t, result)
	want2 := `package sample

const forever = true

const typed bool = true

func run(work func() bool) {
	for {
		if work() {
			break
		}
	}
	for {
		if work() {
			break
		}
	}
	for true /* spin */ {
		if work() {
			break
		}
	}
	for forever {
		if work() {
			break
		}
	}
	for typed {
		if work() {
			break
		}
	}
}
`
	if fixed != want2 {
		t.Fatalf("for-true-loop fixed source = %q", fixed)
	}
	second := runOnePedanticRule(t, "for-true-loop", fixed)
	if len(second.Files[0].Diagnostics) != 3 {
		t.Fatalf("fixed for-true-loop result = %#v", second)
	}
}

func TestForTrueLoopIgnoresOtherConditionsAndClauses(t *testing.T) {
	t.Parallel()

	input := `package sample

type flag bool

type alias = bool

const off = false

const named flag = true

const aliased alias = true

func run(work func() bool) {
	for false {
	}
	for off {
	}
	for (true) {
		if work() {
			break
		}
	}
	for named {
		if work() {
			break
		}
	}
	for aliased {
		if work() {
			break
		}
	}
	for i := 0; true; i++ {
		if work() {
			break
		}
	}
	for ; true; work() {
		if work() {
			break
		}
	}
	running := true
	for running {
		running = work()
	}
	for work() {
	}
	{
		const true = false
		for true {
		}
	}
	for {
	}
}
`
	result := runOnePedanticRule(t, "for-true-loop", input)
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 0 {
		t.Fatalf("for-true-loop negative result = %#v", result)
	}
}

func TestForTrueLoopMetadata(t *testing.T) {
	t.Parallel()

	assertS1RuleMetadata(
		t,
		"for-true-loop",
		rules.RequireTypes,
		[]rules.NodeKind{rules.NodeForStmt},
		[]rules.Category{rules.CategoryStyle},
		[]string{"remove-true-condition"},
	)
}

func TestForTrueLoopRejectsUnexpectedInput(t *testing.T) {
	t.Parallel()

	rule := rules.NewForTrueLoopRule().(rules.TypesRule)
	if findings, err := rule.RunTypes(nil, nil); err == nil || findings != nil {
		t.Fatalf("RunTypes(nil, nil) = %#v, %v", findings, err)
	}
	if findings, err := rule.RunTypes(nil, &ast.ForStmt{}); err == nil || findings != nil {
		t.Fatalf("RunTypes(nil, loop) = %#v, %v", findings, err)
	}
}

func BenchmarkForTrueLoopPackageAnalysis(b *testing.B) {
	benchmarkPedanticExpressionRule(
		b,
		"for-true-loop",
		"package sample\nfunc run(work func() bool) {\n\tfor true {\n\t\tif work() {\n\t\t\tbreak\n\t\t}\n\t}\n}\n",
	)
}

// applySafeFixes applies every safe fix the result offers to its single file
// and returns the formatted source.
func applySafeFixes(t *testing.T, result analysis.PackageResult) string {
	t.Helper()
	path := result.Files[0].Path
	file, found := result.Sources.Lookup(path)
	if !found {
		t.Fatalf("source %q is missing", path)
	}
	selections, ambiguous := fixengine.SelectSafe(result.Files[0].Diagnostics)
	if len(ambiguous) != 0 {
		t.Fatalf("SelectSafe() ambiguous = %#v", ambiguous)
	}
	applied, err := fixengine.Coordinate(
		file,
		selections,
		fixengine.Options{
			Format: glippyformat.Options{Width: 100, TabWidth: 8, FitBudget: 10_000},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(applied.Applied) != len(selections) || len(applied.Rejected) != 0 {
		t.Fatalf("applied fixes = %#v", applied)
	}
	return string(applied.Bytes)
}

func assertS1RuleMetadata(
	t *testing.T,
	ruleID string,
	requirement rules.Requirement,
	interests []rules.NodeKind,
	categories []rules.Category,
	fixes []string,
) {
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
	names := make([]string, 0, len(metadata.Fixes))
	for _, fix := range metadata.Fixes {
		if fix.Safety != rules.FixSafe {
			t.Fatalf("%s fix %q safety = %q", ruleID, fix.Name, fix.Safety)
		}
		names = append(names, fix.Name)
	}
	if !found ||
		metadata.DefaultSeverity != rules.SeverityWarn ||
		!reflect.DeepEqual(metadata.Presets, []rules.Preset{rules.PresetStyle}) ||
		metadata.MinimumGoVersion != "1.25" ||
		metadata.Requirement != requirement ||
		!reflect.DeepEqual(metadata.NodeInterests, interests) ||
		!reflect.DeepEqual(metadata.Categories, categories) ||
		metadata.RunOnGenerated ||
		metadata.RunDespiteTypeErrors ||
		!reflect.DeepEqual(names, fixes) ||
		!strings.Contains(metadata.Documentation, "Staticcheck's S10") {
		t.Fatalf("%s metadata = %#v, found = %v", ruleID, metadata, found)
	}
}
