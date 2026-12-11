package nilability

import (
	"go/types"
	"slices"
	"strings"
	"testing"
)

// TestResultAliases covers results that alias an argument or a field
// chain of it: the caller reads the result's fields as the argument's
// fields after the call. The silent probes cover a field the argument
// sets, a callee write the caller sees, a callee whose effects stay
// open, returns that disagree on the alias and a write after the call.
func TestResultAliases(t *testing.T) {
	solved, pkg := solveTest(
		t,
		`
type leaf struct{ p *int }

type node struct {
	child *leaf
	mid *node
}

type wrap struct{ in *node }

func forward(n *node) *node { return n }

func project(w *wrap) *node { return w.in }

func clearChild(n *node) *node {
	n.child = nil
	return n
}

func fillChild(n *node) *node {
	n.child = &leaf{}
	return n
}

var hook func(*node)

func incomplete(n *node) *node {
	hook(n)
	return n
}

func either(a, b *node, c bool) *node {
	if c {
		return a
	}
	return b
}

func reportedForward() *int {
	n := &node{}
	m := forward(n)
	return m.child.p
}

func silentForwardSet() *int {
	n := &node{child: &leaf{}}
	m := forward(n)
	return m.child.p
}

func reportedProjection() *int {
	w := &wrap{in: &node{}}
	m := project(w)
	return m.child.p
}

func silentProjectionSet() *int {
	w := &wrap{in: &node{child: &leaf{}}}
	m := project(w)
	return m.child.p
}

func reportedCleared() *int {
	n := &node{child: &leaf{}}
	m := clearChild(n)
	return m.child.p
}

func silentFilled() *int {
	n := &node{}
	m := fillChild(n)
	return m.child.p
}

func silentIncomplete() *int {
	n := &node{}
	m := incomplete(n)
	return m.child.p
}

func silentEither(c bool) *int {
	m := either(&node{}, &node{}, c)
	return m.child.p
}

func relay(y *node) *node { return forward(y) }

func relayProject(w *wrap) *node { return project(w) }

// forward may write any field, so the chain past it is not an alias.
func relayForwardProject(w *wrap) *node { return forward(project(w)) }

func relayMid(y *node) *node { return forward(y).mid }

func relayFill(y *node) *node {
	m := forward(y)
	m.child = &leaf{}
	return m
}

func relaySwap(w *wrap) *node {
	r := project(w)
	w.in = &node{child: &leaf{}}
	return r
}

func relayEither(a, b *node, c bool) *node {
	if c {
		return forward(a)
	}
	return forward(b)
}

func reportedRelay() *int {
	n := &node{}
	m := relay(n)
	return m.child.p
}

func silentRelaySet() *int {
	n := &node{child: &leaf{}}
	m := relay(n)
	return m.child.p
}

func reportedRelayProject() *int {
	w := &wrap{in: &node{}}
	m := relayProject(w)
	return m.child.p
}

func silentRelayMid() *int {
	n := &node{mid: &node{}}
	m := relayMid(n)
	return m.child.p
}

func silentRelayFill() *int {
	n := &node{}
	m := relayFill(n)
	return m.child.p
}

func silentRelayEither(c bool) *int {
	m := relayEither(&node{}, &node{}, c)
	return m.child.p
}

type pair struct {
	existing *leaf
	requested *leaf
}

func newPair(existing, requested *leaf) *pair {
	return &pair{existing: existing, requested: requested}
}

func newPairViaCall(existing, requested *leaf) *pair {
	return newPair(existing, requested)
}

func newPairEither(existing, requested *leaf, c bool) *pair {
	if c {
		return &pair{existing: requested}
	}
	return &pair{existing: existing}
}

func newPairStale(existing, requested *leaf) *pair {
	p := newPair(existing, requested)
	p.existing = &leaf{}
	return p
}

func reportedPair() int {
	p := newPair(nil, &leaf{})
	return *p.existing.p
}

func silentPairOther() *int {
	x := 1
	p := newPair(nil, &leaf{p: &x})
	return p.requested.p
}

func silentPairSet() *int {
	p := newPair(&leaf{}, nil)
	return p.existing.p
}

func reportedPairViaCall() int {
	p := newPairViaCall(nil, &leaf{})
	return *p.existing.p
}

func silentPairOverwritten() *int {
	p := newPair(nil, nil)
	p.existing = &leaf{}
	return p.existing.p
}

func silentPairEither(c bool) *int {
	p := newPairEither(nil, &leaf{}, c)
	return p.existing.p
}

func silentPairStale() *int {
	p := newPairStale(nil, nil)
	return p.existing.p
}

func reportedProjectedNil() *int {
	w := &wrap{}
	return project(w).child.p
}

func silentProjectedSet() *node {
	w := &wrap{in: &node{}}
	return project(w).mid
}

func mustIn(w *wrap) *node {
	if w.in == nil {
		panic("no in")
	}
	return w.in
}

// mustIn's own result is never nil, whatever the argument held.
func silentMustIn() *node {
	return mustIn(&wrap{}).mid
}

// A write after project(w) moves w.in off the node project returned.
func silentProjectMoved() *int {
	w := &wrap{in: &node{child: &leaf{}}}
	m := project(w)
	w.in = &node{}
	return m.child.p
}

// The returned node's nil child is not tracked once w.in moves, so it
// stays unreported rather than read from the new node.
func silentProjectMovedOld() *int {
	w := &wrap{in: &node{}}
	m := project(w)
	w.in = &node{child: &leaf{}}
	return m.child.p
}

func projectThenMove(w *wrap) *node {
	r := project(w)
	w.in = &node{}
	return r
}

type config struct{ client *node }

type errT struct{}

func (errT) Error() string { return "bad" }

var errBad error = errT{}

func validate(c *config) (*config, error) {
	if c.client == nil {
		return c, errBad
	}
	return c, nil
}

func silentValidated() *node {
	v, err := validate(&config{})
	if err != nil {
		return nil
	}
	return v.client.mid
}

func pairErr(existing, requested *leaf) (*pair, error) {
	return &pair{existing: existing, requested: requested}, nil
}

func pairErrVia(existing, requested *leaf) (*pair, error) {
	return pairErr(existing, requested)
}

func reportedPairErrVia() int {
	p, err := pairErrVia(nil, &leaf{})
	if err != nil {
		return 0
	}
	return *p.existing.p
}

func (n *node) self() *node { return n }

func reportedSelf() *int {
	n := &node{}
	return n.self().child.p
}

func silentSelfSet() *int {
	n := &node{child: &leaf{}}
	return n.self().child.p
}

func recurse(n *node, k int) *node {
	if k > 0 {
		return recurse(n, k - 1)
	}
	return n
}

func recurseSwap(a, b *node, k int) *node {
	if k > 0 {
		return recurseSwap(b, a, k - 1)
	}
	return a
}

func silentRecurseSwap(k int) *int {
	m := recurseSwap(&node{child: &leaf{}}, &node{}, k)
	return m.child.p
}

func silentWrittenAfter() *int {
	n := &node{}
	m := forward(n)
	n.child = &leaf{}
	return m.child.p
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
	if checked != 32 {
		t.Errorf("checked %d probes, want 32", checked)
	}
	for name, want := range
		map[string][]ResultAlias{
			"forward": {{Param: 0}},
			"project": {{Param: 0, Path: path(0)}},
			"clearChild": {{Param: 0}},
			"incomplete": {{Param: 0}},
			"either": nil,
			"relay": {{Param: 0}},
			"relayProject": {{Param: 0, Path: path(0)}},
			"relayMid": nil,
			"relayForwardProject": nil,
			"relayFill": {{Param: 0}},
			"relaySwap": nil,
			"relayEither": nil,
			"newPair": {
				{ResultPath: path(0), Param: 0},
				{ResultPath: path(1), Param: 1},
			},
			"newPairViaCall": {
				{ResultPath: path(0), Param: 0},
				{ResultPath: path(1), Param: 1},
			},
			"newPairEither": nil,
			"newPairStale": {{ResultPath: path(1), Param: 1}},
			"projectThenMove": nil,
			"validate": {{Param: 0}},
			"pairErrVia": {
				{ResultPath: path(0), Param: 0},
				{ResultPath: path(1), Param: 1},
			},
			// The first analysis of a recursive component sees no alias
			// for the recursive call, and aliases only shrink.
			"recurse": nil,
			"recurseSwap": nil,
		} {
		summary, found := solved.Summary(pkg.Func(name).Object().(*types.Func))
		if !found {
			t.Fatalf("%s has no summary", name)
		}
		if !slices.Equal(summary.ResultAliases, want) {
			t.Errorf("%s aliases %v, want %v", name, summary.ResultAliases, want)
		}
	}
}

// TestAliasMovedInCallee covers a callee that moves the chain its
// alias names after the aliasing call: the node it returns is the old
// one, so its shape must not take the new node's nil child.
func TestAliasMovedInCallee(t *testing.T) {
	solved, pkg := solveTest(
		t,
		`
type leaf struct{ p *int }

type node struct{ child *leaf }

type wrap struct{ in *node }

func project(w *wrap) *node { return w.in }

func projectThenMove(w *wrap) *node {
	r := project(w)
	w.in = &node{}
	return r
}
`,
		Config{},
	)
	summary := summaryOf(t, solved, pkg, "projectThenMove")
	if len(summary.Shapes) > 0 && len(summary.Shapes[0]) > 0 {
		t.Errorf("projectThenMove shape %v, want none", summary.Shapes[0])
	}
}

// TestResultAliasFacts covers result aliases in a fact: they round-trip
// and only canonical, sorted aliases of existing results and parameters
// are accepted.
func TestResultAliasFacts(t *testing.T) {
	aliases := []ResultAlias{
		{Result: 0, ResultPath: path(0), Param: -1},
		{Result: 0, ResultPath: path(1, 0), Param: 0, Path: path(1, 2)},
		{Result: 1, Param: 0},
	}
	summary := Summary{
		Results: []Result{{State: ResultNonNil}, {State: ResultNonNil}},
		Params: []Param{{}},
		ResultAliases: aliases,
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
	if got := decoded.Summary().ResultAliases; !slices.Equal(got, aliases) {
		t.Errorf("round trip gave %v, want %v", got, aliases)
	}
	elementPath := path(0)
	elementPath.Fields[0] = elementStep
	tooLong := path(0, 0, 0)
	tooLong.Len = maxFieldDepth + 1
	invalid := map[string][]ResultAlias{
		"missing result": {{Result: 2}},
		"missing parameter": {{Param: 1}},
		"below the receiver": {{Param: -2}},
		"element step": {{Path: elementPath}},
		"too long": {{Path: tooLong}},
		"result path element step": {{ResultPath: elementPath}},
		"result path too long": {{ResultPath: tooLong}},
		"unsorted": {{Result: 1}, {Result: 0}},
		"duplicate": {{Result: 0}, {Result: 0}},
		"two for one result path": {{Result: 0}, {Result: 0, Param: -1}},
		"nested result paths": {
			{Result: 0, ResultPath: path(0)},
			{Result: 0, ResultPath: path(0, 1)},
		},
	}
	for name, aliases := range invalid {
		t.Run(
			name,
			func(t *testing.T) {
				broken := summary
				broken.ResultAliases = aliases
				if _, err := NewFact(broken); err == nil {
					t.Error("NewFact accepted invalid result aliases")
				}
			},
		)
	}
}

// TestDeclaredResultDropsAliases covers a declared result: its fields
// are the declaration's business, so an inferred alias of it goes, and
// another result's alias stays.
func TestDeclaredResultDropsAliases(t *testing.T) {
	base := Summary{
		Results: []Result{{State: ResultUnknown}, {State: ResultUnknown}},
		Params: []Param{{}},
		ResultAliases: []ResultAlias{{Result: 0}, {Result: 1}},
	}
	declared := Declared{Results: map[int]Result{0: {State: ResultNonNil}}}.apply(base)
	if want := []ResultAlias{{Result: 1}}; !slices.Equal(declared.ResultAliases, want) {
		t.Errorf("aliases %v, want %v", declared.ResultAliases, want)
	}
	if len(base.ResultAliases) != 2 {
		t.Errorf("apply changed the base aliases to %v", base.ResultAliases)
	}
}
