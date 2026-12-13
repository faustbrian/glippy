package analysis_test

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"

	pkgfactanalyzer "golang.org/x/tools/go/analysis/passes/pkgfact"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/cache"
	"github.com/faustbrian/glippy/internal/rules"
)

// TestRunPackagesGivesATestRecompiledDependencyItsTestBuildFacts checks the
// in-process scheduler against go vet. Root p has an internal test file,
// and its external test imports helper, which imports p. go vet analyzes
// helper recompiled for p's test, so helper's package facts include those of
// p's internal test file: go vet reports h="helper" p="root" t="test".
// helper also uses image/color and text/tabwriter, which no root imports,
// so their types come to the check through helper's export data.
func TestRunPackagesGivesATestRecompiledDependencyItsTestBuildFacts(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	for path, contents := range
		map[string]string{
			"go.mod": "module example.com/order\n\ngo 1.26.0\n",
			"p/p.go": "package p\n\nconst _p_ = \"root\"\n",
			"p/p_internal_test.go": "package p\n\nconst _t_ = \"test\"\n",
			"helper/helper.go": "package helper\n\nimport (\n\t_ \"example.com/order/p\"\n\t\"image/color\"\n\t\"text/tabwriter\"\n)\n\nconst _h_ = \"helper\"\n\nfunc f() { _ = color.Black; _ = tabwriter.Debug }\n",
			"p/p_test.go": "package p_test\n\nimport _ \"example.com/order/helper\"\n",
		} {
		writeTypesFixture(t, filepath.Join(root, path), contents)
	}
	options := adapterOptions("test-recompiled-dependency")
	options.Metadata.Requirement = rules.RequireTypes
	options.ReadOnlyAudited = true
	adapted, err := analysis.AdaptAnalyzer(pkgfactanalyzer.Analyzer, options)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := rules.NewRegistry(adapted)
	if err != nil {
		t.Fatal(err)
	}
	result, err := analysis.RunPackages(
		context.Background(),
		registry,
		analysis.RunOptions{Preset: rules.PresetCorrectness},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"./p"},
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
	var messages []string
	for _, file := range result.Files {
		if filepath.Base(file.Path) != "p_test.go" {
			continue
		}
		for _, diagnostic := range file.Diagnostics {
			messages = append(messages, diagnostic.Message)
		}
	}
	if len(messages) != 1 || messages[0] != `h="helper" p="root" t="test"` {
		t.Fatalf(
			"p_test's import of helper = %q, want helper's test-build package facts",
			messages,
		)
	}
}

// TestRunPackagesKeepsTestBuildFactsInTheTest checks that the test-build
// facts of a recompiled dependency reach only the test: q imports helper
// outside any test, and sees helper's ordinary facts, as go vet reports.
func TestRunPackagesKeepsTestBuildFactsInTheTest(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	for path, contents := range
		map[string]string{
			"go.mod": "module example.com/order\n\ngo 1.26.0\n",
			"p/p.go": "package p\n\nconst _p_ = \"root\"\n",
			"p/p_internal_test.go": "package p\n\nconst _t_ = \"test\"\n",
			"helper/helper.go": "package helper\n\nimport _ \"example.com/order/p\"\n\nconst _h_ = \"helper\"\n",
			"p/p_test.go": "package p_test\n\nimport _ \"example.com/order/helper\"\n",
			"q/q.go": "package q\n\nimport _ \"example.com/order/helper\"\n",
		} {
		writeTypesFixture(t, filepath.Join(root, path), contents)
	}
	options := adapterOptions("test-recompiled-dependency")
	options.Metadata.Requirement = rules.RequireTypes
	options.ReadOnlyAudited = true
	adapted, err := analysis.AdaptAnalyzer(pkgfactanalyzer.Analyzer, options)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := rules.NewRegistry(adapted)
	if err != nil {
		t.Fatal(err)
	}
	result, err := analysis.RunPackages(
		context.Background(),
		registry,
		analysis.RunOptions{Preset: rules.PresetCorrectness},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"./..."},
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
	want := map[string]string{
		"p_test.go": `h="helper" p="root" t="test"`,
		"q.go": `h="helper" p="root"`,
	}
	for _, file := range result.Files {
		expected, found := want[filepath.Base(file.Path)]
		if !found {
			continue
		}
		delete(want, filepath.Base(file.Path))
		if len(file.Diagnostics) != 1 || file.Diagnostics[0].Message != expected {
			t.Errorf(
				"%s diagnostics = %#v, want %q",
				file.Path,
				file.Diagnostics,
				expected,
			)
		}
	}
	if len(want) != 0 {
		t.Errorf("no result for %v", want)
	}
}

// TestRunPackagesGivesRecompiledFactsForFilePatternsAndCachedRuns covers the
// recompiled helper when only p's external test file is requested, which
// makes p's test variant recompiled too and an import only helper has an
// incomplete stub in the load, and across two cached runs, whose
// second restores helper's test-build entry apart from the ordinary one.
func TestRunPackagesGivesRecompiledFactsForFilePatternsAndCachedRuns(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	for path, contents := range
		map[string]string{
			"go.mod": "module example.com/order\n\ngo 1.26.0\n",
			"p/p.go": "package p\n\nconst _p_ = \"root\"\n",
			"p/p_internal_test.go": "package p\n\nconst _t_ = \"test\"\n",
			"helper/helper.go": "package helper\n\nimport _ \"example.com/order/p\"\n\nconst _h_ = \"helper\"\n",
			"p/p_test.go": "package p_test\n\nimport _ \"example.com/order/helper\"\n",
			"q/q.go": "package q\n\nimport _ \"example.com/order/helper\"\n",
		} {
		writeTypesFixture(t, filepath.Join(root, path), contents)
	}
	options := adapterOptions("test-recompiled-dependency")
	options.Metadata.Requirement = rules.RequireTypes
	options.ReadOnlyAudited = true
	adapted, err := analysis.AdaptAnalyzer(pkgfactanalyzer.Analyzer, options)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := rules.NewRegistry(adapted)
	if err != nil {
		t.Fatal(err)
	}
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
	run := func(pattern string, cached bool) ([]string, analysis.StatisticsSnapshot) {
		t.Helper()
		statistics := analysis.NewStatistics()
		runOptions := analysis.RunOptions{
			Preset: rules.PresetCorrectness,
			Statistics: statistics,
		}
		if cached {
			runOptions.Cache = &analysis.PackageCacheOptions{
				Store: store,
				ToolVersion: "v0.1.0",
				BuildGoVersion: "go1.27",
				SourceGoVersion: "1.26",
				Configuration: cache.DigestOf([]byte("configuration")),
				FormatterMode: "glippy-v1",
			}
		}
		result, err := analysis.RunPackages(
			context.Background(),
			registry,
			runOptions,
			analysis.PackageLoadOptions{
				Dir: root,
				Patterns: []string{pattern},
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
		var messages []string
		for _, file := range result.Files {
			for _, diagnostic := range file.Diagnostics {
				messages = append(
					messages,
					filepath.Base(file.Path) + ": " + diagnostic.Message,
				)
			}
		}
		return messages, statistics.Snapshot()
	}
	testBuild := `p_test.go: h="helper" p="root" t="test"`
	want := []string{`helper.go: p="root"`, testBuild, `q.go: h="helper" p="root"`}
	for round := 1; round <= 2; round++ {
		got, statistics := run("./...", true)
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Errorf("cached run %d = %q, want %q", round, got, want)
		}
		// The second run restores every package's entry, helper's test
		// build included, and analyzes nothing again.
		if round == 2 && (statistics.Cache.Misses != 0 || statistics.Cache.Hits == 0) {
			t.Errorf("cached run 2 statistics = %#v, want only hits", statistics.Cache)
		}
	}
	// helper now imports a package no root imports, which the file= load
	// holds only as an incomplete stub until its export data completes it.
	writeTypesFixture(
		t,
		filepath.Join(root, "helper", "helper.go"),
		"package helper\n\nimport (\n\t_ \"example.com/order/p\"\n\t\"text/tabwriter\"\n)\n\n" +
			"const _h_ = \"helper\"\n\nvar _ = tabwriter.NewWriter\n",
	)
	if got, _ := run("file=" + filepath.Join(root, "p", "p_test.go"), false);
		!slices.Contains(got, testBuild) {
		t.Errorf("file= pattern = %q, want %q", got, testBuild)
	}
}
