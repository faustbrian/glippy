package analysis_test

import (
	"context"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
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
	ran := map[string]bool{}
	// The rule reads effect facts, without which an SSA rule's run loads
	// every root.
	metadata := ssaMetadata("restart-runs")
	metadata.RequiresEffectFacts = true
	unscoped, err := rules.NewRegistry(
		ssaRule{
			metadata: metadata,
			run: func(ctx *rules.SSAContext) ([]rules.Finding, error) {
				mu.Lock()
				ran[ctx.Package().Path()] = true
				mu.Unlock()
				return nil, nil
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
	lint := func(ctx context.Context, cached bool) (analysis.PackageResult, []string) {
		t.Helper()
		mu.Lock()
		clear(ran)
		mu.Unlock()
		options := analysis.RunOptions{Preset: rules.PresetCorrectness}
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
		return result, slices.Sorted(maps.Keys(ran))
	}
	lint(context.Background(), true)
	// Without the new root, the edit loads and analyzes only c.
	write("c/c.go", "package c\nfunc F() {}\nfunc G() {}\n")
	backdate(t, root)
	if _, analyzed := lint(context.Background(), true);
		!slices.Equal(analyzed, []string{module + "/c"}) {
		t.Fatalf("an edit of c analyzed %q, want only c", analyzed)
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
	restarted, analyzed := lint(appear, true)
	full, analyzedInFull := lint(context.Background(), false)
	if !slices.Contains(analyzed, module + "/a") || !slices.Equal(analyzed, analyzedInFull) {
		t.Fatalf(
			"the run analyzed %q, want every root, as an uncached run: %q",
			analyzed,
			analyzedInFull,
		)
	}
	if !reflect.DeepEqual(restarted.Files, full.Files) ||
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
