package analysis_test

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	pkgfactanalyzer "golang.org/x/tools/go/analysis/passes/pkgfact"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/cache"
	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/source"
)

// TestRunPackagesKeepsSyntaxResultsAcrossRuns covers syntax rules, which
// read only their file: an unchanged file's results come from the cache, an
// edited file is checked again, and the output equals an uncached run.
func TestRunPackagesKeepsSyntaxResultsAcrossRuns(t *testing.T) {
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
	write("go.mod", "module example.com/files\n\ngo 1.26.0\n")
	write("a/a.go", "package a\n\n// FLAG\nconst A = 1\n")
	write("b/b.go", "package b\n\nconst B = 1\n")
	write("c/c.go", "package c\n\nconst C = 1\n")
	backdate(t, root)
	var checked atomic.Int64
	metadata := analysisMetadata("file-seen", rules.NodeFile, false)
	syntax := syntaxFileRule{
		metadata: metadata,
		run: func(ctx *rules.Context) ([]rules.Finding, error) {
			checked.Add(1)
			if !strings.Contains(string(ctx.File().Bytes()), "FLAG") {
				return nil, nil
			}
			return []rules.Finding{
				{
					MessageKey: "file.flagged",
					Message: "flagged " + filepath.Base(ctx.File().Path()),
					Range: source.Range{End: 7},
				},
			}, nil
		},
	}
	options := analysis.AnalyzerAdapterOptions{
		Metadata: analysisMetadata("syntax-cache-facts", rules.NodeFile, false),
		ReadOnlyAudited: true,
	}
	options.Metadata.Requirement = rules.RequireTypes
	adapted, err := analysis.AdaptAnalyzer(pkgfactanalyzer.Analyzer, options)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := rules.NewRegistry(adapted, syntax)
	if err != nil {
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
	configuration := cache.DigestOf([]byte("configuration"))
	run := func(cached bool) ([]analysis.Result, int64) {
		t.Helper()
		checked.Store(0)
		runOptions := analysis.RunOptions{Preset: rules.PresetCorrectness}
		if cached {
			runOptions.Cache = &analysis.PackageCacheOptions{
				Store: store,
				ToolVersion: "v0.1.0",
				BuildGoVersion: "go1.27",
				SourceGoVersion: "1.26",
				Configuration: configuration,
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
				Patterns: []string{"./..."},
				ModuleMode: analysis.ModuleReadonly,
				Env: append(os.Environ(), "CGO_ENABLED=0", "GOENV=off"),
				GOOS: "linux",
				GOARCH: "amd64",
			},
		)
		if err != nil {
			t.Fatal(err)
		}
		return result.Files, checked.Load()
	}
	if _, cold := run(true); cold != 3 {
		t.Fatalf("cold run checked %d files, want 3", cold)
	}
	if files, warm := run(true); warm != 0 {
		t.Fatalf("warm run checked %d files, want none", warm)
	} else if uncached, _ := run(false); !reflect.DeepEqual(files, uncached) {
		t.Fatalf(
			"restored syntax results differ from an uncached run:\n%#v\n%#v",
			files,
			uncached,
		)
	}
	write("b/b.go", "package b\n\n// FLAG\nconst B = 1\n")
	backdate(t, root)
	files, edited := run(true)
	if edited != 1 {
		t.Fatalf("after editing b the run checked %d files, want 1", edited)
	}
	if uncached, _ := run(false); !reflect.DeepEqual(files, uncached) {
		t.Fatalf(
			"results after an edit differ from an uncached run:\n%#v\n%#v",
			files,
			uncached,
		)
	}
	flagged := 0
	for _, file := range files {
		flagged += len(file.Diagnostics)
	}
	if flagged != 2 {
		t.Fatalf("after flagging b the run reported %d findings, want 2", flagged)
	}
	// A file saved just now leaves the whole run unkeyed; the unchanged
	// directories still restore their syntax results.
	write("c/c.go", "package c\n\n// FLAG\nconst C = 1\n")
	files, fresh := run(true)
	if fresh != 1 {
		t.Fatalf("after a fresh edit of c the run checked %d files, want 1", fresh)
	}
	if uncached, _ := run(false); !reflect.DeepEqual(files, uncached) {
		t.Fatalf(
			"results after a fresh edit differ from an uncached run:\n%#v\n%#v",
			files,
			uncached,
		)
	}
	configuration = cache.DigestOf([]byte("other configuration"))
	if _, reconfigured := run(true); reconfigured != 3 {
		t.Fatalf(
			"after a configuration change the run checked %d files, want 3",
			reconfigured,
		)
	}
}
