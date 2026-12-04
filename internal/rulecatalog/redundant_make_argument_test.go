package rulecatalog_test

import (
	"go/ast"
	"path/filepath"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

func TestRedundantMakeArgumentReportsDefaultSizesWithSafeFixes(t *testing.T) {
	t.Parallel()

	input := `package sample

import "math"

type channel chan int

type values []int

type holder struct{ n int }

type I interface {
	chan int
}

type C interface {
	chan int
}

type receive interface {
	<-chan int
}

func run(x int, u uint, a []int, m map[string][]int, w holder, p *int, boxed any) {
	_ = make(chan int, 0)
	_ = make(channel, 0)
	_ = make(chan int, 0x0)
	_ = make(chan int, -0)
	_ = make(chan int, +(0))
	_ = make(chan struct{ A int "x" }, 0)
	_ = (make)(chan int, 0)
	_ = make(/* kind */ chan int, 0,)
	_ = make([]int, 1, 1)
	_ = make([]int, x, x)
	_ = make(values, (x), x)
	_ = make([]int, len(a), len(a))
	_ = make([]int, cap(a), cap(a))
	_ = make([]int, x+1, x+1)
	_ = make([]int, -x, -x)
	_ = make([]int, int(u), int(u))
	_ = make([]int, min(x, 4), min(x, 4))
	_ = make([]int, max(x, 4), max(x, 4))
	_ = make([]int, w.n, w.n)
	_ = make([]int, math.MaxInt8, math.MaxInt8)
	_ = make([]int, a[0], a[0])
	_ = make([]int, len(m["k"]), len(m["k"]))
	_ = make([]int, *p, *p)
	_ = make([]int, len(a[1:]), len(a[1:]))
	_ = make([]int, len(a[1:2:3]), len(a[1:2:3]))
	_ = make([]int, boxed.(int), boxed.(int))
	_ = make([]byte, len("a  b"), len("a  b"))
	_ = make(
		[]int,
		x,
		x,
	)
}

func generic[T chan int, C chan T, P I, S ~[]int](n int) (T, C, P, S) {
	return make(T, 0), make(C, 0), make(P, 0), make(S, n, n)
}

func self[T chan T]() T {
	return make(T, 0)
}

func element[T any]() chan T {
	return make(chan T, 0)
}

func nested[P interface {
	C
	any
}, U chan int | channel, R receive]() (P, U, R) {
	return make(P, 0), make(U, 0), make(R, 0)
}
`
	result := runOnePedanticRule(t, "redundant-make-argument", input)
	diagnostics := result.Files[0].Diagnostics
	channel := "a zero buffer size is the default for make with a channel type"
	slice := "a capacity equal to the length is the default for make with a slice type"
	want := []struct {
		message string
		help string
	}{
		{channel, "use make(chan int)"},
		{channel, "use make(channel)"},
		{channel, "use make(chan int)"},
		{channel, "use make(chan int)"},
		{channel, "use make(chan int)"},
		{channel, "use make(chan struct{ A int \"x\" })"},
		{channel, "use make(chan int)"},
		{channel, "use make(chan int)"},
		{slice, "use make([]int, 1)"},
		{slice, "use make([]int, x)"},
		{slice, "use make(values, (x))"},
		{slice, "use make([]int, len(a))"},
		{slice, "use make([]int, cap(a))"},
		{slice, "use make([]int, x+1)"},
		{slice, "use make([]int, -x)"},
		{slice, "use make([]int, int(u))"},
		{slice, "use make([]int, min(x, 4))"},
		{slice, "use make([]int, max(x, 4))"},
		{slice, "use make([]int, w.n)"},
		{slice, "use make([]int, math.MaxInt8)"},
		{slice, "use make([]int, a[0])"},
		{slice, "use make([]int, len(m[\"k\"]))"},
		{slice, "use make([]int, *p)"},
		{slice, "use make([]int, len(a[1:]))"},
		{slice, "use make([]int, len(a[1:2:3]))"},
		{slice, "use make([]int, boxed.(int))"},
		{slice, "use make([]byte, len(\"a  b\"))"},
		{slice, "use make([]int, x)"},
		{channel, "use make(T)"},
		{channel, "use make(C)"},
		{channel, "use make(P)"},
		{slice, "use make(S, n)"},
		{channel, "use make(T)"},
		{channel, "use make(chan T)"},
		{channel, "use make(P)"},
		{channel, "use make(U)"},
		{channel, "use make(R)"},
	}
	if len(diagnostics) != len(want) {
		t.Fatalf("redundant-make-argument result = %#v", diagnostics)
	}
	for index, diagnostic := range diagnostics {
		if diagnostic.RuleID != "redundant-make-argument" ||
			diagnostic.Message != want[index].message ||
			diagnostic.Help != want[index].help ||
			len(diagnostic.Fixes) != 1 ||
			diagnostic.Fixes[0].Name != "remove-make-argument" ||
			diagnostic.Fixes[0].Safety != rules.FixSafe ||
			len(diagnostic.Fixes[0].Edits) != 1 ||
			diagnostic.Fixes[0].Edits[0].NewText != "" ||
			diagnostic.Fixes[0].Edits[0].Range.End != diagnostic.Range.End {
			t.Fatalf("redundant-make-argument diagnostic[%d] = %#v", index, diagnostic)
		}
	}
	fixed := applyFirstFixes(t, input, diagnostics)
	for _, expected := range
		[]string{
			"_ = make(chan int)\n\t_ = make(channel)\n\t_ = make(chan int)\n",
			"_ = (make)(chan int)\n\t_ = make(/* kind */ chan int,)\n",
			"_ = make(values, (x))\n",
			"_ = make([]byte, len(\"a  b\"))\n\t_ = make(\n\t\t[]int,\n\t\tx,\n\t)\n",
			"return make(T), make(C), make(P), make(S, n)\n",
		} {
		if !strings.Contains(fixed, expected) {
			t.Fatalf(
				"redundant-make-argument fixed source lacks %q:\n%s",
				expected,
				fixed,
			)
		}
	}
	requireNoFindingsAfterFix(t, "redundant-make-argument", fixed)
}

func TestRedundantMakeArgumentIgnoresMeaningfulAndUnrepeatableSizes(t *testing.T) {
	t.Parallel()

	input := `package sample

import "fmt"

type values []int

type holder struct{ n, m int }

func f() int { return 1 }

func run(x, y int, a, b []int, ch chan int, w holder, p, q *int, list fmt.Stringer) {
	const c = 0
	make := func(kind, size int) int { return size }
	_ = make(1, 0)
}

func sizes(x, y int, a, b []int, ch chan int, w holder, p, q *int, values2 values, boxed any) {
	const c = 0
	_ = make([]int, 0)
	_ = make(values, 0)
	_ = make(chan int, c)
	_ = make(chan int, 1)
	_ = make(chan int, ^-1)
	_ = make(chan int, 0*1)
	_ = make(chan int, 0.0)
	_ = make(map[int]int, 0)
	_ = make([]int, 1, 2)
	_ = make([]int, x, y)
	_ = make([]int, 1, 0x1)
	_ = make([]int, f(), f())
	_ = make([]int, <-ch, <-ch)
	_ = make([]int, len(a), cap(a))
	_ = make([]int, len(a), len(b))
	_ = make([]int, len(a), x)
	_ = make([]int, max(x, y), max(x))
	_ = make([]int, copy(a, b), copy(a, b))
	_ = make([]int, x+1, x-1)
	_ = make([]int, x+1, y+1)
	_ = make([]int, -x, +x)
	_ = make([]int, a[0], a[1])
	_ = make([]int, *p, *q)
	_ = make([]int, w.n, w.m)
	_ = make([]int, x, w.n)
	_ = make([]int, *p, x)
	_ = make([]int, -x, x)
	_ = make([]int, x+1, x)
	_ = make([]int, a[0], x)
	_ = make([]int, 1, x)
	_ = make([]int, boxed.(int), boxed.(int8))
	_ = make([]int, len(a[1:]), len(a[2:]))
	_ = make([]int, len(a[1:]), len(a[1:2]))
	_ = make([]int, len(a[1:2:3]), len(a[1:2]))
	_ = make([]int, len(a[1:]), len(b[1:]))
	_ = make([]int, boxed.(int), x)
	_ = make([]int, len(a[1:]), x)
	_ = make([]int, len([]int{1}), len([]int{1}))
	_ = make([]int, len(values2.items()), len(values2.items()))
	_ = len(a)
	_ = fmt.Sprint(x)
	_ = f()
}

func (values) items() []int { return nil }

type slices interface {
	[]int
}

func generic[S []int, N interface{ slices }]() (S, N) {
	return make(S, 0), make(N, 0)
}
`
	result := runOnePedanticRule(t, "redundant-make-argument", input)
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 0 {
		t.Fatalf("redundant-make-argument negative result = %#v", result.Files)
	}
}

func TestRedundantMakeArgumentWithholdsFixThatWouldDropComments(t *testing.T) {
	t.Parallel()

	input := `package sample

func run(n int) ([]int, chan int) {
	return make([]int, n /* length */, n), make(chan int, /* unbuffered */ 0)
}
`
	result := runOnePedanticRule(t, "redundant-make-argument", input)
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 2 {
		t.Fatalf("redundant-make-argument comment result = %#v", result)
	}
	for index, diagnostic := range result.Files[0].Diagnostics {
		if len(diagnostic.Fixes) != 0 ||
			len(diagnostic.WithheldFixes) != 1 ||
			diagnostic.WithheldFixes[0].Name != "remove-make-argument" ||
			diagnostic.WithheldFixes[0].Reason != rules.FixWithheldComments {
			t.Fatalf(
				"redundant-make-argument comment diagnostic[%d] = %#v",
				index,
				diagnostic,
			)
		}
	}
}

func TestRedundantMakeArgumentHonorsSuppressionsGeneratedFilesAndTypeErrors(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/redundantmake\n\ngo 1.25.0\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "suppressed.go"),
		`package sample

func suppressed() chan int {
	//glippy:ignore redundant-make-argument -- keeps the buffer size visible
	return make(chan int, 0)
}
`,
	)
	writeFixture(
		t,
		filepath.Join(root, "generated.go"),
		"// Code generated by fixture. DO NOT EDIT.\npackage sample\n\nfunc generated() chan int { return make(chan int, 0) }\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "invalid", "invalid.go"),
		`package invalid

func invalid() chan int {
	var broken string = 1
	_ = broken
	return make(chan int, 0)
}
`,
	)
	result := runOneRulePackages(t, root, "redundant-make-argument")
	requirePolicyFiles(t, "redundant-make-argument", result)
}

func TestRedundantMakeArgumentMetadata(t *testing.T) {
	t.Parallel()

	requireStyleRuleMetadata(
		t,
		"redundant-make-argument",
		rules.NodeCallExpr,
		"remove-make-argument",
		"Staticcheck's S1019",
	)
}

func TestRedundantMakeArgumentRejectsInvalidInputs(t *testing.T) {
	t.Parallel()

	rule := rules.NewRedundantMakeArgumentRule().(rules.TypesRule)
	if findings, err := rule.RunTypes(nil, &ast.CallExpr{}); err == nil || findings != nil {
		t.Fatalf("RunTypes(nil, call) = %#v, %v", findings, err)
	}
	if findings, err := rule.RunTypes(nil, &ast.Ident{}); err == nil || findings != nil {
		t.Fatalf("RunTypes(nil, ident) = %#v, %v", findings, err)
	}
	ctx, file := mismatchedTypesContext(
		t,
		"package sample\n\nfunc run() chan int { return make(chan int, 0) }\n",
	)
	var call *ast.CallExpr
	ast.Inspect(
		file,
		func(node ast.Node) bool {
			if found, ok := node.(*ast.CallExpr); ok {
				call = found
			}
			return call == nil
		},
	)
	if findings, err := rule.RunTypes(ctx, call); err == nil || findings != nil {
		t.Fatalf("RunTypes(mismatched source) = %#v, %v", findings, err)
	}
}

func BenchmarkRedundantMakeArgumentPackageAnalysis(b *testing.B) {
	benchmarkPedanticExpressionRule(
		b,
		"redundant-make-argument",
		"package sample\nfunc run(n int) []int { return make([]int, n, n) }\n",
	)
}

func runOneRulePackages(t *testing.T, root, ruleID string) analysis.PackageResult {
	t.Helper()
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	result, err := analysis.RunPackages(
		t.Context(),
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
	return result
}

// requirePolicyFiles checks the suppressed.go, generated.go and invalid.go
// fixture set: one suppressed finding and no findings in generated or
// ill-typed files.
func requirePolicyFiles(t *testing.T, ruleID string, result analysis.PackageResult) {
	t.Helper()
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
			t.Fatalf("unexpected %s policy file %q", ruleID, file.Path)
		}
	}
}
