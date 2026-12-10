package nilability

import (
	"strings"
	"testing"
)

const deepGlobalProbes = `
var deepQueue = make(chan *int, 1)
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
