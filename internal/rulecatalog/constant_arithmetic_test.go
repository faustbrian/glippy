package rulecatalog_test

import (
	"context"
	"go/ast"
	"go/constant"
	"go/parser"
	"go/token"
	"go/types"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

var constantArithmeticRuleIDs = []string{
	"ineffective-bitwise-operation",
	"literal-division-truncates-to-zero",
	"constant-negative-zero",
}

// expectedArithmeticFinding is one diagnostic; its range is the first
// occurrence of text inside the next occurrence of anchor, or of text itself
// when anchor is empty.
type expectedArithmeticFinding struct {
	text, message, help, anchor string
}

func assertArithmeticFindings(
	t *testing.T,
	input string,
	diagnostics []rules.Diagnostic,
	ruleID string,
	want []expectedArithmeticFinding,
) {
	t.Helper()
	if len(diagnostics) != len(want) {
		t.Fatalf("%s diagnostics = %#v", ruleID, diagnostics)
	}
	searchFrom := 0
	for index, diagnostic := range diagnostics {
		anchor := want[index].anchor
		if anchor == "" {
			anchor = want[index].text
		}
		anchorStart := strings.Index(input[searchFrom:], anchor)
		relative := strings.Index(anchor, want[index].text)
		if anchorStart < 0 || relative < 0 {
			t.Fatalf("%s missing diagnostic text %q", ruleID, anchor)
		}
		start := searchFrom + anchorStart + relative
		end := start + len(want[index].text)
		if diagnostic.RuleID != ruleID ||
			diagnostic.MessageKey != ruleID ||
			diagnostic.Message != want[index].message ||
			diagnostic.Help != want[index].help ||
			diagnostic.Range.Start != start ||
			diagnostic.Range.End != end ||
			len(diagnostic.Fixes) != 0 {
			t.Fatalf("%s diagnostic[%d] = %#v", ruleID, index, diagnostic)
		}
		searchFrom = end
	}
}

func TestIneffectiveBitwiseOperationReportsStaticcheckPositives(t *testing.T) {
	t.Parallel()

	input := `package sample

const a = 0

const (
	b = iota
	c
)

const (
	y = 42

	d = iota
)

type Flag uint8

const (
	FlagA Flag = iota
	FlagB
)

const z, w = iota, iota

const p = (iota)

func fn(x int) {
	println(x | 0)
	println(x & 0)
	println(x ^ 0)
	println((x << 5) | 0)
	println(x | 1)
	println(x << 0)

	println(x | a)
	println(x | b)
	println(x & b)
	println(x | c)

	// d is iota, but its value is 1
	println(x | d)
}

func tpfn[T int](x T) {
	_ = x & 0
}

func more[T ~int | ~uint8](v T, x int, f Flag, s string) {
	_ = v | 0
	_ = x &^ 0
	_ = 0 | x
	_ = x | (0)
	_ = x | -0
	_ = x | 0x0
	_ = x ^ +0
	_ = x | '\x00'
	_ = x | (2 - 2)
	_ = x | ^0
	_ = 0 & 0
	_ = b | b
	_ = x | -a
	_ = f & FlagA
	_ = f | FlagB
	_ = x | z
	_ = x | p
	_ = x | len(s)
	_ = 1 | 0
	const local = iota
	_ = x & local
	_ = x | 0 == 2
	_ = x & 0 > 0
	_ = x + 0
	_ = s + ""
	const k = 5 | iota
	_ = (x & 0) == 1 & 0
}
`
	result := runOnePedanticRule(t, "ineffective-bitwise-operation", input)
	const literalHelp = "remove the operation, or use the mask that was meant"
	iotaHelp := func(name string) string {
		return name +
			" is declared as iota and is 0; declare it as 1 << iota if it is a flag"
	}
	assertArithmeticFindings(
		t,
		input,
		result.Files[0].Diagnostics,
		"ineffective-bitwise-operation",
		[]expectedArithmeticFinding{
			{"x | 0", "x | 0 always equals x", literalHelp, ""},
			{"x & 0", "x & 0 always equals 0", literalHelp, ""},
			{"x ^ 0", "x ^ 0 always equals x", literalHelp, ""},
			{"(x << 5) | 0", "(x << 5) | 0 always equals (x << 5)", literalHelp, ""},
			{"x | b", "x | b always equals x", iotaHelp("b"), ""},
			{"x & b", "x & b always equals 0", iotaHelp("b"), ""},
			{"x & 0", "x & 0 always equals 0", literalHelp, ""},
			{"v | 0", "v | 0 always equals v", literalHelp, ""},
			{"x | (0)", "x | (0) always equals x", literalHelp, ""},
			{"x | -0", "x | -0 always equals x", literalHelp, ""},
			{"x | 0x0", "x | 0x0 always equals x", literalHelp, ""},
			{"x ^ +0", "x ^ +0 always equals x", literalHelp, ""},
			{"f & FlagA", "f & FlagA always equals 0", iotaHelp("FlagA"), ""},
			{"1 | 0", "1 | 0 always equals 1", literalHelp, ""},
			{"x & local", "x & local always equals 0", iotaHelp("local"), ""},
			{"x | 0", "x | 0 always equals x", literalHelp, ""},
			{"x & 0", "x & 0 always equals 0", literalHelp, ""},
			{"1 & 0", "1 & 0 always equals 0", literalHelp, ""},
		},
	)
}

func TestIneffectiveBitwiseOperationLeavesOverlapsToOtherRules(t *testing.T) {
	t.Parallel()

	input := `package sample

const b = iota

func fn(x int) {
	_ = x & 0 == 0
	_ = x & 0 != 1
	_ = 0 == (x & 0)
	_ = x & b == 0
	_ = (x & 0) == 1 & 0
	_ = x & 0 > 0
	_ = 0 & 0
	_ = b | b
}
`
	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/constantarithmetic\n\ngo 1.25.0\n",
	)
	writeFixture(t, filepath.Join(root, "sample.go"), input)
	result := runConstantArithmetic(
		t,
		root,
		[]string{"ineffective-bitwise-operation", "bad-bit-mask", "identical-operands"},
	)
	var got []string
	for _, diagnostic := range result.Files[0].Diagnostics {
		got = append(
			got,
			diagnostic.RuleID +
				" " +
				input[diagnostic.Range.Start:diagnostic.Range.End],
		)
	}
	want := []string{
		"bad-bit-mask x & 0 == 0",
		"bad-bit-mask x & 0 != 1",
		"bad-bit-mask 0 == (x & 0)",
		"bad-bit-mask x & b == 0",
		"bad-bit-mask (x & 0) == 1 & 0",
		"ineffective-bitwise-operation 1 & 0",
		"ineffective-bitwise-operation x & 0",
		"identical-operands 0 & 0",
		"identical-operands b | b",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("masked comparison diagnostics = %q", got)
	}
}

func TestIneffectiveBitwiseOperationIgnoresDotImportedAndShadowedIota(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/constantarithmetic\n\ngo 1.25.0\n",
	)
	writeFixture(t, filepath.Join(root, "foo", "foo.go"), "package foo\n\nconst X = 0\n")
	writeFixture(
		t,
		filepath.Join(root, "foo", "foo_test.go"),
		"package foo_test\n\nimport . \"example.com/constantarithmetic/foo\"\n\nvar _ = 1 | X\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "shadowed", "shadowed.go"),
		"package shadowed\n\nconst iota = 0\n\nconst (\n\ta = iota\n)\n\nfunc fn(x int) {\n\t_ = x | a\n}\n",
	)
	result := runConstantArithmetic(t, root, []string{"ineffective-bitwise-operation"})
	if len(result.Files) != 3 {
		t.Fatalf("dot import result = %#v", result)
	}
	for _, file := range result.Files {
		if len(file.Diagnostics) != 0 {
			t.Fatalf("dot import diagnostics = %#v", file)
		}
	}
}

func TestIneffectiveBitwiseOperationNeedsTheConstantDeclaration(t *testing.T) {
	t.Parallel()

	rule := rules.NewIneffectiveBitwiseOperationRule().(rules.TypesRule)
	fileSet := token.NewFileSet()
	file, err := parser.ParseFile(
		fileSet,
		"sample.go",
		"package p\n\n// note\n",
		parser.ParseComments,
	)
	if err != nil {
		t.Fatal(err)
	}
	package_ := types.NewPackage("example.com/p", "p")
	for _, test := range
		[]struct {
			name string
			syntax *ast.File
			position token.Pos
		}{
			{"outside every file", nil, token.Pos(5000)},
			{"outside every declaration", file, file.FileStart + 13},
		} {
		zero := &ast.Ident{Name: "zero"}
		operation := &ast.BinaryExpr{X: &ast.Ident{Name: "x"}, Op: token.OR, Y: zero}
		info := &types.Info{
			Types: map[ast.Expr]types.TypeAndValue{
				operation: {Type: types.Typ[types.Int]},
			},
			Uses: map[*ast.Ident]types.Object{
				zero: types.NewConst(
					test.position,
					package_,
					"zero",
					types.Typ[types.Int],
					constant.MakeInt64(0),
				),
			},
		}
		ctx := rules.NewTypesContext(
			nil,
			test.syntax,
			fileSet,
			"",
			package_,
			info,
			false,
			rules.OptionSet{},
			nil,
		)
		if findings, err := rule.RunTypes(ctx, operation); err != nil || findings != nil {
			t.Fatalf("%s: RunTypes = %#v, %v", test.name, findings, err)
		}
	}
}

func TestLiteralDivisionTruncatesToZeroReportsStaticcheckPositives(t *testing.T) {
	t.Parallel()

	input := `package sample

import "math"

func foo(x float64) {}

func fn() {
	_ = 2 / 3
	_ = 4 / 2
	_ = 4 / 3
	_ = 0 / 2
	_ = 2 / 3.
	_ = 2 / 3.0
	_ = 2.0 / 3
	const _ = 2 / 3
	const _ float64 = 2 / 3
	_ = float64(2 / 3)

	foo(1 / 2)
}

func more(x float64) {
	_ = -2 / 3
	_ = 2 / -3
	_ = (2) / (3)
	_ = -4 / 3
	_ = float64((2 / 3))
	_ = float64(0 / 2)
	_ = int64(1 / 2)
	_ = math.Pow(x, 1/2)
	_ = float64(2/3 + 1)
	_ = 0x1 / 0x2
	var i, j = 1, 2
	_ = i / j
	_ = 1 / j
	_ = i / 2
	_ = 1 / 2 * x
	_ = 'a' / 'b'
	_ = 1 % 2
	const n = 1
	_ = n / 2
}
`
	result := runOnePedanticRule(t, "literal-division-truncates-to-zero", input)
	const help = "write one operand as a float literal, such as 2.0 / 3, if a fraction was meant"
	assertArithmeticFindings(
		t,
		input,
		result.Files[0].Diagnostics,
		"literal-division-truncates-to-zero",
		[]expectedArithmeticFinding{
			{"2 / 3", "the integer division 2 / 3 results in zero", help, "= 2 / 3\n"},
			{"0 / 2", "the integer division 0 / 2 results in zero", help, ""},
			{
				"2 / 3",
				"the integer division 2 / 3 results in zero",
				help,
				"const _ = 2 / 3",
			},
			{
				"2 / 3",
				"the integer division 2 / 3 results in zero",
				help,
				"float64 = 2 / 3",
			},
			{"1 / 2", "the integer division 1 / 2 results in zero", help, "foo(1 / 2)"},
			{"-2 / 3", "the integer division -2 / 3 results in zero", help, ""},
			{"2 / -3", "the integer division 2 / -3 results in zero", help, ""},
			{"(2) / (3)", "the integer division (2) / (3) results in zero", help, ""},
			{
				"0 / 2",
				"the integer division 0 / 2 results in zero",
				help,
				"float64(0 / 2)",
			},
			{
				"1 / 2",
				"the integer division 1 / 2 results in zero",
				help,
				"int64(1 / 2)",
			},
			{"1/2", "the integer division 1/2 results in zero", help, ""},
			{"2/3", "the integer division 2/3 results in zero", help, ""},
			{"0x1 / 0x2", "the integer division 0x1 / 0x2 results in zero", help, ""},
			{"1 / 2", "the integer division 1 / 2 results in zero", help, "1 / 2 * x"},
		},
	)
}

func TestLiteralDivisionTruncatesToZeroLeavesConversionsToIntegerDivisionRule(t *testing.T) {
	t.Parallel()

	input := `package sample

func fn() {
	_ = float64(2 / 3)
	_ = float32((1 / 2))
	_ = float64(0 / 2)
	_ = int64(1 / 2)
}
`
	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/constantarithmetic\n\ngo 1.25.0\n",
	)
	writeFixture(t, filepath.Join(root, "sample.go"), input)
	result := runConstantArithmetic(
		t,
		root,
		[]string{
			"literal-division-truncates-to-zero",
			"integer-division-before-conversion",
		},
	)
	var got []string
	for _, diagnostic := range result.Files[0].Diagnostics {
		got = append(
			got,
			diagnostic.RuleID +
				" " +
				input[diagnostic.Range.Start:diagnostic.Range.End],
		)
	}
	want := []string{
		"integer-division-before-conversion float64(2 / 3)",
		"integer-division-before-conversion float32((1 / 2))",
		"literal-division-truncates-to-zero 0 / 2",
		"literal-division-truncates-to-zero 1 / 2",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("converted division diagnostics = %q", got)
	}
}

func TestConstantNegativeZeroReportsStaticcheckPositives(t *testing.T) {
	t.Parallel()

	input := `package sample

const x = 0.0

func foo(float64) {}

func fn() {
	_ = -0.0
	_ = float32(-0.0)
	_ = float64(-0.0)
	_ = -float32(0)
	_ = -float64(0)
	_ = -float32(0.0)
	_ = -float64(0.0)

	// intentionally not flagged
	_ = -x
}

type float64x = float64

func more() {
	_ = -(0.0)
	_ = -0.
	_ = -.0
	_ = -0.00
	_ = -0e0
	_ = float64(-(0))
	_ = (float64)(-0)
	_ = -(float64)(0)
	_ = -float64((0))
	_ = -float64(-0)
	_ = float64x(-0)
	_ = -float64x(0)
	_ = -0
	_ = +0.0
	_ = float64(-1)
	_ = float64(+0)
	_ = float64(-0.)
	_ = -float64(1)
	_ = -float64(0.)
	_ = -float64(x)
	_ = -float64(-0.0)
	foo(-0)
	_ = -(func(x float64) float64 { return x })(0)
	_ = complex128(-0)
	const c = -0.0
}

func shadowed() {
	type float64 int
	_ = -float64(0)
	_ = float64(-0)
}
`
	result := runOnePedanticRule(t, "constant-negative-zero", input)
	const help = "use math.Copysign(0, -1) for a negative zero, or write 0"
	literal := "in Go, the floating-point literal -0.0 is the same as 0.0, it does not produce a negative zero"
	expression := func(text, same string) expectedArithmeticFinding {
		return expectedArithmeticFinding{
			text,
			"in Go, the floating-point expression " +
				text +
				" is the same as " +
				same +
				", it does not produce a negative zero",
			help,
			"",
		}
	}
	assertArithmeticFindings(
		t,
		input,
		result.Files[0].Diagnostics,
		"constant-negative-zero",
		[]expectedArithmeticFinding{
			{"-0.0", literal, help, ""},
			{"-0.0", literal, help, ""},
			{"-0.0", literal, help, ""},
			expression("-float32(0)", "float32(0)"),
			expression("-float64(0)", "float64(0)"),
			expression("-float32(0.0)", "float32(0.0)"),
			expression("-float64(0.0)", "float64(0.0)"),
			{"-(0.0)", literal, help, ""},
			expression("float64(-(0))", "float64(0)"),
			expression("(float64)(-0)", "float64(0)"),
			expression("-(float64)(0)", "float64(0)"),
			expression("-float64((0))", "float64(0)"),
			expression("float64(-0)", "float64(0)"),
			{"-0.0", literal, help, ""},
			{"-0.0", literal, help, ""},
		},
	)
}

func TestConstantArithmeticRulesHonorSuppressionsGeneratedFilesAndTypeErrors(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/constantarithmetic\n\ngo 1.25.0\n",
	)
	body := `
func calls(x int) {
	_ = x | 0
	_ = 1 / 2
	_ = -0.0
}
`
	suppressed := strings.
		NewReplacer(
			"\n\t_ = x | 0",
			"\n\t//glippy:ignore ineffective-bitwise-operation -- fixture\n\t_ = x | 0",
			"\n\t_ = 1 / 2",
			"\n\t//glippy:ignore literal-division-truncates-to-zero -- fixture\n\t_ = 1 / 2",
			"\n\t_ = -0.0",
			"\n\t//glippy:ignore constant-negative-zero -- fixture\n\t_ = -0.0",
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
		"package invalid\n" + body + "\nvar broken string = 1\n",
	)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	overrides := make(map[string]rules.Severity, len(constantArithmeticRuleIDs))
	for _, ruleID := range constantArithmeticRuleIDs {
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
		t.Fatalf("constant arithmetic policy result = %#v", result)
	}
	for _, file := range result.Files {
		switch filepath.Base(file.Path) {
		case "suppressed.go":
			got := make([]string, 0, len(file.Suppressed))
			for _, suppression := range file.Suppressed {
				got = append(got, suppression.Diagnostic.RuleID)
			}
			if len(file.Diagnostics) != 0 ||
				!reflect.DeepEqual(got, constantArithmeticRuleIDs) {
				t.Fatalf("suppressed constant arithmetic result = %#v", file)
			}
		case "generated.go", "invalid.go":
			if len(file.Diagnostics) != 0 || len(file.Suppressed) != 0 {
				t.Fatalf("%s constant arithmetic result = %#v", file.Path, file)
			}
		default:
			t.Fatalf("unexpected policy file %q", file.Path)
		}
	}
}

func TestConstantArithmeticRulesMetadata(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	interests := map[string][]rules.NodeKind{
		"ineffective-bitwise-operation": {rules.NodeBinaryExpr},
		"literal-division-truncates-to-zero": {rules.NodeBinaryExpr},
		"constant-negative-zero": {rules.NodeUnaryExpr, rules.NodeCallExpr},
	}
	staticcheck := map[string]string{
		"ineffective-bitwise-operation": "SA4016",
		"literal-division-truncates-to-zero": "SA4025",
		"constant-negative-zero": "SA4026",
	}
	for _, ruleID := range constantArithmeticRuleIDs {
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
			!reflect.DeepEqual(
				metadata.Presets,
				[]rules.Preset{rules.PresetSuspicious},
			) ||
			metadata.MinimumGoVersion != "1.25" ||
			metadata.Requirement != rules.RequireTypes ||
			!reflect.DeepEqual(metadata.NodeInterests, interests[ruleID]) ||
			!reflect.DeepEqual(
				metadata.Categories,
				[]rules.Category{
					rules.CategoryCorrectness,
					rules.CategorySuspicious,
				},
			) ||
			metadata.RunOnGenerated ||
			metadata.RunDespiteTypeErrors ||
			len(metadata.Fixes) != 0 ||
			!strings.Contains(
				metadata.Documentation,
				"Staticcheck reports the same mistake as " + staticcheck[ruleID],
			) {
			t.Fatalf("%s metadata = %#v, found = %v", ruleID, metadata, found)
		}
	}
}

func TestConstantArithmeticRulesRejectUnexpectedInput(t *testing.T) {
	t.Parallel()

	typesRules := []rules.TypesRule{
		rules.NewIneffectiveBitwiseOperationRule().(rules.TypesRule),
		rules.NewLiteralDivisionTruncatesToZeroRule().(rules.TypesRule),
		rules.NewConstantNegativeZeroRule().(rules.TypesRule),
	}
	for _, rule := range typesRules {
		if findings, err := rule.RunTypes(nil, nil); err == nil || findings != nil {
			t.Fatalf("%T RunTypes(nil, nil) = %#v, %v", rule, findings, err)
		}
	}
	ctx := rules.NewTypesContext(
		nil,
		nil,
		token.NewFileSet(),
		"",
		nil,
		&types.Info{},
		false,
		rules.OptionSet{},
		nil,
	)
	if findings, err := rules.NewConstantNegativeZeroRule().(rules.TypesRule).RunTypes(
		ctx,
		&ast.Ident{},
	);
		err == nil || findings != nil {
		t.Fatalf("constant-negative-zero RunTypes(ident) = %#v, %v", findings, err)
	}
}

func runConstantArithmetic(t *testing.T, root string, ruleIDs []string) analysis.PackageResult {
	t.Helper()
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	overrides := make(map[string]rules.Severity, len(ruleIDs))
	for _, ruleID := range ruleIDs {
		overrides[ruleID] = rules.SeverityWarn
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
			Tests: true,
		},
	)
	if err != nil || len(result.LoadDiagnostics) != 0 || len(result.SourceProblems) != 0 {
		t.Fatalf("constant arithmetic run = %#v, %v", result, err)
	}
	return result
}

func BenchmarkConstantArithmeticRulesPackageAnalysis(b *testing.B) {
	root := b.TempDir()
	writeFixture(
		b,
		filepath.Join(root, "go.mod"),
		"module example.com/constantarithmetic\n\ngo 1.25.0\n",
	)
	writeFixture(
		b,
		filepath.Join(root, "sample.go"),
		"package sample\n\nfunc mask(x int) int { return x | 0 + 1/2 }\n\nvar zero = -0.0\n",
	)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		b.Fatal(err)
	}
	overrides := make(map[string]rules.Severity, len(constantArithmeticRuleIDs))
	for _, ruleID := range constantArithmeticRuleIDs {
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
			len(result.Files[0].Diagnostics) != 3 {
			b.Fatalf("benchmark result = %#v, error = %v", result, runErr)
		}
	}
}
