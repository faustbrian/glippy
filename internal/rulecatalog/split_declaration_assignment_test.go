package rulecatalog_test

import (
	"context"
	"go/ast"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

const splitDeclarationAssignmentInput = `package sample

func value(n int) int { return n }

func run(flag bool) {
	var x int
	x = 1
	_ = x

	var y interface{}
	y = 1
	_ = y

	if flag {
		var x string
		x = ""
		_ = x
	}

	var (
		z int64
	)
	z = 2
	_ = z

	var counter int
	counter = value(/* seed */ 3)
	counter++
	_ = counter

	var callback func() int
	callback = func() int {
		return 4
	}
	_ = callback

	var outer func() int
	outer = func() int {
		var inner int
		inner = 5
		return inner
	}
	_ = outer
}

func generic[T any](items []T) []T {
	var copied []T
	copied = append(items[:0:0], items...)
	return copied
}
`

func TestSplitDeclarationAssignmentReportsMergeablePairsWithSafeFixes(t *testing.T) {
	t.Parallel()

	input := splitDeclarationAssignmentInput
	result := runOnePedanticRule(t, "split-declaration-assignment", input)
	diagnostics := result.Files[0].Diagnostics
	want := []struct {
		name string
		merged string
	}{
		{"x", "var x int = 1"},
		{"y", "var y interface{} = 1"},
		{"x", "var x string = \"\""},
		{"z", "var z int64 = 2"},
		{"counter", "var counter int = value(/* seed */ 3)"},
		{"callback", "var callback func() int = func() int {\n\t\treturn 4\n\t}"},
		{"outer", ""},
		{"inner", "var inner int = 5"},
		{"copied", "var copied []T = append(items[:0:0], items...)"},
	}
	if len(diagnostics) != len(want) {
		t.Fatalf("split-declaration-assignment result = %#v", diagnostics)
	}
	for index, diagnostic := range diagnostics {
		expected := want[index]
		if diagnostic.RuleID != "split-declaration-assignment" ||
			diagnostic.Message !=
				"declaration of " +
					expected.name +
					" is directly followed by its only assignment" ||
			diagnostic.Help !=
				"declare " + expected.name + " with the assigned value" ||
			!strings.HasPrefix(input[diagnostic.Range.Start:], "var ") {
			t.Fatalf(
				"split-declaration-assignment diagnostic[%d] = %#v",
				index,
				diagnostic,
			)
		}
		if expected.merged == "" {
			if len(diagnostic.Fixes) != 0 ||
				len(diagnostic.WithheldFixes) != 0 ||
				!reflect.DeepEqual(
					diagnostic.Notes,
					[]string{
						"the fix is offered once the declaration inside the assigned value is merged",
					},
				) {
				t.Fatalf(
					"split-declaration-assignment nested diagnostic = %#v",
					diagnostic,
				)
			}
			continue
		}
		if len(diagnostic.Fixes) != 1 ||
			diagnostic.Fixes[0].Name != "merge-declaration-assignment" ||
			diagnostic.Fixes[0].Safety != rules.FixSafe ||
			len(diagnostic.Fixes[0].Edits) != 1 ||
			diagnostic.Fixes[0].Edits[0].Range != diagnostic.Range ||
			diagnostic.Fixes[0].Edits[0].NewText != expected.merged {
			t.Fatalf(
				"split-declaration-assignment diagnostic[%d] = %#v",
				index,
				diagnostic,
			)
		}
	}
	var fixable []rules.Diagnostic
	for _, diagnostic := range diagnostics {
		if len(diagnostic.Fixes) != 0 {
			fixable = append(fixable, diagnostic)
		}
	}
	fixed := applyFirstFixes(t, input, fixable)
	second := runOnePedanticRule(t, "split-declaration-assignment", fixed).Files[0].Diagnostics
	if len(second) != 1 ||
		second[0].Fixes[0].Edits[0].NewText !=
			"var outer func() int = func() int {\n\t\tvar inner int = 5\n\t\treturn inner\n\t}" {
		t.Fatalf("split-declaration-assignment second run = %#v", second)
	}
	requireNoFindingsAfterFix(
		t,
		"split-declaration-assignment",
		applyFirstFixes(t, fixed, second),
	)
}

func TestSplitDeclarationAssignmentIgnoresPairsThatCannotMerge(t *testing.T) {
	t.Parallel()

	input := `package sample

var unrelated int

func run() {
	var z []string
	z = append(z, "")
	_ = z

	var f func()
	f = func() { f() }
	_ = f

	var a int
	a = 1
	a = 2
	_ = a

	var b int
	b = 1
	// do stuff
	b = 2
	_ = b

	var c int
	unrelated = 1
	_ = c

	var d int
	func() { d = 2 }()
	d = 1
	_ = d

	var e int
	e = 1
	func() { e = 2 }()
	_ = e

	var g, h int
	g = 1
	_, _ = g, h

	var i int
	i += 1
	_ = i

	var j, k int
	j, k = 1, 2
	_, _ = j, k

	var l int
	(l) = 1
	_ = l

	var _ int
	_ = 1

	const m = 1
	n := m
	_ = n

	type o int
	var p o
	p = 1
	p = 2
	_ = p

	var (
		q int
		r int
	)
	q = 1
	_, _ = q, r

	switch {
	case true:
		var s int
		s = 1
		_ = s
	}

	var t int
	_ = t
}

func last() int {
	var u int
	return u
}
`
	result := runOnePedanticRule(t, "split-declaration-assignment", input)
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 0 {
		t.Fatalf("split-declaration-assignment negative result = %#v", result.Files)
	}
}

func TestSplitDeclarationAssignmentKeepsOuterPairWhenInnerPairCannotBeFixed(t *testing.T) {
	t.Parallel()

	input := `package sample

func run() (int, int) {
	var commented func() int
	commented = func() int {
		var inner int // seed
		inner = 5
		return inner
	}
	var suppressed func() int
	suppressed = func() int {
		//glippy:ignore split-declaration-assignment -- kept apart on purpose
		var inner int
		inner = 6
		return inner
	}
	return commented(), suppressed()
}
`
	result := runOnePedanticRule(t, "split-declaration-assignment", input)
	diagnostics := result.Files[0].Diagnostics
	if len(diagnostics) != 3 ||
		!strings.HasPrefix(input[diagnostics[0].Range.Start:], "var commented") ||
		len(diagnostics[0].Fixes) != 0 ||
		len(diagnostics[0].Notes) != 1 ||
		len(diagnostics[1].WithheldFixes) != 1 ||
		!strings.HasPrefix(input[diagnostics[2].Range.Start:], "var suppressed") ||
		len(diagnostics[2].Fixes) != 0 ||
		len(diagnostics[2].Notes) != 1 ||
		len(result.Files[0].Suppressed) != 1 {
		t.Fatalf("split-declaration-assignment nested result = %#v", result.Files[0])
	}
}

func TestSplitDeclarationAssignmentWithholdsFixThatWouldDropComments(t *testing.T) {
	t.Parallel()

	input := `package sample

func run() int {
	var x int // counted below
	x = 1
	var y int
	// set once
	y = 2
	return x + y
}
`
	result := runOnePedanticRule(t, "split-declaration-assignment", input)
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 2 {
		t.Fatalf("split-declaration-assignment comment result = %#v", result)
	}
	for index, diagnostic := range result.Files[0].Diagnostics {
		if len(diagnostic.Fixes) != 0 ||
			len(diagnostic.WithheldFixes) != 1 ||
			diagnostic.WithheldFixes[0].Name != "merge-declaration-assignment" ||
			diagnostic.WithheldFixes[0].Reason != rules.FixWithheldComments {
			t.Fatalf(
				"split-declaration-assignment comment diagnostic[%d] = %#v",
				index,
				diagnostic,
			)
		}
	}
}

// TestSplitDeclarationAssignmentKeepsRelatedRuleFindings shows that the
// rule leaves the ineffective-assignment finding on a declaration followed by
// two assignments alone, and that a merged declaration is exactly what
// redundant-type-declaration then reviews.
func TestSplitDeclarationAssignmentKeepsRelatedRuleFindings(t *testing.T) {
	t.Parallel()

	input := `package sample

func value() int { return 1 }

func run() (int, any) {
	var overwritten int
	overwritten = value()
	overwritten = 2

	var merged int
	merged = value()

	var boxed any
	boxed = 3
	return overwritten + merged, boxed
}
`
	before := runSplitDeclarationRules(t, input)
	if got := diagnosticRuleCounts(before);
		got["ineffective-assignment"] != 1 ||
			got["split-declaration-assignment"] != 2 ||
			got["redundant-type-declaration"] != 0 {
		t.Fatalf("related rules before fix = %#v", before)
	}
	var splits []rules.Diagnostic
	for _, diagnostic := range before {
		if diagnostic.RuleID == "split-declaration-assignment" {
			splits = append(splits, diagnostic)
		}
	}
	fixed := applyFirstFixes(t, input, splits)
	if !strings.Contains(fixed, "var merged int = value()\n") ||
		!strings.Contains(fixed, "var boxed any = 3\n") {
		t.Fatalf("split-declaration-assignment fixed source:\n%s", fixed)
	}
	after := runSplitDeclarationRules(t, fixed)
	if got := diagnosticRuleCounts(after);
		got["ineffective-assignment"] != 1 ||
			got["split-declaration-assignment"] != 0 ||
			got["redundant-type-declaration"] != 1 {
		t.Fatalf("related rules after fix = %#v", after)
	}
}

func TestSplitDeclarationAssignmentHonorsSuppressionsGeneratedFilesAndTypeErrors(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/splitdeclaration\n\ngo 1.25.0\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "suppressed.go"),
		`package sample

func suppressed() int {
	//glippy:ignore split-declaration-assignment -- mirrors the generated form
	var x int
	x = 1
	return x
}
`,
	)
	writeFixture(
		t,
		filepath.Join(root, "generated.go"),
		"// Code generated by fixture. DO NOT EDIT.\npackage sample\n\nfunc generated() int {\n\tvar x int\n\tx = 1\n\treturn x\n}\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "invalid", "invalid.go"),
		`package invalid

func invalid() int {
	var broken string = 1
	_ = broken
	var x int
	x = 1
	return x
}
`,
	)
	result := runOneRulePackages(t, root, "split-declaration-assignment")
	requirePolicyFiles(t, "split-declaration-assignment", result)
}

func TestSplitDeclarationAssignmentMetadata(t *testing.T) {
	t.Parallel()

	requireStyleRuleMetadata(
		t,
		"split-declaration-assignment",
		rules.NodeBlockStmt,
		"merge-declaration-assignment",
		"Staticcheck's S1021",
	)
}

func TestSplitDeclarationAssignmentRejectsInvalidInputs(t *testing.T) {
	t.Parallel()

	rule := rules.NewSplitDeclarationAssignmentRule().(rules.TypesRule)
	if findings, err := rule.RunTypes(nil, &ast.BlockStmt{}); err == nil || findings != nil {
		t.Fatalf("RunTypes(nil, block) = %#v, %v", findings, err)
	}
	if findings, err := rule.RunTypes(nil, &ast.Ident{}); err == nil || findings != nil {
		t.Fatalf("RunTypes(nil, ident) = %#v, %v", findings, err)
	}
	ctx, file := mismatchedTypesContext(
		t,
		"package sample\n\nfunc run() int {\n\tvar x int\n\tx = 1\n\treturn x\n}\n",
	)
	body := file.Decls[0].(*ast.FuncDecl).Body
	if findings, err := rule.RunTypes(ctx, body); err == nil || findings != nil {
		t.Fatalf("RunTypes(mismatched source) = %#v, %v", findings, err)
	}
}

func BenchmarkSplitDeclarationAssignmentPackageAnalysis(b *testing.B) {
	benchmarkPedanticExpressionRule(
		b,
		"split-declaration-assignment",
		"package sample\nfunc run() int {\n\tvar x int\n\tx = 1\n\treturn x\n}\n",
	)
}

func runSplitDeclarationRules(t *testing.T, input string) []rules.Diagnostic {
	t.Helper()
	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/splitdeclarationrelated\n\ngo 1.25.0\n",
	)
	writeFixture(t, filepath.Join(root, "sample.go"), input)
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
				"ineffective-assignment": rules.SeverityWarn,
				"redundant-type-declaration": rules.SeverityWarn,
				"split-declaration-assignment": rules.SeverityWarn,
			},
			SourceGoVersion: "go1.25",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if err != nil || len(result.Files) != 1 || len(result.LoadDiagnostics) != 0 {
		t.Fatalf("related rules result = %#v, %v", result, err)
	}
	return result.Files[0].Diagnostics
}

func diagnosticRuleCounts(diagnostics []rules.Diagnostic) map[string]int {
	counts := make(map[string]int)
	for _, diagnostic := range diagnostics {
		counts[diagnostic.RuleID]++
	}
	return counts
}
