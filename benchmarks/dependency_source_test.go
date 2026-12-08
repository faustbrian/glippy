package benchmarks_test

import (
	"context"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rules"
)

// BenchmarkPackagesLoadDependencySourceRetainedHeap reports the heap a typed
// load with dependency syntax still holds after garbage collection. The
// fixture imports net/http, so most of that heap belongs to standard-library
// dependency files. It measures the load only; analysis that later reads a
// dependency file's index is outside it.
func BenchmarkPackagesLoadDependencySourceRetainedHeap(b *testing.B) {
	dir, err := filepath.Abs("testdata/dependencies")
	if err != nil {
		b.Fatal(err)
	}
	options := analysis.PackageLoadOptions{
		Dir: dir,
		Patterns: []string{"./..."},
		Requirement: rules.RequireTypes,
		LoadDependencySyntax: true,
		ModuleMode: analysis.ModuleReadonly,
		Env: append(typedProfileEnvironment(), "GOWORK=off"),
	}
	b.ReportAllocs()
	var retained uint64
	for b.Loop() {
		loaded, err := analysis.LoadPackages(context.Background(), options)
		if err != nil {
			b.Fatal(err)
		}
		if len(loaded.Sources.Paths()) < 100 {
			b.Fatalf(
				"load retained %d sources, want the dependency graph",
				len(loaded.Sources.Paths()),
			)
		}
		b.StopTimer()
		runtime.GC()
		var memory runtime.MemStats
		runtime.ReadMemStats(&memory)
		retained += memory.HeapAlloc
		runtime.KeepAlive(loaded)
		b.StartTimer()
	}
	b.ReportMetric(float64(retained) / float64(b.N), "retained-B/op")
}
