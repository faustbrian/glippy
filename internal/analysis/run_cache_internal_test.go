package analysis

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/faustbrian/glippy/internal/cache"
	"github.com/faustbrian/glippy/internal/contracts"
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
	// A stamped file rewritten during the run, even with an old time,
	// leaves the run unstored too.
	if stored(
		func() {
			goMod := filepath.Join(root, "go.mod")
			if err := os.WriteFile(
				goMod,
				[]byte("module example.com/embeds\n\ngo 1.26.0\n\n// changed\n"),
				0o600,
			);
				err != nil {
				t.Fatal(err)
			}
			earlier := old.Add(-time.Minute)
			if err := os.Chtimes(goMod, earlier, earlier); err != nil {
				t.Fatal(err)
			}
		},
	) {
		t.Fatal("stored a result after go.mod changed")
	}
	// A file added to a package directory, or a go.work appearing in a
	// directory the go command searches, also leaves the run unstored.
	if stored(
		func() {
			if err := os.WriteFile(filepath.Join(root, "extra.s"), nil, 0o600);
				err != nil {
				t.Fatal(err)
			}
		},
	) {
		t.Fatal("stored a result after a file was added to the package directory")
	}
	for _, path := range []string{root, filepath.Join(root, "extra.s")} {
		if err := os.Chtimes(path, old, old); err != nil {
			t.Fatal(err)
		}
	}
	if stored(
		func() {
			goWork := filepath.Join(filepath.Dir(root), "go.work")
			if err := os.WriteFile(goWork, []byte("go 1.26.0\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		},
	) {
		t.Fatal("stored a result after a go.work appeared")
	}
	if err := os.Remove(filepath.Join(filepath.Dir(root), "go.work")); err != nil {
		t.Fatal(err)
	}
	if !stored(func() {}) {
		t.Fatal("did not store an unchanged run")
	}
}

// TestPackageRunCacheKeysEveryInputAndStoresUnderRecordedListings covers
// the key's inputs, each of which changes the run key, and a result filed
// under the directory listings it recorded, so a stale listing is never
// found under the current one.
func TestPackageRunCacheKeysEveryInputAndStoresUnderRecordedListings(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	for path, contents := range
		map[string]string{
			"go.mod": "module example.com/limits\n\ngo 1.26.0\n",
			"limits.go": "package limits\nimport \"embed\"\n//go:embed assets\nvar assets embed.FS\n",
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
	backdate := func() {
		t.Helper()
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
	}
	backdate()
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
	set, err := contracts.ParseFiles(
		[]contracts.File{
			{
				Path: "contracts.toml",
				Bytes: []byte(
					"version = 1\n[[functions]]\nsymbol = \"example.com/limits.Stop\"\nnoreturn = true\n",
				),
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	type input struct {
		options PackageLoadOptions
		rules cache.Digest
		needsBuild bool
	}
	base := input{
		options: PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			ModuleMode: ModuleReadonly,
			Env: append(os.Environ(), "CGO_ENABLED=0", "GOENV=off"),
			GOOS: "linux",
			GOARCH: "amd64",
		},
		rules: cache.DigestOf([]byte("rules")),
		needsBuild: true,
	}
	prepare := func(in input) *packageRunCache {
		t.Helper()
		runCache, err := preparePackageRunCache(
			context.Background(),
			plan,
			in.options,
			in.rules,
			in.needsBuild,
		)
		if err != nil || runCache == nil {
			t.Fatalf("preparePackageRunCache() = %v, %v", runCache, err)
		}
		return runCache
	}
	runCache := prepare(base)
	for name, change := range
		map[string]func(
			*input,
		){
			"rule metadata": func(in *input) {
				in.rules = cache.DigestOf([]byte("other rules"))
			},
			"source file limit": func(in *input) {
				in.options.MaxSourceFiles = 1
			},
			"contracts": func(in *input) {
				in.options.Contracts = set
			},
			"tests": func(in *input) {
				in.options.Tests = true
			},
		} {
		changed := base
		change(&changed)
		if prepare(changed).key == runCache.key {
			t.Errorf("changing the %s kept the run key", name)
		}
	}
	// What an embed pattern leaves out is part of the package build facts.
	hidden := filepath.Join(root, "assets", ".hidden")
	if err := os.WriteFile(hidden, []byte("x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	backdate()
	if prepare(base).key == runCache.key {
		t.Error("a new embed exclusion kept the run key")
	}
	if err := os.Remove(hidden); err != nil {
		t.Fatal(err)
	}
	backdate()
	stale := PackageResult{
		DirectoryReads: map[string]map[string]cache.Digest{
			packagelayout.Rule.ID: {root: cache.DigestOf([]byte("stale listing"))},
		},
	}
	// A result whose directory no longer lists as it read it is not
	// stored at all.
	if err := runCache.store(context.Background(), stale, packageRunCore{}); err != nil {
		t.Fatal(err)
	}
	if _, found, err := store.Get(context.Background(), runCache.key); err != nil || found {
		t.Fatalf("a stale listing was stored: %t, %v", found, err)
	}
	var result PackageResult
	if _, hit, err := runCache.restore(context.Background(), nil, nil, nil, &result);
		err != nil || hit {
		t.Fatalf("restore() hit = %t, err = %v, want a stale listing to miss", hit, err)
	}
	current, err := packagelayout.ListingDigest(root)
	if err != nil {
		t.Fatal(err)
	}
	stale.DirectoryReads[packagelayout.Rule.ID][root] = current
	// Packages that saw the directory list differently read it at
	// different times, so the run is not stored either.
	mixed := packageRunCore{
		directoryReads: map[string]map[string]map[string]cache.Digest{
			"example.com/limits": {packagelayout.Rule.ID: {root: current}},
			"example.com/other": {
				packagelayout.
					Rule.
					ID: {root: cache.DigestOf([]byte("earlier listing"))},
			},
		},
	}
	if err := runCache.store(context.Background(), stale, mixed); err != nil {
		t.Fatal(err)
	}
	if _, found, err := store.Get(context.Background(), runCache.key); err != nil || found {
		t.Fatalf("a run with mixed listings was stored: %t, %v", found, err)
	}
	if err := runCache.store(context.Background(), stale, packageRunCore{}); err != nil {
		t.Fatal(err)
	}
	if _, hit, err := runCache.restore(context.Background(), nil, nil, nil, &result);
		err != nil || !hit {
		t.Fatalf("restore() hit = %t, err = %v, want the current listing to hit", hit, err)
	}
	// A directory change that touches no Go file can change which
	// directories the run reads. The new result is stored behind the old
	// manifest's chain and found again. A run key of its own keeps the
	// results stored above out of the chain.
	runCache = &packageRunCache{
		plan: runCache.plan,
		key: cache.Key(cache.DigestOf([]byte("layout run"))),
		stamps: runCache.stamps,
	}
	layout := t.TempDir()
	listing := func(directory string) cache.Digest {
		t.Helper()
		digest, err := packagelayout.ListingDigest(directory)
		if err != nil {
			t.Fatal(err)
		}
		return digest
	}
	first := PackageResult{
		DirectoryReads: map[string]map[string]cache.Digest{
			packagelayout.Rule.ID: {layout: listing(layout)},
		},
		RootPackagePaths: []string{"first"},
	}
	if err := runCache.store(context.Background(), first, packageRunCore{}); err != nil {
		t.Fatal(err)
	}
	if _, hit, err := runCache.restore(context.Background(), nil, nil, nil, &result);
		err != nil || !hit {
		t.Fatalf("restore() hit = %t, err = %v, want the first result", hit, err)
	}
	nested := filepath.Join(layout, "nested")
	if err := os.Mkdir(nested, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, hit, err := runCache.restore(context.Background(), nil, nil, nil, &result);
		err != nil || hit {
		t.Fatalf("restore() hit = %t, err = %v, want a changed listing to miss", hit, err)
	}
	second := PackageResult{
		DirectoryReads: map[string]map[string]cache.Digest{
			packagelayout.Rule.ID: {layout: listing(layout), nested: listing(nested)},
		},
		RootPackagePaths: []string{"second"},
	}
	if err := runCache.store(context.Background(), second, packageRunCore{}); err != nil {
		t.Fatal(err)
	}
	result = PackageResult{}
	if _, hit, err := runCache.restore(context.Background(), nil, nil, nil, &result);
		err != nil || !hit || !slices.Equal(result.RootPackagePaths, []string{"second"}) {
		t.Fatalf(
			"restore() after the read directories changed = %t, %v, %v, want the second result",
			hit,
			err,
			result.RootPackagePaths,
		)
	}
}

// TestPackageRunCacheStoresWhenTheBuildCacheChanges covers a run with tests,
// whose test mains the go command generates into its build cache: building
// during the run writes new entries there and refreshes the times of reused
// ones, which must not keep the run from being stored.
func TestPackageRunCacheStoresWhenTheBuildCacheChanges(t *testing.T) {
	t.Parallel()

	buildCache := t.TempDir()
	// A module inside the build cache is still keyed by content: only the
	// cache's own outputs are known by their names.
	root := filepath.Join(buildCache, "module")
	if err := os.Mkdir(root, 0o755); err != nil {
		t.Fatal(err)
	}
	for path, contents := range
		map[string]string{
			"go.mod": "module example.com/tested\n\ngo 1.26.0\n",
			"tested.go": "package tested\n",
			"tested_test.go": "package tested\nimport \"testing\"\nfunc TestNothing(t *testing.T) {}\n",
		} {
		if err := os.WriteFile(filepath.Join(root, path), []byte(contents), 0o600);
			err != nil {
			t.Fatal(err)
		}
	}
	old := time.Now().Add(-time.Hour)
	for _, path := range
		[]string{
			root,
			filepath.Join(root, "go.mod"),
			filepath.Join(root, "tested.go"),
			filepath.Join(root, "tested_test.go"),
		} {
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
	options := PackageLoadOptions{
		Dir: root,
		Patterns: []string{"."},
		Tests: true,
		ModuleMode: ModuleReadonly,
		Env: append(
			os.Environ(),
			"CGO_ENABLED=0",
			"GOENV=off",
			"GOCACHE=" + buildCache + "/",
			"GOCACHEPROG=",
		),
		GOOS: "linux",
		GOARCH: "amd64",
	}
	// The first listing generates the test main; files written moments ago
	// are too recent to key, so the cache's files are aged first.
	if _, err := preparePackageRunCache(
		context.Background(),
		plan,
		options,
		cache.DigestOf([]byte("rules")),
		false,
	);
		err != nil {
		t.Fatal(err)
	}
	age := func(when time.Time) {
		t.Helper()
		if err := filepath.WalkDir(
			buildCache,
			func(path string, _ os.DirEntry, err error) error {
				if err != nil {
					return err
				}
				if path == root {
					return filepath.SkipDir
				}
				return os.Chtimes(path, when, when)
			},
		);
			err != nil {
			t.Fatal(err)
		}
	}
	age(old)
	runCache, err := preparePackageRunCache(
		context.Background(),
		plan,
		options,
		cache.DigestOf([]byte("rules")),
		false,
	)
	if err != nil || runCache == nil {
		t.Fatalf("preparePackageRunCache() = %v, %v", runCache, err)
	}
	// A build during the run adds an entry to every cache directory and
	// refreshes the times of the files it reuses.
	entries, err := os.ReadDir(buildCache)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.IsDir() && entry.Name() != "module" {
			if err := os.WriteFile(
				filepath.Join(buildCache, entry.Name(), "new-d"),
				nil,
				0o600,
			);
				err != nil {
				t.Fatal(err)
			}
		}
	}
	age(time.Now())
	if err := runCache.store(context.Background(), PackageResult{}, packageRunCore{});
		err != nil {
		t.Fatal(err)
	}
	if _, found, err := store.Get(context.Background(), runCache.key); err != nil || !found {
		t.Fatalf("store after a build-cache change: found = %t, err = %v", found, err)
	}
	source := filepath.Join(root, "tested.go")
	if err := os.WriteFile(source, []byte("package tested // edit\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(source, old, old); err != nil {
		t.Fatal(err)
	}
	age(old)
	edited, err := preparePackageRunCache(
		context.Background(),
		plan,
		options,
		cache.DigestOf([]byte("rules")),
		false,
	)
	if err != nil || edited == nil {
		t.Fatalf("preparePackageRunCache() after the edit = %v, %v", edited, err)
	}
	if edited.key == runCache.key {
		t.Fatal("an edit of a module inside the build cache kept the run key")
	}
}
