package analysis_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	pkgfactanalyzer "golang.org/x/tools/go/analysis/passes/pkgfact"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/cache"
	"github.com/faustbrian/glippy/internal/rules"
)

// TestRunPackagesStatisticsExplainWholeRunCacheSkips covers --stats for the
// whole-run cache: a run with a source too recent to store counts why it was
// not stored, and a run the cache restores counts no analysis load.
func TestRunPackagesStatisticsExplainWholeRunCacheSkips(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeTypesFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/reasons\n\ngo 1.26.0\n",
	)
	writeTypesFixture(t, filepath.Join(root, "reasons.go"), "package reasons\n\nfunc F() {}\n")
	options := analysis.AnalyzerAdapterOptions{
		Metadata: analysisMetadata("run-cache-reasons", rules.NodeFile, false),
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
	lint := func() analysis.StatisticsSnapshot {
		t.Helper()
		statistics := analysis.NewStatistics()
		if _, err := analysis.RunPackages(
			context.Background(),
			registry,
			analysis.RunOptions{
				Preset: rules.PresetCorrectness,
				Statistics: statistics,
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
				Patterns: []string{"."},
				ModuleMode: analysis.ModuleReadonly,
				Env: append(os.Environ(), "CGO_ENABLED=0", "GOENV=off"),
				GOOS: "linux",
				GOARCH: "amd64",
			},
		);
			err != nil {
			t.Fatal(err)
		}
		return statistics.Snapshot()
	}
	// The source was just modified, so its stamp cannot show a later edit:
	// the run is keyed, but its result is not stored.
	backdate(t, root)
	future := time.Now().Add(time.Hour)
	if err := os.Chtimes(filepath.Join(root, "reasons.go"), future, future); err != nil {
		t.Fatal(err)
	}
	recent := lint()
	if len(recent.Cache.WholeRunUnkeyed) != 0 ||
		recent.Cache.WholeRunSkipped["recent-source"] != 1 {
		t.Fatalf(
			"unkeyed and skipped reasons = %v and %v",
			recent.Cache.WholeRunUnkeyed,
			recent.Cache.WholeRunSkipped,
		)
	}
	if recent.AnalysisLoads != 1 {
		t.Fatalf("analysis loads = %d, want 1", recent.AnalysisLoads)
	}
	backdate(t, root)
	stored := lint()
	if len(stored.Cache.WholeRunUnkeyed) != 0 || len(stored.Cache.WholeRunSkipped) != 0 {
		t.Fatalf(
			"a keyed, stored run counted %v and %v",
			stored.Cache.WholeRunUnkeyed,
			stored.Cache.WholeRunSkipped,
		)
	}
	restored := lint()
	if restored.AnalysisLoads != 0 || restored.PackageLoads.Calls == 0 {
		t.Fatalf(
			"a restored run counted %d analysis loads and %d listings, want 0 and some",
			restored.AnalysisLoads,
			restored.PackageLoads.Calls,
		)
	}
	// A recent run with unchanged contents restores the stored result,
	// because restoring checks every source's contents.
	if err := os.Chtimes(filepath.Join(root, "reasons.go"), future, future); err != nil {
		t.Fatal(err)
	}
	recentRestored := lint()
	if recentRestored.AnalysisLoads != 0 || len(recentRestored.Cache.WholeRunUnkeyed) != 0 {
		t.Fatalf(
			"a recent unchanged run counted %d analysis loads and unkeyed reasons %v",
			recentRestored.AnalysisLoads,
			recentRestored.Cache.WholeRunUnkeyed,
		)
	}
	// Content of the same length with the same stamp is still seen, so the
	// stored result is not restored and the new one is not stored.
	writeTypesFixture(t, filepath.Join(root, "reasons.go"), "package reasons\n\nfunc G() {}\n")
	if err := os.Chtimes(filepath.Join(root, "reasons.go"), future, future); err != nil {
		t.Fatal(err)
	}
	edited := lint()
	if edited.AnalysisLoads != 1 || edited.Cache.WholeRunSkipped["recent-source"] != 1 {
		t.Fatalf(
			"a recent edited run counted %d analysis loads and skipped reasons %v",
			edited.AnalysisLoads,
			edited.Cache.WholeRunSkipped,
		)
	}
}
