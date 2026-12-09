package analysis_test

import (
	"sync/atomic"
	"context"
	"go/types"
	"path/filepath"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/contracts"
	"github.com/faustbrian/glippy/internal/nilability"
	"github.com/faustbrian/glippy/internal/rules"
)

const nilabilityDependencySource = `package dep

type T struct{ F int }

func Get(ok bool) *T {
	if ok {
		return &T{}
	}
	return nil
}

func Load() (*T, error) { return &T{}, nil }

func Must(t *T) int { return t.F }

func hidden() *T { return nil }
`

const nilabilityRootSource = `package project

import "example.com/project/dep"

func inspect() int { return dep.Get(false).F }

func checked() int {
	t, err := dep.Load()
	if err != nil {
		return 0
	}
	return t.F + dep.Must(nil)
}
`

func writeNilabilityFixture(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	writeTypesFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/project\n\ngo 1.26.0\n",
	)
	writeTypesFixture(t, filepath.Join(root, "dep", "dep.go"), nilabilityDependencySource)
	writeTypesFixture(t, filepath.Join(root, "project.go"), nilabilityRootSource)
	return root
}

// TestRunSSAExposesNilability checks that the SSA rule context reaches the
// nilability analysis of its function and the summaries of a selected-module
// dependency, computed at load time.
func TestRunSSAExposesNilability(t *testing.T) {
	t.Parallel()

	loaded, err := analysis.LoadPackages(
		context.Background(),
		analysis.PackageLoadOptions{
			Dir: writeNilabilityFixture(t),
			Patterns: []string{"."},
			Requirement: rules.RequireSSA,
			LoadEffectFacts: true,
			LoadNilabilityFacts: true,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	sinks := make(map[string][]nilability.SinkKind)
	summaries := make(map[string]nilability.ResultState)
	metadata := ssaMetadata("package-nilability")
	metadata.RequiresEffectFacts = true
	metadata.RequiresNilabilityFacts = true
	rule := ssaRule{
		metadata: metadata,
		run: func(ctx *rules.SSAContext) ([]rules.Finding, error) {
			name := ctx.Function().Name()
			for _, sink := range ctx.Nilability().Sinks() {
				sinks[name] = append(sinks[name], sink.Kind)
			}
			if ctx.Nilability() != ctx.Nilability() {
				t.Error("the analysis of one function was computed twice")
			}
			dep := ctx.Package().Imports()[0]
			for _, function := range []string{"Get", "Load", "Must"} {
				object := dep.Scope().Lookup(function).(*types.Func)
				summary, found := ctx.NilabilitySummary(object)
				if !found {
					t.Errorf("no summary for dep.%s", function)
					continue
				}
				if len(summary.Results) > 0 {
					summaries[function] = summary.Results[0].State
				}
			}
			return nil, nil
		},
	}
	registry, err := rules.NewRegistry(rule)
	if err != nil {
		t.Fatal(err)
	}
	selection, err := registry.Resolve(rules.PresetCorrectness, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := analysis.RunSSA(context.Background(), loaded, registry, selection);
		err != nil {
		t.Fatal(err)
	}
	if summaries["Get"] != nilability.ResultMayNil ||
		summaries["Load"] != nilability.ResultNonNil {
		t.Errorf("dependency summaries = %v", summaries)
	}
	if len(sinks["inspect"]) != 1 || sinks["inspect"][0] != nilability.SinkFieldAddr {
		t.Errorf("inspect sinks = %v", sinks["inspect"])
	}
	if len(sinks["checked"]) != 1 || sinks["checked"][0] != nilability.SinkDemandedParam {
		t.Errorf("checked sinks = %v", sinks["checked"])
	}
}

func TestLoadPackagesRejectsNilabilityWithoutEffects(t *testing.T) {
	t.Parallel()

	_, err := analysis.LoadPackages(
		context.Background(),
		analysis.PackageLoadOptions{
			Dir: t.TempDir(),
			Patterns: []string{"."},
			Requirement: rules.RequireSSA,
			LoadNilabilityFacts: true,
		},
	)
	if err == nil || err.Error() != "nilability facts require effect facts" {
		t.Fatalf("LoadPackages() error = %v", err)
	}
}

// TestRunSSASummarizesLintedPackagesForEachOther checks that a linted
// package reads another linted package's summary, not only a dependency's.
func TestRunSSASummarizesLintedPackagesForEachOther(t *testing.T) {
	t.Parallel()

	root := writeNilabilityFixture(t)
	writeTypesFixture(
		t,
		filepath.Join(root, "user", "user.go"),
		"package user\n\nimport \"example.com/project/dep\"\n\nfunc Use() int { return dep.Get(false).F }\n",
	)
	loaded, err := analysis.LoadPackages(
		context.Background(),
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"./..."},
			Requirement: rules.RequireSSA,
			LoadEffectFacts: true,
			LoadNilabilityFacts: true,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	reported := 0
	metadata := ssaMetadata("linted-nilability")
	metadata.RequiresEffectFacts = true
	metadata.RequiresNilabilityFacts = true
	rule := ssaRule{
		metadata: metadata,
		run: func(ctx *rules.SSAContext) ([]rules.Finding, error) {
			if ctx.Function().Name() == "Use" {
				reported += len(ctx.Nilability().Sinks())
			}
			return nil, nil
		},
	}
	registry, err := rules.NewRegistry(rule)
	if err != nil {
		t.Fatal(err)
	}
	selection, err := registry.Resolve(rules.PresetCorrectness, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := analysis.RunSSA(context.Background(), loaded, registry, selection);
		err != nil {
		t.Fatal(err)
	}
	if reported != 1 {
		t.Errorf(
			"Use reports %d sinks for a nil result of another linted package, want 1",
			reported,
		)
	}
}

// TestRunPackagesSummarizesLintedPackagesForEachOther checks the command
// line path, where the linted packages' nilability facts come from their
// own effect layer instead of the rule tier.
func TestRunPackagesSummarizesLintedPackagesForEachOther(t *testing.T) {
	t.Parallel()

	root := writeNilabilityFixture(t)
	writeTypesFixture(
		t,
		filepath.Join(root, "user", "user.go"),
		"package user\n\nimport \"example.com/project/dep\"\n\nfunc Use() int { return dep.Get(false).F }\n",
	)
	var reported atomic.Int64
	metadata := ssaMetadata("linted-nilability")
	metadata.RequiresEffectFacts = true
	metadata.RequiresNilabilityFacts = true
	rule := ssaRule{
		metadata: metadata,
		run: func(ctx *rules.SSAContext) ([]rules.Finding, error) {
			if ctx.Function().Name() == "Use" {
				reported.Add(int64(len(ctx.Nilability().Sinks())))
			}
			return nil, nil
		},
	}
	registry, err := rules.NewRegistry(rule)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := analysis.RunPackages(
		context.Background(),
		registry,
		analysis.RunOptions{Preset: rules.PresetCorrectness},
		analysis.PackageLoadOptions{Dir: root, Patterns: []string{"./..."}},
	);
		err != nil {
		t.Fatal(err)
	}
	if got := reported.Load(); got != 1 {
		t.Errorf(
			"Use reports %d sinks for a nil result of another linted package, want 1",
			got,
		)
	}
}

// TestLintedSummariesSeeLintedNoReturnHelpers checks that a linted package's
// summary sees a no-return helper of its own, as the rule tier does.
func TestLintedSummariesSeeLintedNoReturnHelpers(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeTypesFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/project\n\ngo 1.26.0\n",
	)
	writeTypesFixture(
		t,
		filepath.Join(root, "a", "a.go"),
		"package a\n\nimport \"os\"\n\ntype T struct{ F int }\n\nvar m map[string]*T\n\nfunc fail() { os.Exit(1) }\n\nfunc MustGet(k string) *T {\n\tt := m[k]\n\tif t == nil {\n\t\tfail()\n\t}\n\treturn t\n}\n",
	)
	writeTypesFixture(
		t,
		filepath.Join(root, "b", "b.go"),
		"package b\n\nimport \"example.com/project/a\"\n\nfunc Use() int { return a.MustGet(\"x\").F }\n",
	)
	loaded, err := analysis.LoadPackages(
		context.Background(),
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"./..."},
			Requirement: rules.RequireSSA,
			LoadEffectFacts: true,
			LoadNilabilityFacts: true,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	reported := -1
	metadata := ssaMetadata("linted-no-return")
	metadata.RequiresEffectFacts = true
	metadata.RequiresNilabilityFacts = true
	rule := ssaRule{
		metadata: metadata,
		run: func(ctx *rules.SSAContext) ([]rules.Finding, error) {
			if ctx.Function().Name() == "Use" {
				reported = len(ctx.Nilability().Sinks())
			}
			return nil, nil
		},
	}
	registry, err := rules.NewRegistry(rule)
	if err != nil {
		t.Fatal(err)
	}
	selection, err := registry.Resolve(rules.PresetCorrectness, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := analysis.RunSSA(context.Background(), loaded, registry, selection);
		err != nil {
		t.Fatal(err)
	}
	if reported != 0 {
		t.Errorf(
			"Use reports %d sinks for a result checked before a linted no-return helper",
			reported,
		)
	}
}

// TestRunSSAAppliesModelsAndContracts checks that the standard-library
// models and the project contracts take precedence in the SSA context.
func TestRunSSAAppliesModelsAndContracts(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeTypesFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/project\n\ngo 1.26.0\n",
	)
	writeTypesFixture(
		t,
		filepath.Join(root, "dep", "dep.go"),
		"package dep\n\ntype T struct{ F int }\n\nfunc Fresh() *T { return &T{} }\n",
	)
	writeTypesFixture(
		t,
		filepath.Join(root, "project.go"),
		`package project

import (
	"errors"
	"fmt"
	"net/url"

	"example.com/project/dep"
)

func joined() string { return errors.Join(nil, nil).Error() }

func joinedNonNil(fail bool) string {
	var other error
	if fail {
		other = errors.New("failed")
	}
	return errors.Join(fmt.Errorf("wrapped: %w", other), other).Error()
}

func parsed() string {
	u, err := url.Parse("x")
	if err != nil {
		return ""
	}
	return u.Path
}

func declared() int { return dep.Fresh().F }
`,
	)
	set, err := contracts.ParseFiles(
		[]contracts.File{
			{
				Path: "contracts.toml",
				Bytes: []byte(
					"version = 1\n[[functions]]\nsymbol = \"example.com/project/dep.Fresh\"\nnil-results = [{ result = 0, state = \"may-nil\" }]\n",
				),
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	loaded, err := analysis.LoadPackages(
		context.Background(),
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			Requirement: rules.RequireSSA,
			LoadEffectFacts: true,
			LoadNilabilityFacts: true,
			Contracts: set,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	sinks := make(map[string]int)
	metadata := ssaMetadata("models-nilability")
	metadata.RequiresEffectFacts = true
	metadata.RequiresNilabilityFacts = true
	rule := ssaRule{
		metadata: metadata,
		run: func(ctx *rules.SSAContext) ([]rules.Finding, error) {
			sinks[ctx.Function().Name()] = len(ctx.Nilability().Sinks())
			return nil, nil
		},
	}
	registry, err := rules.NewRegistry(rule)
	if err != nil {
		t.Fatal(err)
	}
	selection, err := registry.Resolve(rules.PresetCorrectness, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := analysis.RunSSA(context.Background(), loaded, registry, selection);
		err != nil {
		t.Fatal(err)
	}
	want := map[string]int{"joined": 1, "joinedNonNil": 0, "parsed": 0, "declared": 1}
	for name, count := range want {
		if sinks[name] != count {
			t.Errorf(
				"%s has %d sinks, want %d (all: %v)",
				name,
				sinks[name],
				count,
				sinks,
			)
		}
	}
}

// TestRunSSAOrdersLintedPackagesByImports checks that a linted package that
// sorts before the package it imports still reads that package's summary.
func TestRunSSAOrdersLintedPackagesByImports(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeTypesFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/project\n\ngo 1.26.0\n",
	)
	writeTypesFixture(
		t,
		filepath.Join(root, "zdep", "zdep.go"),
		"package zdep\n\ntype T struct{ F int }\n\nfunc Get() *T { return nil }\n",
	)
	writeTypesFixture(
		t,
		filepath.Join(root, "auser", "auser.go"),
		"package auser\n\nimport \"example.com/project/zdep\"\n\nfunc Use() int { return zdep.Get().F }\n",
	)
	loaded, err := analysis.LoadPackages(
		context.Background(),
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"./..."},
			Requirement: rules.RequireSSA,
			LoadEffectFacts: true,
			LoadNilabilityFacts: true,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	reported := -1
	metadata := ssaMetadata("ordered-nilability")
	metadata.RequiresEffectFacts = true
	metadata.RequiresNilabilityFacts = true
	rule := ssaRule{
		metadata: metadata,
		run: func(ctx *rules.SSAContext) ([]rules.Finding, error) {
			if ctx.Function().Name() == "Use" {
				reported = len(ctx.Nilability().Sinks())
			}
			return nil, nil
		},
	}
	registry, err := rules.NewRegistry(rule)
	if err != nil {
		t.Fatal(err)
	}
	selection, err := registry.Resolve(rules.PresetCorrectness, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := analysis.RunSSA(context.Background(), loaded, registry, selection);
		err != nil {
		t.Fatal(err)
	}
	if reported != 1 {
		t.Errorf(
			"Use reports %d sinks for a nil result of a package it imports, want 1",
			reported,
		)
	}
}

// TestRunSSAOrdersThroughUnlintedPackages checks the import order follows a
// path through a package the rule tier does not analyze, here a package of
// generated code only.
func TestRunSSAOrdersThroughUnlintedPackages(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeTypesFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/project\n\ngo 1.26.0\n",
	)
	writeTypesFixture(
		t,
		filepath.Join(root, "zdep", "zdep.go"),
		"package zdep\n\ntype T struct{ F int }\n\nfunc (*T) Next() *T { return nil }\n",
	)
	writeTypesFixture(
		t,
		filepath.Join(root, "mid", "mid.go"),
		"// Code generated by hand. DO NOT EDIT.\n\npackage mid\n\nimport \"example.com/project/zdep\"\n\nfunc New() *zdep.T { return &zdep.T{} }\n",
	)
	writeTypesFixture(
		t,
		filepath.Join(root, "auser", "auser.go"),
		"package auser\n\nimport \"example.com/project/mid\"\n\nfunc Use() int { return mid.New().Next().F }\n",
	)
	loaded, err := analysis.LoadPackages(
		context.Background(),
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"./..."},
			Requirement: rules.RequireSSA,
			LoadEffectFacts: true,
			LoadNilabilityFacts: true,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	reported := -1
	metadata := ssaMetadata("ordered-through-generated")
	metadata.RequiresEffectFacts = true
	metadata.RequiresNilabilityFacts = true
	rule := ssaRule{
		metadata: metadata,
		run: func(ctx *rules.SSAContext) ([]rules.Finding, error) {
			if ctx.Function().Name() == "Use" {
				reported = len(ctx.Nilability().Sinks())
			}
			return nil, nil
		},
	}
	registry, err := rules.NewRegistry(rule)
	if err != nil {
		t.Fatal(err)
	}
	selection, err := registry.Resolve(rules.PresetCorrectness, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := analysis.RunSSA(context.Background(), loaded, registry, selection);
		err != nil {
		t.Fatal(err)
	}
	if reported != 1 {
		t.Errorf(
			"Use reports %d sinks for a nil result reached through a generated package, want 1",
			reported,
		)
	}
}

// TestRunSSAOrdersThroughTestCopies checks that an external test package
// that imports a helper recompiled for the test reads the helper's summary.
// The recompiled copy is not linted, so its facts come from the load's
// dependency layers rather than from the linted helper.
func TestRunSSAOrdersThroughTestCopies(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeTypesFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/project\n\ngo 1.26.0\n",
	)
	writeTypesFixture(
		t,
		filepath.Join(root, "store", "store.go"),
		"package store\n\ntype T struct{ F int }\n",
	)
	writeTypesFixture(
		t,
		filepath.Join(root, "store", "store_test.go"),
		"package store_test\n\nimport (\n\t\"testing\"\n\n\t\"example.com/project/storetest\"\n)\n\nfunc use() int { return storetest.New().F }\n\nfunc TestUse(t *testing.T) { _ = use }\n",
	)
	writeTypesFixture(
		t,
		filepath.Join(root, "storetest", "storetest.go"),
		"package storetest\n\nimport \"example.com/project/store\"\n\nfunc New() *store.T { return nil }\n",
	)
	loaded, err := analysis.LoadPackages(
		context.Background(),
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"./..."},
			Requirement: rules.RequireSSA,
			Tests: true,
			LoadEffectFacts: true,
			LoadNilabilityFacts: true,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	reported := -1
	metadata := ssaMetadata("ordered-through-test-copies")
	metadata.RequiresEffectFacts = true
	metadata.RequiresNilabilityFacts = true
	rule := ssaRule{
		metadata: metadata,
		run: func(ctx *rules.SSAContext) ([]rules.Finding, error) {
			if ctx.Function().Name() == "use" {
				reported = len(ctx.Nilability().Sinks())
			}
			return nil, nil
		},
	}
	registry, err := rules.NewRegistry(rule)
	if err != nil {
		t.Fatal(err)
	}
	selection, err := registry.Resolve(rules.PresetCorrectness, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := analysis.RunSSA(context.Background(), loaded, registry, selection);
		err != nil {
		t.Fatal(err)
	}
	if reported != 1 {
		t.Errorf("use reports %d sinks for a nil result of a test helper, want 1", reported)
	}
}
