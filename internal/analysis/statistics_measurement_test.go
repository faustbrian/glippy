package analysis

import (
	"runtime/metrics"
	"testing"
)

var statisticsMeasurementSink []byte

func TestStatisticsMeasurementCountsAllocationsBetweenItsEnds(t *testing.T) {
	statistics := NewStatistics()
	started := beginStatisticsMeasurement(statistics)
	for range 1000 {
		statisticsMeasurementSink = make([]byte, 4096)
	}
	measured := finishStatisticsMeasurement(started)
	if measured.Calls != 1 || measured.Duration <= 0 {
		t.Fatalf("measured = %#v, want one call with a duration", measured)
	}
	if measured.Allocations < 1000 || measured.AllocatedBytes < 1000 * 4096 {
		t.Fatalf("measured = %#v, want at least 1000 allocations of 4096 bytes", measured)
	}
	if empty := finishStatisticsMeasurement(beginStatisticsMeasurement(nil));
		empty != (StatisticsMetric{}) {
		t.Fatalf("measurement without statistics = %#v", empty)
	}
}

// Rule callbacks are measured once per node, millions of times in a large
// repository, so a measurement must not stop the world.
func TestStatisticsMeasurementDoesNotStopTheWorld(t *testing.T) {
	statistics := NewStatistics()
	before := stopTheWorldPauses(t)
	for range 1000 {
		finishStatisticsMeasurement(beginStatisticsMeasurement(statistics))
	}
	if pauses := stopTheWorldPauses(t) - before; pauses > 100 {
		t.Fatalf("1000 measurements stopped the world %d times", pauses)
	}
}

func stopTheWorldPauses(t *testing.T) uint64 {
	t.Helper()
	samples := []metrics.Sample{{Name: "/sched/pauses/total/other:seconds"}}
	metrics.Read(samples)
	if samples[0].Value.Kind() != metrics.KindFloat64Histogram {
		t.Fatalf("pause metric kind = %v", samples[0].Value.Kind())
	}
	var total uint64
	for _, count := range samples[0].Value.Float64Histogram().Counts {
		total += count
	}
	return total
}
