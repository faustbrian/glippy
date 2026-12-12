package analysis_test

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	goanalysis "golang.org/x/tools/go/analysis"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/cache"
	"github.com/faustbrian/glippy/internal/rules"
)

// TestRunPackagesRunsExternalFactRuleInProcessWhenGoVetIsIncomplete covers a
// load where one package imports a module that is missing, as while
// editing: go vet then vets nothing, so the rule runs in process, skips the
// ill-typed packages and still reports the healthy one.
func TestRunPackagesRunsExternalFactRuleInProcessWhenGoVetIsIncomplete(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeTypesFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/incomplete\n\ngo 1.26.0\n",
	)
	writeTypesFixture(
		t,
		filepath.Join(root, "broken", "broken.go"),
		"package broken\n\nimport _ \"example.com/missing/pkg\"\n",
	)
	writeTypesFixture(
		t,
		filepath.Join(root, "healthy", "healthy.go"),
		"package healthy\n\nfunc run() {}\n",
	)
	// go vet vets only the test variant of a package whose test file
	// fails; its own files still keep their findings.
	writeTypesFixture(
		t,
		filepath.Join(root, "tested", "tested.go"),
		"package tested\n\nfunc run() {}\n",
	)
	writeTypesFixture(
		t,
		filepath.Join(root, "tested", "tested_test.go"),
		"package tested\n\nvar _ int = \"text\"\n",
	)
	_ = assertIncompleteVetFallsBackInProcess(
		t,
		root,
		nil,
		[]string{"healthy.go: in-process finding", "tested.go: in-process finding"},
		"./...",
	)
}

// TestRunPackagesSkipsIllTypedCachedDependencyInProcess covers the same
// fallback with the dependency fact cache on and a dependency, not a root,
// whose function body has a type error: the metadata listing does not
// type-check, so the dependency is keyed, yet the in-process pass skips it
// and must not try to store facts it never produced.
func TestRunPackagesSkipsIllTypedCachedDependencyInProcess(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeTypesFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/incomplete\n\ngo 1.26.0\n",
	)
	writeTypesFixture(
		t,
		filepath.Join(root, "lib", "lib.go"),
		"package lib\n\nfunc F() {\n\tvar x int = \"text\"\n\t_ = x\n}\n",
	)
	writeTypesFixture(
		t,
		filepath.Join(root, "app", "app.go"),
		"package app\n\nimport _ \"example.com/incomplete/lib\"\n",
	)
	writeTypesFixture(
		t,
		filepath.Join(root, "healthy", "healthy.go"),
		"package healthy\n\nfunc run() {}\n",
	)
	backdate(t, root)
	store, err := cache.Open(filepath.Join(t.TempDir(), "cache"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(
		func() {
			if err := store.Close(); err != nil {
				t.Error(err)
			}
		},
	)
	run := func() analysis.StatisticsCache {
		t.Helper()
		return assertIncompleteVetFallsBackInProcess(
			t,
			root,
			packageAnalyzerCacheOptions(store),
			[]string{"healthy.go: in-process finding"},
			"./app",
			"./healthy",
		)
	}
	keyed := run()
	// A source edited just now is too recent to key, so lib is not looked
	// up; the keyed run must have looked it up, or this test no longer
	// covers a keyed ill-typed dependency.
	now := time.Now()
	if err := os.Chtimes(filepath.Join(root, "lib", "lib.go"), now, now); err != nil {
		t.Fatal(err)
	}
	if unkeyed := run(); keyed.Lookups <= unkeyed.Lookups {
		t.Fatalf(
			"cache lookups with lib keyed = %d, with lib too recent to key = %d; lib was never keyed",
			keyed.Lookups,
			unkeyed.Lookups,
		)
	}
}

func assertIncompleteVetFallsBackInProcess(
	t *testing.T,
	root string,
	cacheOptions *analysis.PackageCacheOptions,
	want []string,
	patterns ...string,
) analysis.StatisticsCache {
	t.Helper()
	analyzer := &goanalysis.Analyzer{
		Name: "externalfacts",
		Doc: "runs through an exact external fact driver",
		Run: func(pass *goanalysis.Pass) (any, error) {
			if pass.Pkg.Path() == "example.com/incomplete/healthy" ||
				pass.Pkg.Path() == "example.com/incomplete/tested" {
				pass.ReportRangef(pass.Files[0].Name, "in-process finding")
			}
			return nil, nil
		},
		FactTypes: []goanalysis.Fact{new(adapterFact)},
	}
	options := adapterOptions("external-package-facts")
	options.Metadata.Requirement = rules.RequireTypes
	options.ReadOnlyAudited = true
	options.ExternalFactExecution = &analysis.AnalyzerExternalFactExecution{
		Identity: "externalfacts-v1",
		Analyzer: "externalfacts",
		Audited: true,
	}
	adapted, err := analysis.AdaptAnalyzer(analyzer, options)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := rules.NewRegistry(adapted)
	if err != nil {
		t.Fatal(err)
	}
	requests := 0
	runner := packageFactAnalyzerRunnerFunc(
		func(
			_ context.Context,
			request analysis.PackageFactAnalyzerRequest,
		) ([]analysis.PackageFactAnalyzerDiagnostic, error) {
			requests++
			if !request.PackageErrors {
				t.Fatal("the request does not report the load's package errors")
			}
			return nil, analysis.ErrPackageFactAnalyzerIncomplete
		},
	)
	statistics := analysis.NewStatistics()
	result, err := analysis.RunPackages(
		analysis.WithPackageFactAnalyzerRunner(context.Background(), runner),
		registry,
		analysis.RunOptions{
			Preset: rules.PresetCorrectness,
			Cache: cacheOptions,
			Statistics: statistics,
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: patterns,
			Tests: true,
			ModuleMode: analysis.ModuleReadonly,
			Env: append(os.Environ(), "CGO_ENABLED=0", "GOENV=off"),
			GOOS: runtime.GOOS,
			GOARCH: runtime.GOARCH,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if requests != 1 {
		t.Fatalf("external runner requests = %d, want 1", requests)
	}
	if len(result.LoadDiagnostics) == 0 {
		t.Fatal("the broken package produced no load diagnostic")
	}
	var found []string
	for _, file := range result.Files {
		for _, diagnostic := range file.Diagnostics {
			if diagnostic.RuleID == "external-package-facts" {
				found = append(
					found,
					filepath.Base(file.Path) + ": " + diagnostic.Message,
				)
			}
		}
	}
	slices.Sort(found)
	found = slices.Compact(found)
	if !slices.Equal(found, want) {
		t.Fatalf(
			"findings = %s, want %s",
			strings.Join(found, "; "),
			strings.Join(want, "; "),
		)
	}
	return statistics.Snapshot().Cache
}
