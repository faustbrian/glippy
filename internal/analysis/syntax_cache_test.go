package analysis_test

import (
	"context"
	"fmt"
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
	registry := syntaxCacheRegistry(t, &checked)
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

// syntaxCacheRegistry returns a registry with a file-scoped syntax rule that
// counts the files it checks and reports a finding with related ranges,
// notes and a fix on each file holding FLAG, beside a typed analyzer.
func syntaxCacheRegistry(t *testing.T, checked *atomic.Int64) *rules.Registry {
	t.Helper()
	metadata := analysisMetadata("file-seen", rules.NodeFile, false)
	metadata.Scope = rules.ScopeFile
	metadata.Fixes = []rules.FixMetadata{
		{Name: "rewrite", Description: "rewrite the flagged file", Safety: rules.FixSafe},
	}
	syntax := syntaxFileRule{
		metadata: metadata,
		run: func(ctx *rules.Context) ([]rules.Finding, error) {
			checked.Add(1)
			if !strings.Contains(string(ctx.File().Bytes()), "FLAG") {
				return nil, nil
			}
			flagged := source.Range{End: 7}
			return []rules.Finding{
				{
					MessageKey: "file.flagged",
					Message: "flagged " + filepath.Base(ctx.File().Path()),
					Range: flagged,
					Related: []rules.Related{
						{Range: flagged, Message: "flag here"},
					},
					Notes: []string{"flags are kept per file"},
					Help: "drop the flag",
					Fixes: []rules.Fix{
						{
							Name: "rewrite",
							Safety: rules.FixSafe,
							Edits: []rules.Edit{
								{
									Range: flagged,
									NewText: "package",
								},
							},
						},
					},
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
	return registry
}

// runSyntaxCacheModule lints a module with the syntax cache registry,
// cached in store when it is set, with an optional session and overlay.
func runSyntaxCacheModule(
	t *testing.T,
	root string,
	registry *rules.Registry,
	store *cache.Store,
	session *analysis.PackageSession,
	overlay map[string][]byte,
) []analysis.Result {
	t.Helper()
	runOptions := analysis.RunOptions{Preset: rules.PresetCorrectness, PackageSession: session}
	if store != nil {
		runOptions.Cache = &analysis.PackageCacheOptions{
			Store: store,
			ToolVersion: "v0.1.0",
			BuildGoVersion: "go1.27",
			SourceGoVersion: "1.26",
			Configuration: cache.DigestOf([]byte("configuration")),
			FormatterMode: "glippy-v1",
			WholeRun: session == nil && len(overlay) == 0,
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
			Overlay: overlay,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	return result.Files
}

// TestRunPackagesRechecksOnlyTheEditedSyntaxChunk covers a directory of
// many files: an edit re-checks only the chunk holding the edited file,
// and the output equals an uncached run.
func TestRunPackagesRechecksOnlyTheEditedSyntaxChunk(t *testing.T) {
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
	write("go.mod", "module example.com/many\n\ngo 1.26.0\n")
	const files = 40
	for index := range files {
		write(
			fmt.Sprintf("many/f%02d.go", index),
			fmt.Sprintf("package many\n\nconst C%02d = 1\n", index),
		)
	}
	backdate(t, root)
	var checked atomic.Int64
	registry := syntaxCacheRegistry(t, &checked)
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
	runSyntaxCacheModule(t, root, registry, store, nil, nil)
	if cold := checked.Swap(0); cold != files {
		t.Fatalf("cold run checked %d files, want %d", cold, files)
	}
	write("many/f17.go", "package many\n\n// FLAG\nconst C17 = 1\n")
	backdate(t, root)
	cached := runSyntaxCacheModule(t, root, registry, store, nil, nil)
	if edited := checked.Swap(0); edited < 1 || edited > 32 {
		t.Fatalf(
			"after one edit the run checked %d of %d files, want one chunk",
			edited,
			files,
		)
	}
	if uncached := runSyntaxCacheModule(t, root, registry, nil, nil, nil);
		!reflect.DeepEqual(cached, uncached) {
		t.Fatalf(
			"results after an edit differ from an uncached run:\n%#v\n%#v",
			cached,
			uncached,
		)
	}
}

// TestRunPackagesKeepsSyntaxResultsInPackageSessions covers editor runs,
// which use a package session and overlays: unchanged files restore their
// syntax results, an edited overlay is checked again, and the output
// equals an uncached run with the same overlay.
func TestRunPackagesKeepsSyntaxResultsInPackageSessions(t *testing.T) {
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
	write("go.mod", "module example.com/session\n\ngo 1.26.0\n")
	write("a/a.go", "package a\n\nconst A = 1\n")
	write("b/b.go", "package b\n\n// FLAG\nconst B = 1\n")
	backdate(t, root)
	var checked atomic.Int64
	registry := syntaxCacheRegistry(t, &checked)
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
	session := analysis.NewPackageSession()
	path := filepath.Join(root, "a", "a.go")
	for _, step := range
		[]struct {
			contents string
			want int64
		}{
			{"package a\n\nconst A = 2\n", 2},
			{"package a\n\nconst A = 2\n", 0},
			{"package a\n\n// FLAG\nconst A = 3\n", 1},
		} {
		overlay := map[string][]byte{path: []byte(step.contents)}
		checked.Store(0)
		cached := runSyntaxCacheModule(t, root, registry, store, session, overlay)
		if got := checked.Load(); got != step.want {
			t.Fatalf("session run checked %d files, want %d", got, step.want)
		}
		if uncached := runSyntaxCacheModule(t, root, registry, nil, nil, overlay);
			!reflect.DeepEqual(cached, uncached) {
			t.Fatalf(
				"session results differ from an uncached run:\n%#v\n%#v",
				cached,
				uncached,
			)
		}
	}
}
