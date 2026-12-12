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

const returnsInterfaceInput = `package sample

import (
	"fmt"
	"io"
	. "io/fs"

	"example.com/sample/store"
	. "example.com/sample/store"
)

type Dotted = FileInfo

func Dot() Reader { return nil }

type Store interface{ Get() string }

type Alias = Store

type memory struct{}

func (memory) Get() string { return "" }

func NewStore() Store { return memory{} }

func NewAlias() Alias { return memory{} }

func Pair() (first, second Store, other store.Reader, err error) { return nil, nil, nil, nil }

func (memory) Reader() store.Reader { return nil }

func Std() (io.Reader, fmt.Stringer) { return nil, nil }

func Empty() (any, interface{}, interface{ Get() string }) { return nil, nil, nil }

func Concrete() (*memory, memory, error) { return nil, memory{}, nil }

func Generic[T Store](value T) T { return value }

func NoResults() {}

func Two() (Store, Alias) { return nil, nil }

type Generic2[T any] interface{ Get() T }

func Instances() (Generic2[int], Generic2[string], Generic2[int]) { return nil, nil, nil }

type Value interface{}

func Named() Value { return nil }

type errorReporter interface{ Report() }

func Reporter() errorReporter { return nil }

type StdAlias = io.Reader

type AnonAlias = interface{ Get() string }

func Aliases() (StdAlias, AnonAlias, Dotted) { return nil, nil, nil }
`

func TestReturnsInterfaceReportsNamedInterfaces(t *testing.T) {
	t.Parallel()

	diagnostics := runReturnsInterface(t)
	want := []struct {
		after, typ, message string
	}{
		{
			"func Dot() ",
			"Reader",
			"Dot returns interface example.com/sample/store.Reader instead of a concrete type",
		},
		{
			"func NewStore() ",
			"Store",
			"NewStore returns interface Store instead of a concrete type",
		},
		{
			"func NewAlias() ",
			"Alias",
			"NewAlias returns interface Store instead of a concrete type",
		},
		{
			"func Pair() (first, second ",
			"Store",
			"Pair returns interface Store instead of a concrete type",
		},
		{
			"Store, other ",
			"store.Reader",
			"Pair returns interface example.com/sample/store.Reader instead of a concrete type",
		},
		{
			"func (memory) Reader() ",
			"store.Reader",
			"Reader returns interface example.com/sample/store.Reader instead of a concrete type",
		},
		{"func Two() (", "Store", "Two returns interface Store instead of a concrete type"},
		{
			"func Instances() (",
			"Generic2[int]",
			"Instances returns interface Generic2[int] instead of a concrete type",
		},
		{
			"Generic2[int], ",
			"Generic2[string]",
			"Instances returns interface Generic2[string] instead of a concrete type",
		},
		{
			"func Named() ",
			"Value",
			"Named returns interface Value instead of a concrete type",
		},
		{
			"func Reporter() ",
			"errorReporter",
			"Reporter returns interface errorReporter instead of a concrete type",
		},
	}
	if len(diagnostics) != len(want) {
		t.Fatalf("diagnostics = %#v", diagnostics)
	}
	for index, diagnostic := range diagnostics {
		start := strings.Index(returnsInterfaceInput, want[index].after) +
			len(want[index].after)
		if diagnostic.RuleID != "returns-interface" ||
			diagnostic.Range.Start != start ||
			diagnostic.Range.End != start + len(want[index].typ) ||
			diagnostic.Message != want[index].message ||
			diagnostic.Help !=
				"return the concrete type, and let callers declare the interface they need" {
			t.Fatalf("diagnostic[%d] = %#v, want start %d", index, diagnostic, start)
		}
	}
}

func TestReturnsInterfaceRejectsUnexpectedInput(t *testing.T) {
	t.Parallel()

	rule := rules.NewReturnsInterfaceRule().(rules.TypesRule)
	if _, err := rule.RunTypes(nil, nil); err == nil {
		t.Fatal("RunTypes(nil, nil) error = nil")
	}
}

func runReturnsInterface(t *testing.T) []rules.Diagnostic {
	t.Helper()
	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "go.mod"), "module example.com/sample\n\ngo 1.25.0\n")
	writeFixture(t, filepath.Join(root, "sample.go"), returnsInterfaceInput)
	writeFixture(
		t,
		filepath.Join(root, "store", "store.go"),
		"package store\n\ntype Reader interface{ Read() string }\n",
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
				"returns-interface": rules.SeverityWarn,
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
