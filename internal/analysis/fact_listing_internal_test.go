package analysis

import (
	"context"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/faustbrian/glippy/internal/cache"
)

// TestPackageFactMetadataFromTheKeyListingEqualsItsOwnListing covers the
// fact metadata a run takes from the whole-run cache's key listing, which
// lists tests: for every dependency it gives the same identity, imports,
// size and source digest, and the same shared environment, as a listing of
// its own without tests. The fixture has an external test whose helper
// imports the root, a test-only import, and a package a test recompiles.
func TestPackageFactMetadataFromTheKeyListingEqualsItsOwnListing(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	for path, contents := range
		map[string]string{
			"go.mod": "module example.com/metadata\n\ngo 1.26.0\n",
			"p/p.go": "package p\n\nimport _ \"example.com/metadata/q\"\n",
			"p/p_internal_test.go": "package p\n\nimport _ \"example.com/metadata/testonly\"\n",
			"p/p_test.go": "package p_test\n\nimport _ \"example.com/metadata/helper\"\n",
			"helper/helper.go": "package helper\n\nimport _ \"example.com/metadata/p\"\n",
			"q/q.go": "package q\n",
			"testonly/testonly.go": "package testonly\n",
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
	options := PackageLoadOptions{
		Dir: root,
		Patterns: []string{"./p"},
		Tests: true,
		ModuleMode: ModuleReadonly,
		Env: append(os.Environ(), "CGO_ENABLED=0", "GOENV=off"),
		GOOS: "linux",
		GOARCH: "amd64",
	}
	newPlan := func() *packageCachePlan {
		return &packageCachePlan{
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
	}
	compare := func(t *testing.T, dependencies []string, wantReuse bool) {
		t.Helper()
		own, err := loadPackageFactMetadata(
			context.Background(),
			dependencies,
			options,
			newPlan(),
		)
		if err != nil {
			t.Fatal(err)
		}
		reusing := newPlan()
		reusing.keepListing = true
		runCache, err := preparePackageRunCache(
			context.Background(),
			reusing,
			options,
			cache.DigestOf(nil),
			false,
		)
		if err != nil || runCache == nil || reusing.listing == nil {
			t.Fatalf(
				"preparePackageRunCache() = %v, %v, listing %v",
				runCache,
				err,
				reusing.listing,
			)
		}
		// The metadata records a package load only when it lists for itself.
		statistics := NewStatistics()
		reused, err := loadPackageFactMetadata(
			withStatistics(context.Background(), statistics),
			dependencies,
			options,
			reusing,
		)
		if err != nil {
			t.Fatal(err)
		}
		if listed := statistics.Snapshot().PackageLoads.Calls; (listed == 0) != wantReuse {
			t.Fatalf("the metadata listed %d times, want reuse %t", listed, wantReuse)
		}
		if reusing.listing != nil {
			t.Fatal("the key listing was kept after the metadata read it")
		}
		if !own.cacheable || !reused.cacheable || own.environment != reused.environment {
			t.Fatalf(
				"environment = %v/%t, own listing %v/%t",
				reused.environment,
				reused.cacheable,
				own.environment,
				own.cacheable,
			)
		}
		for _, path := range dependencies {
			if own.ids[path] != reused.ids[path] ||
				own.sizes[path] != reused.sizes[path] ||
				own.sources[path] != reused.sources[path] ||
				!slices.Equal(own.imports[path], reused.imports[path]) {
				t.Fatalf(
					"%s: reused %q %d %v %v, own listing %q %d %v %v",
					path,
					reused.ids[path],
					reused.sizes[path],
					reused.sources[path],
					reused.imports[path],
					own.ids[path],
					own.sizes[path],
					own.sources[path],
					own.imports[path],
				)
			}
		}
		if got, want := slices.Sorted(
			maps.Keys(reused.ids),
		), slices.Sorted(maps.Keys(own.ids));
			!slices.Equal(got, want) {
			t.Fatalf("reused metadata lists %v, own listing %v", got, want)
		}
	}
	// Each dependency has a plain package in the key listing, so it is
	// reused.
	t.Run(
		"reused",
		func(t *testing.T) {
			compare(
				t,
				[]string{"example.com/metadata/q", "example.com/metadata/testonly"},
				true,
			)
		},
	)
	// helper imports p, whose test recompiles it, so the key listing holds
	// only helper [p.test]; the metadata lists for itself.
	t.Run(
		"recompiled for a test",
		func(t *testing.T) {
			compare(
				t,
				[]string{"example.com/metadata/helper", "example.com/metadata/q"},
				false,
			)
		},
	)
}
