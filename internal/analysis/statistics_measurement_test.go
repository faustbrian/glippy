package analysis

import (
	"runtime"
	"runtime/metrics"
	"testing"
)

var (
	statisticsMeasurementSink []byte
	statisticsTinySink *[8]byte
)

func TestStatisticsMeasurementCountsAllocationsBetweenItsEnds(t *testing.T) {
	statistics := NewStatistics()
	started := beginStatisticsMeasurement(statistics)
	for range 1000 {
		statisticsMeasurementSink = make([]byte, 4096)
	}
	// The counters advance a cached span at a time; a collection flushes
	// every cache, so the window's allocations are all counted.
	runtime.GC()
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

// runtime.MemStats.Mallocs counts allocations packed into tiny blocks one
// by one, and so does the measurement.
func TestStatisticsMeasurementCountsTinyAllocations(t *testing.T) {
	statistics := NewStatistics()
	started := beginStatisticsMeasurement(statistics)
	for range 1000 {
		statisticsTinySink = new([8]byte)
	}
	runtime.GC()
	if measured := finishStatisticsMeasurement(started); measured.Allocations < 1000 {
		t.Fatalf("measured = %#v, want at least 1000 tiny allocations", measured)
	}
}

// Tiers, phases, package loads and fact passes are measured many times in a
// large repository, so a measurement must neither stop the world nor
// allocate.
func TestStatisticsMeasurementDoesNotStopTheWorldOrAllocate(t *testing.T) {
	statistics := NewStatistics()
	before := stopTheWorldPauses(t)
	for range 1000 {
		finishStatisticsMeasurement(beginStatisticsMeasurement(statistics))
	}
	if pauses := stopTheWorldPauses(t) - before; pauses > 100 {
		t.Fatalf("1000 measurements stopped the world %d times", pauses)
	}
	allocations := testing.AllocsPerRun(
		100,
		func() {
			finishStatisticsMeasurement(beginStatisticsMeasurement(statistics))
		},
	)
	if allocations != 0 {
		t.Fatalf("a measurement allocated %v times", allocations)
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
