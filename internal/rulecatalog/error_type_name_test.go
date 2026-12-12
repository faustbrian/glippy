package rulecatalog_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

func TestErrorTypeNameReportsUnsuffixedErrorTypes(t *testing.T) {
	t.Parallel()

	input := `package sample

type BadInput struct{ Field string }

func (e *BadInput) Error() string { return "bad " + e.Field }

type timeout int

func (timeout) Error() string { return "timeout" }

type (
	ErrMissing struct{}
	ParseErr struct{}
)

func (ErrMissing) Error() string { return "missing" }

func (ParseErr) Error() string { return "parse" }

type Problems []error

func (Problems) Error() string { return "problems" }
`
	diagnostics := runErrorTypeName(t, input)
	want := []struct {
		name, suggestion string
	}{
		{"BadInput", "BadInputError"},
		{"timeout", "timeoutError"},
		{"ErrMissing", "MissingError"},
		{"ParseErr", "ParseError"},
		{"Problems", "ProblemsError"},
	}
	if len(diagnostics) != len(want) {
		t.Fatalf("diagnostics = %#v", diagnostics)
	}
	for index, diagnostic := range diagnostics {
		start := strings.Index(input, want[index].name + " ")
		if diagnostic.MessageKey != "error-type-name" ||
			diagnostic.Range.Start != start ||
			diagnostic.Range.End != start + len(want[index].name) ||
			diagnostic.Message !=
				want[index].name +
					" implements error, but its name does not end in Error" ||
			diagnostic.Help !=
				"name the type with an Error suffix, such as " +
					want[index].suggestion ||
			len(diagnostic.Fixes) != 0 {
			t.Fatalf("diagnostic[%d] = %#v, want start %d", index, diagnostic, start)
		}
	}
}

func TestErrorTypeNameIgnoresNamedAndOtherTypes(t *testing.T) {
	t.Parallel()

	input := `package sample

import "errors"

type PathError struct{}

func (*PathError) Error() string { return "path" }

type ValidationErrors []error

func (ValidationErrors) Error() string { return "validation" }

type FieldErrors map[string]error

func (FieldErrors) Error() string { return "fields" }

type Failure interface{ Error() string }

type Wrapped struct{ error }

type Stringer struct{}

func (Stringer) String() string { return "s" }

type Odd struct{}

func (Odd) Error(code int) string { return "odd" }

type Bytes struct{}

func (Bytes) Error() []byte { return nil }

type Alias = PathError

var ErrX = errors.New("x")

func local() {
	type inner struct{}
	_ = inner{}
}
`
	if diagnostics := runErrorTypeName(t, input); len(diagnostics) != 0 {
		t.Fatalf("diagnostics = %#v", diagnostics)
	}
}

func TestErrorTypeNameRequiresTypes(t *testing.T) {
	t.Parallel()

	rule := rules.NewErrorTypeNameRule().(rules.TypesRule)
	if _, err := rule.RunTypes(nil, nil); err == nil {
		t.Fatal("RunTypes(nil, nil) error = nil")
	}
}

func runErrorTypeName(t *testing.T, input string) []rules.Diagnostic {
	t.Helper()
	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "go.mod"), "module example.com/sample\n\ngo 1.25.0\n")
	writeFixture(t, filepath.Join(root, "sample.go"), input)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	result, err := runFixturePackages(
		context.Background(),
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{"error-type-name": rules.SeverityWarn},
			SourceGoVersion: "go1.25",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if err != nil || len(result.LoadDiagnostics) != 0 || len(result.Files) != 1 {
		t.Fatalf("fixture = %#v, %v", result, err)
	}
	return result.Files[0].Diagnostics
}
