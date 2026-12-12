package analysis_test

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	pkgfactanalyzer "golang.org/x/tools/go/analysis/passes/pkgfact"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/cache"
	"github.com/faustbrian/glippy/internal/rules"
)

// TestRunPackagesListsTheFactGraphOnceWithTheWholeRunCache covers a run that
// misses the whole-run cache: the fact rules' metadata comes from the cache
// key's listing instead of a go list run of its own, so the run lists no more
// often than one without the whole-run cache, and finds the same.
func TestRunPackagesListsTheFactGraphOnceWithTheWholeRunCache(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	for path, contents := range
		map[string]string{
			"go.mod": "module example.com/listing\n\ngo 1.26.0\n",
			"dep/dep.go": "package dep\n\nconst _greeting_ = \"dep\"\n",
			"app/app.go": "package app\n\nimport _ \"example.com/listing/dep\"\n",
			"app/app_test.go": "package app\n\nimport _ \"example.com/listing/helper\"\n",
			"helper/helper.go": "package helper\n\nconst _help_ = \"helper\"\n",
		} {
		writeTypesFixture(t, filepath.Join(root, path), contents)
	}
	backdate(t, root)
	options := analysis.AnalyzerAdapterOptions{
		Metadata: analysisMetadata("listing-facts", rules.NodeFile, false),
		ReadOnlyAudited: true,
	}
	options.Metadata.Requirement = rules.RequireTypes
	adapted, err := analysis.AdaptAnalyzer(pkgfactanalyzer.Analyzer, options)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := rules.NewRegistry(adapted)
	if err != nil {
		t.Fatal(err)
	}
	lint := func(wholeRun bool) (analysis.PackageResult, uint64) {
		t.Helper()
		store, err := cache.Open(filepath.Join(t.TempDir(), "cache"))
		if err != nil {
			t.Fatal(err)
		}
		defer func() {
			if err := store.Close(); err != nil {
				t.Error(err)
			}
		}()
		statistics := analysis.NewStatistics()
		result, err := analysis.RunPackages(
			context.Background(),
			registry,
			analysis.RunOptions{
				Preset: rules.PresetCorrectness,
				Statistics: statistics,
				Cache: &analysis.PackageCacheOptions{
					Store: store,
					ToolVersion: "v0.1.0",
					BuildGoVersion: "go1.27",
					SourceGoVersion: "1.26",
					Configuration: cache.DigestOf([]byte("configuration")),
					FormatterMode: "glippy-v1",
					WholeRun: wholeRun,
				},
			},
			analysis.PackageLoadOptions{
				Dir: root,
				Patterns: []string{"./app"},
				Tests: true,
				ModuleMode: analysis.ModuleReadonly,
				Env: append(os.Environ(), "CGO_ENABLED=0", "GOENV=off"),
				GOOS: "linux",
				GOARCH: "amd64",
			},
		)
		if err != nil {
			t.Fatal(err)
		}
		return result, statistics.Snapshot().PackageLoads.Calls
	}
	plain, plainLoads := lint(false)
	cached, cachedLoads := lint(true)
	if cachedLoads != plainLoads {
		t.Fatalf(
			"a whole-run cache miss made %d package loads, without the cache %d",
			cachedLoads,
			plainLoads,
		)
	}
	if !reflect.DeepEqual(cached.Files, plain.Files) {
		t.Fatalf("findings differ:\n%#v\n%#v", cached.Files, plain.Files)
	}
}
