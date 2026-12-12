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

func TestDynamicErrorReturnReportsInlineErrors(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	. "errors"
	e "errors"
	"fmt"
)

const userFormat = "no user %d"

type User struct{}

type Store struct{}

func Aliased() error { return e.New("aliased") }

func Dotted() error { return New("dotted") }

func Named(id int) error { return fmt.Errorf(userFormat+"!", id) }

func Generic[T any](value T) error { return fmt.Errorf("bad %v", value) }

func Find(id int) (*User, error) {
	if id < 0 {
		return nil, e.New("negative id")
	}
	return nil, fmt.Errorf("no user %d", id)
}

func (Store) Save(u *User) error {
	return (fmt.Errorf("save %v failed: %%w is not a verb here", u))
}

func Parse(s string) error {
	return fmt.Errorf("parse %q: %-5d", s, 1)
}
`
	diagnostics := runDynamicErrorReturn(t, input)
	want := []struct {
		function, call string
	}{
		{"Aliased", "e.New(\"aliased\")"},
		{"Dotted", "New(\"dotted\")"},
		{"Named", "fmt.Errorf(userFormat+\"!\", id)"},
		{"Generic", "fmt.Errorf(\"bad %v\", value)"},
		{"Find", "e.New(\"negative id\")"},
		{"Find", "fmt.Errorf(\"no user %d\", id)"},
		{"Save", "fmt.Errorf(\"save %v failed: %%w is not a verb here\", u)"},
		{"Parse", "fmt.Errorf(\"parse %q: %-5d\", s, 1)"},
	}
	if len(diagnostics) != len(want) {
		t.Fatalf("diagnostics = %#v", diagnostics)
	}
	for index, diagnostic := range diagnostics {
		start := strings.Index(input, want[index].call)
		if diagnostic.MessageKey != "dynamic-error-return" ||
			diagnostic.Range.Start != start ||
			diagnostic.Range.End != start + len(want[index].call) ||
			diagnostic.Message !=
				want[index].function +
					" returns an error created inline, which callers cannot match with errors.Is" ||
			diagnostic.Help !=
				"declare a package-level sentinel such as ErrNotFound and return it, wrap one with fmt.Errorf(\"...: %w\", ErrNotFound), or return an error type" ||
			len(diagnostic.Fixes) != 0 {
			t.Fatalf("diagnostic[%d] = %#v, want start %d", index, diagnostic, start)
		}
	}
}

func TestDynamicErrorReturnIgnoresSentinelsAndWraps(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"errors"
	"fmt"
)

var ErrNotFound = errors.New("not found")

type parseError struct{}

func (*parseError) Error() string { return "parse" }

func Wrapped(id int) error { return fmt.Errorf("user %d: %w", id, ErrNotFound) }

func WrappedWithFlags(err error) error { return fmt.Errorf("load: %+w", err) }

func Sentinel() error { return ErrNotFound }

func Typed() error { return &parseError{} }

func Converted() error { return error(nil) }

func unexported() error { return errors.New("internal") }

func Assigned() error {
	err := errors.New("assigned")
	return err
}

func Literal() func() error {
	return func() error { return errors.New("in literal") }
}

func Dynamic(format string) error { return fmt.Errorf(format) }

func Other() string { return fmt.Sprintf("%d", 1) }

func Indexed(err error) error { return fmt.Errorf("load %[1]w", err) }

func Unparsed(err error) error { return fmt.Errorf("load %", err) }

func Spread(parts ...any) error { return fmt.Errorf("op %s: %w", parts...) }

func Nested() error { return fmt.Errorf("load: %w", errors.New("boom")) }

type store struct{}

func (store) Save() error { return errors.New("hidden") }
`
	if diagnostics := runDynamicErrorReturn(t, input); len(diagnostics) != 0 {
		t.Fatalf("diagnostics = %#v", diagnostics)
	}
}

func TestDynamicErrorReturnIgnoresTestFiles(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "go.mod"), "module example.com/sample\n\ngo 1.25.0\n")
	writeFixture(t, filepath.Join(root, "sample.go"), "package sample\n")
	writeFixture(
		t,
		filepath.Join(root, "fake_test.go"),
		"package sample\n\nimport \"errors\"\n\ntype Fake struct{}\n\nfunc (Fake) Load() error { return errors.New(\"boom\") }\n",
	)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	result, err := runFixturePackages(
		context.Background(),
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{
				"dynamic-error-return": rules.SeverityWarn,
			},
			SourceGoVersion: "go1.25",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			ModuleMode: analysis.ModuleReadonly,
			Tests: true,
		},
	)
	if err != nil || len(result.LoadDiagnostics) != 0 {
		t.Fatalf("fixture = %#v, %v", result, err)
	}
	sawTest := false
	for _, file := range result.Files {
		sawTest = sawTest || strings.HasSuffix(file.Path, "fake_test.go")
		if len(file.Diagnostics) != 0 {
			t.Fatalf("%s diagnostics = %#v", file.Path, file.Diagnostics)
		}
	}
	if len(result.Files) != 2 || !sawTest {
		t.Fatalf("files = %#v", result.Files)
	}
}

func TestDynamicErrorReturnIgnoresMainPackages(t *testing.T) {
	t.Parallel()

	input := "package main\n\nimport \"errors\"\n\nfunc Run() error { return errors.New(\"bad flag\") }\n\nfunc main() { _ = Run() }\n"
	if diagnostics := runDynamicErrorReturn(t, input); len(diagnostics) != 0 {
		t.Fatalf("diagnostics = %#v", diagnostics)
	}
}

func TestDynamicErrorReturnRequiresTypes(t *testing.T) {
	t.Parallel()

	rule := rules.NewDynamicErrorReturnRule().(rules.TypesRule)
	if _, err := rule.RunTypes(nil, nil); err == nil {
		t.Fatal("RunTypes(nil, nil) error = nil")
	}
}

func runDynamicErrorReturn(t *testing.T, input string) []rules.Diagnostic {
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
			Overrides: map[string]rules.Severity{
				"dynamic-error-return": rules.SeverityWarn,
			},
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
