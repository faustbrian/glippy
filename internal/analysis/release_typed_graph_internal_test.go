package analysis

import (
	"math"
	"testing"
)

// TestReturnsFreedPagesOnlyUnderASoftMemoryLimit covers the release before
// the fact phase: without a soft limit the freed typed graph stays with the
// process, and any limit, from a container or GOMEMLIMIT, returns it.
func TestReturnsFreedPagesOnlyUnderASoftMemoryLimit(t *testing.T) {
	t.Parallel()

	if returnsFreedPages(math.MaxInt64) {
		t.Fatal("a run without a soft memory limit returns its freed pages")
	}
	for _, limit := range []int64{4 << 30, math.MaxInt64 - 1} {
		if !returnsFreedPages(limit) {
			t.Fatalf("a run under a %d-byte limit keeps its freed pages", limit)
		}
	}
}
