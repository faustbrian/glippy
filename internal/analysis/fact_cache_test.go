package analysis

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/faustbrian/glippy/internal/cache"
)

func TestWriteDependencyFactsSkipsSourcesChangedDuringTheRun(t *testing.T) {
	t.Parallel()

	directory := t.TempDir()
	leaf := filepath.Join(directory, "leaf.go")
	importer := filepath.Join(directory, "importer.go")
	for _, path := range []string{leaf, importer} {
		if err := os.WriteFile(path, []byte("package p\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	stamp := func(path string) packageFactSourceStamp {
		t.Helper()
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		return packageFactSourceStamp{path: path, size: info.Size(), modified: info.ModTime()}
	}
	metadata := packageFactMetadata{
		imports: map[string][]string{"example.com/importer": {"example.com/leaf"}},
		stamps: map[string][]packageFactSourceStamp{
			"example.com/leaf": {stamp(leaf)},
			"example.com/importer": {stamp(importer)},
		},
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
	plan := &packageCachePlan{options: PackageCacheOptions{Store: store}}
	leafKey := cache.Key(cache.DigestOf([]byte("leaf")))
	importerKey := cache.Key(cache.DigestOf([]byte("importer")))
	runs := []packageFactRun{
		{
			writes: []dependencyFactWrite{
				{path: "example.com/leaf", key: leafKey, encoded: []byte(`{"leaf":1}`)},
				{
					path: "example.com/importer",
					key: importerKey,
					encoded: []byte(`{"importer":1}`),
				},
			},
		},
	}
	// The leaf changes after the metadata read; neither the leaf nor the
	// package that imports it may be written under the old digest.
	later := time.Now().Add(time.Minute)
	if err := os.Chtimes(leaf, later, later); err != nil {
		t.Fatal(err)
	}
	if err := writeDependencyFacts(context.Background(), plan, runs, metadata); err != nil {
		t.Fatal(err)
	}
	for _, key := range []cache.Key{leafKey, importerKey} {
		if _, found, err := store.Get(context.Background(), key); err != nil || found {
			t.Fatalf("Get(%s) found = %t, err = %v; want no entry", key, found, err)
		}
	}
	metadata.stamps["example.com/leaf"] = []packageFactSourceStamp{stamp(leaf)}
	if err := writeDependencyFacts(context.Background(), plan, runs, metadata); err != nil {
		t.Fatal(err)
	}
	for _, key := range []cache.Key{leafKey, importerKey} {
		if _, found, err := store.Get(context.Background(), key); err != nil || !found {
			t.Fatalf("Get(%s) found = %t, err = %v; want the entry", key, found, err)
		}
	}
}
