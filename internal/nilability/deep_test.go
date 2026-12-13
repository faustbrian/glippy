package nilability

import (
	"strings"
	"testing"
)

const deepProbes = `
func reportedIndexWrite(a []*int) {
	a[1] = nil
	_ = *a[0] // want
}

func reportedSameIndex(a []*int) {
	a[0] = nil
	_ = *a[0] // want
}

func reportedRange(a []*int) {
	a[1] = nil
	for _, v := range a {
		_ = *v // want
	}
}

func reportedMapWrite(m map[int]*int) {
	m[1] = nil
	for _, v := range m {
		_ = *v // want
	}
}

func reportedSend(c chan *int) {
	c <- nil
	_ = *<-c // want
}

func reportedCommaOkReceive(c chan *int) {
	c <- nil
	v, ok := <-c
	if ok {
		_ = *v // want
	}
}

type deepHolder struct {
	f []*int
}

func reportedField(s *deepHolder) {
	s.f[1] = nil
	x := 1
	s.f[2] = &x
	_ = *s.f[0] // want
}

func reportedAppend() {
	a := []*int{new(int)}
	a = append(a, nil)
	_ = *a[1] // want
}

func reportedLoopCarried(a []*int, n int) {
	for i := range n {
		_ = *a[0] // want
		if i == 3 {
			a[1] = nil
		}
	}
}

func reportedArrayIndex(a [2]*int) {
	a[1] = nil
	_ = *a[0] // want
}

func silentNoWrite(a []*int) {
	_ = *a[0]
}

func silentWriteAfter(a []*int) {
	_ = *a[0]
	a[1] = nil
}

func silentClearing(a []*int) {
	item := a[len(a)-1]
	a[len(a)-1] = nil
	_ = *item
	_ = *a[0]
}

func silentClearingIndex(a []*int, n int) {
	item := a[n-1]
	a[n-1] = nil
	_ = *item
	_ = *a[0]
}

func reportedNotClearing(a []*int, n int) {
	_ = a[n]
	a[n-1] = nil
	_ = *a[0] // want
}

func silentCheckedElement(a []*int) {
	a[1] = nil
	if a[0] != nil {
		_ = *a[0]
	}
}

func silentCheckedAcrossCall(a []*int, f func()) {
	a[1] = nil
	if a[0] != nil {
		f()
		_ = *a[0]
	}
}

func silentOverwritten(a []*int) {
	a[0] = nil
	x := 1
	a[0] = &x
	_ = *a[0]
}

func silentOtherCollection(a, b []*int) {
	a[1] = nil
	_ = *b[0]
}

func silentOtherField(s *deepHolder, t *deepHolder) {
	s.f[1] = nil
	_ = *t.f[0]
}


func undemandedAppendOtherIndex(p *int) {
	a := []*int{new(int)}
	a = append(a, p)
	_ = *a[0]
}

func silentOffsetReslice(a []*int) {
	if a[0] == nil {
		b := a[1:]
		_ = *b[0]
	}
}

func silentCallFillsElement(a []*int, fill func(int)) {
	if a[0] == nil {
		fill(0)
		_ = *a[0]
	}
}

func silentCopyFillsElement(a, b []*int) {
	if a[0] == nil {
		copy(a, b)
		_ = *a[0]
	}
}

func silentRangeClearing(buffer []*int, rounds int) {
	for range rounds {
		for _, item := range buffer {
			_ = *item
		}
		for i := range buffer {
			buffer[i] = nil
		}
	}
}

func silentTailClearing(a []*int, j int) {
	for k := j; k < len(a); k++ {
		a[k] = nil
	}
	a = a[:j]
	_ = *a[0]
}

func deepFatal() {}

func silentAfterFatal(a []*int, b bool) {
	if b {
		a[1] = nil
		deepFatal()
	}
	_ = *a[0]
}

func undemandedWholeArrayStore(p *int, other [2]*int) {
	var arr [2]*int
	arr[0] = p
	arr = other
	_ = *arr[0]
}

func undemandedOffsetReslice(p *int, a []*int) {
	a[0] = p
	b := a[1:]
	_ = *b[0]
}

func undemandedResliceWrite(p *int, a []*int) {
	a[1] = p
	b := a[1:]
	x := 1
	b[0] = &x
	_ = *a[1]
}

func undemandedParameterValue(p *int, a []*int) {
	a[1] = p
	_ = *a[0]
}

func silentSliceLiteral(x *int) {
	a := []*int{x, nil}
	for _, v := range a {
		_ = *v
	}
}

type deepPair [2]*int

// A conversion is not addressable, so its element is read by an Index of
// the array value.
func reportedArrayValueIndex(a [2]*int) {
	a[1] = nil
	_ = *deepPair(a)[0] // want
}

func deepFetch() (*int, error) { return new(int), nil }

// A value written with its error unchecked counts as Unknown, since the
// read cannot see the guard.
func silentGuardedWrite(a []*int) error {
	v, err := deepFetch()
	a[1] = v
	_ = *a[0]
	return err
}

func silentMapLiteral() {
	m := map[int]*int{1: nil, 2: new(int)}
	for _, v := range m {
		_ = *v
	}
}

func reportedMapAfterLiteral() {
	m := map[int]*int{2: new(int)}
	m[1] = nil
	for _, v := range m {
		_ = *v // want
	}
}

func reportedClosedReceive(c chan *int) {
	v, ok := <-c
	_ = *v // want
	if !ok {
		return
	}
}

func silentClosedReceiveGuarded(c chan *int) {
	v, ok := <-c
	if ok {
		_ = *v
	}
}

func silentClosedReceiveDiscarded(c chan *int) {
	v, _ := <-c
	_ = *v
}

func silentRangeChannel(c chan *int) {
	for v := range c {
		_ = *v
	}
}

// Silent by a known gap, not by design: a select with more than one case
// leaves its values Unknown, so its comma-ok receives are not guarded yet
// (DEVELOP-7202).
func silentSelectTwoCases(c, d chan *int) {
	select {
	case v, ok := <-c:
		_ = *v
		if !ok {
			return
		}
	case v := <-d:
		_ = *v
	}
}

// go/ssa builds a one-case select as a plain comma-ok receive.
func reportedClosedSelectSingleCase(c chan *int) {
	select {
	case v, ok := <-c:
		_ = *v // want
		if !ok {
			return
		}
	}
}

func silentSelectSingleCaseGuarded(c chan *int) {
	select {
	case v, ok := <-c:
		if ok {
			_ = *v
		}
	}
}

// An appended nil lands in another array, so a reslice whose bound
// equals its index there does not cut it off.
func reportedAppendThenReslice() []*int {
	b := []*int{new(int)}
	b = append(b, nil)
	c := b[:0]
	_ = *b[1] // want
	return c
}
`

// deepResolver models deepFatal as never returning.
var deepResolver = testResolver{
	"deepFatal": {NoReturn: true},
	"deepFetch": {
		Results: []Result{
			{State: ResultNilWithError, Guards: 1 << 1},
			{State: ResultMayNil},
		},
	},
}

func TestDeepNilability(t *testing.T) {
	pkg := buildTestPackage(t, testPrelude + deepProbes)
	wantLines := markedLines(testPrelude + deepProbes)
	checked := 0
	for name := range pkg.Members {
		function := pkg.Func(name)
		if function == nil {
			continue
		}
		sinks := Analyze(function, deepResolver).Sinks()
		switch {
		case strings.HasPrefix(name, "silent"):
			checked++
			if len(sinks) != 0 {
				t.Errorf("%s: %v", name, sinkLabels(sinks))
			}
		case strings.HasPrefix(name, "reported"):
			checked++
			// Each reported probe marks the line of its one finding, whose
			// nil is the literal it stores.
			want := wantLines[name]
			if len(sinks) != 1 || len(want) != 1 {
				t.Errorf(
					"%s: %v, want one finding at lines %v",
					name,
					sinkLabels(sinks),
					want,
				)
				continue
			}
			// A probe named for a closed channel's nil is the zero value of
			// a receive; every other one stores the nil literal.
			origin := LiteralNil
			if strings.Contains(name, "Closed") {
				origin = ClosedChannel
			}
			line := pkg.Prog.Fset.Position(sinks[0].Instr.Pos()).Line
			if line != want[0] || !sinkHasOrigin(sinks[0], origin) {
				t.Errorf(
					"%s: finding at line %d with %v, want line %d from origin %d",
					name,
					line,
					sinks[0].Value.Origins,
					want[0],
					origin,
				)
			}
		}
	}
	const probes = 39
	if checked != probes {
		t.Errorf("checked %d probes, want %d", checked, probes)
	}
}

// A parameter stored into an element is not what a read of another
// element, or of an element through another key, reads.
func TestDeepNilabilityParameterValue(t *testing.T) {
	pkg := buildTestPackage(t, testPrelude + deepProbes)
	checked := 0
	for name := range pkg.Members {
		if !strings.HasPrefix(name, "undemanded") {
			continue
		}
		checked++
		if demands := analyze(pkg.Func(name), deepResolver).demands[0]; demands != 0 {
			t.Errorf("%s: parameter p demands %v", name, demands)
		}
	}
	if checked != 5 {
		t.Errorf("checked %d probes, want 5", checked)
	}
}

// markedLines maps each function of source to the lines marked "// want".
func markedLines(source string) map[string][]int {
	marked := map[string][]int{}
	function := ""
	for index, line := range strings.Split(source, "\n") {
		if name, found := strings.CutPrefix(line, "func "); found {
			function, _, _ = strings.Cut(name, "(")
		}
		if strings.HasSuffix(line, "// want") {
			marked[function] = append(marked[function], index + 1)
		}
	}
	return marked
}

// TestPassedOkDropsMissOrigins checks that inside `if ok` a comma-ok read
// whose collection also holds a written value that may be nil keeps only
// that value's origins: the guard-only miss or closed-channel nil is gone,
// so a map read alone makes it nil there (DEVELOP-7202).
func TestPassedOkDropsMissOrigins(t *testing.T) {
	body := `
func receive(m map[int]*int, c chan *int) {
	c <- m[0]
	v, ok := <-c
	if ok {
		_ = *v
	}
}

func lookup(m map[int]*int, n map[int]*int) {
	n[1] = m[0]
	v, ok := n[1]
	if ok {
		_ = *v
	}
}

func lookupMissed(m map[int]*int, n map[int]*int) {
	n[1] = m[0]
	v, ok := n[1]
	if !ok {
		_ = *v
	}
}

func storedNil(c chan *int) {
	c <- nil
	v, ok := <-c
	if ok {
		_ = *v
	}
}

func returned(m map[int]*int, n map[int]*int) *int {
	n[1] = m[0]
	v, ok := n[1]
	if ok {
		return v
	}
	return new(int)
}

func receiveMissed(m map[int]*int, c chan *int) {
	c <- m[0]
	v, ok := <-c
	if !ok {
		_ = *v
	}
}
`
	pkg := buildTestPackage(t, testPrelude + body)
	for name, origin := range
		map[string]OriginKind{"receive": ClosedChannel, "lookup": MapMiss} {
		sinks := Analyze(pkg.Func(name), deepResolver).Sinks()
		if len(sinks) != 1 {
			t.Errorf("%s: %v, want one finding", name, sinkLabels(sinks))
			continue
		}
		if sinkHasOrigin(sinks[0], origin) || !sinks[0].Value.OnlyMapRead() {
			t.Errorf(
				"%s: origins %v, want only the map read's",
				name,
				sinks[0].Value.Origins,
			)
		}
	}
	// Where ok failed, the miss still explains the value.
	for name, origin := range
		map[string]OriginKind{"receiveMissed": ClosedChannel, "lookupMissed": MapMiss} {
		sinks := Analyze(pkg.Func(name), deepResolver).Sinks()
		if len(sinks) != 1 || !sinkHasOrigin(sinks[0], origin) {
			t.Errorf("%s: %v, want the miss's nil", name, sinkLabels(sinks))
		}
	}
	// A nil sent, not read from a map, is still reported past ok.
	sinks := Analyze(pkg.Func("storedNil"), deepResolver).Sinks()
	if len(sinks) != 1 ||
		sinks[0].Value.OnlyMapRead() ||
		sinkHasOrigin(sinks[0], ClosedChannel) {
		t.Errorf("storedNil: %v, want the sent nil alone", sinkLabels(sinks))
	}
	// A read returned past ok gives the map read's reason, not the miss's.
	solved, solvedPkg := solveTest(t, body, Config{})
	summary := summaryOf(t, solved, solvedPkg, "returned")
	if summary.Results[0].Reason != ReturnsMapRead {
		t.Errorf("returned: reason %v, want the map read's", summary.Results[0].Reason)
	}
}

// TestPassedOkAfterMergeDropsMissOrigins checks that an ok checked only
// after a merge that includes the read still rules out the miss: the
// merged value keeps only the written value's origins (DEVELOP-7417).
func TestPassedOkAfterMergeDropsMissOrigins(t *testing.T) {
	body := `
func receiveMerged(m map[int]*int, c chan *int, cond bool) {
	c <- m[0]
	v, ok := <-c
	x := v
	if cond {
		x = new(int)
	}
	if ok {
		_ = *x
	}
}

func lookupMerged(m map[int]*int, n map[int]*int, cond bool) {
	n[1] = m[0]
	v, ok := n[1]
	x := v
	if cond {
		x = new(int)
	}
	if ok {
		_ = *x
	}
}

func otherRead(m map[int]*int, c chan *int, cond bool) {
	c <- m[0]
	v, own := <-c
	noteOk(own)
	_, ok := <-c
	x := v
	if cond {
		x = new(int)
	}
	if ok {
		_ = *x
	}
}

func reassigned(m map[int]*int, c chan *int, cond bool) {
	c <- m[0]
	v, ok := <-c
	x := v
	if cond {
		x = new(int)
	}
	noteOk(ok)
	ok = len(c) > 0
	if ok {
		_ = *x
	}
}

func receiveLoop(m map[int]*int, c chan *int, n int) {
	c <- m[0]
	v, ok := <-c
	x := v
	for i := 0; i < n; i++ {
		x = new(int)
	}
	if ok {
		_ = *x
	}
}

func receiveNested(m map[int]*int, c chan *int, cond, other bool) {
	c <- m[0]
	v, ok := <-c
	x := v
	if cond {
		x = new(int)
	}
	if other {
		x = new(int)
	}
	if ok {
		_ = *x
	}
}

func returnedMerged(m map[int]*int, n map[int]*int, cond bool) *int {
	n[1] = m[0]
	v, ok := n[1]
	x := v
	if cond {
		x = new(int)
	}
	if ok {
		return x
	}
	return new(int)
}

func reassignedOnEdge(m map[int]*int, c chan *int, cond bool) {
	c <- m[0]
	v, ok := <-c
	x := v
	if cond {
		ok = len(c) > 0
	} else {
		x = new(int)
	}
	if ok {
		_ = *x
	}
}

func noteOk(bool) {}

func nilEdge(m map[int]*int, c chan *int, cond bool) {
	c <- m[0]
	v, ok := <-c
	x := v
	if cond {
		x = nil
	}
	if ok {
		_ = *x
	}
}
`
	pkg := buildTestPackage(t, testPrelude + body)
	for name, origin := range
		map[string]OriginKind{
			"receiveMerged": ClosedChannel,
			"lookupMerged": MapMiss,
			"receiveLoop": ClosedChannel,
			"receiveNested": ClosedChannel,
		} {
		sinks := Analyze(pkg.Func(name), deepResolver).Sinks()
		if len(sinks) != 1 {
			t.Errorf("%s: %v, want one finding", name, sinkLabels(sinks))
			continue
		}
		if sinkHasOrigin(sinks[0], origin) || !sinks[0].Value.OnlyMapRead() {
			t.Errorf(
				"%s: origins %v, want only the map read's",
				name,
				sinks[0].Value.Origins,
			)
		}
	}
	// An ok that is not the read's own still leaves the closed channel.
	for _, name := range []string{"otherRead", "reassigned", "reassignedOnEdge"} {
		sinks := Analyze(pkg.Func(name), deepResolver).Sinks()
		if len(sinks) != 1 || !sinkHasOrigin(sinks[0], ClosedChannel) {
			t.Errorf("%s: %v, want the closed channel's nil", name, sinkLabels(sinks))
		}
	}
	// A nil on the other edge is still reported past ok.
	sinks := Analyze(pkg.Func("nilEdge"), deepResolver).Sinks()
	if len(sinks) != 1 ||
		!sinkHasOrigin(sinks[0], LiteralNil) ||
		sinkHasOrigin(sinks[0], ClosedChannel) {
		t.Errorf("nilEdge: %v, want the literal nil alone", sinkLabels(sinks))
	}
	// A merged read returned past ok gives the map read's reason.
	solved, solvedPkg := solveTest(t, body, Config{})
	summary := summaryOf(t, solved, solvedPkg, "returnedMerged")
	if summary.Results[0].Reason != ReturnsMapRead {
		t.Errorf(
			"returnedMerged: reason %v, want the map read's",
			summary.Results[0].Reason,
		)
	}
}
