package nilability

import (
	"go/types"
	"strings"
	"testing"
)

const deepGlobalProbes = `
var deepQueue = make(chan *int, 1)
var deepCond bool

type deepFailure struct{}

func (deepFailure) Error() string { return "" }

var deepTable = map[string]*int{}
var deepList []*int
var deepSafe = make([]*int, 1)

func deepFeed() {
	deepQueue <- nil
}

func deepRegister(name string, value *int) {
	deepTable[name] = value
}

func deepAppendNil() {
	deepList = append(deepList, nil)
}

func deepFill() {
	x := 1
	deepSafe[0] = &x
}

func reportedGlobalReceive() {
	_ = *<-deepQueue
}

func reportedGlobalRange() {
	for _, v := range deepList {
		_ = *v
	}
}

func silentGlobalSetter() {
	for _, v := range deepTable {
		_ = *v
	}
}

func silentGlobalFilled() {
	_ = *deepSafe[0]
}

func deepDrain(c chan *int) {
	for v := range c {
		_ = *v
	}
}

func reportedGlobalPassed() {
	deepDrain(deepQueue)
}

var deepJobs []*int
var deepSource = map[string]*int{}
var deepCopy = map[string]*int{}

func deepPop() {
	deepJobs[0] = nil
	deepJobs = deepJobs[1:]
}

func deepTake() *int {
	j := deepJobs[0]
	deepFeed()
	deepJobs[0] = nil
	return j
}

func silentPoppedQueue() {
	_ = *deepJobs[0]
}

func deepAlias(a, b string) {
	deepCopy[a] = deepSource[b]
}

func deepFirst() *int {
	return <-deepQueue
}

func reportedGlobalReceiveResult() {
	_ = *deepFirst()
}

var deepHandlers []*int

func deepAdd(h *int, on bool) {
	v := h
	if !on {
		v = nil
	}
	deepHandlers = append(deepHandlers, v)
}

func deepServe(c *int) {
	for _, h := range deepHandlers {
		_ = *h
	}
	_ = c
}

var deepDiscarded []*int
var deepMixed []*int

func deepGet() (*int, error) {
	if deepCond {
		return nil, deepFailure{}
	}
	x := 1
	return &x, nil
}

func deepMaybe() *int {
	if deepCond {
		return nil
	}
	x := 1
	return &x
}

func deepFillDiscarded() {
	v, _ := deepGet()
	deepDiscarded = append(deepDiscarded, v)
	w, _ := deepGet()
	deepMixed = append(deepMixed, w)
	deepMixed = append(deepMixed, deepMaybe())
}

func deepUseDiscarded() {
	_ = *deepDiscarded[0]
}

func deepUseMixed() {
	_ = *deepMixed[0]
}

var deepOwn []*int

func deepOwnStoreAndRead() {
	deepOwn = append(deepOwn, nil)
	_ = *deepOwn[0]
}
`

func TestDeepGlobalElements(t *testing.T) {
	solved, pkg := solveTest(t, deepGlobalProbes, Config{})
	checked := 0
	for name := range pkg.Members {
		function := pkg.Func(name)
		if function == nil {
			continue
		}
		sinks := solved.Function(function).Sinks()
		switch {
		case strings.HasPrefix(name, "silent"):
			checked++
			if len(sinks) != 0 {
				t.Errorf("%s: %v", name, sinkLabels(sinks))
			}
		case strings.HasPrefix(name, "reported"):
			checked++
			if len(sinks) != 1 {
				t.Errorf("%s: %v, want one finding", name, sinkLabels(sinks))
			}
		}
	}
	const probes = 7
	if checked != probes {
		t.Errorf("checked %d probes, want %d", checked, probes)
	}
}

// Elements a package map holds only from other map reads keep the map
// read's origin, so the map-reads option still governs their findings.
func TestDeepGlobalElementsKeepMapReads(t *testing.T) {
	solved, pkg := solveTest(
		t,
		deepGlobalProbes +
			`
func deepUseCopies() {
	for _, v := range deepCopy {
		_ = *v
	}
}
`,
		Config{},
	)
	sinks := solved.Function(pkg.Func("deepUseCopies")).Sinks()
	if len(sinks) != 1 || !sinks[0].Value.OnlyMapRead() {
		t.Errorf("copied map reads: %v", sinkLabels(sinks))
	}
}

// A storing function's parameters are not a reader's: reading elements
// stored from them demands nothing of the reader's own parameters.
func TestDeepGlobalElementsDropStorerParameters(t *testing.T) {
	solved, pkg := solveTest(t, deepGlobalProbes, Config{})
	summary, _ := solved.Summary(pkg.Func("deepServe").Object().(*types.Func))
	if demands := summary.Param(0).Demands; demands != 0 {
		t.Errorf("the reader's parameter demands %v", demands)
	}
	sinks := solved.Function(pkg.Func("deepServe")).Sinks()
	if len(sinks) != 1 {
		t.Fatalf("deepServe: %v, want one finding", sinkLabels(sinks))
	}
	for _, origin := range sinks[0].Value.Origins {
		if origin.Kind == Parameter || !origin.Elsewhere {
			t.Errorf("an imported origin keeps %+v", origin)
		}
	}
}

// Elements stored from discarded errors stay paired with their guards, so
// only a value whose every nil is such a result passes the discarded-guard
// test, even when stores from several places are joined.
func TestDeepGlobalElementsPairDiscardedGuards(t *testing.T) {
	solved, pkg := solveTest(t, deepGlobalProbes, Config{})
	discarded := solved.Function(pkg.Func("deepUseDiscarded")).Sinks()
	if len(discarded) != 1 || !discarded[0].Value.OnlyDiscardedGuard() {
		t.Errorf("discarded-only elements: %v", sinkLabels(discarded))
	}
	mixed := solved.Function(pkg.Func("deepUseMixed")).Sinks()
	if len(mixed) != 1 || mixed[0].Value.OnlyDiscardedGuard() {
		t.Errorf("mixed elements pass as discarded only: %v", sinkLabels(mixed))
	}
}

// A function that stores into a package variable and reads it back sees
// its own store's origin once, not again as stored elsewhere.
func TestDeepGlobalElementsMergeOwnOrigins(t *testing.T) {
	solved, pkg := solveTest(t, deepGlobalProbes, Config{})
	sinks := solved.Function(pkg.Func("deepOwnStoreAndRead")).Sinks()
	if len(sinks) != 1 {
		t.Fatalf("deepOwnStoreAndRead: %v, want one finding", sinkLabels(sinks))
	}
	for index, origin := range sinks[0].Value.Origins {
		if origin.Elsewhere {
			t.Errorf(
				"origin %d is kept as stored elsewhere: %+v",
				index,
				sinks[0].Value.Origins,
			)
		}
	}
}

func TestMergeOriginsKeepsTheLocalOrigin(t *testing.T) {
	local := Origin{Kind: CalleeResult, Index: 0, Pos: 10}
	imported := local
	imported.Elsewhere = true
	for _, order := range [][2]Origin{{local, imported}, {imported, local}} {
		merged := mergeOrigins([]Origin{order[0]}, []Origin{order[1]})
		if len(merged) != 1 || merged[0].Elsewhere {
			t.Errorf("merging %+v gives %+v", order, merged)
		}
	}
}
