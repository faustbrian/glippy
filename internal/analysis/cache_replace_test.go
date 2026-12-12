package analysis_test

import (
	"bytes"
	"context"
	"encoding/hex"
	"go/ast"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	goanalysis "golang.org/x/tools/go/analysis"
	pkgfactanalyzer "golang.org/x/tools/go/analysis/passes/pkgfact"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/cache"
	"github.com/faustbrian/glippy/internal/rules"
)

// TestRunPackagesReplacesCachedEntriesThatFailToRestore covers entries with
// a valid envelope that no longer restore, such as ones a newer glippy wrote
// in another shape: the next run replaces them, so the run after it
// restores instead of recomputing on every run.
func TestRunPackagesReplacesCachedEntriesThatFailToRestore(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	for path, contents := range
		map[string]string{
			"go.mod": "module example.com/app\n\ngo 1.26.0\n\nrequire example.com/one v0.0.0\n\nreplace example.com/one => ./one\n",
			"one/go.mod": "module example.com/one\n\ngo 1.26.0\n",
			"one/one.go": "package one\nconst _greeting_ = \"one\"\n",
			"a/a.go": "package a\nimport _ \"example.com/one\"\n",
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
	options := adapterOptions("replace-facts")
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
	cacheRoot := filepath.Join(t.TempDir(), "cache")
	store, err := cache.Open(cacheRoot)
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
	lint := func() {
		t.Helper()
		if _, err := analysis.RunPackages(
			context.Background(),
			registry,
			analysis.RunOptions{
				Preset: rules.PresetCorrectness,
				Cache: packageAnalyzerCacheOptions(store),
			},
			analysis.PackageLoadOptions{
				Dir: root,
				Patterns: []string{"./..."},
				ModuleMode: analysis.ModuleReadonly,
				Env: append(os.Environ(), "CGO_ENABLED=0", "GOENV=off"),
				GOOS: runtime.GOOS,
				GOARCH: runtime.GOARCH,
			},
		);
			err != nil {
			t.Fatal(err)
		}
	}
	counts := func() (int, int) {
		mu.Lock()
		defer mu.Unlock()
		return analyzed["example.com/one"], analyzed["example.com/app/a"]
	}
	lint()
	// Give the dependency's fact entry and the root's result entry a shape
	// restore rejects, with a valid envelope.
	replaced := 0
	if err := filepath.WalkDir(
		cacheRoot,
		func(path string, entry os.DirEntry, err error) error {
			if err != nil ||
				!entry.Type().IsRegular() ||
				!strings.HasSuffix(path, ".cache") {
				return err
			}
			decoded, err := hex.DecodeString(strings.TrimSuffix(entry.Name(), ".cache"))
			if err != nil {
				return err
			}
			var key cache.Key
			copy(key[:], decoded)
			payload, found, err := store.Get(context.Background(), key)
			if err != nil || !found {
				return err
			}
			if !bytes.Contains(payload, []byte(`"snapshots"`)) &&
				!bytes.Contains(payload, []byte(`"factSnapshots"`)) {
				return nil
			}
			replaced++
			return store.Replace(context.Background(), key, []byte(`{"version":-1}`))
		},
	);
		err != nil {
		t.Fatal(err)
	}
	if replaced != 2 {
		t.Fatalf("rewrote %d entries, want the dependency's and the root's", replaced)
	}
	one, a := counts()
	lint()
	if gotOne, gotA := counts(); gotOne != one + 1 || gotA != a + 1 {
		t.Fatalf(
			"entries that fail to restore were not recomputed: one %d, a %d",
			gotOne - one,
			gotA - a,
		)
	}
	one, a = counts()
	lint()
	if gotOne, gotA := counts(); gotOne != one || gotA != a {
		t.Fatalf(
			"the run after a recompute analyzed again: one %d, a %d",
			gotOne - one,
			gotA - a,
		)
	}
}

// TestRunPackagesReplacesNativeEntriesThatFailToRestore covers the native
// typed tiers' cache the same way: an entry with a valid envelope that no
// longer restores is replaced once, and the next run restores it.
func TestRunPackagesReplacesNativeEntriesThatFailToRestore(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeTypesFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/nativereplace\n\ngo 1.26.0\n",
	)
	writeTypesFixture(
		t,
		filepath.Join(root, "native.go"),
		"package nativereplace\nfunc run(){target()}\nfunc target(){}\n",
	)
	backdate(t, root)
	var mu sync.Mutex
	runs := 0
	registry, err := rules.NewRegistry(
		typesRule{
			metadata: typesMetadata("native-replace", rules.NodeCallExpr),
			run: func(ctx *rules.TypesContext, node ast.Node) ([]rules.Finding, error) {
				mu.Lock()
				runs++
				mu.Unlock()
				return nil, nil
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	cacheRoot := filepath.Join(t.TempDir(), "cache")
	store, err := cache.Open(cacheRoot)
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
	lint := func() analysis.StatisticsCache {
		t.Helper()
		statistics := analysis.NewStatistics()
		if _, err := analysis.RunPackages(
			context.Background(),
			registry,
			analysis.RunOptions{
				Preset: rules.PresetCorrectness,
				Cache: packageAnalyzerCacheOptions(store),
				Statistics: statistics,
			},
			packageAnalyzerCacheLoadOptions(root),
		);
			err != nil {
			t.Fatal(err)
		}
		return statistics.Snapshot().Cache
	}
	count := func() int {
		mu.Lock()
		defer mu.Unlock()
		return runs
	}
	lint()
	if replaced := replaceCachedEntries(t, store, cacheRoot, `"requirement"`); replaced != 1 {
		t.Fatalf("rewrote %d native entries, want 1", replaced)
	}
	before := count()
	if counts := lint(); count() == before || counts.Invalidations != 1 || counts.Writes != 1 {
		t.Fatalf(
			"the unrestorable entry: rule ran again = %t, cache = %+v",
			count() != before,
			counts,
		)
	}
	before = count()
	if counts := lint(); count() != before || counts.Hits != 1 {
		t.Fatalf(
			"the run after the replace: rule ran again = %t, cache = %+v",
			count() != before,
			counts,
		)
	}
}

// replaceCachedEntries gives every entry whose payload contains marker a
// shape restore rejects and returns how many it rewrote.
func replaceCachedEntries(t *testing.T, store *cache.Store, cacheRoot, marker string) int {
	t.Helper()
	return replaceCachedPayloads(
		t,
		store,
		cacheRoot,
		func(payload []byte) bool {
			return bytes.Contains(payload, []byte(marker))
		},
		[]byte(`{"version":-1}`),
	)
}

// replaceCachedPayloads replaces every entry whose payload matches with
// replacement, keeping a valid envelope, and returns how many it rewrote.
func replaceCachedPayloads(
	t *testing.T,
	store *cache.Store,
	cacheRoot string,
	matches func([]byte) bool,
	replacement []byte,
) int {
	t.Helper()
	replaced := 0
	if err := filepath.WalkDir(
		cacheRoot,
		func(path string, entry os.DirEntry, err error) error {
			if err != nil ||
				!entry.Type().IsRegular() ||
				!strings.HasSuffix(path, ".cache") {
				return err
			}
			decoded, err := hex.DecodeString(strings.TrimSuffix(entry.Name(), ".cache"))
			if err != nil {
				return err
			}
			var key cache.Key
			copy(key[:], decoded)
			payload, found, err := store.Get(context.Background(), key)
			if err != nil || !found || !matches(payload) {
				return err
			}
			replaced++
			return store.Replace(context.Background(), key, replacement)
		},
	);
		err != nil {
		t.Fatal(err)
	}
	return replaced
}
