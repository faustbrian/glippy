package analysis

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/faustbrian/glippy/internal/cache"
	"github.com/faustbrian/glippy/internal/policy/analyzers/packagelayout"
)

// TestStoreManifestChainReplacesRejectedEntries covers a result that read
// directories, stored behind a manifest: an unreadable entry the lookup
// rejected at the manifest's place, or at the result's, is replaced, and a
// lookup then finds the new result.
func TestStoreManifestChainReplacesRejectedEntries(t *testing.T) {
	t.Parallel()

	directory := t.TempDir()
	listing, err := packagelayout.ListingDigest(directory)
	if err != nil {
		t.Fatal(err)
	}
	reads := map[string]map[string]cache.Digest{packagelayout.Rule.ID: {directory: listing}}
	result := []byte(`{"version":1,"result":"new"}`)
	for _, test := range
		[]struct {
			name string
			// seed stores the unreadable entry and returns its key.
			seed func(*testing.T, *cache.Store, cache.Key) cache.Key
		}{
			{
				name: "at the manifest's place",
				seed: func(
					t *testing.T,
					store *cache.Store,
					base cache.Key,
				) cache.Key {
					if err := store.Put(
						context.Background(),
						base,
						[]byte("not json"),
					);
						err != nil {
						t.Fatal(err)
					}
					return base
				},
			},
			{
				name: "behind a manifest",
				seed: func(
					t *testing.T,
					store *cache.Store,
					base cache.Key,
				) cache.Key {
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
					if err := store.Put(context.Background(), base, manifest);
						err != nil {
						t.Fatal(err)
					}
					resultKey, _ := readsKey(base, reads)
					if err := store.Put(
						context.Background(),
						resultKey,
						[]byte(`{"version":-1}`),
					);
						err != nil {
						t.Fatal(err)
					}
					return resultKey
				},
			},
		} {
		t.Run(
			test.name,
			func(t *testing.T) {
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
					plan: &packageCachePlan{
						options: PackageCacheOptions{Store: store},
					},
				}
				base := cache.Key(cache.DigestOf([]byte(test.name)))
				found, key, err := c.lookupManifestChain(
					ctx,
					base,
					map[string]cache.Digest{},
				)
				if err != nil || found != nil {
					t.Fatalf("lookup of an empty store = %q, %v", found, err)
				}
				rejectedKey := test.seed(t, store, base)
				found, key, err = c.lookupManifestChain(
					ctx,
					base,
					map[string]cache.Digest{},
				)
				if err != nil || found == nil || key != rejectedKey {
					t.Fatalf(
						"lookup = %q at %v, %v, want the seeded entry",
						found,
						key,
						err,
					)
				}
				// Restore could not decode it.
				c.reject(key)
				skipped, err := c.storeManifestChain(
					ctx,
					base,
					reads,
					result,
					map[string]cache.Digest{},
				)
				if err != nil || skipped != "" {
					t.Fatalf("storeManifestChain() = %q, %v", skipped, err)
				}
				found, _, err = c.lookupManifestChain(
					ctx,
					base,
					map[string]cache.Digest{},
				)
				if err != nil || !bytes.Equal(found, result) {
					t.Fatalf(
						"lookup after the store = %q, %v, want the new result",
						found,
						err,
					)
				}
			},
		)
	}
}
