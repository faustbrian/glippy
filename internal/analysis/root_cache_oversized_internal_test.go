package analysis

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/cache"
	"github.com/faustbrian/glippy/internal/policy/analyzers/packagelayout"
	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/source"
)

func openRootCacheTestStore(t *testing.T) *cache.Store {
	t.Helper()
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
	return store
}

// TestReuseRootsReusesEveryCachedGroup covers a run that missed the
// whole-run cache, as one whose entry is too large to store does, while
// every root group is cached: every group is reused and none analyzed. A
// group whose key leads to the oversized marker is a miss.
func TestReuseRootsReusesEveryCachedGroup(t *testing.T) {
	t.Parallel()

	store := openRootCacheTestStore(t)
	ctx := context.Background()
	group := func(name string) packageRootGroup {
		return packageRootGroup{
			path: "example.com/m/" + name,
			members: []string{"example.com/m/" + name},
			key: cache.Key(cache.DigestOf([]byte(name))),
		}
	}
	groups := []packageRootGroup{group("a"), group("b"), group("c")}
	for _, cached := range groups {
		if err := store.Put(ctx, cached.key, []byte(`{"version":1}`)); err != nil {
			t.Fatal(err)
		}
	}
	c := &packageRunCache{
		plan: &packageCachePlan{options: PackageCacheOptions{Store: store}},
		roots: packageRootIndex{
			index: func(cache.Digest) error {
				return nil
			},
			groups: groups,
		},
	}
	reuse, err := c.reuseRoots(ctx, nil, nil, nil, cache.Digest{})
	if err != nil {
		t.Fatal(err)
	}
	if reuse.analyze == nil ||
		len(reuse.analyze) != 0 ||
		len(reuse.misses) != 0 ||
		len(reuse.reused) != 3 ||
		len(reuse.entries) != 3 {
		t.Fatalf(
			"reuse = analyze %v, misses %v, reused %v, want every group reused",
			reuse.analyze,
			reuse.misses,
			reuse.reused,
		)
	}

	// The marker sits under the key the group's result would have: its key
	// with the listings it read, which its manifest names.
	marked := group("d")
	directory := t.TempDir()
	listed, err := packagelayout.ListingDigest(directory)
	if err != nil {
		t.Fatal(err)
	}
	manifest, err := json.Marshal(
		rootManifest{Directories: map[string][]string{packagelayout.Rule.ID: {directory}}},
	)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Put(ctx, marked.key, manifest); err != nil {
		t.Fatal(err)
	}
	markerKey, ok := readsKey(
		marked.key,
		map[string]map[string]cache.Digest{packagelayout.Rule.ID: {directory: listed}},
	)
	if !ok {
		t.Fatal("readsKey() refused package-layout reads")
	}
	if err := store.Put(ctx, markerKey, packageRunOversizedMarker); err != nil {
		t.Fatal(err)
	}
	c.roots.groups = append(groups, marked)
	reuse, err = c.reuseRoots(ctx, nil, nil, nil, cache.Digest{})
	if err != nil {
		t.Fatal(err)
	}
	if len(reuse.misses) != 1 ||
		reuse.misses[0].path != marked.path ||
		!reuse.analyze[marked.members[0]] ||
		len(reuse.entries) != 3 {
		t.Fatalf(
			"reuse = misses %v, analyze %v, want the marked group missed",
			reuse.misses,
			reuse.analyze,
		)
	}
}

// TestStoreRootsMarksAnOversizedGroup covers a root group whose entry
// exceeds the store's size limit: a marker takes its place under the key
// its result would have, and a later store for that key and listing is
// not encoded or stored.
func TestStoreRootsMarksAnOversizedGroup(t *testing.T) {
	t.Parallel()

	store := openRootCacheTestStore(t)
	ctx := context.Background()
	c := &packageRunCache{plan: &packageCachePlan{options: PackageCacheOptions{Store: store}}}
	const id = "example.com/m/big"
	group := packageRootGroup{
		path: id,
		members: []string{id},
		key: cache.Key(cache.DigestOf([]byte("big"))),
	}
	file, err := source.Load("/m/big/big.go", []byte("package big\n"))
	if err != nil {
		t.Fatal(err)
	}
	core := func(message string) packageRunCore {
		diagnostics := []rules.Diagnostic{}
		if message != "" {
			diagnostics = append(
				diagnostics,
				rules.Diagnostic{
					RuleID: "large",
					MessageKey: "large",
					Message: message,
					Path: file.Path(),
					Severity: rules.SeverityWarn,
				},
			)
		}
		return packageRunCore{
			files: []*source.File{file},
			byPath: map[string][]rules.Diagnostic{file.Path(): diagnostics},
			packageIDsByPath: map[string]string{file.Path(): id},
		}
	}
	large := core(strings.Repeat("x", cache.MaxEntrySize + 1))
	if err := c.storeRoots(ctx, PackageResult{}, large, []packageRootGroup{group}); err != nil {
		t.Fatal(err)
	}
	markerKey, _ := readsKey(group.key, nil)
	marked, found, err := store.Get(ctx, markerKey)
	if err != nil || !found || !bytes.Equal(marked, packageRunOversizedMarker) {
		t.Fatalf(
			"the result key holds %q, %t, %v, want the oversized marker",
			marked,
			found,
			err,
		)
	}
	// A result for the same key and listing is not stored again, even
	// when it would fit.
	if err := c.storeRoots(ctx, PackageResult{}, core(""), []packageRootGroup{group});
		err != nil {
		t.Fatal(err)
	}
	if _, found, err := store.Get(ctx, group.key); err != nil || found {
		t.Fatalf("a result was stored under the marked group key: %t, %v", found, err)
	}
}
