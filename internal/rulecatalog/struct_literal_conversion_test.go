package rulecatalog_test

import (
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/source"
)

func TestStructLiteralConversionReportsCopiedFieldsWithSafeFixes(t *testing.T) {
	t.Parallel()

	input := `package sample

type t1 struct {
	a int
	b int
}

type t2 struct {
	a int
	b int
}

type t3 t1

type tagged struct {
	a int ` +
		"`json:\"a\"`" +
		`
	b int ` +
		"`json:\"b\"`" +
		`
}

type alias = t2

type T1 struct {
	A int
	B int
}

type T2 struct {
	A int
	B int
}

type T3[T any] struct {
	A T
	B T
}

type T4[T any] struct {
	A T
	B T
}

func run(v1 t1, v2 alias, pair T3[int], one T1) {
	_ = t2{v1.a, v1.b}
	_ = t2{a: v1.a, b: v1.b}
	_ = t2{b: v1.b, a: v1.a}
	_ = t3{v1.a, v1.b}
	_ = tagged{v1.a, v1.b}
	_ = alias{a: v1.a, b: v1.b}
	_ = t1{a: v2.a, b: v2.b}
	_ = (t2{v1.a, v1.b}).a
	_ = T4[int]{pair.A, pair.B}
	_ = T4[int]{A: pair.A, B: pair.B}.A
	_ = T2{pair.A, pair.B}
	_ = T4[int]{one.A, one.B}
	_ = T2{one.A, one.B}
}

func generic[T any](value T3[T]) T4[T] {
	return T4[T]{A: value.A, B: value.B}
}
`
	result := runOnePedanticRule(t, "struct-literal-conversion", input)
	wantMessages := []string{
		"struct literal copies every field of v1 (type t1) into t2",
		"struct literal copies every field of v1 (type t1) into t2",
		"struct literal copies every field of v1 (type t1) into t2",
		"struct literal copies every field of v1 (type t1) into t3",
		"struct literal copies every field of v1 (type t1) into tagged",
		"struct literal copies every field of v1 (type t1) into alias",
		"struct literal copies every field of v2 (type alias) into t1",
		"struct literal copies every field of v1 (type t1) into t2",
		"struct literal copies every field of pair (type T3[int]) into T4[int]",
		"struct literal copies every field of pair (type T3[int]) into T4[int]",
		"struct literal copies every field of pair (type T3[int]) into T2",
		"struct literal copies every field of one (type T1) into T4[int]",
		"struct literal copies every field of one (type T1) into T2",
		"struct literal copies every field of value (type T3[T]) into T4[T]",
	}
	diagnostics := result.Files[0].Diagnostics
	messages := make([]string, 0, len(diagnostics))
	for _, diagnostic := range diagnostics {
		messages = append(messages, diagnostic.Message)
		if diagnostic.RuleID != "struct-literal-conversion" ||
			len(diagnostic.Fixes) != 1 ||
			diagnostic.Fixes[0].Name != "convert-struct-value" ||
			diagnostic.Fixes[0].Safety != rules.FixSafe ||
			len(diagnostic.Fixes[0].Edits) != 1 ||
			diagnostic.Fixes[0].Edits[0].Range != diagnostic.Range ||
			diagnostic.Help !=
				"convert the value with " + diagnostic.Fixes[0].Edits[0].NewText {
			t.Fatalf("struct-literal-conversion diagnostic = %#v", diagnostic)
		}
	}
	if !reflect.DeepEqual(messages, wantMessages) {
		t.Fatalf("struct-literal-conversion messages = %#v", messages)
	}
	fixed := applyFirstFixes(t, input, diagnostics)
	for _, want := range
		[]string{
			"_ = t2(v1)\n\t_ = t2(v1)\n\t_ = t2(v1)\n\t_ = t3(v1)\n\t_ = tagged(v1)\n",
			"_ = alias(v1)\n\t_ = t1(v2)\n\t_ = (t2(v1)).a\n",
			"_ = T4[int](pair)\n\t_ = T4[int](pair).A\n\t_ = T2(pair)\n\t_ = T4[int](one)\n\t_ = T2(one)\n",
			"return T4[T](value)\n",
		} {
		if !strings.Contains(fixed, want) {
			t.Fatalf(
				"struct-literal-conversion fixed source lacks %q:\n%s",
				want,
				fixed,
			)
		}
	}
	requireNoFindingsAfterFix(t, "struct-literal-conversion", fixed)
}

func TestStructLiteralConversionIgnoresLiteralsThatAreNotWholeValueCopies(t *testing.T) {
	t.Parallel()

	input := `package sample

import "os"

type t1 struct {
	a int
	b int
}

type t2 struct {
	a int
	b int
}

type swapped struct {
	b int
	a int
}

type wrapper struct {
	inner t1
}

type pointer *t1

type alias = t2

type ints []int

type files struct {
	Stdin *os.File
	Stdout *os.File
}

type T3[T any] struct {
	A T
	B T
}

type T4[T any] struct {
	A T
	B T
}

func value() t1 { return t1{} }

func run(v1, v2 t1, p *t1, named pointer, w wrapper, anonymous struct{ a, b int }, t3 T3[int], aliased alias) {
	_ = t1{v1.a, v1.b}
	_ = t2{v1.a, v2.b}
	_ = t2{v1.b, v1.a}
	_ = t2{a: v1.b, b: v1.a}
	_ = t2{a: v1.a}
	_ = t2{}
	_ = t2{1, v1.b}
	_ = t2{p.a, p.b}
	_ = t2{named.a, named.b}
	_ = t2{w.inner.a, w.inner.b}
	_ = t2{value().a, value().b}
	_ = t2{anonymous.a, anonymous.b}
	_ = struct{ a, b int }{v1.a, v1.b}
	_ = ints{v1.a, v1.b}
	_ = swapped{v1.b, v1.a}
	_ = []t2{{v1.a, v1.b}}
	_ = &t2{v1.a, v1.b}
	_ = &(t2{v1.a, v1.b})
	_ = files{os.Stdin, os.Stdout}
	_ = T4[any]{t3.A, t3.B}
	_ = t2{aliased.a, aliased.b}
	_ = alias{aliased.a, aliased.b}
}
`
	result := runOnePedanticRule(t, "struct-literal-conversion", input)
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 0 {
		t.Fatalf("struct-literal-conversion negative result = %#v", result)
	}
}

func TestStructLiteralConversionWithholdsFixThatWouldDropComments(t *testing.T) {
	t.Parallel()

	input := `package sample

type t1 struct {
	a int
	b int
}

type t2 struct {
	a int
	b int
}

func run(v1 t1) t2 {
	return t2{
		a: v1.a, // first
		b: v1.b,
	}
}
`
	result := runOnePedanticRule(t, "struct-literal-conversion", input)
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 1 {
		t.Fatalf("struct-literal-conversion comment result = %#v", result)
	}
	diagnostic := result.Files[0].Diagnostics[0]
	if len(diagnostic.Fixes) != 0 ||
		len(diagnostic.WithheldFixes) != 1 ||
		diagnostic.WithheldFixes[0].Name != "convert-struct-value" ||
		diagnostic.WithheldFixes[0].Reason != rules.FixWithheldComments {
		t.Fatalf("struct-literal-conversion comment diagnostic = %#v", diagnostic)
	}
}

func TestStructLiteralConversionRequiresBothTypesInOnePackage(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/structconversion\n\ngo 1.25.0\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "other", "other.go"),
		`package other

type A struct {
	X int
	Y int
}

type B struct {
	X int
	Y int
}
`,
	)
	writeFixture(
		t,
		filepath.Join(root, "sample.go"),
		`package sample

import "example.com/structconversion/other"

type Local struct {
	X int
	Y int
}

func run(a other.A, local Local) {
	_ = other.B{X: a.X, Y: a.Y}
	_ = Local{X: a.X, Y: a.Y}
	_ = other.B{X: local.X, Y: local.Y}
}
`,
	)
	result := runOneRulePackages(t, root, "struct-literal-conversion")
	var diagnostics []rules.Diagnostic
	for _, file := range result.Files {
		diagnostics = append(diagnostics, file.Diagnostics...)
	}
	if len(diagnostics) != 1 ||
		diagnostics[0].Message !=
			"struct literal copies every field of a (type other.A) into other.B" ||
		diagnostics[0].Fixes[0].Edits[0].NewText != "other.B(a)" {
		t.Fatalf("struct-literal-conversion package result = %#v", diagnostics)
	}
}

func TestStructLiteralConversionHonorsSuppressionsGeneratedFilesAndTypeErrors(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/structconversion\n\ngo 1.25.0\n",
	)
	types_ := "type t1 struct{ a int }\n\ntype t2 struct{ a int }\n"
	writeFixture(
		t,
		filepath.Join(root, "suppressed.go"),
		"package sample\n\n" +
			types_ +
			`
func suppressed(v t1) t2 {
	//glippy:ignore struct-literal-conversion -- documents each copied field
	return t2{a: v.a}
}
`,
	)
	writeFixture(
		t,
		filepath.Join(root, "generated.go"),
		"// Code generated by fixture. DO NOT EDIT.\npackage sample\n\nfunc generated(v t1) t2 { return t2{a: v.a} }\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "invalid", "invalid.go"),
		"package invalid\n\n" +
			types_ +
			`
func invalid(v t1) t2 {
	var broken string = 1
	_ = broken
	return t2{a: v.a}
}
`,
	)
	result := runOneRulePackages(t, root, "struct-literal-conversion")
	requirePolicyFiles(t, "struct-literal-conversion", result)
}

func TestStructLiteralConversionMetadata(t *testing.T) {
	t.Parallel()

	requireStyleRuleMetadata(
		t,
		"struct-literal-conversion",
		rules.NodeFile,
		"convert-struct-value",
		"Staticcheck's S1016",
	)
}

func TestStructLiteralConversionRejectsInvalidInputs(t *testing.T) {
	t.Parallel()

	rule := rules.NewStructLiteralConversionRule().(rules.TypesRule)
	if findings, err := rule.RunTypes(nil, &ast.File{}); err == nil || findings != nil {
		t.Fatalf("RunTypes(nil, file) = %#v, %v", findings, err)
	}
	if findings, err := rule.RunTypes(nil, &ast.Ident{}); err == nil || findings != nil {
		t.Fatalf("RunTypes(nil, ident) = %#v, %v", findings, err)
	}
	ctx, file := mismatchedTypesContext(
		t,
		`package sample

type t1 struct{ a int }

type t2 struct{ a int }

func run(v t1) (t2, t2) { return t2{a: v.a}, t2{a: v.a} }
`,
	)
	if findings, err := rule.RunTypes(ctx, file); err == nil || findings != nil {
		t.Fatalf("RunTypes(mismatched source) = %#v, %v", findings, err)
	}
}

func BenchmarkStructLiteralConversionPackageAnalysis(b *testing.B) {
	benchmarkPedanticExpressionRule(
		b,
		"struct-literal-conversion",
		"package sample\ntype a struct{ x int }\ntype b struct{ x int }\nfunc run(v a) b { return b{x: v.x} }\n",
	)
}

// applyFirstFixes applies the first fix of every diagnostic to the input,
// from the last edit to the first so earlier offsets stay valid.
func applyFirstFixes(t *testing.T, input string, diagnostics []rules.Diagnostic) string {
	t.Helper()
	var edits []rules.Edit
	for _, diagnostic := range diagnostics {
		if len(diagnostic.Fixes) == 0 {
			t.Fatalf("diagnostic without fix = %#v", diagnostic)
		}
		edits = append(edits, diagnostic.Fixes[0].Edits...)
	}
	slices.SortFunc(
		edits,
		func(left, right rules.Edit) int {
			return right.Range.Start - left.Range.Start
		},
	)
	output := input
	for _, edit := range edits {
		output = output[:edit.Range.Start] + edit.NewText + output[edit.Range.End:]
	}
	return output
}

// requireNoFindingsAfterFix loads the fixed source, which fails the test when
// it does not type-check, and requires that the rule reports nothing more.
func requireNoFindingsAfterFix(t *testing.T, ruleID, fixed string) {
	t.Helper()
	result := runOnePedanticRule(t, ruleID, fixed)
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 0 {
		t.Fatalf("%s after fix = %#v\n%s", ruleID, result.Files, fixed)
	}
}

func requireStyleRuleMetadata(
	t *testing.T,
	ruleID string,
	node rules.NodeKind,
	fix string,
	staticcheck string,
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
	if !found ||
		metadata.DefaultSeverity != rules.SeverityWarn ||
		!reflect.DeepEqual(metadata.Presets, []rules.Preset{rules.PresetStyle}) ||
		metadata.MinimumGoVersion != "1.25" ||
		metadata.Requirement != rules.RequireTypes ||
		!reflect.DeepEqual(metadata.NodeInterests, []rules.NodeKind{node}) ||
		!reflect.DeepEqual(
			metadata.Categories,
			[]rules.Category{rules.CategoryStyle, rules.CategoryComplexity},
		) ||
		metadata.RunOnGenerated ||
		metadata.RunDespiteTypeErrors ||
		!strings.Contains(metadata.Documentation, staticcheck) ||
		len(metadata.Fixes) != 1 ||
		metadata.Fixes[0].Name != fix ||
		metadata.Fixes[0].Safety != rules.FixSafe {
		t.Fatalf("%s metadata = %#v, found = %v", ruleID, metadata, found)
	}
}

// mismatchedTypesContext type-checks input parsed as sample.go but pairs it
// with physical source loaded under another path, so every range lookup
// fails.
func mismatchedTypesContext(t *testing.T, input string) (*rules.TypesContext, *ast.File) {
	t.Helper()
	fileSet := token.NewFileSet()
	syntax, err := parser.ParseFile(fileSet, "sample.go", input, parser.ParseComments)
	if err != nil {
		t.Fatal(err)
	}
	info := &types.Info{
		Types: map[ast.Expr]types.TypeAndValue{},
		Defs: map[*ast.Ident]types.Object{},
		Uses: map[*ast.Ident]types.Object{},
		Selections: map[*ast.SelectorExpr]*types.Selection{},
	}
	config := types.Config{Importer: importer.Default()}
	package_, err := config.Check("sample", fileSet, []*ast.File{syntax}, info)
	if err != nil {
		t.Fatal(err)
	}
	physical, err := source.Load("other.go", []byte(input))
	if err != nil {
		t.Fatal(err)
	}
	return rules.NewTypesContext(
		physical,
		syntax,
		fileSet,
		"sample",
		package_,
		info,
		false,
		rules.OptionSet{},
		nil,
	), syntax
}
