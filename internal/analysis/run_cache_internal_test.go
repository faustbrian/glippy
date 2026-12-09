package analysis

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/faustbrian/glippy/internal/cache"
	"github.com/faustbrian/glippy/internal/policy/analyzers/packagelayout"
)

// TestPackageRunCacheSkipsStoreWhenEmbedExclusionsChange covers a file the
// go command leaves out of an embedded directory appearing after the key
// was built: no stamp covers that directory, so store must check what the
// patterns leave out again rather than file the result under the old key.
func TestPackageRunCacheSkipsStoreWhenEmbedExclusionsChange(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	for path, contents := range
		map[string]string{
			"go.mod": "module example.com/embeds\n\ngo 1.26.0\n",
			"embeds.go": "package embeds\nimport \"embed\"\n//go:embed assets\nvar assets embed.FS\n",
			"assets/a.txt": "a\n",
		} {
		full := filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	old := time.Now().Add(-time.Hour)
	if err := filepath.WalkDir(
		root,
		func(path string, _ os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			return os.Chtimes(path, old, old)
		},
	);
		err != nil {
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
	plan := &packageCachePlan{
		options: PackageCacheOptions{
			Store: store,
			ToolVersion: "v0.1.0",
			BuildGoVersion: "go1.27",
			SourceGoVersion: "1.26",
			Configuration: cache.DigestOf([]byte("configuration")),
			FormatterMode: "glippy-v1",
			WholeRun: true,
		},
	}
	stored := func(change func()) bool {
		t.Helper()
		runCache, err := preparePackageRunCache(
			context.Background(),
			plan,
			PackageLoadOptions{
				Dir: root,
				Patterns: []string{"."},
				ModuleMode: ModuleReadonly,
				Env: append(os.Environ(), "CGO_ENABLED=0", "GOENV=off"),
				GOOS: "linux",
				GOARCH: "amd64",
			},
			cache.DigestOf([]byte("rules")),
			true,
		)
		if err != nil || runCache == nil {
			t.Fatalf("preparePackageRunCache() = %v, %v", runCache, err)
		}
		change()
		if err := runCache.store(context.Background(), PackageResult{}, packageRunCore{});
			err != nil {
			t.Fatal(err)
		}
		_, found, err := store.Get(context.Background(), runCache.key)
		if err != nil {
			t.Fatal(err)
		}
		return found
	}
	hidden := filepath.Join(root, "assets", ".hidden")
	if stored(
		func() {
			if err := os.WriteFile(hidden, []byte("x\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Chtimes(filepath.Dir(hidden), old, old); err != nil {
				t.Fatal(err)
			}
		},
	) {
		t.Fatal("stored a result after an embed exclusion appeared")
	}
	if !stored(func() {}) {
		t.Fatal("did not store an unchanged run")
	}
}

// TestPackageRunCacheKeysLoadLimitsAndStoresUnderRecordedListings covers two
// key inputs: a load limit changes the run key, and a result is filed under
// the directory listings it recorded, so a stale listing is never found
// under the current one.
func TestPackageRunCacheKeysLoadLimitsAndStoresUnderRecordedListings(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	for path, contents := range
		map[string]string{
			"go.mod": "module example.com/limits\n\ngo 1.26.0\n",
			"limits.go": "package limits\n",
		} {
		if err := os.WriteFile(filepath.Join(root, path), []byte(contents), 0o600);
			err != nil {
			t.Fatal(err)
		}
	}
	old := time.Now().Add(-time.Hour)
	for _, path := range
		[]string{root, filepath.Join(root, "go.mod"), filepath.Join(root, "limits.go")} {
		if err := os.Chtimes(path, old, old); err != nil {
			t.Fatal(err)
		}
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
	plan := &packageCachePlan{
		options: PackageCacheOptions{
			Store: store,
			ToolVersion: "v0.1.0",
			BuildGoVersion: "go1.27",
			SourceGoVersion: "1.26",
			Configuration: cache.DigestOf([]byte("configuration")),
			FormatterMode: "glippy-v1",
			WholeRun: true,
		},
	}
	prepare := func(maxSourceFiles int) *packageRunCache {
		t.Helper()
		runCache, err := preparePackageRunCache(
			context.Background(),
			plan,
			PackageLoadOptions{
				Dir: root,
				Patterns: []string{"."},
				ModuleMode: ModuleReadonly,
				Env: append(os.Environ(), "CGO_ENABLED=0", "GOENV=off"),
				GOOS: "linux",
				GOARCH: "amd64",
				MaxSourceFiles: maxSourceFiles,
			},
			cache.DigestOf([]byte("rules")),
			false,
		)
		if err != nil || runCache == nil {
			t.Fatalf("preparePackageRunCache() = %v, %v", runCache, err)
		}
		return runCache
	}
	runCache := prepare(0)
	if prepare(1).key == runCache.key {
		t.Fatal("a different source file limit kept the run key")
	}
	stale := PackageResult{
		DirectoryReads: map[string]map[string]cache.Digest{
			packagelayout.Rule.ID: {root: cache.DigestOf([]byte("stale listing"))},
		},
	}
	if err := runCache.store(context.Background(), stale, packageRunCore{}); err != nil {
		t.Fatal(err)
	}
	var result PackageResult
	if _, hit, err := runCache.restore(context.Background(), nil, nil, nil, &result);
		err != nil || hit {
		t.Fatalf("restore() hit = %t, err = %v, want a stale listing to miss", hit, err)
	}
}
