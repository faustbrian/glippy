package analysis

import (
	"sync"
	"testing"
	"time"

	"github.com/faustbrian/glippy/internal/rules"
)

// TestStatisticsRuleCallbacksAccumulateAcrossWorkers covers rule callbacks
// recorded from many goroutines at once: every call and its time reach the
// rule, and a separately measured rule cost merges into the same entry.
func TestStatisticsRuleCallbacksAccumulateAcrossWorkers(t *testing.T) {
	t.Parallel()

	statistics := NewStatistics()
	const workers, calls = 8, 500
	var group sync.WaitGroup
	for range workers {
		group.Go(
			func() {
				// Each callback started a millisecond ago.
				for range calls {
					started := time.Now().Add(-time.Millisecond)
					statistics.recordRule(
						"callback",
						rules.RequireSyntax,
						started,
					)
				}
			},
		)
	}
	group.Wait()
	statistics.recordRuleMetric(
		"callback",
		rules.RequireSyntax,
		StatisticsMetric{
			Calls: 1,
			Duration: time.Second,
			Allocations: 7,
			AllocatedBytes: 70,
		},
	)
	statistics.recordRuleMetric(
		"facts",
		rules.RequireTypes,
		StatisticsMetric{Calls: 1, Duration: time.Millisecond, Allocations: 3},
	)
	snapshot := statistics.Snapshot()
	if len(snapshot.Rules) != 2 {
		t.Fatalf("rules = %+v, want callback and facts", snapshot.Rules)
	}
	callback, facts := snapshot.Rules[0], snapshot.Rules[1]
	if callback.ID != "callback" ||
		callback.Requirement != rules.RequireSyntax ||
		callback.Metric.Calls != workers * calls + 1 ||
		callback.Metric.Duration < time.Second + workers * calls * time.Millisecond ||
		callback.Metric.Allocations != 7 ||
		callback.Metric.AllocatedBytes != 70 {
		t.Fatalf("callback rule = %+v", callback)
	}
	if facts.ID != "facts" || facts.Metric.Calls != 1 || facts.Metric.Allocations != 3 {
		t.Fatalf("facts rule = %+v", facts)
	}
	// A snapshot does not move the counts, so a second one agrees.
	if again := statistics.Snapshot(); again.Rules[0].Metric.Calls != callback.Metric.Calls {
		t.Fatalf(
			"second snapshot calls = %d, want %d",
			again.Rules[0].Metric.Calls,
			callback.Metric.Calls,
		)
	}
}

// TestStatisticsRuleCallbackDoesNotAllocate pins
// the per-callback cost: once a rule is known, timing a callback allocates
// nothing, and without statistics it records nothing.
func TestStatisticsRuleCallbackDoesNotAllocate(t *testing.T) {
	statistics := NewStatistics()
	statistics.recordRule("known", rules.RequireSyntax, beginRuleMeasurement(statistics))
	allocations := testing.AllocsPerRun(
		100,
		func() {
			statistics.recordRule(
				"known",
				rules.RequireSyntax,
				beginRuleMeasurement(statistics),
			)
		},
	)
	if allocations != 0 {
		t.Fatalf("timing a callback allocated %v times", allocations)
	}
	var none *Statistics
	if started := beginRuleMeasurement(none); !started.IsZero() {
		t.Fatalf("beginRuleMeasurement(nil) = %v, want the zero time", started)
	}
	none.recordRule("known", rules.RequireSyntax, time.Now())
}
