package analysis

import (
	"bytes"
	"context"
	"path/filepath"
	"testing"

	"github.com/faustbrian/glippy/internal/cache"
	"github.com/faustbrian/glippy/internal/policy/analyzers/packagelayout"
	"github.com/faustbrian/glippy/internal/rules"
)

// TestStoreRootFilesResultsUnderTheListingsTheyRead checks that a root
// that read no directory is stored at its key alone and found there, and
// that a root whose directory changed since it read it is not stored.
func TestStoreRootFilesResultsUnderTheListingsTheyRead(t *testing.T) {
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
	c := &packageRunCache{plan: &packageCachePlan{options: PackageCacheOptions{Store: store}}}
	ctx := context.Background()
	entry := []byte(`{"version":1}`)

	plain := packageRootGroup{key: cache.Key(cache.DigestOf([]byte("plain")))}
	if err := c.storeRoot(ctx, plain, nil, entry, map[string]cache.Digest{}); err != nil {
		t.Fatal(err)
	}
	stored, found, err := store.Get(ctx, plain.key)
	if err != nil || !found || !bytes.Equal(stored, entry) {
		t.Fatalf("a root that read no directory: %q, %t, %v", stored, found, err)
	}
	if got, err := c.lookupRoot(ctx, plain, map[string]cache.Digest{});
		err != nil || !bytes.Equal(got, entry) {
		t.Fatalf("lookup of a root that read no directory: %q, %v", got, err)
	}

	stale := packageRootGroup{key: cache.Key(cache.DigestOf([]byte("stale")))}
	reads := map[string]map[string]cache.Digest{
		packagelayout.Rule.ID: {t.TempDir(): cache.DigestOf([]byte("an older listing"))},
	}
	if err := c.storeRoot(ctx, stale, reads, entry, map[string]cache.Digest{}); err != nil {
		t.Fatal(err)
	}
	if _, found, err := store.Get(ctx, stale.key); err != nil || found {
		t.Fatalf("a root whose directory changed was stored: %t, %v", found, err)
	}

	// Members that saw one directory list differently are not stored.
	mixed := packageRootGroup{
		key: cache.Key(cache.DigestOf([]byte("mixed"))),
		members: []string{"example.com/m/p", "example.com/m/p [example.com/m/p.test]"},
	}
	directory := t.TempDir()
	listed, err := packagelayout.ListingDigest(directory)
	if err != nil {
		t.Fatal(err)
	}
	core := packageRunCore{
		byPath: map[string][]rules.Diagnostic{},
		directoryReads: map[string]map[string]map[string]cache.Digest{
			mixed.members[0]: {
				packagelayout.Rule.ID: {directory: cache.DigestOf([]byte("first"))},
			},
			mixed.members[1]: {packagelayout.Rule.ID: {directory: listed}},
		},
	}
	if err := c.storeRoots(ctx, PackageResult{}, core, []packageRootGroup{mixed}); err != nil {
		t.Fatal(err)
	}
	if _, found, err := store.Get(ctx, mixed.key); err != nil || found {
		t.Fatalf(
			"a group whose members disagree on a listing was stored: %t, %v",
			found,
			err,
		)
	}
}
