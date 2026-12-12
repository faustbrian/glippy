package rulecatalog_test

import (
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

const interfaceMethodCountInput = `package sample

import "io"

type Big interface {
	A()
	B()
	C() error
}

type Composed interface {
	io.Reader
	io.Writer
	A()
	B()
}

type Number interface {
	~int | ~int64
	String() string
	Format() string
}

type Funcs interface {
	func()
	A()
	B()
}

func Use(v interface {
	A()
	B()
	C()
}) {
}
`

func TestInterfaceMethodCountReportsDeclaredMethods(t *testing.T) {
	t.Parallel()

	got := interfaceMethodCountFindings(t, "sample.go", 2, false)
	want := []struct {
		after, message string
	}{
		{"type Big ", "interface declares too many methods (3/2)"},
		{"func Use(v ", "interface declares too many methods (3/2)"},
	}
	if len(got) != len(want) {
		t.Fatalf("diagnostics = %#v", got)
	}
	for index, diagnostic := range got {
		start := strings.Index(interfaceMethodCountInput, want[index].after) +
			len(want[index].after)
		if diagnostic.Range.Start != start ||
			diagnostic.Range.End != start + len("interface") ||
			diagnostic.Message != want[index].message ||
			diagnostic.Help !=
				"split the interface into smaller ones that each consumer needs" {
			t.Fatalf("diagnostic[%d] = %#v, want start %d", index, diagnostic, start)
		}
	}
	if quiet := interfaceMethodCountFindings(t, "sample.go", 3, false); len(quiet) != 0 {
		t.Fatalf("maximum 3 diagnostics = %#v", quiet)
	}
	if tests := interfaceMethodCountFindings(t, "sample_test.go", 2, false); len(tests) != 0 {
		t.Fatalf("test file diagnostics = %#v", tests)
	}
	if tests := interfaceMethodCountFindings(t, "sample_test.go", 2, true); len(tests) != 2 {
		t.Fatalf("included test file diagnostics = %#v", tests)
	}
}

func TestInterfaceMethodCountRequiresItsOptions(t *testing.T) {
	t.Parallel()

	rule := rules.NewInterfaceMethodCountRule().(rules.SyntaxRule)
	if _, err := rule.RunSyntax(nil, nil); err == nil {
		t.Fatal("RunSyntax(nil, nil) error = nil")
	}
}

func interfaceMethodCountFindings(
	t *testing.T,
	path string,
	maximum int64,
	includeTests bool,
) []rules.Diagnostic {
	t.Helper()
	result := runCatalogComplexityFile(
		t,
		path,
		interfaceMethodCountInput,
		"go1.25",
		map[string]rules.OptionSet{
			"interface-method-count": rules.NewOptionSet(
				map[string]rules.OptionValue{
					"maximum": rules.IntegerOption(maximum),
					"include-tests": rules.BooleanOption(includeTests),
				},
			),
		},
	)
	var diagnostics []rules.Diagnostic
	for _, diagnostic := range result.Diagnostics {
		if diagnostic.RuleID == "interface-method-count" {
			diagnostics = append(diagnostics, diagnostic)
		}
	}
	return diagnostics
}
