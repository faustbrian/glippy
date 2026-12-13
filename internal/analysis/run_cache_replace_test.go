package analysis_test

import (
	"fmt"
	"bytes"
	"context"
	"encoding/hex"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/cache"
	"github.com/faustbrian/glippy/internal/rules"
)

// TestRunPackagesReplacesWholeRunAndRootEntriesThatFailToRestore covers the
// whole-run and per-root caches: an entry with a valid envelope that no
// longer restores is replaced by the next run's result, and the run after
// that restores it instead of analyzing again.
func TestRunPackagesReplacesWholeRunAndRootEntriesThatFailToRestore(t *testing.T) {
	t.Parallel()

	for _, partial := range []bool{false, true} {
		t.Run(
			fmt.Sprintf("partial roots %t", partial),
			func(t *testing.T) {
				t.Parallel()
				assertReplacesUnrestorableEntries(t, partial)
			},
		)
	}
}

// assertReplacesUnrestorableEntries runs the replacement case with partial
// roots on or off.
func assertReplacesUnrestorableEntries(t *testing.T, partial bool) {
	t.Helper()
	const module = "example.com/replaceruns"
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
	metadata := ssaMetadata("replace-runs")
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
		map[string]rules.Scope{"replace-runs": rules.ScopeClosure},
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
	var loads uint64
	var files int
	lint := func() []string {
		t.Helper()
		mu.Lock()
		clear(ran)
		mu.Unlock()
		statistics := analysis.NewStatistics()
		defer func() {
			snapshot := statistics.Snapshot()
			loads = snapshot.PackageLoads.Calls
			files = snapshot.Files
		}()
		if _, err := analysis.RunPackages(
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
					WholeRun: true,
					PartialRoots: partial,
				},
			},
			analysis.PackageLoadOptions{
				Dir: root,
				Patterns: []string{"./..."},
				ModuleMode: analysis.ModuleReadonly,
				Env: append(os.Environ(), "CGO_ENABLED=0", "GOENV=off"),
				GOOS: "linux",
				GOARCH: "amd64",
			},
		);
			err != nil {
			t.Fatal(err)
		}
		mu.Lock()
		defer mu.Unlock()
		return slices.Sorted(maps.Keys(ran))
	}
	// rewrite gives every run entry that matches a shape restore rejects,
	// keeping a valid envelope. A whole run lists its root packages; a root
	// group's entry does not.
	rewrite := func(wholeRun bool) int {
		t.Helper()
		rewritten := 0
		if err := filepath.WalkDir(
			cacheRoot,
			func(path string, entry os.DirEntry, err error) error {
				if err != nil ||
					!entry.Type().IsRegular() ||
					!strings.HasSuffix(path, ".cache") {
					return err
				}
				decoded, err := hex.DecodeString(
					strings.TrimSuffix(entry.Name(), ".cache"),
				)
				if err != nil {
					return err
				}
				var key cache.Key
				copy(key[:], decoded)
				payload, found, err := store.Get(context.Background(), key)
				if err != nil ||
					!found ||
					!bytes.Contains(payload, []byte(`"rootPackagePaths"`)) {
					return err
				}
				if bytes.Contains(payload, []byte(`"rootPackagePaths":null`)) ==
					wholeRun {
					return nil
				}
				rewritten++
				return store.Replace(
					context.Background(),
					key,
					[]byte(`{"version":-1}`),
				)
			},
		);
			err != nil {
			t.Fatal(err)
		}
		return rewritten
	}
	// rejected counts the entries that still hold the rewritten payload.
	rejected := func() int {
		t.Helper()
		count := 0
		if err := filepath.WalkDir(
			cacheRoot,
			func(path string, entry os.DirEntry, err error) error {
				if err != nil ||
					!entry.Type().IsRegular() ||
					!strings.HasSuffix(path, ".cache") {
					return err
				}
				decoded, err := hex.DecodeString(
					strings.TrimSuffix(entry.Name(), ".cache"),
				)
				if err != nil {
					return err
				}
				var key cache.Key
				copy(key[:], decoded)
				payload, found, err := store.Get(context.Background(), key)
				if err == nil &&
					found &&
					bytes.Equal(payload, []byte(`{"version":-1}`)) {
					count++
				}
				return err
			},
		);
			err != nil {
			t.Fatal(err)
		}
		return count
	}
	every := []string{module + "/a", module + "/b", module + "/c", module + "/d"}
	if got := lint(); !slices.Equal(got, every) {
		t.Fatalf("the first run analyzed %v", got)
	}

	// The whole-run entry: one run recomputes and replaces it, and the next
	// restores it, listing packages only for its key.
	if rewritten := rewrite(true); rewritten != 1 {
		t.Fatalf("rewrote %d whole-run entries, want 1", rewritten)
	}
	lint()
	if left := rejected(); left != 0 {
		t.Fatalf("%d unrestorable entries left after a run", left)
	}
	lint()
	if loads != 1 {
		t.Fatalf(
			"the run after the replace made %d package loads, want the key listing alone",
			loads,
		)
	}

	// Root group entries: an edit run cannot reuse them, analyzes every
	// root and replaces them; the next edit reuses them again.
	rewritten := rewrite(false)
	if rewritten == 0 {
		t.Fatal("no root group entry to rewrite")
	}
	write("d/d.go", "package d\nfunc F() { _ = 1 }\n")
	backdate(t, root)
	lint()
	// The edited root's entry belongs to its old key, which no run reads
	// again; every other group's entry is replaced.
	if left := rejected(); left != 1 {
		t.Fatalf(
			"%d of %d unrestorable root entries left after a run, want 1",
			left,
			rewritten,
		)
	}
	// The replacing run also stored the group it analyzed, d's under its
	// new key, so an edit of another root reuses d.
	write("c/c.go", "package c\nfunc F() { _ = 1 }\n")
	backdate(t, root)
	if got := lint(); !slices.Equal(got, []string{module + "/c"}) {
		t.Fatalf("an edit of c after the replace analyzed %v, want only c", got)
	}
	// With partial roots on, that run loaded only c, one of the four roots'
	// files.
	if partial && files != 1 {
		t.Fatalf("an edit of c with partial roots loaded %d files, want only c's", files)
	}
	write("d/d.go", "package d\nfunc F() { _ = 2 }\n")
	backdate(t, root)
	if got := lint(); !slices.Equal(got, []string{module + "/d"}) {
		t.Fatalf("the edit after the replace analyzed %v, want only d", got)
	}
}
