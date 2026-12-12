package analysis

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/cache"
	"github.com/faustbrian/glippy/internal/policy/analyzers/packagelayout"
	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/source"
)

// TestPackageRunCacheMarksAnOversizedRun covers a run whose entry exceeds
// the store's size limit: a marker takes its place under the key its result
// would have, the next store for that key and listing is skipped, and a
// lookup misses.
func TestPackageRunCacheMarksAnOversizedRun(t *testing.T) {
	t.Parallel()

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
	statistics := NewStatistics()
	ctx := withStatistics(context.Background(), statistics)
	c := &packageRunCache{
		plan: &packageCachePlan{options: PackageCacheOptions{Store: store}},
		key: cache.Key(cache.DigestOf([]byte("oversized run"))),
	}
	file, err := source.Load("/m/big.go", []byte("package big\n"))
	if err != nil {
		t.Fatal(err)
	}
	core := packageRunCore{
		files: []*source.File{file},
		byPath: map[string][]rules.Diagnostic{
			file.Path(): {
				{
					RuleID: "large",
					MessageKey: "large",
					Message: strings.Repeat("x", cache.MaxEntrySize + 1),
					Path: file.Path(),
					Severity: rules.SeverityWarn,
				},
			},
		},
	}
	if err := c.store(ctx, PackageResult{}, core); err != nil {
		t.Fatal(err)
	}
	markerKey, _ := readsKey(c.key, nil)
	marked, found, err := store.Get(ctx, markerKey)
	if err != nil || !found || !bytes.Equal(marked, packageRunOversizedMarker) {
		t.Fatalf(
			"the result key holds %q, %t, %v, want the oversized marker",
			marked,
			found,
			err,
		)
	}
	// A result for the same key and listings is not encoded or stored
	// again, even when it would fit.
	small := packageRunCore{
		files: []*source.File{file},
		byPath: map[string][]rules.Diagnostic{},
	}
	if err := c.store(ctx, PackageResult{}, small); err != nil {
		t.Fatal(err)
	}
	if _, found, err := store.Get(ctx, c.key); err != nil || found {
		t.Fatalf("a result was stored under the marked run key: %t, %v", found, err)
	}
	// --stats counts both skipped stores.
	if skipped := statistics.Snapshot().Cache.WholeRunSkipped; skipped["oversized"] != 2 {
		t.Fatalf("skipped stores = %v, want 2 oversized", skipped)
	}
	var result PackageResult
	if _, hit, err := c.restore(ctx, nil, nil, nil, &result); err != nil || hit {
		t.Fatalf("restore() over the marker = %t, %v, want a miss", hit, err)
	}
}

// TestPackageRunCacheStoresOtherListingsBesideAnOversizedMarker covers a
// marker left by a run that read some directories: a run with the same key
// but other listings, whose entry fits, is still stored behind the run key's
// manifest.
func TestPackageRunCacheStoresOtherListingsBesideAnOversizedMarker(t *testing.T) {
	t.Parallel()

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
	ctx := context.Background()
	c := &packageRunCache{
		plan: &packageCachePlan{options: PackageCacheOptions{Store: store}},
		key: cache.Key(cache.DigestOf([]byte("listed run"))),
	}
	directory := t.TempDir()
	earlier := map[string]map[string]cache.Digest{
		packagelayout.Rule.ID: {directory: cache.DigestOf([]byte("an earlier listing"))},
	}
	markerKey, _ := readsKey(c.key, earlier)
	if err := store.Put(ctx, markerKey, packageRunOversizedMarker); err != nil {
		t.Fatal(err)
	}
	current, err := packagelayout.ListingDigest(directory)
	if err != nil {
		t.Fatal(err)
	}
	reads := map[string]map[string]cache.Digest{packagelayout.Rule.ID: {directory: current}}
	file, err := source.Load("/m/small.go", []byte("package small\n"))
	if err != nil {
		t.Fatal(err)
	}
	core := packageRunCore{files: []*source.File{file}, byPath: map[string][]rules.Diagnostic{}}
	if err := c.store(ctx, PackageResult{DirectoryReads: reads}, core); err != nil {
		t.Fatal(err)
	}
	if _, found, err := store.Get(ctx, c.key); err != nil || !found {
		t.Fatalf("no manifest under the run key: %t, %v", found, err)
	}
	resultKey, _ := readsKey(c.key, reads)
	if _, found, err := store.Get(ctx, resultKey); err != nil || !found {
		t.Fatalf("no result under the current listing: %t, %v", found, err)
	}
}
