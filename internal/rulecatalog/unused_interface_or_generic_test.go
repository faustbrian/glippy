package rulecatalog_test

import (
	"context"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

const unusedInterfaceOrGenericKit = `package kit

type Unused interface{ Run() }

type Implemented interface{ Close() }

type ReferencedOnly interface{ Flush() }

func Accept(value ReferencedOnly) {}

type closer struct{}

func (closer) Close() {}

func New() any { return closer{} }

func Map[T any](value T) T { return Map(value) }

func Used[T any](value T) T { return value }

func TestedOnly[T any](value T) T { return value }

type Box[T any] struct{ value T }

func (b Box[T]) Get() T { var _ Box[T]; return b.value }

type Pair[K comparable, V any] struct{ key K; value V }

type Constraint interface{ ~int | ~string }

type Empty interface{}

type Number interface{ ~int; String() string }

type unexported[T any] struct{ value T }

func Pairs() any { return Pair[string, int]{} }
`

func TestUnusedInterfaceOrGenericReportsDeadAbstractions(t *testing.T) {
	t.Parallel()

	result := runUnusedInterfaceOrGeneric(
		t,
		map[string]string{
			"cmd/app/main.go": "package main\n\nimport \"example.com/app/internal/kit\"\n\nfunc main() { _ = kit.Used(1); _ = kit.New(); _ = kit.Pairs(); kit.Accept(nil) }\n",
			"internal/kit/kit.go": unusedInterfaceOrGenericKit,
			"internal/kit/kit_test.go": "package kit\n\nimport \"testing\"\n\nfunc TestTestedOnly(t *testing.T) { _ = TestedOnly(1) }\n",
			"pkg/public/public.go": "package public\n\ntype Unused interface{ Run() }\n\nfunc Map[T any](value T) T { return value }\n",
		},
	)
	got := make([]string, 0)
	for _, file := range result.Files {
		for _, diagnostic := range file.Diagnostics {
			if diagnostic.RuleID != "unused-interface-or-generic" ||
				diagnostic.MessageKey != "unused-interface-or-generic" ||
				len(diagnostic.Fixes) != 0 {
				t.Fatalf("unused-interface-or-generic diagnostic = %#v", diagnostic)
			}
			source := unusedInterfaceOrGenericKit
			got = append(
				got,
				filepath.Base(file.Path) +
					": " +
					source[diagnostic.Range.Start:diagnostic.Range.End] +
					": " +
					diagnostic.Message,
			)
		}
	}
	slices.Sort(got)
	want := []string{
		"kit.go: Box: generic type Box is never instantiated in its module",
		"kit.go: Map: generic function Map is never instantiated in its module",
		"kit.go: Unused: interface Unused has no implementation and no use in its module",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("unused-interface-or-generic diagnostics = %q, want %q", got, want)
	}
}

func TestUnusedInterfaceOrGenericCountsUsesAcrossPackages(t *testing.T) {
	t.Parallel()

	result := runUnusedInterfaceOrGeneric(
		t,
		map[string]string{
			"internal/kit/kit.go": "package kit\n\ntype Store interface{ Load() }\n\nfunc Clone[T any](value T) T { return value }\n",
			"internal/use/use.go": "package use\n\nimport \"example.com/app/internal/kit\"\n\nvar _ kit.Store\n\nvar Value = kit.Clone(1)\n",
		},
	)
	for _, file := range result.Files {
		if len(file.Diagnostics) != 0 {
			t.Fatalf("unused-interface-or-generic cross-package result = %#v", file)
		}
	}
}

func TestUnusedInterfaceOrGenericMetadata(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	metadata, found := registry.Metadata("unused-interface-or-generic")
	if !found ||
		metadata.DefaultSeverity != rules.SeverityWarn ||
		!reflect.DeepEqual(metadata.Presets, []rules.Preset{rules.PresetRestriction}) ||
		metadata.MinimumGoVersion != "1.25" ||
		metadata.Requirement != rules.RequireTypes ||
		!metadata.RequiresDependencySyntax ||
		len(metadata.NodeInterests) != 0 ||
		!reflect.DeepEqual(
			metadata.Categories,
			[]rules.Category{rules.CategoryMaintainability},
		) ||
		metadata.RunOnGenerated ||
		metadata.RunDespiteTypeErrors ||
		len(metadata.Fixes) != 0 {
		t.Fatalf("unused-interface-or-generic metadata = %#v, found = %v", metadata, found)
	}
}

func TestUnusedInterfaceOrGenericRejectsMissingContext(t *testing.T) {
	t.Parallel()

	rule := rules.NewUnusedInterfaceOrGenericRule().(rules.PackageRule)
	if findings, err := rule.RunPackage(nil); err == nil || findings != nil {
		t.Fatalf("RunPackage(nil) = %#v, %v", findings, err)
	}
}

func runUnusedInterfaceOrGeneric(t *testing.T, files map[string]string) analysis.PackageResult {
	t.Helper()
	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "go.mod"), "module example.com/app\n\ngo 1.25.0\n")
	for name, content := range files {
		writeFixture(t, filepath.Join(root, filepath.FromSlash(name)), content)
	}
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
				"unused-interface-or-generic": rules.SeverityWarn,
			},
			SourceGoVersion: "go1.25",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"./..."},
			Tests: true,
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.LoadDiagnostics) != 0 || len(result.SourceProblems) != 0 {
		t.Fatalf(
			"unused-interface-or-generic load = diagnostics %#v, source problems %#v",
			result.LoadDiagnostics,
			result.SourceProblems,
		)
	}
	return result
}
