package rulecatalog_test

import (
	"context"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

// The positive and negative cases follow Staticcheck's S1032 testdata.
const sortWrapperCallInput = `package sample

import (
	"sort"
	ordering "sort"
)

type MyIntSlice []int

func (s MyIntSlice) Len() int           { return 0 }
func (s MyIntSlice) Less(i, j int) bool { return true }
func (s MyIntSlice) Swap(i, j int)      {}

func fn1() {
	var a []int
	sort.Sort(sort.IntSlice(a))
}

func fn2() {
	var b []float64
	sort.Sort(sort.Float64Slice(b))
}

func fn3() {
	var c []string
	sort.Sort(sort.StringSlice(c))
}

func fn8() {
	var a []int
	sort.Sort(sort.IntSlice(a))
	sort.Sort(sort.IntSlice(a))
}

func fn9() {
	func() {
		var a []int
		sort.Sort(sort.IntSlice(a))
	}()
}

func fn10() {
	var a MyIntSlice
	sort.Sort(sort.IntSlice(a))
}

func generic[S ~[]string](values S) {
	sort.Sort(sort.StringSlice(values))
}

func renamed(values []int) {
	ordering.Sort(sort.IntSlice(values))
}

func parenthesized(values []int) {
	(sort.Sort)(ordering.IntSlice(values))
}

func multiline(groups map[string][]string) {
	sort.Sort(sort.StringSlice(
		groups["names"],
	))
}

func nested(values []int, data sort.Interface) {
	sort.Sort(data)
	func() {
		sort.Sort(sort.IntSlice(values))
	}()
}

func wrapped(values sort.IntSlice) {
	sort.Sort(sort.IntSlice(values))
}

func methodExpression(values []int) {
	sort.IntSlice.Sort(values)
	sort.Sort(sort.IntSlice(values))
}
`

func TestSortWrapperCallReportsStaticcheckPositivesWithSafeFixes(t *testing.T) {
	t.Parallel()

	result := runOnePedanticRule(t, "sort-wrapper-call", sortWrapperCallInput)
	want := []struct {
		call string
		replacement string
		helper string
		wrapper string
	}{
		{"sort.Sort(sort.IntSlice(a))", "sort.Ints(a)", "Ints", "IntSlice"},
		{"sort.Sort(sort.Float64Slice(b))", "sort.Float64s(b)", "Float64s", "Float64Slice"},
		{"sort.Sort(sort.StringSlice(c))", "sort.Strings(c)", "Strings", "StringSlice"},
		{"sort.Sort(sort.IntSlice(a))", "sort.Ints(a)", "Ints", "IntSlice"},
		{"sort.Sort(sort.IntSlice(a))", "sort.Ints(a)", "Ints", "IntSlice"},
		{"sort.Sort(sort.IntSlice(a))", "sort.Ints(a)", "Ints", "IntSlice"},
		{"sort.Sort(sort.IntSlice(a))", "sort.Ints(a)", "Ints", "IntSlice"},
		{
			"sort.Sort(sort.StringSlice(values))",
			"sort.Strings(values)",
			"Strings",
			"StringSlice",
		},
		{
			"ordering.Sort(sort.IntSlice(values))",
			"ordering.Ints(values)",
			"Ints",
			"IntSlice",
		},
		{"(sort.Sort)(ordering.IntSlice(values))", "sort.Ints(values)", "Ints", "IntSlice"},
		{
			"sort.Sort(sort.StringSlice(\n\t\tgroups[\"names\"],\n\t))",
			"sort.Strings(groups[\"names\"])",
			"Strings",
			"StringSlice",
		},
		{"sort.Sort(sort.IntSlice(values))", "sort.Ints(values)", "Ints", "IntSlice"},
		{"sort.Sort(sort.IntSlice(values))", "sort.Ints(values)", "Ints", "IntSlice"},
		{"sort.Sort(sort.IntSlice(values))", "sort.Ints(values)", "Ints", "IntSlice"},
	}
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != len(want) {
		t.Fatalf("sort-wrapper-call result = %#v", result)
	}
	input := sortWrapperCallInput
	searchFrom := 0
	for index, diagnostic := range result.Files[0].Diagnostics {
		expected := want[index]
		start := strings.Index(input[searchFrom:], expected.call)
		if start < 0 {
			t.Fatalf("missing call %q", expected.call)
		}
		start += searchFrom
		end := start + len(expected.call)
		searchFrom = end
		if diagnostic.RuleID != "sort-wrapper-call" ||
			diagnostic.MessageKey != "sort-wrapper-call" ||
			diagnostic.Message !=
				"should use sort." +
					expected.helper +
					"(...) instead of sort.Sort(sort." +
					expected.wrapper +
					"(...))" ||
			diagnostic.Help != "call sort." + expected.helper + " directly" ||
			diagnostic.Range.Start != start ||
			diagnostic.Range.End != end ||
			len(diagnostic.Fixes) != 1 ||
			diagnostic.Fixes[0].Name != "use-sort-helper" ||
			diagnostic.Fixes[0].Safety != rules.FixSafe ||
			len(diagnostic.Fixes[0].Edits) != 1 ||
			diagnostic.Fixes[0].Edits[0].Range != diagnostic.Range ||
			strings.Join(strings.Fields(diagnostic.Fixes[0].Edits[0].NewText), "") !=
				strings.Join(strings.Fields(expected.replacement), "") {
			t.Fatalf("sort-wrapper-call diagnostic[%d] = %#v", index, diagnostic)
		}
	}
}

func TestSortWrapperCallFixesCompileAndLeaveNothingToReport(t *testing.T) {
	t.Parallel()

	result := runOnePedanticRule(t, "sort-wrapper-call", sortWrapperCallInput)
	fixed := applyAllFixes(t, result, "use-sort-helper")
	for _, expected := range
		[]string{
			"sort.Ints(a)",
			"sort.Float64s(b)",
			"sort.Strings(c)",
			"sort.Strings(values)",
			"ordering.Ints(values)",
			`sort.Strings(groups["names"])`,
		} {
		if !strings.Contains(fixed, expected) {
			t.Fatalf("fixed source lacks %q:\n%s", expected, fixed)
		}
	}
	if strings.Contains(fixed, "IntSlice(") ||
		strings.Contains(fixed, "Float64Slice(") ||
		strings.Contains(fixed, "StringSlice(") {
		t.Fatalf("fixed source keeps a wrapper conversion:\n%s", fixed)
	}
	// runOnePedanticRule fails when the fixed package does not type-check.
	second := runOnePedanticRule(t, "sort-wrapper-call", fixed)
	if len(second.Files) != 1 || len(second.Files[0].Diagnostics) != 0 {
		t.Fatalf("fixed sort-wrapper-call result = %#v", second)
	}
}

func TestSortWrapperCallIgnoresStaticcheckNegatives(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"sort"
	. "sort"
)

type MyIntSlice []int

func (s MyIntSlice) Len() int           { return 0 }
func (s MyIntSlice) Less(i, j int) bool { return true }
func (s MyIntSlice) Swap(i, j int)      {}

func fn4() {
	var a []int
	sort.Sort(MyIntSlice(a))
}

func fn5() {
	var d MyIntSlice
	sort.Sort(d)
}

func fn6() {
	var e sort.Interface
	sort.Sort(e)
}

func fn7() {
	var a []int
	var e sort.Interface
	sort.Sort(e)
	sort.Sort(sort.IntSlice(a))
}

func laterOther(a []int, e sort.Interface) {
	sort.Sort(sort.IntSlice(a))
	sort.Sort(e)
	sort.Sort(sort.IntSlice(a))
}

func innerOther(a []int, e sort.Interface) {
	sort.Sort(sort.IntSlice(a))
	func() {
		sort.Sort(e)
	}()
}

func dotWrapper(a []int) {
	sort.Sort(IntSlice(a))
}

func parenthesizedArgument(a []int) {
	sort.Sort((sort.IntSlice(a)))
}

func reverse(a []int) {
	sort.Sort(sort.Reverse(sort.IntSlice(a)))
}

func stable(a []int) {
	sort.Stable(sort.IntSlice(a))
}

func value(a []int) {
	run := sort.Sort
	run(sort.IntSlice(a))
}

func methodExpressions(a []int) {
	sort.IntSlice.Sort(sort.IntSlice(a))
	sort.StringSlice.Sort(sort.StringSlice(nil))
	sort.Float64Slice.Sort(sort.Float64Slice(nil))
}

func interfaceConversion(a sort.IntSlice) {
	sort.Sort(sort.Interface(a))
}

func otherCalls(a []int) {
	sort.Ints(a)
	_ = sort.IntSlice(a)
	_ = len(a)
}
`
	result := runOnePedanticRule(t, "sort-wrapper-call", input)
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 0 {
		t.Fatalf("sort-wrapper-call negative result = %#v", result)
	}
}

func TestSortWrapperCallOffersNoFixThroughDotImportOrOverComments(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"sort"
	. "sort"
)

func dot(a []int) {
	Sort(sort.IntSlice(a))
}

func inside(a []int) {
	sort.Sort(sort.IntSlice( /* keep */ a))
}

func before(a []int) {
	sort.Sort( /* keep */ sort.IntSlice(a))
}

var _ = Ints
`
	result := runOnePedanticRule(t, "sort-wrapper-call", input)
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 3 {
		t.Fatalf("sort-wrapper-call no-fix result = %#v", result)
	}
	diagnostics := result.Files[0].Diagnostics
	if len(diagnostics[0].Fixes) != 0 || len(diagnostics[0].WithheldFixes) != 0 {
		t.Fatalf("dot-import sort-wrapper-call diagnostic = %#v", diagnostics[0])
	}
	for index, diagnostic := range diagnostics[1:] {
		if len(diagnostic.Fixes) != 0 ||
			len(diagnostic.WithheldFixes) != 1 ||
			diagnostic.WithheldFixes[0].Name != "use-sort-helper" ||
			diagnostic.WithheldFixes[0].Reason != rules.FixWithheldComments {
			t.Fatalf(
				"sort-wrapper-call comment diagnostic[%d] = %#v",
				index,
				diagnostic,
			)
		}
	}
}

func TestSortWrapperCallHonorsSuppressionsGeneratedFilesAndTypeErrors(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/sortwrappercall\n\ngo 1.25.0\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "suppressed.go"),
		`package sample

import "sort"

func suppressed(values []int) {
	//glippy:ignore sort-wrapper-call -- mirrors a generic helper elsewhere
	sort.Sort(sort.IntSlice(values))
}
`,
	)
	writeFixture(
		t,
		filepath.Join(root, "generated.go"),
		`// Code generated by fixture. DO NOT EDIT.
package sample

import "sort"

func generated(values []int) { sort.Sort(sort.IntSlice(values)) }
`,
	)
	writeFixture(
		t,
		filepath.Join(root, "invalid", "invalid.go"),
		`package invalid

import "sort"

func invalid(values []int) {
	var broken string = 1
	_ = broken
	sort.Sort(sort.IntSlice(values))
}
`,
	)
	assertStyleRulePolicy(t, root, "sort-wrapper-call")
}

func TestSortWrapperCallMetadata(t *testing.T) {
	t.Parallel()

	assertStyleRuleMetadata(t, "sort-wrapper-call", "use-sort-helper")
}

func TestSortWrapperCallRejectsMissingTypeInformation(t *testing.T) {
	t.Parallel()

	rule := rules.NewSortWrapperCallRule().(rules.TypesRule)
	if findings, err := rule.RunTypes(nil, nil); err == nil || findings != nil {
		t.Fatalf("RunTypes(nil, nil) = %#v, %v", findings, err)
	}
}

func BenchmarkSortWrapperCallPackageAnalysis(b *testing.B) {
	benchmarkPedanticExpressionRule(
		b,
		"sort-wrapper-call",
		"package sample\nimport \"sort\"\nfunc run(values []int) { sort.Sort(sort.IntSlice(values)) }\n",
	)
}

// assertStyleRulePolicy checks that a style rule honors suppressions and
// skips generated files and packages with type errors.
func assertStyleRulePolicy(t *testing.T, root, ruleID string) {
	t.Helper()
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	result, err := analysis.RunPackages(
		context.Background(),
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{ruleID: rules.SeverityError},
			SourceGoVersion: "go1.25",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"./..."},
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Files) != 3 || len(result.LoadDiagnostics) == 0 {
		t.Fatalf("%s policy result = %#v", ruleID, result)
	}
	for _, file := range result.Files {
		switch filepath.Base(file.Path) {
		case "suppressed.go":
			if len(file.Diagnostics) != 0 ||
				len(file.Suppressed) != 1 ||
				file.Suppressed[0].Diagnostic.RuleID != ruleID ||
				file.Suppressed[0].Diagnostic.Severity != rules.SeverityError {
				t.Fatalf("suppressed %s result = %#v", ruleID, file)
			}
		case "generated.go", "invalid.go":
			if len(file.Diagnostics) != 0 || len(file.Suppressed) != 0 {
				t.Fatalf("excluded %s result = %#v", ruleID, file)
			}
		default:
			t.Fatalf("unexpected policy file %q", file.Path)
		}
	}
}

// assertStyleRuleMetadata checks the shared metadata of a typed style rule
// with one safe fix that visits call expressions.
func assertStyleRuleMetadata(t *testing.T, ruleID, fixName string) {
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
		!reflect.DeepEqual(metadata.NodeInterests, []rules.NodeKind{rules.NodeCallExpr}) ||
		!reflect.DeepEqual(
			metadata.Categories,
			[]rules.Category{rules.CategoryStyle, rules.CategoryComplexity},
		) ||
		metadata.RunOnGenerated ||
		metadata.RunDespiteTypeErrors ||
		len(metadata.Fixes) != 1 ||
		metadata.Fixes[0].Name != fixName ||
		metadata.Fixes[0].Safety != rules.FixSafe ||
		!strings.Contains(metadata.Documentation, "Staticcheck's S10") {
		t.Fatalf("%s metadata = %#v, found = %v", ruleID, metadata, found)
	}
}
