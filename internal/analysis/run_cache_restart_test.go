package analysis_test

import (
	"context"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/cache"
	"github.com/faustbrian/glippy/internal/rules"
)

// TestRunPackagesRestartsInFullWhenARootAppearsAfterTheListing covers the
// restart of a run with partial roots when the reused roots no longer cover
// the load. After an edit of c, a run lists the module and plans to load
// only c. Between that listing and the load, c gains an external test, a
// root the listing never saw, so the load holds a root that is neither
// analyzed nor reused. The run starts over in full: it analyzes every root
// and reports what an uncached run reports.
func TestRunPackagesRestartsInFullWhenARootAppearsAfterTheListing(t *testing.T) {
	t.Parallel()

	const module = "example.com/restartruns"
	root := t.TempDir()
	write := func(path, contents string) {
		t.Helper()
		writeTypesFixture(t, filepath.Join(root, path), contents)
	}
	write("go.mod", "module " + module + "\n\ngo 1.26.0\n")
	for _, name := range []string{"a", "b", "c", "d"} {
		write(name + "/" + name + ".go", "package " + name + "\nfunc F() {}\n")
	}
	backdate(t, root)
	var mu sync.Mutex
	// ran counts the functions the rule ran on by package, so a package
	// analyzed twice in one run shows.
	ran := map[string]int{}
	// The rule reads effect facts, without which an SSA rule's run loads
	// every root.
	metadata := ssaMetadata("restart-runs")
	metadata.RequiresEffectFacts = true
	unscoped, err := rules.NewRegistry(
		ssaRule{
			metadata: metadata,
			run: func(ctx *rules.SSAContext) ([]rules.Finding, error) {
				mu.Lock()
				ran[ctx.Package().Path()]++
				mu.Unlock()
				range_, err := ctx.Range(ctx.Syntax())
				if err != nil {
					return nil, err
				}
				return []rules.Finding{
					{
						MessageKey: "restart-runs",
						Message: "function",
						Range: range_,
					},
				}, nil
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := unscoped.WithScopes(
		map[string]rules.Scope{"restart-runs": rules.ScopeClosure},
	)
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
	lint := func(
		ctx context.Context,
		cached bool,
	) (analysis.PackageResult, map[string]int, analysis.StatisticsSnapshot) {
		t.Helper()
		mu.Lock()
		clear(ran)
		mu.Unlock()
		statistics := analysis.NewStatistics()
		options := analysis.RunOptions{
			Preset: rules.PresetCorrectness,
			Statistics: statistics,
		}
		if cached {
			options.Cache = &analysis.PackageCacheOptions{
				Store: store,
				ToolVersion: "v0.1.0",
				BuildGoVersion: "go1.27",
				SourceGoVersion: "1.26",
				Configuration: cache.DigestOf([]byte("configuration")),
				FormatterMode: "glippy-v1",
				WholeRun: true,
				PartialRoots: true,
			}
		}
		result, err := analysis.RunPackages(
			ctx,
			registry,
			options,
			analysis.PackageLoadOptions{
				Dir: root,
				Patterns: []string{"./..."},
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
		mu.Lock()
		defer mu.Unlock()
		return result, maps.Clone(ran), statistics.Snapshot()
	}
	lint(context.Background(), true)
	// Without the new root, the edit loads only c, fewer files than a run
	// of every root, and analyzes only c.
	write("c/c.go", "package c\nfunc F() {}\nfunc G() {}\n")
	backdate(t, root)
	_, analyzed, partial := lint(context.Background(), true)
	_, _, every := lint(context.Background(), false)
	if !maps.Equal(analyzed, map[string]int{module + "/c": 2}) || partial.Files >= every.Files {
		t.Fatalf(
			"an edit of c analyzed %v and loaded %d of %d files, want only c, partially",
			analyzed,
			partial.Files,
			every.Files,
		)
	}
	write("c/c.go", "package c\nfunc F() {}\nfunc G() {}\nfunc H() {}\n")
	backdate(t, root)
	var once sync.Once
	appear := analysis.WithAfterRunListing(
		context.Background(),
		func() {
			once.Do(
				func() {
					write(
						"c/c_ext_test.go",
						"package c_test\n\nimport _ \"" + module + "/c\"\n",
					)
					backdate(t, root)
				},
			)
		},
	)
	restarted, analyzed, statistics := lint(appear, true)
	full, analyzedInFull, _ := lint(context.Background(), false)
	// The partial load found the new root, so the run started over before
	// analyzing anything: two analysis loads, and every function analyzed
	// once, as in an uncached run.
	if statistics.AnalysisLoads != 2 ||
		analyzedInFull[module + "/a"] != 1 ||
		!maps.Equal(analyzed, analyzedInFull) {
		t.Fatalf(
			"the run made %d analysis loads and analyzed %v, want 2 and as an uncached run: %v",
			statistics.AnalysisLoads,
			analyzed,
			analyzedInFull,
		)
	}
	if !reflect.DeepEqual(restarted.Files, full.Files) ||
		!reflect.DeepEqual(restarted.SourceProblems, full.SourceProblems) ||
		!reflect.DeepEqual(restarted.LoadDiagnostics, full.LoadDiagnostics) ||
		!reflect.DeepEqual(restarted.RootPackagePaths, full.RootPackagePaths) ||
		!reflect.DeepEqual(restarted.DependencyPackagePaths, full.DependencyPackagePaths) {
		t.Fatalf(
			"the restarted run differs from an uncached run:\n%#v\n%#v",
			restarted.Files,
			full.Files,
		)
	}
}
