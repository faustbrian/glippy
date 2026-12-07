package rulecatalog_test

import (
	"go/ast"
	"path/filepath"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

const structAllocationFormInput = `package sample

type point struct {
	x, y int
}

type alias = point

type counter int

func use(...any) {}

func allocate() {
	use(new(point))
	use(new(alias))
	use(new(struct{}))
	use(new(counter))
	use(new(int))
	use(&point{})
	use(&point{x: 1})
	use(&[2]int{})
	use(generic[point]())
	if p := new(point); p != nil {
		use(p)
	}
	use(
		new(
			point, /* zero */
		),
	)
}

func generic[T any]() *T {
	return new(T)
}
`

const structAllocationFormFixed = `package sample

type point struct {
	x, y int
}

type alias = point

type counter int

func use(...any) {}

func allocate() {
	use(&point{})
	use(&alias{})
	use(&struct{}{})
	use(new(counter))
	use(new(int))
	use(&point{})
	use(&point{x: 1})
	use(&[2]int{})
	use(generic[point]())
	if p := (&point{}); p != nil {
		use(p)
	}
	use(
		new(
			point, /* zero */
		),
	)
}

func generic[T any]() *T {
	return new(T)
}
`

func TestStructAllocationFormReportsNewOfStructByDefault(t *testing.T) {
	t.Parallel()

	result := runOnePedanticRule(t, "struct-allocation-form", structAllocationFormInput)
	assertDiagnosticTexts(
		t,
		structAllocationFormInput,
		result,
		"struct-allocation-form",
		"new(point)",
		"new(alias)",
		"new(struct{})",
		"new(point)",
		"new(\n\t\t\tpoint, /* zero */\n\t\t)",
	)
	commented := result.Files[0].Diagnostics[4]
	if len(commented.Fixes) != 0 || len(commented.WithheldFixes) != 1 {
		t.Fatalf("struct-allocation-form commented diagnostic = %#v", commented)
	}
	first := result.Files[0].Diagnostics[0]
	if first.MessageKey != "struct-allocation-form" ||
		first.Message != "allocate the zero struct with &point{} instead of new(point)" ||
		len(first.Fixes) != 1 ||
		first.Fixes[0].Name != "rewrite-struct-allocation" ||
		first.Fixes[0].Safety != rules.FixSafe {
		t.Fatalf("struct-allocation-form diagnostic = %#v", first)
	}
	if fixed := applyAllSafeFixes(t, result); fixed != structAllocationFormFixed {
		t.Fatalf("fixed source =\n%s", fixed)
	}
}

func TestStructAllocationFormPrefersNewWhenConfigured(t *testing.T) {
	t.Parallel()

	result := runRuleWithOptions(
		t,
		"struct-allocation-form",
		map[string]string{"sample.go": structAllocationFormInput},
		map[string]rules.OptionValue{"prefer-new": rules.BooleanOption(true)},
	)
	assertDiagnosticTexts(
		t,
		structAllocationFormInput,
		result,
		"struct-allocation-form",
		"&point{}",
	)
	diagnostic := result.Files[0].Diagnostics[0]
	if diagnostic.Message != "allocate the zero struct with new(point) instead of &point{}" {
		t.Fatalf("struct-allocation-form diagnostic = %#v", diagnostic)
	}
	if fixed := applyAllSafeFixes(t, result); fixed != structAllocationFormFixedNew {
		t.Fatalf("fixed source =\n%s", fixed)
	}
}

const structAllocationFormFixedNew = `package sample

type point struct {
	x, y int
}

type alias = point

type counter int

func use(...any) {}

func allocate() {
	use(new(point))
	use(new(alias))
	use(new(struct{}))
	use(new(counter))
	use(new(int))
	use(new(point))
	use(&point{x: 1})
	use(&[2]int{})
	use(generic[point]())
	if p := new(point); p != nil {
		use(p)
	}
	use(
		new(
			point, /* zero */
		),
	)
}

func generic[T any]() *T {
	return new(T)
}
`

func TestStructAllocationFormIgnoresNewOfValue(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "go.mod"), "module example.com/rules\n\ngo 1.26.0\n")
	writeFixture(
		t,
		filepath.Join(root, "sample.go"),
		"package sample\n\ntype point struct {\n\tx int\n}\n\nvar origin = new(point{x: 1})\n",
	)
	result := runRulesInDirectory(t, root, "struct-allocation-form")
	if len(result.LoadDiagnostics) != 0 || len(diagnosticsOf(result)) != 0 {
		t.Fatalf("struct-allocation-form result = %#v", result)
	}
}

const structAllocationFormUnsafeInput = `package sample

type point struct {
	x, y int
}

type grid struct {
	cells [3]int
}

var cellCount = len(new(grid).cells)

var literalCount = len((&grid{}).cells)

func replace(old, new string) *point {
	return &point{}
}
`

func TestStructAllocationFormWithholdsUnsafeFixes(t *testing.T) {
	t.Parallel()

	defaults := runOnePedanticRule(t, "struct-allocation-form", structAllocationFormUnsafeInput)
	assertDiagnosticTexts(
		t,
		structAllocationFormUnsafeInput,
		defaults,
		"struct-allocation-form",
		"new(grid)",
	)
	preferNew := runRuleWithOptions(
		t,
		"struct-allocation-form",
		map[string]string{"sample.go": structAllocationFormUnsafeInput},
		map[string]rules.OptionValue{"prefer-new": rules.BooleanOption(true)},
	)
	assertDiagnosticTexts(
		t,
		structAllocationFormUnsafeInput,
		preferNew,
		"struct-allocation-form",
		"&grid{}",
		"&point{}",
	)
	want := []string{
		"rewriting inside len or cap changes constness",
		"rewriting inside len or cap changes constness",
		"new does not name the predeclared function",
	}
	for index, diagnostic := range
		append(diagnosticsOf(defaults), diagnosticsOf(preferNew)...) {
		if len(diagnostic.Fixes) != 0 ||
			len(diagnostic.WithheldFixes) != 1 ||
			diagnostic.WithheldFixes[0].Name != "rewrite-struct-allocation" ||
			diagnostic.WithheldFixes[0].Reason != rules.FixWithheldSemantics ||
			diagnostic.WithheldFixes[0].Message != want[index] {
			t.Fatalf("struct-allocation-form diagnostic[%d] = %#v", index, diagnostic)
		}
	}
}

func TestStructAllocationFormRejectsUnexpectedInput(t *testing.T) {
	t.Parallel()

	rule := rules.NewStructAllocationFormRule().(rules.TypesRule)
	if _, err := rule.RunTypes(nil, &ast.CallExpr{}); err == nil {
		t.Fatal("struct-allocation-form accepted a missing context")
	}
	if _, err := rule.RunTypes(nil, &ast.Ident{}); err == nil {
		t.Fatal("struct-allocation-form accepted an identifier")
	}
}
