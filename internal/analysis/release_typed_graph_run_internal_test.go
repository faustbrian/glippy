//go:build unix

package analysis

import (
	"context"
	"errors"
	"math"
	"os"
	"path/filepath"
	"runtime/debug"
	"testing"
	"time"

	goanalysis "golang.org/x/tools/go/analysis"

	"github.com/faustbrian/glippy/internal/cache"
	"github.com/faustbrian/glippy/internal/rules"
)

type releaseTestFact struct{}

func (*releaseTestFact) AFact() {}

// TestRunPackagesKeepsFreedPagesOnlyBesideAStartedGoVet covers the release
// before the fact phase through RunPackages: a cached whole run, whose go
// vet starts after the load, keeps the freed typed graph, and a run with an
// overlay, whose go vet starts only after the release, returns it. It swaps
// the package's release seams, so it must not run in parallel.
func TestRunPackagesKeepsFreedPagesOnlyBesideAStartedGoVet(t *testing.T) {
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
	write("go.mod", "module example.com/release\n\ngo 1.26.0\n")
	write("a/a.go", "package a\n\nfunc A() {}\n")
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
	goBinary := filepath.Join(t.TempDir(), "go")
	if err := os.WriteFile(goBinary, []byte("#!/bin/sh\nprintf '{}'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	runner, err := NewUnitcheckerFactAnalyzerRunner(
		UnitcheckerFactAnalyzerRunnerOptions{Executable: "/opt/glippy", GoBinary: goBinary},
	)
	if err != nil {
		t.Fatal(err)
	}
	adapted, err := AdaptAnalyzer(
		&goanalysis.Analyzer{
			Name: "printf",
			Doc: "runs through go vet",
			Run: func(*goanalysis.Pass) (any, error) {
				return nil, errors.New("in-process fact analyzer executed")
			},
			FactTypes: []goanalysis.Fact{new(releaseTestFact)},
		},
		AnalyzerAdapterOptions{
			Metadata: rules.Metadata{
				ID: "release-printf",
				Summary: "runs through go vet",
				Documentation: "Runs through go vet.",
				DefaultSeverity: rules.SeverityWarn,
				Presets: []rules.Preset{rules.PresetCorrectness},
				MinimumGoVersion: "1.22",
				Requirement: rules.RequireTypes,
				NodeInterests: []rules.NodeKind{rules.NodeFile},
				Categories: []rules.Category{rules.CategoryCorrectness},
				Examples: []rules.Example{{Incorrect: "bad()", Correct: "good()"}},
			},
			ReadOnlyAudited: true,
			ExternalFactExecution: &AnalyzerExternalFactExecution{
				Identity: UnitcheckerPrintfIdentity,
				Analyzer: "printf",
				Audited: true,
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := rules.NewRegistry(adapted)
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
	var freed, collected int
	previousFree, previousCollect := freeOSMemory, collectGarbage
	freeOSMemory = func() {
		freed++
	}
	collectGarbage = func() {
		collected++
	}
	previousLimit := debug.SetMemoryLimit(math.MaxInt64)
	t.Cleanup(
		func() {
			freeOSMemory, collectGarbage = previousFree, previousCollect
			debug.SetMemoryLimit(previousLimit)
		},
	)
	run := func(overlay map[string][]byte) {
		t.Helper()
		freed, collected = 0, 0
		if _, err := RunPackages(
			WithPackageFactAnalyzerRunner(context.Background(), runner),
			registry,
			RunOptions{
				Preset: rules.PresetCorrectness,
				Cache: &PackageCacheOptions{
					Store: store,
					ToolVersion: "v0.1.0",
					BuildGoVersion: "go1.27",
					SourceGoVersion: "1.26",
					Configuration: cache.DigestOf([]byte("configuration")),
					FormatterMode: "glippy-v1",
					WholeRun: true,
				},
			},
			PackageLoadOptions{
				Dir: root,
				Patterns: []string{"./..."},
				Tests: true,
				ModuleMode: ModuleReadonly,
				Env: append(os.Environ(), "CGO_ENABLED=0", "GOENV=off"),
				GOOS: "linux",
				GOARCH: "amd64",
				Overlay: overlay,
			},
		);
			err != nil {
			t.Fatal(err)
		}
	}
	run(nil)
	if collected != 1 || freed != 0 {
		t.Fatalf(
			"a cached whole run collected %d times and freed %d times, want 1 and 0",
			collected,
			freed,
		)
	}
	run(
		map[string][]byte{
			filepath.Join(
				root,
				"a",
				"a.go",
			): []byte("package a\n\nfunc A() { _ = 1 }\n"),
		},
	)
	if collected != 0 || freed != 1 {
		t.Fatalf(
			"a run with an overlay collected %d times and freed %d times, want 0 and 1",
			collected,
			freed,
		)
	}
}
