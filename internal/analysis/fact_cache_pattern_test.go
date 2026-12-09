package analysis_test

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"sync"
	"testing"

	goanalysis "golang.org/x/tools/go/analysis"
	pkgfactanalyzer "golang.org/x/tools/go/analysis/passes/pkgfact"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/cache"
	"github.com/faustbrian/glippy/internal/rules"
)

// TestRunPackagesKeepsDependencyFactsAcrossNarrowerPatterns covers a run of
// one root after a run of every root: the dependencies the narrower run
// still imports restore their facts, though its graph holds fewer modules.
func TestRunPackagesKeepsDependencyFactsAcrossNarrowerPatterns(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	for path, contents := range
		map[string]string{
			"go.mod": "module example.com/app\n\ngo 1.26.0\n\nrequire (\n\texample.com/one v0.0.0\n\texample.com/two v0.0.0\n)\n\nreplace (\n\texample.com/one => ./one\n\texample.com/two => ./two\n)\n",
			"one/go.mod": "module example.com/one\n\ngo 1.26.0\n",
			"one/one.go": "package one\nconst _greeting_ = \"one\"\n",
			"two/go.mod": "module example.com/two\n\ngo 1.26.0\n",
			"two/two.go": "package two\nconst _greeting_ = \"two\"\n",
			"a/a.go": "package a\nimport _ \"example.com/one\"\n",
			"b/b.go": "package b\nimport _ \"example.com/two\"\n",
		} {
		writeTypesFixture(t, filepath.Join(root, path), contents)
	}
	backdate(t, root)
	var mu sync.Mutex
	analyzed := map[string]int{}
	upstream := *pkgfactanalyzer.Analyzer
	run := upstream.Run
	upstream.Run = func(pass *goanalysis.Pass) (any, error) {
		mu.Lock()
		analyzed[pass.Pkg.Path()]++
		mu.Unlock()
		return run(pass)
	}
	options := adapterOptions("pattern-facts")
	options.Metadata.Requirement = rules.RequireTypes
	options.ReadOnlyAudited = true
	adapted, err := analysis.AdaptAnalyzer(&upstream, options)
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
	lint := func(pattern string, cached ...bool) analysis.PackageResult {
		t.Helper()
		runOptions := analysis.RunOptions{Preset: rules.PresetCorrectness}
		if len(cached) == 0 {
			runOptions.Cache = packageAnalyzerCacheOptions(store)
		}
		result, err := analysis.RunPackages(
			context.Background(),
			registry,
			runOptions,
			analysis.PackageLoadOptions{
				Dir: root,
				Patterns: []string{pattern},
				ModuleMode: analysis.ModuleReadonly,
				Env: append(os.Environ(), "CGO_ENABLED=0", "GOENV=off"),
				GOOS: runtime.GOOS,
				GOARCH: runtime.GOARCH,
			},
		)
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	lint("./...")
	if analyzed["example.com/one"] != 1 {
		t.Fatalf("the full run analyzed one %d times, want 1", analyzed["example.com/one"])
	}
	restored := lint("./a")
	if analyzed["example.com/one"] != 1 {
		t.Fatalf("the narrower run analyzed one again: %v", analyzed)
	}
	if uncached := lint("./a", false); !reflect.DeepEqual(restored.Files, uncached.Files) {
		t.Fatalf(
			"restored facts changed the findings:\n%#v\n%#v",
			restored.Files,
			uncached.Files,
		)
	}
	// The dependency's own go.mod is still part of its key.
	writeTypesFixture(
		t,
		filepath.Join(root, "one", "go.mod"),
		"module example.com/one\n\ngo 1.26.0\n\n// edited\n",
	)
	backdate(t, root)
	lint("./a")
	if analyzed["example.com/one"] != 3 {
		t.Fatalf(
			"after editing one's go.mod it was analyzed %d times, want 3",
			analyzed["example.com/one"],
		)
	}
}
