package analysis_test

import (
	"context"
	"fmt"
	"go/types"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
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

// TestRunPackagesNilabilityDoesNotDependOnWhichPackagesAreRoots checks
// that a linted package sees the same nilability facts of the packages it
// reaches whichever of them the run lists as roots: generated, imported
// by a package that is not a root, across a diamond, and with tests.
func TestRunPackagesNilabilityDoesNotDependOnWhichPackagesAreRoots(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	for path, contents := range
		map[string]string{
			"go.mod": "module example.com/m\n\ngo 1.26.0\n",
			"p/p.go": "// Code generated by fixture. DO NOT EDIT.\n\npackage p\n\ntype T struct{ F int }\n\nfunc Get(ok bool) *T {\n\tif ok {\n\t\treturn &T{}\n\t}\n\treturn nil\n}\n\nfunc Must() *T { return &T{} }\n",
			"d/d.go": "package d\n\nimport \"example.com/m/p\"\n\nfunc Wrap(ok bool) *p.T { return p.Get(ok) }\n\nfunc Sure() *p.T { return p.Must() }\n",
			// A non-nil result passes up the diamond only through facts.
			"b/b.go": "package b\n\nfunc Find(k string) *int {\n\tv := len(k)\n\treturn &v\n}\n",
			"c/c.go": "package c\n\nimport \"example.com/m/b\"\n\nfunc Look(k string) *int { return b.Find(k) }\n",
			"a/a.go": "package a\n\nimport \"example.com/m/c\"\n\nfunc Seek(k string) *int { return c.Look(k) }\n",
			"a/a_test.go": "package a\n\nimport \"testing\"\n\nfunc TestSeek(t *testing.T) { _ = Seek(\"x\") }\n",
			// An internal test that stores nil into g's variable changes
			// g's test variant only, never what r sees (DEVELOP-7124).
			"g/g.go": "package g\n\ntype Client struct{ N int }\n\nvar client = &Client{}\n\n// Shared is set to nil by the internal test too.\nvar Shared = &Client{}\n\nfunc Default() *Client { return client }\n",
			"s/s.go": "package s\n\nimport \"example.com/m/g\"\n\nfunc Get() *g.Client { return g.Shared }\n",
			"g/g_test.go": "package g\n\nimport \"testing\"\n\nfunc TestDefault(t *testing.T) {\n\tclient = nil\n\tShared = nil\n\t_ = Default()\n}\n",
			"r/r.go": "package r\n\nimport (\n\t\"example.com/m/a\"\n\t_ \"example.com/m/b\"\n\t\"example.com/m/d\"\n\t\"example.com/m/g\"\n\t\"example.com/m/s\"\n)\n\nfunc Run() { _, _, _, _, _ = d.Wrap(true), d.Sure(), a.Seek(\"x\"), g.Default(), s.Get() }\n",
		} {
		writeTypesFixture(t, filepath.Join(root, path), contents)
	}
	seen := func(tests bool, patterns ...string) map[string]string {
		t.Helper()
		var mutex sync.Mutex
		summaries := make(map[string]string)
		metadata := ssaMetadata("reached-nilability")
		metadata.RequiresEffectFacts = true
		metadata.RequiresNilabilityFacts = true
		rule := ssaRule{
			metadata: metadata,
			run: func(ctx *rules.SSAContext) ([]rules.Finding, error) {
				if ctx.Package().Path() != "example.com/m/r" ||
					ctx.Function().Name() != "Run" {
					return nil, nil
				}
				visited := make(map[*types.Package]bool)
				var visit func(*types.Package)
				visit = func(pkg *types.Package) {
					if visited[pkg] {
						return
					}
					visited[pkg] = true
					for _, imported := range pkg.Imports() {
						visit(imported)
					}
					if !strings.HasPrefix(pkg.Path(), "example.com/m/") ||
						pkg == ctx.Package() {
						return
					}
					for _, name := range pkg.Scope().Names() {
						function, ok := pkg.Scope().Lookup(
							name,
						).(*types.Func)
						if !ok {
							continue
						}
						summary, found := ctx.NilabilitySummary(function)
						mutex.Lock()
						summaries[function.FullName()] = fmt.Sprintf(
							"%v %+v",
							found,
							summary,
						)
						mutex.Unlock()
					}
				}
				visit(ctx.Package())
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
			analysis.PackageLoadOptions{Dir: root, Patterns: patterns, Tests: tests},
		);
			err != nil {
			t.Fatal(err)
		}
		return summaries
	}
	want := seen(false, "./r")
	if len(want) != 9 {
		t.Fatalf("Run reaches %d functions, want 9: %#v", len(want), want)
	}
	for _, name := range []string{"example.com/m/g.Default", "example.com/m/s.Get"} {
		if !strings.Contains(want[name], "State:non-nil") {
			t.Fatalf("%s is not non-nil: %s", name, want[name])
		}
	}
	if !strings.Contains(want["example.com/m/a.Seek"], "State:non-nil") {
		t.Fatalf("a.Seek does not see c.Look's fact: %s", want["example.com/m/a.Seek"])
	}
	for name, summary := range want {
		if !strings.HasPrefix(summary, "true ") {
			t.Fatalf("%s has no nilability fact: %s", name, summary)
		}
	}
	for name, run := range
		map[string]struct {
			tests bool
			roots []string
		}{
			"generated p as a root under a non-root importer": {
				roots: []string{"./r", "./p"},
			},
			"the diamond's middle as a root": {roots: []string{"./r", "./c"}},
			"every package as a root": {roots: []string{"./..."}},
			"every package as a root with tests": {
				tests: true,
				roots: []string{"./..."},
			},
		} {
		if got := seen(run.tests, run.roots...); !reflect.DeepEqual(got, want) {
			t.Errorf("%s:\n%#v\nwant\n%#v", name, got, want)
		}
	}
}

// TestRunPackagesExternalTestsReadRecompiledDependencyFacts checks that an
// external test reads the ordinary facts of a dependency recompiled for its
// test, whether the run lints only the tested package or every package
// (DEVELOP-7124).
func TestRunPackagesExternalTestsReadRecompiledDependencyFacts(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	for path, contents := range
		map[string]string{
			"go.mod": "module example.com/m\n\ngo 1.26.0\n",
			"p/p.go": "package p\n\ntype T struct{ F int }\n\nfunc Make() *T { return &T{} }\n",
			"p/p_internal_test.go": "package p\n\nimport \"testing\"\n\nfunc TestMake(t *testing.T) { _ = Make() }\n",
			// q imports p, so p's external test gets q recompiled for it.
			"q/q.go": "package q\n\nimport \"example.com/m/p\"\n\nfunc Wrap() *p.T { return p.Make() }\n",
			"p/p_test.go": "package p_test\n\nimport (\n\t\"testing\"\n\n\t\"example.com/m/q\"\n)\n\nfunc TestWrap(t *testing.T) { _ = q.Wrap() }\n",
		} {
		writeTypesFixture(t, filepath.Join(root, path), contents)
	}
	for _, patterns := range [][]string{{"./p"}, {"./..."}} {
		var mutex sync.Mutex
		var got string
		metadata := ssaMetadata("reached-nilability")
		metadata.RequiresEffectFacts = true
		metadata.RequiresNilabilityFacts = true
		rule := ssaRule{
			metadata: metadata,
			run: func(ctx *rules.SSAContext) ([]rules.Finding, error) {
				if ctx.Package().Path() != "example.com/m/p_test" ||
					ctx.Function().Name() != "TestWrap" {
					return nil, nil
				}
				for _, imported := range ctx.Package().Imports() {
					if imported.Path() == "example.com/m/q" {
						function := imported.Scope().Lookup(
							"Wrap",
						).(*types.Func)
						summary, found := ctx.NilabilitySummary(function)
						mutex.Lock()
						got = fmt.Sprintf("%v %+v", found, summary)
						mutex.Unlock()
					}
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
			analysis.PackageLoadOptions{Dir: root, Patterns: patterns, Tests: true},
		);
			err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(got, "true ") || !strings.Contains(got, "State:non-nil") {
			t.Errorf(
				"%v: the external test reads q.Wrap as %q, want its non-nil fact",
				patterns,
				got,
			)
		}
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

// TestRunSSAWithholdsBuildVariantFacts loads, for windows, dep as a root
// and dep only as an import. The importer reads neither the nilability
// nor the no-return fact of a dep function defined in dep_windows.go,
// while a caller of an unexported one in that file keeps both, and dep's
// unconstrained functions keep theirs everywhere.
func TestRunSSAWithholdsBuildVariantFacts(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	for path, contents := range
		map[string]string{
			"go.mod": "module example.com/project\n\ngo 1.26.0\n",
			"dep/dep.go": "package dep\n\ntype T struct{ F int }\n\n" +
				"func Shared() *T { return nil }\n\nfunc Stop() { panic(\"stop\") }\n",
			"dep/dep_windows.go": "package dep\n\n" +
				"func Get() *T { return nil }\n\nfunc Fail() { panic(\"fail\") }\n\n" +
				"func get() *T { return nil }\n\nfunc fail() { panic(\"fail\") }\n\n" +
				"func Local() int { return get().F }\n\nfunc Halt() { fail() }\n",
			"project.go": "package project\n\nimport \"example.com/project/dep\"\n\n" +
				"func shared() int { return dep.Shared().F }\n\n" +
				"func variant() int { return dep.Get().F }\n\n" +
				"func halt() { dep.Stop(); dep.Fail() }\n",
		} {
		writeTypesFixture(t, filepath.Join(root, path), contents)
	}
	for _, pattern := range []string{"./...", "."} {
		depRoot := pattern == "./..."
		sinks, noReturns := runBuildVariantNilability(
			t,
			root,
			pattern,
			"Stop",
			"Fail",
			"fail",
		)
		if sinks["shared"] != 1 || sinks["variant"] != 0 || depRoot && sinks["Local"] != 1 {
			t.Errorf(
				"%s: sinks = %v, want shared and, for a dep root, Local",
				pattern,
				sinks,
			)
		}
		// Only the rule tier, which analyzes dep as a root, keeps the
		// fact of fail inside dep.
		want := map[string]bool{"Stop": true, "Fail": false, "fail": depRoot}
		if !reflect.DeepEqual(noReturns, want) {
			t.Errorf("%s: no-returns = %v, want %v", pattern, noReturns, want)
		}
	}
}

// TestRunSSAWithholdsBuildVariantGlobals loads, for windows, dep as a
// root and dep only as an import. A dep variable whose only nil store is
// in dep_windows.go, in a function or a variable initializer's function
// literal, or which that file declares, reads as Unknown in dep's shared
// code and in the importer, while an unconstrained one keeps its state. A
// sentinel dep_windows.go declares keeps its non-nil state, so a check of
// the error it is assigned to still covers a value left nil beside it
// (DEVELOP-7462).
func TestRunSSAWithholdsBuildVariantGlobals(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	for path, contents := range
		map[string]string{
			"go.mod": "module example.com/project\n\ngo 1.26.0\n",
			"dep/dep.go": "package dep\n\ntype T struct{ F int }\n\nvar Default *T\n\nvar Kept *T\n\n" +
				"func ReadDefault() int { return Default.F }\n\n" +
				"func ReadDeclared() int { return Declared.F }\n\n" +
				"func ReadKept() int { return Kept.F }\n\nvar Literal *T\n\n" +
				"func ReadLiteral() int { return Literal.F }\n\n" +
				"type Failure struct{}\n\nfunc (Failure) Error() string { return \"\" }\n\n" +
				"func ReadFull(a bool) int {\n\tvar v *T\n\tvar err error\n" +
				"\tif a {\n\t\tv = &T{}\n\t} else {\n\t\terr = ErrFull\n\t}\n" +
				"\tif err != nil {\n\t\treturn 0\n\t}\n\treturn v.F\n}\n",
			"dep/dep_windows.go": "package dep\n\nfunc Reset() { Default = nil }\n\nvar Declared *T\n\n" +
				"var _ = func() bool { Literal = nil; return true }()\n\n" +
				"var ErrFull error = Failure{}\n",
			"project.go": "package project\n\nimport \"example.com/project/dep\"\n\n" +
				"func useDefault() int { return dep.Default.F }\n\n" +
				"func useLiteral() int { return dep.Literal.F }\n\n" +
				"func useFull(a bool) int {\n\tvar v *dep.T\n\tvar err error\n" +
				"\tif a {\n\t\tv = &dep.T{}\n\t} else {\n\t\terr = dep.ErrFull\n\t}\n" +
				"\tif err != nil {\n\t\treturn 0\n\t}\n\treturn v.F\n}\n\n" +
				"func useDeclared() int { return dep.Declared.F }\n\n" +
				"func useKept() int { return dep.Kept.F }\n",
		} {
		writeTypesFixture(t, filepath.Join(root, path), contents)
	}
	for _, pattern := range []string{"./...", "."} {
		depRoot := pattern == "./..."
		sinks, _ := runBuildVariantNilability(t, root, pattern)
		want := map[string]int{"useKept": 1}
		if depRoot {
			want["ReadKept"] = 1
		}
		for name, count := range sinks {
			if count != want[name] {
				t.Errorf(
					"%s: %s reports %d sinks, want %d",
					pattern,
					name,
					count,
					want[name],
				)
			}
		}
		if sinks["useKept"] != 1 {
			t.Errorf("%s: sinks = %v, want useKept", pattern, sinks)
		}
	}
}

// runBuildVariantNilability runs an SSA rule over the packages pattern
// selects and returns each function's sink count and whether each of
// dep's functions named never returns.
func runBuildVariantNilability(
	t *testing.T,
	root string,
	pattern string,
	named ...string,
) (map[string]int, map[string]bool) {
	t.Helper()
	loaded, err := analysis.LoadPackages(
		context.Background(),
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{pattern},
			Requirement: rules.RequireSSA,
			LoadEffectFacts: true,
			LoadNilabilityFacts: true,
			Env: append(os.Environ(), "GOOS=windows", "GOARCH=amd64", "CGO_ENABLED=0"),
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	var mutex sync.Mutex
	sinks := make(map[string]int)
	noReturns := make(map[string]bool)
	metadata := ssaMetadata("build-variant-nilability")
	metadata.RequiresEffectFacts = true
	metadata.RequiresNilabilityFacts = true
	rule := ssaRule{
		metadata: metadata,
		run: func(ctx *rules.SSAContext) ([]rules.Finding, error) {
			mutex.Lock()
			defer mutex.Unlock()
			sinks[ctx.Function().Name()] += len(ctx.Nilability().Sinks())
			scope := ctx.Package().Scope()
			if ctx.Package().Name() != "dep" {
				scope = ctx.Package().Imports()[0].Scope()
			}
			for _, function := range named {
				noReturns[function] = ctx.NoReturn(
					scope.Lookup(function).(*types.Func),
				)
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
	return sinks, noReturns
}
