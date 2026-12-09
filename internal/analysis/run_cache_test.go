package analysis_test

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	pkgfactanalyzer "golang.org/x/tools/go/analysis/passes/pkgfact"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/cache"
	"github.com/faustbrian/glippy/internal/rules"
)

// backdate gives every file and directory under root an old modification
// time, so the cache's recent-edit rule leaves them keyable.
func backdate(t *testing.T, root string) {
	t.Helper()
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
}

// runCacheRunner returns a function that runs the pkgfact analyzer over
// root, with or without the whole-run cache under cacheRoot, and reports
// the result and its number of package loads.
func runCacheRunner(
	t *testing.T,
	root string,
	cacheRoot string,
	mode analysis.ModuleMode,
) func(cached bool, session ...*analysis.PackageSession) (analysis.PackageResult, uint64) {
	t.Helper()
	options := analysis.AnalyzerAdapterOptions{
		Metadata: analysisMetadata("run-cache-facts", rules.NodeFile, false),
		ReadOnlyAudited: true,
	}
	options.Metadata.Requirement = rules.RequireTypes
	adapted, err := analysis.AdaptAnalyzer(pkgfactanalyzer.Analyzer, options)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := rules.NewRegistry(adapted)
	if err != nil {
		t.Fatal(err)
	}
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
	run := func(
		cached bool,
		session ...*analysis.PackageSession,
	) (analysis.PackageResult, uint64) {
		t.Helper()
		statistics := analysis.NewStatistics()
		runOptions := analysis.RunOptions{
			Preset: rules.PresetCorrectness,
			Statistics: statistics,
		}
		if len(session) > 0 {
			runOptions.PackageSession = session[0]
		}
		if cached {
			runOptions.Cache = &analysis.PackageCacheOptions{
				Store: store,
				ToolVersion: "v0.1.0",
				BuildGoVersion: "go1.27",
				SourceGoVersion: "1.26",
				Configuration: cache.DigestOf([]byte("configuration")),
				FormatterMode: "glippy-v1",
				WholeRun: true,
			}
		}
		result, err := analysis.RunPackages(
			context.Background(),
			registry,
			runOptions,
			analysis.PackageLoadOptions{
				Dir: root,
				Patterns: []string{"."},
				ModuleMode: mode,
				Env: append(os.Environ(), "CGO_ENABLED=0", "GOENV=off"),
				GOOS: "linux",
				GOARCH: "amd64",
			},
		)
		if err != nil {
			t.Fatal(err)
		}
		return result, statistics.Snapshot().PackageLoads.Calls
	}
	return run
}

func TestRunPackagesRestoresAnUnchangedRunWithoutLoading(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	write := func(path, contents string) {
		t.Helper()
		full := filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("go.mod", "module example.com/adapter\n\ngo 1.26.0\n")
	write("leaf/leaf.go", "package leaf\ntype T int\nconst _greeting_ = \"hello\"\n")
	write(
		"adapter.go",
		"package adapter\nimport (\n\t_ \"embed\"\n\t. \"example.com/adapter/leaf\"\n)\n//go:embed asset.txt\nvar asset string\nvar _ T\n",
	)
	write("asset.txt", "asset\n")
	backdate(t, root)
	cacheRoot := filepath.Join(t.TempDir(), "cache")
	run := runCacheRunner(t, root, cacheRoot, analysis.ModuleReadonly)
	message := func(result analysis.PackageResult) string {
		t.Helper()
		for _, file := range result.Files {
			for _, diagnostic := range file.Diagnostics {
				return diagnostic.Message
			}
		}
		return ""
	}
	uncached, _ := run(false)
	if message(uncached) != `greeting="hello"` {
		t.Fatalf("uncached message = %q", message(uncached))
	}
	cold, coldLoads := run(true)
	// The warm run lists the package graph and loads nothing else.
	warm, warmLoads := run(true)
	if warmLoads != 1 || coldLoads <= warmLoads {
		t.Fatalf(
			"package loads cold = %d, warm = %d, want warm to list only",
			coldLoads,
			warmLoads,
		)
	}
	// A package session keeps its own loaded packages, so it always loads.
	if _, loads := run(true, analysis.NewPackageSession()); loads == 1 {
		t.Fatal("a package session run restored the whole run")
	}
	same := func(result, want analysis.PackageResult) bool {
		return reflect.DeepEqual(result.Files, want.Files) &&
			reflect.DeepEqual(result.RootPackagePaths, want.RootPackagePaths) &&
			reflect.DeepEqual(
				result.DependencyPackagePaths,
				want.DependencyPackagePaths,
			) &&
			reflect.DeepEqual(result.LoadDiagnostics, want.LoadDiagnostics) &&
			reflect.DeepEqual(result.SourceProblems, want.SourceProblems) &&
			reflect.DeepEqual(result.DirectoryReads, want.DirectoryReads) &&
			reflect.DeepEqual(result.Sources.Paths(), want.Sources.Paths())
	}
	for _, result := range []analysis.PackageResult{cold, warm} {
		if !same(result, uncached) {
			t.Fatalf(
				"cached result differs from an uncached run:\n%#v\n%#v",
				result,
				uncached,
			)
		}
	}
	// An embedded file is not a Go source, yet removing it fails the load;
	// the cached run must report that too, and match an uncached run.
	if err := os.Remove(filepath.Join(root, "asset.txt")); err != nil {
		t.Fatal(err)
	}
	backdate(t, root)
	missingUncached, _ := run(false)
	missing, missingLoads := run(true)
	if missingLoads == 1 ||
		len(missingUncached.LoadDiagnostics) == 0 ||
		!same(missing, missingUncached) {
		t.Fatalf(
			"after removing an embedded file package loads = %d, load diagnostics = %v, cached = %v",
			missingLoads,
			missingUncached.LoadDiagnostics,
			missing.LoadDiagnostics,
		)
	}
	write("asset.txt", "asset\n")
	backdate(t, root)
	// A dependency edit, backdated so the key and not the recent-edit rule
	// decides, reruns the whole analysis with the new facts.
	write("leaf/leaf.go", "package leaf\ntype T int\nconst _greeting_ = \"changed\"\n")
	backdate(t, root)
	edited, editedLoads := run(true)
	if editedLoads == 1 || message(edited) != `greeting="changed"` {
		t.Fatalf(
			"after a dependency edit message = %q, package loads = %d",
			message(edited),
			editedLoads,
		)
	}
	// An edit that keeps the size and modification time of a file outside
	// the module cache and the Go root still reruns: its contents are keyed.
	sameSizeEdit(t, filepath.Join(root, "leaf", "leaf.go"), "changed", "CHANGED")
	if result, loads := run(true); loads == 1 || message(result) != `greeting="CHANGED"` {
		t.Fatalf(
			"after a same-size edit message = %q, package loads = %d",
			message(result),
			loads,
		)
	}
	sameSizeEdit(t, filepath.Join(root, "leaf", "leaf.go"), "CHANGED", "changed")
	// A corrupt cache costs a full run and changes no finding.
	if err := filepath.WalkDir(
		cacheRoot,
		func(path string, entry os.DirEntry, err error) error {
			if err == nil && entry.Type().IsRegular() {
				return os.WriteFile(path, []byte("corrupt"), 0o600)
			}
			return err
		},
	);
		err != nil {
		t.Fatal(err)
	}
	recovered, recoveredLoads := run(true)
	if recoveredLoads == 1 || !reflect.DeepEqual(recovered.Files, edited.Files) {
		t.Fatalf(
			"after corruption package loads = %d, files equal = %t",
			recoveredLoads,
			reflect.DeepEqual(recovered.Files, edited.Files),
		)
	}
	// A run whose load failed is never stored: the key lists packages but
	// does not build them, so it cannot tell a failure from success.
	write("broken.go", "package adapter\nvar _ = undefined\n")
	backdate(t, root)
	for range 2 {
		failed, failedLoads := run(true)
		if failedLoads == 1 || len(failed.LoadDiagnostics) == 0 {
			t.Fatalf(
				"failed load package loads = %d, load diagnostics = %v",
				failedLoads,
				failed.LoadDiagnostics,
			)
		}
	}
	if err := os.Remove(filepath.Join(root, "broken.go")); err != nil {
		t.Fatal(err)
	}
	// A file modified moments ago is too recent to key, so the run is not
	// cached and still correct.
	write(
		"adapter.go",
		"package adapter\nimport (\n\t_ \"embed\"\n\t. \"example.com/adapter/leaf\"\n)\n//go:embed asset.txt\nvar asset string\nvar _ T\nvar _ = 1\n",
	)
	for range 2 {
		recent, recentLoads := run(true)
		if recentLoads == 1 || message(recent) != `greeting="changed"` {
			t.Fatalf(
				"after a recent edit message = %q, package loads = %d",
				message(recent),
				recentLoads,
			)
		}
	}
}

// sameSizeEdit replaces old with replacement, of the same length, in path
// and restores the file's modification time, so only its contents differ.
func sameSizeEdit(t *testing.T, path, old, replacement string) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	contents, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	edited := strings.Replace(string(contents), old, replacement, 1)
	if len(edited) != len(contents) || edited == string(contents) {
		t.Fatalf("edit of %s changes its size or nothing", path)
	}
	if err := os.WriteFile(path, []byte(edited), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
}

// TestRunPackagesKeysVendoredSourcesByContent covers a vendored dependency:
// it lives in the user's tree and can change in place, so an edit keeping
// its size and time still reruns the analysis.
func TestRunPackagesKeysVendoredSourcesByContent(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	write := func(path, contents string) {
		t.Helper()
		full := filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("go.mod", "module example.com/app\n\ngo 1.26.0\n\nrequire example.com/dep v1.0.0\n")
	write(
		"vendor/modules.txt",
		"# example.com/dep v1.0.0\n## explicit; go 1.26.0\nexample.com/dep\n",
	)
	write(
		"vendor/example.com/dep/dep.go",
		"package dep\ntype T int\nconst _greeting_ = \"hello\"\n",
	)
	write("app.go", "package app\nimport _ \"example.com/dep\"\n")
	backdate(t, root)
	run := runCacheRunner(t, root, filepath.Join(t.TempDir(), "cache"), analysis.ModuleVendor)
	message := func(result analysis.PackageResult) string {
		for _, file := range result.Files {
			for _, diagnostic := range file.Diagnostics {
				return diagnostic.Message
			}
		}
		return ""
	}
	run(true)
	if result, loads := run(true); loads != 1 || message(result) != `greeting="hello"` {
		t.Fatalf("warm message = %q, package loads = %d", message(result), loads)
	}
	sameSizeEdit(
		t,
		filepath.Join(root, "vendor", "example.com", "dep", "dep.go"),
		"hello",
		"HELLO",
	)
	if result, loads := run(true); loads == 1 || message(result) != `greeting="HELLO"` {
		t.Fatalf(
			"after a same-size vendored edit message = %q, package loads = %d",
			message(result),
			loads,
		)
	}
}
