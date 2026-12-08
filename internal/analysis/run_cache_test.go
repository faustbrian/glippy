package analysis_test

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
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
	write("adapter.go", "package adapter\nimport _ \"example.com/adapter/leaf\"\n")
	backdate(t, root)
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
	run := func(cached bool) (analysis.PackageResult, uint64) {
		t.Helper()
		statistics := analysis.NewStatistics()
		runOptions := analysis.RunOptions{
			Preset: rules.PresetCorrectness,
			Statistics: statistics,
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
				ModuleMode: analysis.ModuleReadonly,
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
	for _, result := range []analysis.PackageResult{cold, warm} {
		if !reflect.DeepEqual(result.Files, uncached.Files) ||
			!reflect.DeepEqual(result.RootPackagePaths, uncached.RootPackagePaths) ||
			!reflect.DeepEqual(result.Sources.Paths(), uncached.Sources.Paths()) {
			t.Fatalf(
				"cached result differs from an uncached run:\n%#v\n%#v",
				result.Files,
				uncached.Files,
			)
		}
	}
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
	// A file modified moments ago is too recent to key, so the run is not
	// cached and still correct.
	write("adapter.go", "package adapter\nimport _ \"example.com/adapter/leaf\"\n\nvar _ = 1\n")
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
