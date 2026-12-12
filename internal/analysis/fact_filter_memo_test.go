package analysis_test

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/mod/module"
	modzip "golang.org/x/mod/zip"

	goanalysis "golang.org/x/tools/go/analysis"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/cache"
	"github.com/faustbrian/glippy/internal/rules"
)

type memoExportFact struct {
	Value string
}

func (*memoExportFact) AFact() {}

// TestRunPackagesKeepsDependencyFactFilterAnswers covers the dependency fact
// filter's answers: a later run reuses them without filtering unchanged
// dependencies again, and an edited dependency is filtered anew.
func TestRunPackagesKeepsDependencyFactFilterAnswers(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeTypesFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/memo\n\ngo 1.26.0\n",
	)
	writeTypesFixture(
		t,
		filepath.Join(root, "dep", "dep.go"),
		"package dep\n\nconst Value = 1\n",
	)
	writeTypesFixture(
		t,
		filepath.Join(root, "memo.go"),
		"package memo\n\nimport \"example.com/memo/dep\"\n\nvar _ = dep.Value\n",
	)
	backdate(t, root)
	analyzer, filtered := memoExportsAnalyzer()
	registry := memoExportsRegistry(t, analyzer, filtered)
	cacheRoot := filepath.Join(t.TempDir(), "cache")
	store, err := cache.Open(cacheRoot)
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
	run := func() (string, int64) {
		t.Helper()
		filtered.Store(0)
		result, err := analysis.RunPackages(
			context.Background(),
			registry,
			analysis.RunOptions{
				Preset: rules.PresetCorrectness,
				Cache: packageAnalyzerCacheOptions(store),
			},
			packageAnalyzerCacheLoadOptions(root),
		)
		if err != nil {
			t.Fatal(err)
		}
		messages := ""
		for _, file := range result.Files {
			for _, diagnostic := range file.Diagnostics {
				messages += diagnostic.Message + "\n"
			}
		}
		return messages, filtered.Load()
	}
	if messages, calls := run(); messages != "" || calls == 0 {
		t.Fatalf("cold run: messages %q, filter calls %d", messages, calls)
	}
	if messages, calls := run(); messages != "" || calls != 0 {
		t.Fatalf("warm run: messages %q, filter calls %d, want none", messages, calls)
	}
	// An answer of the wrong shape, with a valid envelope, is filtered anew
	// and replaced rather than failing the run as a conflict.
	if replaced := replaceCachedPayloads(
		t,
		store,
		cacheRoot,
		func(payload []byte) bool {
			return len(payload) == 1
		},
		[]byte("xx"),
	);
		replaced == 0 {
		t.Fatal("no filter answer to rewrite")
	}
	if messages, calls := run(); messages != "" || calls == 0 {
		t.Fatalf("over malformed answers: messages %q, filter calls %d", messages, calls)
	}
	if messages, calls := run(); messages != "" || calls != 0 {
		t.Fatalf(
			"after replacing answers: messages %q, filter calls %d, want none",
			messages,
			calls,
		)
	}
	writeTypesFixture(
		t,
		filepath.Join(root, "dep", "dep.go"),
		"package dep\n\n// EXPORTS\nconst Value = 1\n",
	)
	backdate(t, root)
	if messages, calls := run(); messages != "import exports: EXPORTS\n" || calls == 0 {
		t.Fatalf("after editing dep: messages %q, filter calls %d", messages, calls)
	}
}

// TestRunPackagesNoticesEditedModuleCacheSources covers a dependency in the
// module cache, whose sources are identified by size and modification time
// rather than read: an edit there, as -modcacherw allows, must still reach
// the dependency fact filter and the facts.
func TestRunPackagesNoticesEditedModuleCacheSources(t *testing.T) {
	t.Parallel()

	proxy := t.TempDir()
	library := filepath.Join(t.TempDir(), "lib")
	writeTypesFixture(
		t,
		filepath.Join(library, "go.mod"),
		"module example.com/lib\n\ngo 1.26.0\n",
	)
	writeTypesFixture(
		t,
		filepath.Join(library, "lib.go"),
		"package lib\n\n// EXPORTS one\nconst Value = 1\n",
	)
	version := filepath.Join(proxy, "example.com", "lib", "@v")
	if err := os.MkdirAll(version, 0o755); err != nil {
		t.Fatal(err)
	}
	archive, err := os.Create(filepath.Join(version, "v1.0.0.zip"))
	if err != nil {
		t.Fatal(err)
	}
	if err := modzip.CreateFromDir(
		archive,
		module.Version{Path: "example.com/lib", Version: "v1.0.0"},
		library,
	);
		err != nil {
		t.Fatal(err)
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	for name, contents := range
		map[string]string{
			"list": "v1.0.0\n",
			"v1.0.0.info": "{\"Version\":\"v1.0.0\",\"Time\":\"2026-01-01T00:00:00Z\"}\n",
			"v1.0.0.mod": "module example.com/lib\n\ngo 1.26.0\n",
		} {
		writeTypesFixture(t, filepath.Join(version, name), contents)
	}
	root := t.TempDir()
	writeTypesFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/app\n\ngo 1.26.0\n\nrequire example.com/lib v1.0.0\n",
	)
	writeTypesFixture(
		t,
		filepath.Join(root, "app.go"),
		"package app\n\nimport \"example.com/lib\"\n\nvar _ = lib.Value\n",
	)
	moduleCache := t.TempDir()
	environment := append(
		os.Environ(),
		"GOMODCACHE=" + moduleCache,
		"GOPROXY=file://" + filepath.ToSlash(proxy),
		"GOSUMDB=off",
		"GOFLAGS=-modcacherw",
		"GOTOOLCHAIN=local",
		"CGO_ENABLED=0",
		"GOENV=off",
	)
	tidy := exec.Command("go", "mod", "tidy")
	tidy.Dir = root
	tidy.Env = environment
	if output, err := tidy.CombinedOutput(); err != nil {
		t.Fatalf("go mod tidy: %v\n%s", err, output)
	}
	backdate(t, root)
	backdate(t, moduleCache)
	analyzer, filtered := memoExportsAnalyzer()
	registry := memoExportsRegistry(t, analyzer, filtered)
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
	run := func() (string, int64) {
		t.Helper()
		filtered.Store(0)
		result, err := analysis.RunPackages(
			context.Background(),
			registry,
			analysis.RunOptions{
				Preset: rules.PresetCorrectness,
				Cache: packageAnalyzerCacheOptions(store),
			},
			analysis.PackageLoadOptions{
				Dir: root,
				Patterns: []string{"."},
				ModuleMode: analysis.ModuleReadonly,
				Env: environment,
				GOOS: runtime.GOOS,
				GOARCH: runtime.GOARCH,
			},
		)
		if err != nil {
			t.Fatal(err)
		}
		messages := ""
		for _, file := range result.Files {
			for _, diagnostic := range file.Diagnostics {
				messages += diagnostic.Message + "\n"
			}
		}
		return messages, filtered.Load()
	}
	if messages, calls := run(); messages != "import exports: EXPORTS one\n" || calls == 0 {
		t.Fatalf("cold run: messages %q, filter calls %d", messages, calls)
	}
	if messages, calls := run(); messages != "import exports: EXPORTS one\n" || calls != 0 {
		t.Fatalf("warm run: messages %q, filter calls %d, want none", messages, calls)
	}
	// The filter answers the edit the same way, so the facts' own key must
	// see it. The same size, a newer time: only the stamp shows the edit.
	source := filepath.Join(moduleCache, "example.com", "lib@v1.0.0", "lib.go")
	if err := os.Chmod(source, 0o644); err != nil {
		t.Fatal(err)
	}
	writeTypesFixture(t, source, "package lib\n\n// EXPORTS two\nconst Value = 1\n")
	edited := time.Now().Add(-30 * time.Minute)
	if err := os.Chtimes(source, edited, edited); err != nil {
		t.Fatal(err)
	}
	if messages, calls := run(); messages != "import exports: EXPORTS two\n" || calls == 0 {
		t.Fatalf(
			"after editing the module cache: messages %q, filter calls %d",
			messages,
			calls,
		)
	}
}

// memoExportsAnalyzer exports a fact for a package with an EXPORTS comment
// and reports in a package that imports one.
func memoExportsAnalyzer() (*goanalysis.Analyzer, *atomic.Int64) {
	return &goanalysis.Analyzer{
		Name: "memoexports",
		Doc: "reports when an import exports the fact",
		Run: func(pass *goanalysis.Pass) (any, error) {
			for _, file := range pass.Files {
				for _, comment := range file.Comments {
					text := strings.TrimSpace(comment.Text())
					if strings.HasPrefix(text, "EXPORTS") {
						pass.ExportPackageFact(&memoExportFact{Value: text})
					}
				}
			}
			for _, imported := range pass.Pkg.Imports() {
				fact := new(memoExportFact)
				if pass.ImportPackageFact(imported, fact) {
					pass.Reportf(
						pass.Files[0].Package,
						"import exports: %s",
						fact.Value,
					)
				}
			}
			return nil, nil
		},
		FactTypes: []goanalysis.Fact{new(memoExportFact)},
	}, new(atomic.Int64)
}

// memoExportsRegistry adapts the analyzer with a filter that counts calls.
func memoExportsRegistry(
	t *testing.T,
	analyzer *goanalysis.Analyzer,
	filtered *atomic.Int64,
) *rules.Registry {
	t.Helper()
	options := adapterOptions("memo-exports")
	options.Metadata.Requirement = rules.RequireTypes
	options.ReadOnlyAudited = true
	options.DependencyFactFilter = &analysis.AnalyzerDependencyFactFilter{
		Identity: "memo-exports-v1",
		PackageMayExport: func(
			sources []analysis.AnalyzerDependencyFactSource,
		) (bool, error) {
			filtered.Add(1)
			for _, source := range sources {
				if bytes.Contains(source.Bytes, []byte("EXPORTS")) {
					return true, nil
				}
			}
			return false, nil
		},
		Audited: true,
	}
	adapted, err := analysis.AdaptAnalyzer(analyzer, options)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := rules.NewRegistry(adapted)
	if err != nil {
		t.Fatal(err)
	}
	return registry
}
