package analysis_test

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"

	goanalysis "golang.org/x/tools/go/analysis"
	pkgfactanalyzer "golang.org/x/tools/go/analysis/passes/pkgfact"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/cache"
	"github.com/faustbrian/glippy/internal/rules"
)

// dependencyFactCounter runs pkgfact through a shared cache and counts how
// often each package was analyzed rather than restored.
type dependencyFactCounter struct {
	t *testing.T
	registry *rules.Registry
	store *cache.Store
	mu sync.Mutex
	analyzed map[string]int
	goflags string
}

func newDependencyFactCounter(t *testing.T) *dependencyFactCounter {
	t.Helper()
	counter := &dependencyFactCounter{t: t, analyzed: map[string]int{}}
	upstream := *pkgfactanalyzer.Analyzer
	run := upstream.Run
	upstream.Run = func(pass *goanalysis.Pass) (any, error) {
		counter.mu.Lock()
		counter.analyzed[pass.Pkg.Path()]++
		counter.mu.Unlock()
		return run(pass)
	}
	options := adapterOptions("environment-facts")
	options.Metadata.Requirement = rules.RequireTypes
	options.ReadOnlyAudited = true
	adapted, err := analysis.AdaptAnalyzer(&upstream, options)
	if err != nil {
		t.Fatal(err)
	}
	counter.registry, err = rules.NewRegistry(adapted)
	if err != nil {
		t.Fatal(err)
	}
	counter.store, err = cache.Open(filepath.Join(t.TempDir(), "cache"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(
		func() {
			if err := counter.store.Close(); err != nil {
				t.Error(err)
			}
		},
	)
	return counter
}

// lint runs the rule over the patterns from dir, with the cache unless
// uncached is set.
func (c *dependencyFactCounter) lint(
	dir string,
	overlay map[string][]byte,
	uncached bool,
	patterns ...string,
) analysis.PackageResult {
	c.t.Helper()
	runOptions := analysis.RunOptions{Preset: rules.PresetCorrectness}
	if !uncached {
		runOptions.Cache = packageAnalyzerCacheOptions(c.store)
	}
	result, err := analysis.RunPackages(
		context.Background(),
		c.registry,
		runOptions,
		analysis.PackageLoadOptions{
			Dir: dir,
			Patterns: patterns,
			ModuleMode: analysis.ModuleReadonly,
			Env: append(
				os.Environ(),
				"CGO_ENABLED=0",
				"GOENV=off",
				"GOFLAGS=" + c.goflags,
			),
			GOOS: runtime.GOOS,
			GOARCH: runtime.GOARCH,
			Overlay: overlay,
		},
	)
	if err != nil {
		c.t.Fatal(err)
	}
	return result
}

func (c *dependencyFactCounter) count(path string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.analyzed[path]
}

// assertFinding fails unless some finding of result mentions want.
func assertFinding(t *testing.T, result analysis.PackageResult, want string) {
	t.Helper()
	var messages []string
	for _, file := range result.Files {
		for _, diagnostic := range file.Diagnostics {
			messages = append(messages, diagnostic.Message)
		}
	}
	if !slices.ContainsFunc(
		messages,
		func(message string) bool {
			return strings.Contains(message, want)
		},
	) {
		t.Fatalf("no finding mentions %q: %q", want, messages)
	}
}

func writeDependencyFactFixture(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for path, contents := range files {
		writeTypesFixture(t, filepath.Join(root, path), contents)
	}
	backdate(t, root)
}

// TestRunPackagesKeepsDependencyFactsAcrossRootOverlays covers the language
// server, which overlays every open root file: a keystroke in a root keeps
// its dependencies' keys, while an overlay of a dependency's own file still
// recomputes it.
func TestRunPackagesKeepsDependencyFactsAcrossRootOverlays(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeDependencyFactFixture(
		t,
		root,
		map[string]string{
			"go.mod": "module example.com/app\n\ngo 1.26.0\n\nrequire example.com/one v0.0.0\n\nreplace example.com/one => ./one\n",
			"one/go.mod": "module example.com/one\n\ngo 1.26.0\n",
			"one/one.go": "package one\nconst _greeting_ = \"one\"\n",
			"one/ignored.go": "//go:build ignore\n\npackage one\n",
			"a/a.go": "package a\nimport _ \"example.com/one\"\n",
			"a/a_test.go": "package a\n",
		},
	)
	counter := newDependencyFactCounter(t)
	rootFile := filepath.Join(root, "a", "a.go")
	testFile := filepath.Join(root, "a", "a_test.go")
	counter.lint(root, nil, false, "./...")
	if got := counter.count("example.com/one"); got != 1 {
		t.Fatalf("the first run analyzed one %d times, want 1", got)
	}
	for i, overlay := range
		[]map[string][]byte{
			{rootFile: []byte("package a\nimport _ \"example.com/one\"\nvar _ = 1\n")},
			{
				rootFile: []byte(
					"package a\nimport _ \"example.com/one\"\nvar _ = 2\n",
				),
				testFile: []byte("package a\nvar _ = 2\n"),
			},
		} {
		before := counter.count("example.com/one")
		restored := counter.lint(root, overlay, false, "./...")
		if got := counter.count("example.com/one"); got != before {
			t.Fatalf("root overlay %d analyzed one again", i)
		}
		assertFinding(t, restored, `greeting="one"`)
		uncached := counter.lint(root, overlay, true, "./...")
		if !reflect.DeepEqual(restored.Files, uncached.Files) {
			t.Fatalf(
				"restored facts changed the findings:\n%#v\n%#v",
				restored.Files,
				uncached.Files,
			)
		}
	}
	// An overlay of the dependency's own compiled file, of its go.mod, or of
	// a file it does not compile still recomputes it.
	for name, overlay := range
		map[string]map[string][]byte{
			"compiled file": {
				filepath.Join(
					root,
					"one",
					"one.go",
				): []byte("package one\nconst _greeting_ = \"edited\"\n"),
			},
			"go.mod": {
				filepath.Join(
					root,
					"one",
					"go.mod",
				): []byte("module example.com/one\n\ngo 1.26.0\n\n// edited\n"),
			},
			"ignored file": {
				filepath.Join(
					root,
					"one",
					"ignored.go",
				): []byte("//go:build ignore\n\npackage one\n\n// edited\n"),
			},
		} {
		before := counter.count("example.com/one")
		result := counter.lint(root, overlay, false, "./...")
		if got := counter.count("example.com/one"); got != before + 1 {
			t.Fatalf(
				"an overlay of one's %s ran it %d more times, want 1",
				name,
				got - before,
			)
		}
		if name == "compiled file" {
			assertFinding(t, result, `greeting="edited"`)
		}
	}
}

// TestRunPackagesKeepsDependencyFactsAcrossDirectories covers the same
// package run from the module root and from its own directory.
func TestRunPackagesKeepsDependencyFactsAcrossDirectories(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeDependencyFactFixture(
		t,
		root,
		map[string]string{
			"go.mod": "module example.com/app\n\ngo 1.26.0\n\nrequire example.com/one v0.0.0\n\nreplace example.com/one => ./one\n",
			"one/go.mod": "module example.com/one\n\ngo 1.26.0\n",
			"one/one.go": "package one\nconst _greeting_ = \"one\"\n",
			"a/a.go": "package a\nimport _ \"example.com/one\"\n",
		},
	)
	counter := newDependencyFactCounter(t)
	counter.lint(root, nil, false, "./a")
	restored := counter.lint(filepath.Join(root, "a"), nil, false, ".")
	if got := counter.count("example.com/one"); got != 1 {
		t.Fatalf("a run from another directory analyzed one %d times, want 1", got)
	}
	assertFinding(t, restored, `greeting="one"`)
	uncached := counter.lint(filepath.Join(root, "a"), nil, true, ".")
	if !reflect.DeepEqual(restored.Files, uncached.Files) {
		t.Fatalf(
			"restored facts changed the findings:\n%#v\n%#v",
			restored.Files,
			uncached.Files,
		)
	}
	// A relative path in GOFLAGS resolves against the directory, which
	// then stays part of every key.
	counter.goflags = "-mod=readonly"
	counter.lint(root, nil, false, "./a")
	before := counter.count("example.com/one")
	counter.lint(filepath.Join(root, "a"), nil, false, ".")
	if got := counter.count("example.com/one"); got != before + 1 {
		t.Fatalf(
			"with GOFLAGS set, another directory ran one %d more times, want 1",
			got - before,
		)
	}
}

// TestRunPackagesKeepsDependencyFactsAcrossWorkspaceModules covers a
// narrower pattern in a workspace, which reaches fewer main modules: the
// dependencies it still imports restore, and a main module's go.mod stays
// part of its own packages' keys.
func TestRunPackagesKeepsDependencyFactsAcrossWorkspaceModules(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeDependencyFactFixture(
		t,
		root,
		map[string]string{
			"go.work": "go 1.26.0\n\nuse (\n\t./m1\n\t./m2\n)\n\nreplace example.com/one => ./one\n",
			"one/go.mod": "module example.com/one\n\ngo 1.26.0\n",
			"one/one.go": "package one\nconst _greeting_ = \"one\"\n",
			"m1/go.mod": "module example.com/m1\n\ngo 1.26.0\n\nrequire example.com/one v0.0.0\n",
			"m1/a/a.go": "package a\nimport (\n\t_ \"example.com/one\"\n\t_ \"example.com/m1/lib\"\n)\n",
			"m1/lib/lib.go": "package lib\nconst _greeting_ = \"lib\"\n",
			"m2/go.mod": "module example.com/m2\n\ngo 1.26.0\n",
			"m2/b/b.go": "package b\n",
		},
	)
	counter := newDependencyFactCounter(t)
	counter.lint(root, nil, false, "./m1/a", "./m2/...")
	restored := counter.lint(root, nil, false, "./m1/a")
	if got := counter.count("example.com/one"); got != 1 {
		t.Fatalf("the narrower run analyzed one %d times, want 1", got)
	}
	if got := counter.count("example.com/m1/lib"); got != 1 {
		t.Fatalf("the narrower run analyzed lib %d times, want 1", got)
	}
	assertFinding(t, restored, `greeting="one"`)
	uncached := counter.lint(root, nil, true, "./m1/a")
	if !reflect.DeepEqual(restored.Files, uncached.Files) {
		t.Fatalf(
			"restored facts changed the findings:\n%#v\n%#v",
			restored.Files,
			uncached.Files,
		)
	}
	// lib's main module go.mod is part of lib's key, but not of one's.
	writeDependencyFactFixture(
		t,
		root,
		map[string]string{
			"m1/go.mod": "module example.com/m1\n\ngo 1.26.0\n\nrequire example.com/one v0.0.0\n\n// edited\n",
		},
	)
	counter.lint(root, nil, false, "./m1/a")
	if got := counter.count("example.com/m1/lib"); got != 3 {
		t.Fatalf("after editing m1's go.mod lib ran %d times, want 3", got)
	}
	if got := counter.count("example.com/one"); got != 2 {
		t.Fatalf("after editing m1's go.mod one ran %d times, want 2", got)
	}
}
