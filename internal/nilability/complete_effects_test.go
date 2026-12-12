package nilability

import (
	"go/types"
	"slices"
	"strings"
	"testing"
)

// TestCompleteEffects covers callees whose effects on a parameter's
// object are complete: a call that passes a local object only to such
// parameters writes only the fields its effects list, so the caller
// still reads the others' zero values. The silent probes read real nils
// behind calls that stay opaque, as every call did before.
func TestCompleteEffects(t *testing.T) {
	solved, pkg := solveTest(
		t,
		`
type leaf struct{ p *int }

type node struct {
	child *leaf
	mid *node
}

func forward(n *node) *node { return n }

func clearMidChild(n *node) { n.mid.child = nil }

func silentDetachedByCaller() *int {
	b := &node{child: &leaf{}}
	n := &node{mid: b}
	n.mid = &node{}
	clearMidChild(n)
	return b.child.p
}

func swapMid(p *node) {
	p.mid.child = &leaf{}
	p.mid = &node{}
}

func silentDetachedByCallee() *int {
	b := &node{child: &leaf{}}
	n := &node{mid: b}
	swapMid(n)
	return b.child.p
}

func resetMid(n *node) { n.mid = &node{} }

func silentResetBefore() *int {
	b := &node{child: &leaf{}}
	n := &node{mid: b}
	resetMid(n)
	clearMidChild(n)
	return b.child.p
}

func silentAliasStore() *int {
	b := &node{child: &leaf{}}
	n := &node{mid: b}
	m := forward(n)
	m.mid = &node{}
	clearMidChild(n)
	return b.child.p
}

var external = &node{}

func touchExternal() { external.mid.child.p = new(int) }

func silentExternalContainer() int {
	n := &node{}
	n.mid = external
	l := &leaf{}
	n.mid.child = l
	touchExternal()
	return *l.p
}

func silentWholeStore() *int {
	b := &node{child: &leaf{}}
	n := &node{mid: b}
	*n = node{mid: &node{}}
	clearMidChild(n)
	return b.child.p
}

func look(n *node) { _ = n.child }

var anySink any

var chanSink = make(chan *node, 1)

var mapSink = map[int]*node{}

var nodesSink []*node

var setter func(**leaf)

func silentInterface() *int {
	n := &node{}
	anySink = n
	look(n)
	return n.child.p
}

func silentClosure() *int {
	n := &node{}
	f := func() { n.child = &leaf{} }
	_ = f
	look(n)
	return n.child.p
}

func silentAppend() *int {
	n := &node{}
	nodesSink = append(nodesSink, n)
	look(n)
	return n.child.p
}

func silentChannel() *int {
	n := &node{}
	chanSink <- n
	look(n)
	return n.child.p
}

func silentGoroutine() *int {
	n := &node{}
	go look(n)
	look(n)
	return n.child.p
}

func silentMapStore() *int {
	n := &node{}
	mapSink[0] = n
	look(n)
	return n.child.p
}

func silentFieldAddress() *int {
	n := &node{}
	setter(&n.child)
	look(n)
	return n.child.p
}

func reportedLooked() *int {
	n := &node{}
	look(n)
	return n.child.p
}

func reportedForwarded() *int {
	n := &node{mid: &node{}}
	forward(n)
	return n.mid.child.p
}

func silentForwardedSet() *int {
	n := &node{mid: &node{child: &leaf{}}}
	m := forward(n)
	return m.mid.child.p
}

var hook func(*node)

func passOn(n *node) *node {
	hook(n)
	return n
}

func silentPassedOn() *int {
	n := &node{mid: &node{}}
	m := passOn(n)
	return m.mid.child.p
}

var keep *node

func stash(n *node) *node {
	keep = n
	return n
}

func silentStashed() *int {
	n := &node{mid: &node{}}
	m := stash(n)
	return m.mid.child.p
}

func deferred(n *node) *node {
	defer func() {}()
	return n
}

func silentDeferred() *int {
	n := &node{mid: &node{}}
	m := deferred(n)
	return m.mid.child.p
}

func loop(n *node, k int) *node {
	if k > 0 {
		return loop(n, k - 1)
	}
	n.child = &leaf{}
	return n
}

func silentLoop() *int {
	n := &node{mid: &node{}}
	loop(n, 3)
	return n.mid.child.p
}

func fillChild(n *node) *node {
	n.child = &leaf{}
	return n
}

func silentFilledChild() *int {
	n := &node{}
	fillChild(n)
	return n.child.p
}

func reportedOtherField() *leaf {
	n := &node{}
	fillChild(n)
	return n.mid.child
}
`,
		Config{},
	)
	checked := 0
	for name := range pkg.Members {
		function := pkg.Func(name)
		if function == nil {
			continue
		}
		sinks := Analyze(function, solved).Sinks()
		switch {
		case strings.HasPrefix(name, "silent"):
			checked++
			if len(sinks) != 0 {
				t.Errorf("%s: %v", name, sinkLabels(sinks))
			}
		case strings.HasPrefix(name, "reported"):
			checked++
			if len(sinks) != 1 || sinks[0].Kind != SinkFieldAddr {
				t.Errorf("%s: %v, want one field access", name, sinkLabels(sinks))
			}
		}
	}
	if checked != 22 {
		t.Errorf("checked %d probes, want 22", checked)
	}
	first, _ := paramBit(0)
	for name, want := range
		map[string]uint64{
			"forward": first,
			"fillChild": first,
			"passOn": 0,
			"stash": 0,
			"deferred": 0,
			"loop": 0,
		} {
		summary, found := solved.Summary(pkg.Func(name).Object().(*types.Func))
		if !found {
			t.Fatalf("%s: no summary", name)
		}
		if summary.CompleteEffects != want {
			t.Errorf(
				"%s: complete effects %b, want %b",
				name,
				summary.CompleteEffects,
				want,
			)
		}
	}
}

// TestCompleteEffectFacts covers complete effects in a fact.
func TestCompleteEffectFacts(t *testing.T) {
	first, _ := paramBit(0)
	receiver, _ := paramBit(-1)
	summary := Summary{
		Results: []Result{{State: ResultNonNil}},
		Params: []Param{{}},
		CompleteEffects: receiver | first,
	}
	fact, err := NewFact(summary)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := fact.MarshalBinary()
	if err != nil {
		t.Fatal(err)
	}
	var decoded FunctionNilability
	if err := decoded.UnmarshalBinary(encoded); err != nil {
		t.Fatal(err)
	}
	if got := decoded.Summary().CompleteEffects; got != receiver | first {
		t.Errorf("round trip gave %b, want %b", got, receiver | first)
	}
	second, _ := paramBit(1)
	invalid := fact
	invalid.CompleteEffects = second
	if _, err := invalid.MarshalBinary(); err == nil {
		t.Error("MarshalBinary() accepted a complete parameter the function lacks")
	}
	// The encoding ends with the complete effects and an empty result
	// alias count, so a bit past the parameters there is rejected on
	// decoding too.
	forged := append(slices.Clone(encoded[:len(encoded) - 2]), byte(second), 0)
	if err := decoded.UnmarshalBinary(forged); err == nil {
		t.Errorf("UnmarshalBinary() accepted %x", forged)
	}
}

// TestCompleteEffectsIntoResult covers a parameter stored only into a
// field of a fresh result aliased to it there: the callee writes no
// field of it, so a caller that keeps the result to itself still reads
// the object's zero values. A caller that lets the result escape, or
// writes the object through it, reads nothing.
func TestCompleteEffectsIntoResult(t *testing.T) {
	solved, pkg := solveTest(
		t,
		`
type leaf struct{ p *int }

type node struct{ child *leaf }

type pair struct {
	held *node
	other *node
}

func wrap(n *node) *pair { return &pair{held: n} }

func wrapVia(n *node) *pair { return wrap(n) }

var keptPair *pair

func wrapKept(n *node) *pair {
	p := &pair{held: n}
	keptPair = p
	return p
}

var hook func(*node)

func wrapLoaded(n *node) *pair {
	p := &pair{held: n}
	hook(p.held)
	return p
}

func wrapReplaced(n *node) *pair {
	p := &pair{held: n}
	p.held = &node{}
	return p
}

func wrapElsewhere(n *node) *pair {
	p := &pair{held: n}
	_ = p
	return &pair{held: n, other: &node{}}
}

type box struct{ l *leaf }

func boxChild(n *node) *box { return &box{l: n.child} }

func (n *node) wrapSelf() *pair { return &pair{held: n} }

func wrapEither(n *node, k bool) *pair {
	if k {
		return &pair{held: n}
	}
	return &pair{held: n, other: &node{}}
}

func wrapSwapped(n *node, k bool) *pair {
	if k {
		return &pair{held: n}
	}
	return &pair{other: n}
}

func reportedWrapped() *int {
	n := &node{}
	w := wrap(n)
	_ = w.other
	return n.child.p
}

func reportedWrappedVia() *int {
	n := &node{}
	wrapVia(n)
	return n.child.p
}

var hookPair func(*pair)

func touchKept() { keptPair.held.child = &leaf{} }

func silentResultStored() *int {
	n := &node{}
	keptPair = wrap(n)
	touchKept()
	return n.child.p
}

func silentResultPassed() *int {
	n := &node{}
	hookPair(wrap(n))
	return n.child.p
}

func silentWrittenThroughResult() *int {
	n := &node{}
	w := wrap(n)
	w.held.child = &leaf{}
	return n.child.p
}

func silentWrittenThroughVia() *int {
	n := &node{}
	w := wrapVia(n)
	w.held.child = &leaf{}
	return n.child.p
}

func silentReplacedThenWritten() *int {
	n := &node{}
	w := wrap(n)
	w.held = n
	w.held.child = &leaf{}
	return n.child.p
}

func reportedResultReturned() (*int, *pair) {
	n := &node{}
	w := wrap(n)
	return n.child.p, w
}

var pairs []*pair

func touchPairs() { pairs[0].held.child = &leaf{} }

func silentResultAppended() *int {
	n := &node{}
	pairs = append(pairs, wrap(n))
	touchPairs()
	return n.child.p
}
`,
		Config{},
	)
	checked := 0
	for name := range pkg.Members {
		function := pkg.Func(name)
		if function == nil {
			continue
		}
		sinks := Analyze(function, solved).Sinks()
		switch {
		case strings.HasPrefix(name, "silent"):
			checked++
			if len(sinks) != 0 {
				t.Errorf("%s: %v", name, sinkLabels(sinks))
			}
		case strings.HasPrefix(name, "reported"):
			checked++
			if len(sinks) != 1 || sinks[0].Kind != SinkFieldAddr {
				t.Errorf("%s: %v, want one field access", name, sinkLabels(sinks))
			}
		}
	}
	if checked != 9 {
		t.Errorf("checked %d probes, want 9", checked)
	}
	first, _ := paramBit(0)
	receiver, _ := paramBit(-1)
	method, _, _ := types.LookupFieldOrMethod(
		types.NewPointer(pkg.Pkg.Scope().Lookup("node").Type()),
		true,
		pkg.Pkg,
		"wrapSelf",
	)
	self, found := solved.Summary(method.(*types.Func))
	if !found {
		t.Fatal("wrapSelf: no summary")
	}
	if self.CompleteEffects != receiver {
		t.Errorf("wrapSelf: complete effects %b, want %b", self.CompleteEffects, receiver)
	}
	for name, want := range
		map[string]uint64{
			"wrap": first,
			"wrapVia": first,
			"wrapKept": 0,
			"wrapLoaded": 0,
			"wrapReplaced": 0,
			"wrapElsewhere": 0,
			"boxChild": first,
			"wrapEither": first,
			// Each return stores n into its own fresh result, which is
			// sound, but the returns alias different fields, so no alias
			// holds and the stricter rule leaves n incomplete.
			"wrapSwapped": 0,
		} {
		summary, found := solved.Summary(pkg.Func(name).Object().(*types.Func))
		if !found {
			t.Fatalf("%s: no summary", name)
		}
		if summary.CompleteEffects != want {
			t.Errorf(
				"%s: complete effects %b, want %b",
				name,
				summary.CompleteEffects,
				want,
			)
		}
	}
}
