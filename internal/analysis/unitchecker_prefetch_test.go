package analysis_test

import (
	"context"
	"go/ast"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	goanalysis "golang.org/x/tools/go/analysis"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/cache"
	"github.com/faustbrian/glippy/internal/rules"
)

// TestRunPackagesPrefetchesGoVetOnlyForRunsThatAnalyze covers the go vet
// prefetch through RunPackages: a cached run that misses starts go vet once
// its packages are loaded, so it already runs while they are analyzed, and
// runs it only once; a run restored whole starts none; and a run whose load
// fails starts none, since go vet never runs during the load.
func TestRunPackagesPrefetchesGoVetOnlyForRunsThatAnalyze(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Glippy does not support Windows runtime execution")
	}
	t.Parallel()

	root := t.TempDir()
	writeTypesFixture(t, filepath.Join(root, "go.mod"), "module example.com/vet\n\ngo 1.26.0\n")
	writeTypesFixture(t, filepath.Join(root, "a", "a.go"), "package a\n\nfunc A() {}\n")
	writeTypesFixture(t, filepath.Join(root, "b", "b.go"), "package b\n\nfunc B() {}\n")
	backdate(t, root)
	invocations := filepath.Join(t.TempDir(), "invocations")
	goBinary := filepath.Join(t.TempDir(), "go")
	script := "#!/bin/sh\n" +
		"echo start >> \"$GLIPPY_TEST_INVOCATIONS\"\n" +
		"sleep 1\n" +
		"echo end >> \"$GLIPPY_TEST_INVOCATIONS\"\n" +
		"printf '{}'\n"
	if err := os.WriteFile(goBinary, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	runner, err := analysis.NewUnitcheckerFactAnalyzerRunner(
		analysis.UnitcheckerFactAnalyzerRunnerOptions{
			Executable: "/opt/glippy",
			GoBinary: goBinary,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	analyzer := &goanalysis.Analyzer{
		Name: "printf",
		Doc: "runs through go vet",
		Run: func(*goanalysis.Pass) (any, error) {
			return nil, errors.New("in-process fact analyzer executed")
		},
		FactTypes: []goanalysis.Fact{new(adapterFact)},
	}
	options := adapterOptions("vet-printf")
	options.Metadata.Requirement = rules.RequireTypes
	options.ReadOnlyAudited = true
	options.ExternalFactExecution = &analysis.AnalyzerExternalFactExecution{
		Identity: analysis.UnitcheckerPrintfIdentity,
		Analyzer: "printf",
		Audited: true,
	}
	adapted, err := analysis.AdaptAnalyzer(analyzer, options)
	if err != nil {
		t.Fatal(err)
	}
	// A typed rule, which runs after the load and before the fact phase,
	// waits for go vet to start; it starts by then only through the
	// prefetch, since the printf request comes in the fact phase.
	var startedBeforeFacts atomic.Bool
	var failAfterGoVet atomic.Bool
	// expectedStarts is how many go vet starts the current run should see.
	var expectedStarts atomic.Int64
	expectedStarts.Store(1)
	waitForGoVet := typesRule{
		metadata: typesMetadata("waits-for-go-vet", rules.NodeFile),
		run: func(*rules.TypesContext, ast.Node) ([]rules.Finding, error) {
			for deadline := time.Now().Add(10 * time.Second);
				time.Now().Before(deadline); {
				if contents, err := os.ReadFile(invocations);
					err == nil &&
						int64(strings.Count(string(contents), "start")) >=
							expectedStarts.Load() {
					startedBeforeFacts.Store(true)
					if failAfterGoVet.Load() {
						return nil, errors.New("typed rule failed")
					}
					return nil, nil
				}
				time.Sleep(10 * time.Millisecond)
			}
			return nil, nil
		},
	}
	registry, err := rules.NewRegistry(adapted, waitForGoVet)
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
	count := func(marker string) int {
		t.Helper()
		contents, err := os.ReadFile(invocations)
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		return strings.Count(string(contents), marker)
	}
	run := func(maxPackages int) error {
		t.Helper()
		_, err := analysis.RunPackages(
			analysis.WithPackageFactAnalyzerRunner(context.Background(), runner),
			registry,
			analysis.RunOptions{
				Preset: rules.PresetCorrectness,
				Cache: &analysis.PackageCacheOptions{
					Store: store,
					ToolVersion: "v0.1.0",
					BuildGoVersion: "go1.27",
					SourceGoVersion: "1.26",
					Configuration: cache.DigestOf([]byte("configuration")),
					FormatterMode: "glippy-v1",
					WholeRun: true,
				},
			},
			analysis.PackageLoadOptions{
				Dir: root,
				Patterns: []string{"./..."},
				Tests: true,
				ModuleMode: analysis.ModuleReadonly,
				Env: append(
					os.Environ(),
					"CGO_ENABLED=0",
					"GOENV=off",
					"GLIPPY_TEST_INVOCATIONS=" + invocations,
				),
				GOOS: "linux",
				GOARCH: "amd64",
				MaxPackages: maxPackages,
			},
		)
		return err
	}
	if err := run(0); err != nil {
		t.Fatal(err)
	}
	if !startedBeforeFacts.Load() {
		t.Fatal("go vet did not start before the fact phase of a cached run that missed")
	}
	if starts, ends := count("start"), count("end"); starts != 1 || ends != 1 {
		t.Fatalf(
			"a cached run that missed ran go vet %d times (%d finished), want once",
			starts,
			ends,
		)
	}
	if err := run(0); err != nil {
		t.Fatal(err)
	}
	if starts := count("start"); starts != 1 {
		t.Fatalf("a run restored whole started go vet %d more times, want none", starts - 1)
	}
	if err := run(1); err == nil || !strings.Contains(err.Error(), "package graph exceeds") {
		t.Fatalf("a run over its package limit = %v, want the limit error", err)
	}
	// go vet never runs during the load, so a run whose load fails starts
	// none.
	if starts := count("start"); starts != 1 {
		t.Fatalf(
			"a run whose load failed started go vet %d more times, want none",
			starts - 1,
		)
	}
	// A run that fails after go vet started returns only once go vet has
	// stopped, so the fake never gets to finish.
	writeTypesFixture(t, filepath.Join(root, "a", "a.go"), "package a\n\nfunc A() { _ = 1 }\n")
	backdate(t, root)
	failAfterGoVet.Store(true)
	expectedStarts.Store(2)
	if err := run(0); err == nil || !strings.Contains(err.Error(), "typed rule failed") {
		t.Fatalf("a run whose typed rule failed = %v, want that failure", err)
	}
	if starts := count("start"); starts != 2 {
		t.Fatalf(
			"a run that failed after its load started go vet %d more times, want once",
			starts - 1,
		)
	}
	ends := count("end")
	time.Sleep(1500 * time.Millisecond)
	if count("end") != ends {
		t.Fatal("go vet kept running after a run that failed had returned")
	}
}
