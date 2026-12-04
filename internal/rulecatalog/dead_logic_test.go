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

var deadLogicRuleIDs = []string{
	"ineffective-copy",
	"double-negation",
	"pointless-integer-rounding",
	"benchmark-n-assignment",
	"partially-typed-const-group",
}

func TestIneffectiveCopyReportsStaticcheckPositives(t *testing.T) {
	t.Parallel()

	input := `package sample

type T struct{}

func fn1(_ *T) {}

func fn2() {
	t1 := &T{}
	fn1(&*t1)
	fn1(*&t1)
	fn1(&(*t1))
	fn1(*(&t1))

	_Cvar_something := &T{}
	fn1(&*_Cvar_something)
	_Cfunc_ := &T{}
	fn1(&*_Cfunc_)
	fn1(t1)
	value := *t1
	fn1(&value)
	_ = -1
}
`
	result := runAdoptionSyntaxRule(t, "ineffective-copy", input)
	want := []string{"&*t1", "*&t1", "&(*t1)", "*(&t1)", "&*_Cfunc_"}
	if len(result.Diagnostics) != len(want) {
		t.Fatalf("ineffective-copy result = %#v", result)
	}
	searchFrom := 0
	for index, diagnostic := range result.Diagnostics {
		start := searchFrom + strings.Index(input[searchFrom:], want[index])
		message := "&*x is x itself, so it does not copy x"
		if want[index][0] == '*' {
			message = "*&x is x itself, so it does not copy x"
		}
		if diagnostic.RuleID != "ineffective-copy" ||
			diagnostic.Message != message ||
			diagnostic.Help !=
				"write x, or copy the value explicitly with v := *x and use &v" ||
			diagnostic.Range.Start != start ||
			diagnostic.Range.End != start + len(want[index]) {
			t.Fatalf("ineffective-copy diagnostic[%d] = %#v", index, diagnostic)
		}
		searchFrom = start + len(want[index])
	}
}

func TestDoubleNegationReportsStaticcheckPositivesWithSuggestions(t *testing.T) {
	t.Parallel()

	input := `package sample

func fn(b1, b2 bool) {
	if !!b1 {
		println()
	}

	if b1 && !!b2 {
		println()
	}

	if !(!b1) {
		println()
	}

	if !b1 {
		println()
	}

	if !b1 && !b2 {
		println()
	}
	_ = -(-1)
	_ = !/* why */ !b2
}
`
	result := runAdoptionSyntaxRule(t, "double-negation", input)
	want := []struct {
		text, single string
	}{{"!!b1", "!b1"}, {"!!b2", "!b2"}, {"!(!b1)", "!b1"}, {"!/* why */ !b2", ""}}
	if len(result.Diagnostics) != len(want) {
		t.Fatalf("double-negation result = %#v", result)
	}
	searchFrom := 0
	for index, diagnostic := range result.Diagnostics {
		start := searchFrom + strings.Index(input[searchFrom:], want[index].text)
		end := start + len(want[index].text)
		fixes := diagnostic.Fixes
		if diagnostic.Message != "negating a boolean twice has no effect" ||
			diagnostic.Help != "keep one negation, or remove both" ||
			diagnostic.Range.Start != start ||
			diagnostic.Range.End != end {
			t.Fatalf("double-negation diagnostic[%d] = %#v", index, diagnostic)
		}
		if want[index].single == "" {
			if len(fixes) != 0 {
				t.Fatalf("double-negation diagnostic[%d] fixes = %#v", index, fixes)
			}
		} else if len(fixes) != 1 ||
			fixes[0].Name != "use-single-negation" ||
			fixes[0].Safety != rules.FixSuggestion ||
			len(fixes[0].Edits) != 1 ||
			fixes[0].Edits[0].Range.Start != start ||
			fixes[0].Edits[0].Range.End != end ||
			fixes[0].Edits[0].NewText != want[index].single {
			t.Fatalf("double-negation diagnostic[%d] fixes = %#v", index, fixes)
		}
		searchFrom = end
	}
}

func TestPointlessIntegerRoundingReportsStaticcheckPositives(t *testing.T) {
	t.Parallel()

	input := `package sample

import "math"

type Count int

func fn(x int, c Count, f float32, u uint8) {
	math.Ceil(float64(x))
	math.Floor(float64(x * 2))
	math.Trunc(float64(c))
	math.IsNaN(float64(u))
	math.IsInf(float64(x), 1)
	math.Ceil((float64(x)))
	math.Ceil(float64(f))
	math.Ceil(float64(3))
	math.Sqrt(float64(x))
	math.Ceil(float64(x) / 2)
	math.Ceil(math.Abs(float64(x)))
	math.Ceil(float64(x / 2))
	math.Ceil(float64((x / 2)))
	value := float64(x)
	math.Ceil(value)
}

func fn3[S int8 | int16](x S) {
	math.Ceil(float64(x))
}

func fn4[S int8 | int16 | float32](x S) {
	math.Ceil(float64(x))
}

func exact[S interface{ int }](x S) {
	math.Floor(float64(x))
}

type Integer interface{ ~int | ~int8 }

func div[S int8 | int16](a, b S) {
	math.Ceil(float64(a / b))
}

func constantDivision() {
	const six, three = 6, 3
	math.Ceil(float64(six / three))
}

func named[S Integer](x S) {
	math.Trunc(float64(x))
}

func mixed[S interface{ Integer | ~float32 }](x S) {
	math.Trunc(float64(x))
}
`
	result := runOnePedanticRule(t, "pointless-integer-rounding", input)
	assertRuleRanges(
		t,
		input,
		result,
		"pointless-integer-rounding",
		"pointless-integer-rounding",
		[]string{
			"math.Ceil(float64(x))",
			"math.Floor(float64(x * 2))",
			"math.Trunc(float64(c))",
			"math.IsNaN(float64(u))",
			"math.IsInf(float64(x), 1)",
			"math.Ceil((float64(x)))",
			"math.Ceil(float64(x))",
			"math.Floor(float64(x))",
			"math.Ceil(float64(a / b))",
			"math.Trunc(float64(x))",
		},
	)
}

func TestBenchmarkNAssignmentReportsStaticcheckPositives(t *testing.T) {
	t.Parallel()

	input := `package sample

import "testing"

type fake struct{ N int }

type B = testing.B

type PB = *testing.B

func foo(b *testing.B, f *fake, value testing.B, aliased *B, pointer PB) {
	b.N = 1
	(b.N) = 2
	aliased.N = 3
	pointer.N = 4
	b.N += 1
	b.N++
	f.N = 1
	value.N = 1
	b.N, f.N = 1, 2
	n := b.N
	_ = n
}
`
	result := runOnePedanticRule(t, "benchmark-n-assignment", input)
	assertRuleRanges(
		t,
		input,
		result,
		"benchmark-n-assignment",
		"benchmark-n-assignment",
		[]string{"b.N = 1", "(b.N) = 2", "aliased.N = 3", "pointer.N = 4"},
	)
	for index, name := range []string{"b.N", "b.N", "aliased.N", "pointer.N"} {
		diagnostic := result.Files[0].Diagnostics[index]
		if diagnostic.Message != "should not assign to " + name ||
			diagnostic.Help !=
				"let the testing package set b.N, and use b.Loop or a loop up to b.N" {
			t.Fatalf("benchmark-n-assignment diagnostic[%d] = %#v", index, diagnostic)
		}
	}
}

func TestPartiallyTypedConstGroupReportsStaticcheckPositivesWithSuggestion(t *testing.T) {
	t.Parallel()

	input := `package sample

const c1 int = 0
const c2 = 0

const (
	c3 int = iota
	c4
	c5
)

const (
	c6 int = 1
	c7     = 2 // comment for testing https://github.com/dominikh/go-tools/issues/866
	c8     = 3
)

const (
	c9  int = 1
	c10     = 2
	c11     = 3
	c12 int = 4
)

const (
	c13     = 1
	c14 int = 2
	c15 int = 3
	c16 int = 4
)

const (
	c17     = 1
	c18 int = 2
	c19     = 3
	c20 int = 4
)

const (
	c21 int = 1

	c22 = 2
)

const (
	c23 int = 1
	c24 int = 2

	c25 string = ""
	c26        = ""

	c27     = 1
	c28 int = 2

	c29 int = 1
	c30     = 2
	c31 int = 2

	c32 string = ""
	c33        = ""
)

const (
	c34 int = 1
	c35     = 2

	c36 int = 2
)

const (
	c37 int = 1
	c38     = "2"
)

const (
	c39 int8 = 1.0
	c40      = 'a'
	c41      = 3
)

type String string

const (
	c42 String = ""
	c43        = ""
)

const (
	c44 int = 1
	c45, c46 = 2, 3
)

const (
	c47 int = 1
	c48     = c47 * 2
)

const (
	c49 int = 1
	c50     = -2
)

const (
	c51 int64 = 4 << 20
	c52       = 1024
)

const (
	c53 int = iota
	c54     = 5
)

const (
	c55, c56 int = 1, 2
	c57          = 3
)

const (
	c58 uint = 1
	c59      = -1
)

const (
	c60 string = ""
	c61        = 65
)

const (
	c62 float64 = 1.5
	c63         = 2
)

const (
	c64 complex128 = 1
	c65            = 2i
)

const (
	c66 int8 = 1
	c67      = 300
)

var (
	v1 int = 1
	v2     = 2
)
`
	result := runOnePedanticRule(t, "partially-typed-const-group", input)
	want := []string{
		"c6 int = 1",
		"c25 string = \"\"",
		"c32 string = \"\"",
		"c34 int = 1",
		"c39 int8 = 1.0",
		"c42 String = \"\"",
		"c49 int = 1",
		"c58 uint = 1",
		"c60 string = \"\"",
		"c62 float64 = 1.5",
		"c64 complex128 = 1",
		"c66 int8 = 1",
	}
	assertRuleRanges(
		t,
		input,
		result,
		"partially-typed-const-group",
		"partially-typed-const-group",
		want,
	)
	inserted := [][]string{
		{"c7", "c8"},
		{"c26"},
		{"c33"},
		{"c35"},
		{"c40", "c41"},
		{"c43"},
		{"c50"},
		nil,
		nil,
		{"c63"},
		{"c65"},
		nil,
	}
	types := []string{
		" int",
		" string",
		" string",
		" int",
		" int8",
		" String",
		" int",
		"",
		"",
		" float64",
		" complex128",
		"",
	}
	for index, diagnostic := range result.Files[0].Diagnostics {
		fixes := diagnostic.Fixes
		if inserted[index] == nil {
			if len(fixes) != 0 {
				t.Fatalf(
					"partially-typed-const-group diagnostic[%d] fixes = %#v",
					index,
					fixes,
				)
			}
			continue
		}
		if diagnostic.Message !=
			"only the first constant in this group has an explicit type" ||
			len(fixes) != 1 ||
			fixes[0].Name != "type-every-constant" ||
			fixes[0].Safety != rules.FixSuggestion ||
			len(fixes[0].Edits) != len(inserted[index]) {
			t.Fatalf(
				"partially-typed-const-group diagnostic[%d] = %#v",
				index,
				diagnostic,
			)
		}
		for editIndex, edit := range fixes[0].Edits {
			name := inserted[index][editIndex]
			nameEnd := strings.Index(input, "\n\t" + name + " ") + 2 + len(name)
			if edit.Range.Start != nameEnd ||
				edit.Range.End != nameEnd ||
				edit.NewText != types[index] {
				t.Fatalf(
					"partially-typed-const-group edit[%d][%d] = %#v",
					index,
					editIndex,
					edit,
				)
			}
		}
	}
}

func TestDeadLogicRulesHonorSuppressionsGeneratedFilesAndTypeErrors(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/deadlogic\n\ngo 1.25.0\n",
	)
	body := `
import (
	"math"
	"testing"
)

const (
	first int = 1
	second    = 2
)

func calls(b *testing.B, p *int, ok bool, x int) {
	_ = &*p
	_ = !!ok
	_ = math.Ceil(float64(x))
	b.N = 1
}
`
	suppressed := strings.
		NewReplacer(
			"\n\tfirst int",
			"\n\t//glippy:ignore partially-typed-const-group -- fixture\n\tfirst int",
			"\n\t_ = &*p",
			"\n\t//glippy:ignore ineffective-copy -- fixture\n\t_ = &*p",
			"\n\t_ = !!ok",
			"\n\t//glippy:ignore double-negation -- fixture\n\t_ = !!ok",
			"\n\t_ = math.Ceil",
			"\n\t//glippy:ignore pointless-integer-rounding -- fixture\n\t_ = math.Ceil",
			"\n\tb.N = 1",
			"\n\t//glippy:ignore benchmark-n-assignment -- fixture\n\tb.N = 1",
		).
		Replace("package sample\n" + body)
	writeFixture(t, filepath.Join(root, "suppressed.go"), suppressed)
	writeFixture(
		t,
		filepath.Join(root, "generated", "generated.go"),
		"// Code generated by fixture. DO NOT EDIT.\npackage generated\n" + body,
	)
	writeFixture(
		t,
		filepath.Join(root, "invalid", "invalid.go"),
		"package invalid\n" +
			strings.Replace(
				body,
				"\tb.N = 1\n",
				"\tb.N = 1\n\tvar broken string = 1\n\t_ = broken\n",
				1,
			),
	)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	overrides := make(map[string]rules.Severity, len(deadLogicRuleIDs))
	for _, ruleID := range deadLogicRuleIDs {
		overrides[ruleID] = rules.SeverityError
	}
	result, err := analysis.RunPackages(
		context.Background(),
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: overrides,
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
		t.Fatalf("dead logic policy result = %#v", result)
	}
	for _, file := range result.Files {
		switch filepath.Base(file.Path) {
		case "suppressed.go":
			if len(file.Diagnostics) != 0 ||
				len(file.Suppressed) != len(deadLogicRuleIDs) {
				t.Fatalf("suppressed dead logic result = %#v", file)
			}
			got := make([]string, 0, len(file.Suppressed))
			for _, suppression := range file.Suppressed {
				if suppression.Diagnostic.Severity != rules.SeverityError {
					t.Fatalf(
						"suppressed dead logic severity = %#v",
						suppression,
					)
				}
				got = append(got, suppression.Diagnostic.RuleID)
			}
			want := []string{
				"partially-typed-const-group",
				"ineffective-copy",
				"double-negation",
				"pointless-integer-rounding",
				"benchmark-n-assignment",
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("suppressed dead logic rules = %q", got)
			}
		case "generated.go":
			if len(file.Diagnostics) != 0 || len(file.Suppressed) != 0 {
				t.Fatalf("generated dead logic result = %#v", file)
			}
		case "invalid.go":
			for _, diagnostic := range file.Diagnostics {
				if diagnostic.RuleID == "pointless-integer-rounding" ||
					diagnostic.RuleID == "benchmark-n-assignment" ||
					diagnostic.RuleID == "partially-typed-const-group" {
					t.Fatalf(
						"typed rule ran on an ill-typed package: %#v",
						diagnostic,
					)
				}
			}
		default:
			t.Fatalf("unexpected policy file %q", file.Path)
		}
	}
}

func TestDeadLogicRulesMetadata(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]struct {
		requirement rules.Requirement
		interests []rules.NodeKind
		fixes []string
	}{
		"ineffective-copy": {
			rules.RequireSyntax,
			[]rules.NodeKind{rules.NodeUnaryExpr, rules.NodeStarExpr},
			nil,
		},
		"double-negation": {
			rules.RequireSyntax,
			[]rules.NodeKind{rules.NodeUnaryExpr},
			[]string{"use-single-negation"},
		},
		"pointless-integer-rounding": {
			rules.RequireTypes,
			[]rules.NodeKind{rules.NodeCallExpr},
			nil,
		},
		"benchmark-n-assignment": {
			rules.RequireTypes,
			[]rules.NodeKind{rules.NodeAssignStmt},
			nil,
		},
		"partially-typed-const-group": {
			rules.RequireTypes,
			[]rules.NodeKind{rules.NodeGenDecl},
			[]string{"type-every-constant"},
		},
	}
	for _, ruleID := range deadLogicRuleIDs {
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
		fixes := make([]string, 0, len(metadata.Fixes))
		for _, fix := range metadata.Fixes {
			if fix.Safety != rules.FixSuggestion {
				t.Fatalf("%s fix %q safety = %q", ruleID, fix.Name, fix.Safety)
			}
			fixes = append(fixes, fix.Name)
		}
		expected := want[ruleID]
		if expected.fixes == nil {
			expected.fixes = []string{}
		}
		presets := []rules.Preset{rules.PresetSuspicious}
		categories := []rules.Category{rules.CategoryCorrectness, rules.CategorySuspicious}
		if ruleID == "partially-typed-const-group" {
			categories = []rules.Category{rules.CategorySuspicious}
		}
		if !found ||
			metadata.DefaultSeverity != rules.SeverityWarn ||
			!reflect.DeepEqual(metadata.Presets, presets) ||
			metadata.MinimumGoVersion != "1.25" ||
			metadata.Requirement != expected.requirement ||
			!reflect.DeepEqual(metadata.NodeInterests, expected.interests) ||
			!reflect.DeepEqual(metadata.Categories, categories) ||
			metadata.RunOnGenerated ||
			metadata.RunDespiteTypeErrors ||
			!reflect.DeepEqual(fixes, expected.fixes) {
			t.Fatalf("%s metadata = %#v, found = %v", ruleID, metadata, found)
		}
	}
}

func TestDeadLogicRulesRejectUnexpectedInput(t *testing.T) {
	t.Parallel()

	syntaxRules := []rules.SyntaxRule{
		rules.NewIneffectiveCopyRule().(rules.SyntaxRule),
		rules.NewDoubleNegationRule().(rules.SyntaxRule),
	}
	for _, rule := range syntaxRules {
		if findings, err := rule.RunSyntax(nil, &ast.UnaryExpr{});
			err == nil || findings != nil {
			t.Fatalf("%T RunSyntax(nil, unary) = %#v, %v", rule, findings, err)
		}
	}
	if findings, err := rules.NewIneffectiveCopyRule().(rules.SyntaxRule).RunSyntax(
		&rules.Context{},
		&ast.Ident{},
	);
		err == nil || findings != nil {
		t.Fatalf("ineffective-copy RunSyntax(ident) = %#v, %v", findings, err)
	}
	typesRules := []rules.TypesRule{
		rules.NewPointlessIntegerRoundingRule().(rules.TypesRule),
		rules.NewBenchmarkNAssignmentRule().(rules.TypesRule),
		rules.NewPartiallyTypedConstGroupRule().(rules.TypesRule),
	}
	for _, rule := range typesRules {
		if findings, err := rule.RunTypes(nil, nil); err == nil || findings != nil {
			t.Fatalf("%T RunTypes(nil, nil) = %#v, %v", rule, findings, err)
		}
	}
}

func BenchmarkDeadLogicRulesPackageAnalysis(b *testing.B) {
	root := b.TempDir()
	writeFixture(
		b,
		filepath.Join(root, "go.mod"),
		"module example.com/deadlogic\n\ngo 1.25.0\n",
	)
	writeFixture(
		b,
		filepath.Join(root, "sample.go"),
		"package sample\n\nfunc same(ok bool) bool { return !!ok }\n",
	)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		b.Fatal(err)
	}
	overrides := make(map[string]rules.Severity, len(deadLogicRuleIDs))
	for _, ruleID := range deadLogicRuleIDs {
		overrides[ruleID] = rules.SeverityWarn
	}
	options := analysis.RunOptions{
		Presets: []rules.Preset{},
		Overrides: overrides,
		SourceGoVersion: "go1.25",
	}
	load := analysis.PackageLoadOptions{
		Dir: root,
		Patterns: []string{"."},
		ModuleMode: analysis.ModuleReadonly,
	}
	b.ReportAllocs()
	for b.Loop() {
		result, runErr := analysis.RunPackages(
			context.Background(),
			registry,
			options,
			load,
		)
		if runErr != nil ||
			len(result.Files) != 1 ||
			len(result.Files[0].Diagnostics) != 1 {
			b.Fatalf("benchmark result = %#v, error = %v", result, runErr)
		}
	}
}
