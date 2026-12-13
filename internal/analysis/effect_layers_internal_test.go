package analysis

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/faustbrian/glippy/internal/cache"
	"github.com/faustbrian/glippy/internal/rules"
)

// writeEffectLayerFixture writes files under root and dates them an hour
// back, so the whole-run listing can key them.
func writeEffectLayerFixture(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for path, contents := range files {
		full := filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	old := time.Now().Add(-time.Hour)
	err := filepath.WalkDir(
		root,
		func(path string, _ fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			return os.Chtimes(path, old, old)
		},
	)
	if err != nil {
		t.Fatal(err)
	}
}

// TestListedEffectLayersMatchALoadsLayers covers the listing-derived layer
// identity the root keys use: the whole-run cache's listing names the same
// local non-root packages that a full load's effect layers load, through a
// directory replacement and a chain of local imports, with and without
// tests and dependency syntax, under a file pattern, and when the graph
// holds a local package only recompiled for a test.
func TestListedEffectLayersMatchALoadsLayers(t *testing.T) {
	t.Parallel()

	replaced := t.TempDir()
	writeEffectLayerFixture(
		t,
		replaced,
		map[string]string{
			"app/go.mod": "module example.com/app\n\ngo 1.26.0\n\nrequire example.com/lib v0.0.0\n\nreplace example.com/lib => ../lib\n",
			"app/main.go": "package main\n\nimport \"example.com/lib/a\"\n\nfunc main() { a.A() }\n",
			"app/main_test.go": "package main\n\nimport \"testing\"\n\nfunc TestMain(t *testing.T) {}\n",
			"lib/go.mod": "module example.com/lib\n\ngo 1.26.0\n",
			"lib/a/a.go": "package a\n\nimport \"example.com/lib/b\"\n\nfunc A() { b.B() }\n",
			"lib/b/b.go": "package b\n\nfunc B() { panic(1) }\n",
			"lib/c/c.go": "package c\n\nfunc C() {}\n",
		},
	)
	// g imports r and only r's external test imports g, and r has an
	// internal test, so with tests the graph holds g only recompiled for
	// r's test.
	recompiled := t.TempDir()
	writeEffectLayerFixture(
		t,
		recompiled,
		map[string]string{
			"go.mod": "module example.com/m\n\ngo 1.26.0\n",
			"r/r.go": "package r\n\nfunc R() {}\n",
			"r/r_internal_test.go": "package r\n",
			"r/r_test.go": "package r_test\n\nimport _ \"example.com/m/g\"\n",
			"g/g.go": "package g\n\nimport \"example.com/m/r\"\n\nfunc G() { r.R(); panic(1) }\n",
		},
	)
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
	for _, test := range
		[]struct {
			name string
			dir string
			patterns []string
			tests, syntax bool
		}{
			{
				name: "replaced module",
				dir: filepath.Join(replaced, "app"),
				patterns: []string{"./..."},
			},
			{
				name: "replaced module with tests",
				dir: filepath.Join(replaced, "app"),
				patterns: []string{"./..."},
				tests: true,
			},
			{
				name: "replaced module with dependency syntax",
				dir: filepath.Join(replaced, "app"),
				patterns: []string{"./..."},
				syntax: true,
			},
			{
				name: "replaced module with tests and dependency syntax",
				dir: filepath.Join(replaced, "app"),
				patterns: []string{"./..."},
				tests: true,
				syntax: true,
			},
			{
				name: "file pattern",
				dir: filepath.Join(replaced, "app"),
				patterns: []string{
					"file=" + filepath.Join(replaced, "app", "main.go"),
				},
				tests: true,
			},
			{
				name: "test-recompiled package",
				dir: recompiled,
				patterns: []string{"./r"},
				tests: true,
			},
			{
				name: "test-recompiled package with dependency syntax",
				dir: recompiled,
				patterns: []string{"./r"},
				tests: true,
				syntax: true,
			},
		} {
		options := PackageLoadOptions{
			Dir: test.dir,
			Patterns: test.patterns,
			Tests: test.tests,
			LoadDependencySyntax: test.syntax,
			ModuleMode: ModuleReadonly,
			Env: append(os.Environ(), "GOFLAGS=", "GOENV=off", "CGO_ENABLED=0"),
			GOOS: runtime.GOOS,
			GOARCH: runtime.GOARCH,
			Requirement: rules.RequireTypes,
			LoadEffectFacts: true,
			rootEffectLayer: true,
		}
		runCache, err := preparePackageRunCache(
			context.Background(),
			&packageCachePlan{
				options: PackageCacheOptions{
					Store: store,
					ToolVersion: "v0.1.0",
					BuildGoVersion: "go1.27",
					SourceGoVersion: "1.26",
					Configuration: cache.DigestOf([]byte("configuration")),
					FormatterMode: "glippy-v1",
					WholeRun: true,
				},
			},
			options,
			cache.DigestOf(nil),
			false,
		)
		if err != nil || runCache == nil {
			t.Fatalf("%s: preparePackageRunCache() = %v, %v", test.name, runCache, err)
		}
		loaded, err := LoadPackages(context.Background(), options)
		if err != nil {
			t.Fatal(err)
		}
		if loaded.effectFacts == nil {
			t.Fatalf("%s: the load derived no effect facts", test.name)
		}
		if runCache.effectLayers != loaded.effectFacts.layers {
			t.Errorf(
				"%s: listed effect layers %x, a full load's %x",
				test.name,
				runCache.effectLayers,
				loaded.effectFacts.layers,
			)
		}
		if runCache.effectLayers == cache.DigestOf(nil) {
			t.Errorf("%s: the fixture has no effect layers to compare", test.name)
		}
	}
}

// TestListedEffectLayersFollowGivenPrefixes covers a load given the whole
// run's module prefixes, as a load of only some roots is: it follows them
// and still matches the listing computed with the same prefixes.
func TestListedEffectLayersFollowGivenPrefixes(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeEffectLayerFixture(
		t,
		root,
		map[string]string{
			"go.mod": "module example.com/m\n\ngo 1.26.0\n",
			"a/a.go": "package a\n\nimport \"strings\"\n\nfunc A() string { return strings.ToUpper(\"a\") }\n",
		},
	)
	options := PackageLoadOptions{
		Dir: root,
		Patterns: []string{"./..."},
		ModuleMode: ModuleReadonly,
		Env: append(os.Environ(), "GOFLAGS=", "GOENV=off", "CGO_ENABLED=0"),
		GOOS: runtime.GOOS,
		GOARCH: runtime.GOARCH,
		Requirement: rules.RequireTypes,
		LoadEffectFacts: true,
		rootEffectLayer: true,
	}
	plain, err := LoadPackages(context.Background(), options)
	if err != nil {
		t.Fatal(err)
	}
	listedRoots, err := canonicalPackages(plain.Packages)
	if err != nil {
		t.Fatal(err)
	}
	prefixes := append(effectModulePrefixes(listedRoots), "strings")
	options.effectPrefixes = prefixes
	widened, err := LoadPackages(context.Background(), options)
	if err != nil {
		t.Fatal(err)
	}
	listed, err := listedEffectLayers(listedRoots, prefixes, true)
	if err != nil {
		t.Fatal(err)
	}
	if listed != widened.effectFacts.layers || listed == plain.effectFacts.layers {
		t.Fatalf(
			"widened listed layers %x, load's %x, unwidened %x",
			listed,
			widened.effectFacts.layers,
			plain.effectFacts.layers,
		)
	}
}
