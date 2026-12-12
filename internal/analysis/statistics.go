package analysis

import (
	"context"
	"maps"
	"runtime/metrics"
	"slices"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/faustbrian/glippy/internal/rules"
)

// Statistics collects opt-in process-local analysis measurements. Callers
// share one collector across every file and package in one CLI invocation.
type Statistics struct {
	mu sync.Mutex
	started statisticsMeasurement
	maximumRequirement rules.Requirement
	tierReasons map[rules.Requirement]map[string]struct{}
	dependencySyntaxReasons map[string]struct{}
	effectFactReasons map[string]struct{}
	packageLoads StatisticsMetric
	tiers map[rules.Requirement]StatisticsMetric
	rules map[string]StatisticsRule
	// callbacks accumulates per-call rule costs by rule ID, as
	// *ruleCallbackCost, without taking mu: rule callbacks run on every
	// worker, often once per syntax node.
	callbacks sync.Map
	cache StatisticsCache
	// analysisLoads counts the loads an analysis ran on, as opposed to the
	// whole-run cache's key listing.
	analysisLoads uint64
	runUnkeyed map[string]uint64
	runSkipped map[string]uint64
	packageIDs map[string]struct{}
	filePaths map[string]struct{}
}

// StatisticsMetric is one aggregate process-local measurement.
type StatisticsMetric struct {
	Calls uint64
	Duration time.Duration
	Allocations uint64
	AllocatedBytes uint64
}

// StatisticsRule is one rule's aggregate execution cost.
type StatisticsRule struct {
	ID string
	Requirement rules.Requirement
	Metric StatisticsMetric
}

// StatisticsTier explains and measures one analysis representation.
type StatisticsTier struct {
	Requirement rules.Requirement
	Reasons []string
	Metric StatisticsMetric
}

// StatisticsCache records observable persistent analysis-cache outcomes.
// WholeRunUnkeyed counts, by reason, runs the whole-run cache could not key,
// and WholeRunSkipped results it did not store.
type StatisticsCache struct {
	Lookups uint64
	Hits uint64
	Misses uint64
	Invalidations uint64
	Writes uint64
	WholeRunUnkeyed map[string]uint64
	WholeRunSkipped map[string]uint64
}

// StatisticsSnapshot is one immutable, canonically ordered collector view.
type StatisticsSnapshot struct {
	Total StatisticsMetric
	MaximumRequirement rules.Requirement
	DependencySyntaxReasons []string
	EffectFactReasons []string
	PackageLoads StatisticsMetric
	Tiers []StatisticsTier
	Rules []StatisticsRule
	Cache StatisticsCache
	// AnalysisLoads counts the package loads an analysis ran on; a run the
	// whole-run cache restored lists packages for its key but loads none.
	AnalysisLoads uint64
	Packages int
	Files int
}

type statisticsContextKey struct{}

type statisticsMeasurement struct {
	started time.Time
	mallocs uint64
	totalAlloc uint64
}

// NewStatistics creates an empty opt-in analysis statistics collector.
func NewStatistics() *Statistics {
	statistics := &Statistics{
		tierReasons: make(map[rules.Requirement]map[string]struct{}),
		dependencySyntaxReasons: make(map[string]struct{}),
		effectFactReasons: make(map[string]struct{}),
		tiers: make(map[rules.Requirement]StatisticsMetric),
		rules: make(map[string]StatisticsRule),
		packageIDs: make(map[string]struct{}),
		filePaths: make(map[string]struct{}),
	}
	statistics.started = beginStatisticsMeasurement(statistics)
	return statistics
}

func withStatistics(ctx context.Context, statistics *Statistics) context.Context {
	if statistics == nil {
		return ctx
	}
	return context.WithValue(ctx, statisticsContextKey{}, statistics)
}

func statisticsFromContext(ctx context.Context) *Statistics {
	if ctx == nil {
		return nil
	}
	statistics, _ := ctx.Value(statisticsContextKey{}).(*Statistics)
	return statistics
}

func beginStatisticsMeasurement(statistics *Statistics) statisticsMeasurement {
	if statistics == nil {
		return statisticsMeasurement{}
	}
	mallocs, totalAlloc := readAllocationCounters()
	return statisticsMeasurement{started: time.Now(), mallocs: mallocs, totalAlloc: totalAlloc}
}

func finishStatisticsMeasurement(started statisticsMeasurement) StatisticsMetric {
	if started.started.IsZero() {
		return StatisticsMetric{}
	}
	finished := time.Now()
	mallocs, totalAlloc := readAllocationCounters()
	return StatisticsMetric{
		Calls: 1,
		Duration: finished.Sub(started.started),
		Allocations: positiveDelta(mallocs, started.mallocs),
		AllocatedBytes: positiveDelta(totalAlloc, started.totalAlloc),
	}
}

// allocationMetrics are the runtime/metrics counters that add up to
// runtime.MemStats.Mallocs and TotalAlloc. Reading them does not stop the
// world, as runtime.ReadMemStats does, which dominated a large run when every
// rule callback was measured this way; tiers, phases, package loads and fact
// passes are now. Unlike
// ReadMemStats, a read does not first flush each processor's cached spans,
// so allocations reach the process-wide counters a span at a time: a
// measurement can miss up to a cached span's worth of its own allocations
// per size class and include as many made before it.
var allocationMetrics = [...]string{
	"/gc/heap/allocs:objects",
	"/gc/heap/tiny/allocs:objects",
	"/gc/heap/allocs:bytes",
}

// allocationSamples reuses sample buffers, because metrics.Read makes its
// argument escape and a fresh buffer per read would itself be counted.
var allocationSamples = sync.Pool{
	New: func() any {
		samples := new([len(allocationMetrics)]metrics.Sample)
		for index, name := range allocationMetrics {
			samples[index].Name = name
		}
		return samples
	},
}

// readAllocationCounters returns the process's cumulative heap allocation
// count, tiny allocations included, and allocated bytes.
func readAllocationCounters() (mallocs, totalAlloc uint64) {
	samples := allocationSamples.Get().(*[len(allocationMetrics)]metrics.Sample)
	metrics.Read(samples[:])
	mallocs = samples[0].Value.Uint64() + samples[1].Value.Uint64()
	totalAlloc = samples[2].Value.Uint64()
	allocationSamples.Put(samples)
	return mallocs, totalAlloc
}

func positiveDelta(after, before uint64) uint64 {
	if after < before {
		return 0
	}
	return after - before
}

func addStatisticsMetric(target *StatisticsMetric, measured StatisticsMetric) {
	target.Calls += measured.Calls
	target.Duration += measured.Duration
	target.Allocations += measured.Allocations
	target.AllocatedBytes += measured.AllocatedBytes
}

func (s *Statistics) recordTier(requirement rules.Requirement, started statisticsMeasurement) {
	if s == nil {
		return
	}
	measured := finishStatisticsMeasurement(started)
	s.mu.Lock()
	metric := s.tiers[requirement]
	addStatisticsMetric(&metric, measured)
	s.tiers[requirement] = metric
	s.mu.Unlock()
}

// ruleCallbackCost is one rule's accumulated callback calls and duration.
type ruleCallbackCost struct {
	requirement rules.Requirement
	calls atomic.Uint64
	duration atomic.Int64
}

// beginRuleMeasurement starts timing one rule callback. A callback's
// allocations are not read: the process-wide counters would also count
// what concurrent workers allocate meanwhile, and reading them takes a
// runtime lock that every worker contends for, once per callback. Tiers
// and phases still measure allocations.
func beginRuleMeasurement(statistics *Statistics) time.Time {
	if statistics == nil {
		return time.Time{}
	}
	return time.Now()
}

// recordRule adds one timed callback to a rule.
func (s *Statistics) recordRule(id string, requirement rules.Requirement, started time.Time) {
	if s == nil || started.IsZero() {
		return
	}
	elapsed := time.Since(started)
	loaded, found := s.callbacks.Load(id)
	if !found {
		loaded, _ = s.callbacks.LoadOrStore(id, &ruleCallbackCost{requirement: requirement})
	}
	cost := loaded.(*ruleCallbackCost)
	cost.calls.Add(1)
	cost.duration.Add(int64(elapsed))
}

// recordRuleMetric adds an already measured cost to one rule.
func (s *Statistics) recordRuleMetric(
	id string,
	requirement rules.Requirement,
	measured StatisticsMetric,
) {
	if s == nil {
		return
	}
	s.mu.Lock()
	entry := s.rules[id]
	entry.ID = id
	entry.Requirement = requirement
	addStatisticsMetric(&entry.Metric, measured)
	s.rules[id] = entry
	s.mu.Unlock()
}

func (s *Statistics) recordPackageLoad(started statisticsMeasurement, result PackageLoadResult) {
	if s == nil {
		return
	}
	measured := finishStatisticsMeasurement(started)
	s.mu.Lock()
	addStatisticsMetric(&s.packageLoads, measured)
	for _, package_ := range result.Packages {
		if package_ != nil {
			s.packageIDs[package_.ID] = struct{}{}
		}
	}
	for _, path := range result.Sources.paths {
		s.filePaths[path] = struct{}{}
	}
	s.mu.Unlock()
}

func (s *Statistics) recordSourceFile(path string) {
	if s == nil || path == "" {
		return
	}
	s.mu.Lock()
	s.filePaths[path] = struct{}{}
	s.mu.Unlock()
}

func (s *Statistics) recordPlan(registry *rules.Registry, selection []rules.Selection) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, selected := range selection {
		if selected.Requirement > s.maximumRequirement {
			s.maximumRequirement = selected.Requirement
		}
		reasons := s.tierReasons[selected.Requirement]
		if reasons == nil {
			reasons = make(map[string]struct{})
			s.tierReasons[selected.Requirement] = reasons
		}
		reasons[selected.ID] = struct{}{}
		if selected.Requirement > rules.RequireTypes {
			typeReasons := s.tierReasons[rules.RequireTypes]
			if typeReasons == nil {
				typeReasons = make(map[string]struct{})
				s.tierReasons[rules.RequireTypes] = typeReasons
			}
			typeReasons[selected.ID] = struct{}{}
		}
		metadata, found := registry.Metadata(selected.ID)
		if !found {
			continue
		}
		if metadata.RequiresDependencySyntax {
			s.dependencySyntaxReasons[selected.ID] = struct{}{}
		}
		if metadata.RequiresEffectFacts {
			s.effectFactReasons[selected.ID] = struct{}{}
		}
		if adapted, found := registry.Lookup(selected.ID); found {
			if analyzer, ok := adapted.(*packageAnalyzerRule);
				ok && analyzer.usesFacts() {
				s.dependencySyntaxReasons[selected.ID] = struct{}{}
			}
		}
	}
}

// recordAnalysisLoad counts a package load that an analysis runs on.
func (s *Statistics) recordAnalysisLoad() {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.analysisLoads++
	s.mu.Unlock()
}

// recordRunUnkeyed counts a run the whole-run cache could not key.
func (s *Statistics) recordRunUnkeyed(reason string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	if s.runUnkeyed == nil {
		s.runUnkeyed = make(map[string]uint64)
	}
	s.runUnkeyed[reason]++
	s.mu.Unlock()
}

// recordRunSkipped counts a whole-run result the cache did not store.
func (s *Statistics) recordRunSkipped(reason string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	if s.runSkipped == nil {
		s.runSkipped = make(map[string]uint64)
	}
	s.runSkipped[reason]++
	s.mu.Unlock()
}

func (s *Statistics) recordCacheLookup(found, invalid bool) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.cache.Lookups++
	switch {
	case invalid:
		s.cache.Invalidations++
	case found:
		s.cache.Hits++
	default:
		s.cache.Misses++
	}
	s.mu.Unlock()
}

func (s *Statistics) recordCacheWrite() {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.cache.Writes++
	s.mu.Unlock()
}

// Snapshot returns a deterministic, independently owned statistics view.
func (s *Statistics) Snapshot() StatisticsSnapshot {
	if s == nil {
		return StatisticsSnapshot{}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	requirements := make([]rules.Requirement, 0, len(s.tierReasons))
	for requirement := range s.tierReasons {
		requirements = append(requirements, requirement)
	}
	slices.Sort(requirements)
	tiers := make([]StatisticsTier, 0, len(requirements))
	for _, requirement := range requirements {
		tiers = append(
			tiers,
			StatisticsTier{
				Requirement: requirement,
				Reasons: sortedStatisticsKeys(s.tierReasons[requirement]),
				Metric: s.tiers[requirement],
			},
		)
	}
	merged := maps.Clone(s.rules)
	s.callbacks.Range(
		func(key, value any) bool {
			id := key.(string)
			cost := value.(*ruleCallbackCost)
			entry := merged[id]
			entry.ID = id
			entry.Requirement = cost.requirement
			entry.Metric.Calls += cost.calls.Load()
			entry.Metric.Duration += time.Duration(cost.duration.Load())
			merged[id] = entry
			return true
		},
	)
	ruleIDs := make([]string, 0, len(merged))
	for id := range merged {
		ruleIDs = append(ruleIDs, id)
	}
	sort.Strings(ruleIDs)
	ruleStatistics := make([]StatisticsRule, 0, len(ruleIDs))
	for _, id := range ruleIDs {
		ruleStatistics = append(ruleStatistics, merged[id])
	}
	return StatisticsSnapshot{
		Total: finishStatisticsMeasurement(s.started),
		MaximumRequirement: s.maximumRequirement,
		DependencySyntaxReasons: sortedStatisticsKeys(s.dependencySyntaxReasons),
		EffectFactReasons: sortedStatisticsKeys(s.effectFactReasons),
		PackageLoads: s.packageLoads,
		Tiers: tiers,
		Rules: ruleStatistics,
		Cache: func() StatisticsCache {
			result := s.cache
			result.WholeRunUnkeyed = maps.Clone(s.runUnkeyed)
			result.WholeRunSkipped = maps.Clone(s.runSkipped)
			return result
		}(),
		AnalysisLoads: s.analysisLoads,
		Packages: len(s.packageIDs),
		Files: len(s.filePaths),
	}
}

func sortedStatisticsKeys(values map[string]struct{}) []string {
	result := make([]string, 0, len(values))
	for value := range values {
		result = append(result, value)
	}
	sort.Strings(result)
	return result
}
