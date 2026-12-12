package analysis

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/faustbrian/glippy/internal/cache"
	"github.com/faustbrian/glippy/internal/policy/analyzers/packagelayout"
	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/source"
)

// TestPackageRunCacheCountsWhyItSkipsAStore covers the skipped-store
// reasons --stats reports: a source changed after the listing, a load
// diagnostic other than a cgo boundary, and a different result already
// stored behind the same manifest.
func TestPackageRunCacheCountsWhyItSkipsAStore(t *testing.T) {
	t.Parallel()

	file, err := source.Load("/m/run.go", []byte("package run\n"))
	if err != nil {
		t.Fatal(err)
	}
	core := packageRunCore{files: []*source.File{file}, byPath: map[string][]rules.Diagnostic{}}
	newCache := func(
		t *testing.T,
	) (*packageRunCache, *cache.Store, *Statistics, context.Context) {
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
		statistics := NewStatistics()
		c := &packageRunCache{
			plan: &packageCachePlan{options: PackageCacheOptions{Store: store}},
			key: cache.Key(cache.DigestOf([]byte(t.Name()))),
		}
		return c, store, statistics, withStatistics(context.Background(), statistics)
	}
	skipped := func(statistics *Statistics) map[string]uint64 {
		return statistics.Snapshot().Cache.WholeRunSkipped
	}

	t.Run(
		"source changed",
		func(t *testing.T) {
			t.Parallel()

			c, _, statistics, ctx := newCache(t)
			path := filepath.Join(t.TempDir(), "source.go")
			if err := os.WriteFile(path, []byte("package source\n"), 0o600);
				err != nil {
				t.Fatal(err)
			}
			stamp, err := stampPackageFactSource(path)
			if err != nil {
				t.Fatal(err)
			}
			c.stamps = []packageFactSourceStamp{stamp}
			later := time.Now().Add(time.Minute)
			if err := os.Chtimes(path, later, later); err != nil {
				t.Fatal(err)
			}
			if err := c.store(ctx, PackageResult{}, core); err != nil {
				t.Fatal(err)
			}
			if got := skipped(statistics); got["source-changed"] != 1 || len(got) != 1 {
				t.Fatalf("skipped stores = %v, want one source-changed", got)
			}
		},
	)
	t.Run(
		"load diagnostics",
		func(t *testing.T) {
			t.Parallel()

			c, _, statistics, ctx := newCache(t)
			result := PackageResult{
				LoadDiagnostics: []PackageDiagnostic{
					{PackageID: "example.com/run", Message: "broken"},
				},
			}
			if err := c.store(ctx, result, core); err != nil {
				t.Fatal(err)
			}
			if got := skipped(statistics);
				got["load-diagnostics"] != 1 || len(got) != 1 {
				t.Fatalf("skipped stores = %v, want one load-diagnostics", got)
			}
		},
	)
	t.Run(
		"result conflict",
		func(t *testing.T) {
			t.Parallel()

			c, store, statistics, ctx := newCache(t)
			directory := t.TempDir()
			listing, err := packagelayout.ListingDigest(directory)
			if err != nil {
				t.Fatal(err)
			}
			reads := map[string]map[string]cache.Digest{
				packagelayout.Rule.ID: {directory: listing},
			}
			manifest, err := json.Marshal(
				rootManifest{
					Directories: map[string][]string{
						packagelayout.Rule.ID: {directory},
					},
				},
			)
			if err != nil {
				t.Fatal(err)
			}
			if err := store.Put(ctx, c.key, manifest); err != nil {
				t.Fatal(err)
			}
			resultKey, _ := readsKey(c.key, reads)
			if err := store.Put(ctx, resultKey, []byte("another result")); err != nil {
				t.Fatal(err)
			}
			if err := c.store(ctx, PackageResult{DirectoryReads: reads}, core);
				err != nil {
				t.Fatal(err)
			}
			if got := skipped(statistics);
				got["result-conflict"] != 1 || len(got) != 1 {
				t.Fatalf("skipped stores = %v, want one result-conflict", got)
			}
		},
	)
}
