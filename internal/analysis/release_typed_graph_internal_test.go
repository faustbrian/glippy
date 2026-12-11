package analysis

import (
	"math"
	"runtime/debug"
	"testing"
)

// TestReturnsFreedPagesUnlessGoVetAlreadyRunsWithoutALimit covers the release
// before the fact phase: the freed typed graph stays with the process only
// when go vet already runs beside the load and no soft limit applies; a
// limit, from a container or GOMEMLIMIT, or a go vet that starts later
// returns it.
func TestReturnsFreedPagesUnlessGoVetAlreadyRunsWithoutALimit(t *testing.T) {
	t.Parallel()

	if returnsFreedPages(math.MaxInt64, true) {
		t.Fatal("a run with go vet already running and no limit returns its freed pages")
	}
	if !returnsFreedPages(math.MaxInt64, false) {
		t.Fatal("a run whose go vet starts later keeps its freed pages")
	}
	for _, limit := range []int64{4 << 30, math.MaxInt64 - 1} {
		if !returnsFreedPages(limit, true) {
			t.Fatalf("a run under a %d-byte limit keeps its freed pages", limit)
		}
	}
}

// TestReleaseTypedGraphReadsTheSoftMemoryLimit covers the release itself: it
// reads the process's soft memory limit and whether go vet runs, and makes
// the one release they call for.
func TestReleaseTypedGraphReadsTheSoftMemoryLimit(t *testing.T) {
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
	releaseTypedGraph(true)
	releaseTypedGraph(false)
	debug.SetMemoryLimit(4 << 30)
	releaseTypedGraph(true)
	if collected != 1 || freed != 2 {
		t.Fatalf(
			"releases collected %d times and freed %d times, want 1 and 2",
			collected,
			freed,
		)
	}
}
