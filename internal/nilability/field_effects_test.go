package nilability

import (
	"strings"
	"testing"
)

// TestParamFieldEffects covers a field of an argument's object that the
// callee writes: the caller reads what the callee left there.
func TestParamFieldEffects(t *testing.T) {
	solved, pkg := solveTest(
		t,
		`
type leaf struct{ p *int }

type node struct {
	child *leaf
	mid *node
}

func clear_(n *node) { n.child = nil }

func fill(n *node) { n.child = &leaf{} }

func maybe(n *node) {
	if c {
		n.child = nil
	}
}

func clearDeep(n *node) { n.mid.child = nil }

func forwardClear(n *node) { clear_(n) }

func (n *node) clearSelf() { n.child = nil }

type failure struct{}

func (*failure) Error() string { return "" }

func load() (*leaf, error) {
	if c {
		return nil, &failure{}
	}
	return &leaf{}, nil
}

func (n *node) open() error {
	l, err := load()
	n.child = l
	if err != nil {
		return err
	}
	return nil
}

func silentOpenChecked() *int {
	n := &node{}
	if err := n.open(); err != nil {
		return nil
	}
	return n.child.p
}

func reset(n *node) {
	n.child = nil
	if c {
		n.child = &leaf{}
	} else {
		n.child = &leaf{}
	}
}

func silentReset() *int {
	n := &node{}
	reset(n)
	return n.child.p
}

func newNode() *node { return &node{child: &leaf{}} }

func reportedAfterConstructor() *int {
	n := newNode()
	clear_(n)
	return n.child.p
}

func parse() (*leaf, error) { return load() }

func (n *node) fillParsed() {
	l, _ := parse()
	n.child = l
}

func (n *node) loadOk() bool {
	l, err := load()
	n.child = l
	if err != nil {
		return false
	}
	return true
}

func silentLoadOkChecked() *int {
	n := &node{}
	if !n.loadOk() {
		return nil
	}
	return n.child.p
}

var cache map[string]*leaf

func (n *node) fillFromMap(k string) { n.child = cache[k] }

func readParsed() *int {
	n := &node{}
	n.fillParsed()
	return n.child.p
}

func readFromMap() *int {
	n := &node{}
	n.fillFromMap("k")
	return n.child.p
}

func reportedCleared() *int {
	n := &node{child: &leaf{}}
	clear_(n)
	return n.child.p
}

func silentFilled() *int {
	n := &node{}
	fill(n)
	return n.child.p
}

func reportedMaybe() *int {
	n := &node{child: &leaf{}}
	maybe(n)
	return n.child.p
}

func silentSetAfter() *int {
	n := &node{}
	clear_(n)
	n.child = &leaf{}
	return n.child.p
}

func reportedDeep() *int {
	n := &node{mid: &node{child: &leaf{}}}
	clearDeep(n)
	return n.mid.child.p
}

func reportedForwarded() *int {
	n := &node{child: &leaf{}}
	forwardClear(n)
	return n.child.p
}

func reportedReceiver() *int {
	n := &node{child: &leaf{}}
	n.clearSelf()
	return n.child.p
}

func silentOtherObject() *int {
	n, m := &node{child: &leaf{}}, &node{}
	clear_(m)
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
	if checked != 12 {
		t.Errorf("checked %d probes, want 12", checked)
	}
	for name, only := range
		map[string]func(
			Value,
		) bool{"readParsed": Value.OnlyDiscardedGuard, "readFromMap": Value.OnlyMapRead} {
		sinks := Analyze(pkg.Func(name), solved).Sinks()
		if len(sinks) != 1 || !only(sinks[0].Value) {
			t.Errorf(
				"%s: %v, want one sink the default options suppress",
				name,
				sinkLabels(sinks),
			)
		}
	}
	effects := methodSummary(t, solved, pkg, "node", "fillParsed").FieldEffects
	if len(effects) != 1 {
		t.Errorf("fillParsed: effects %+v", effects)
	}
	for _, effect := range effects {
		if effect.Result.Reason != ReturnsDiscardedResult {
			t.Errorf(
				"fillParsed: effect reason %v, want a discarded result",
				effect.Result.Reason,
			)
		}
	}
}

// TestFieldEffectFactsAreStrict covers field effects a fact rejects.
func TestFieldEffectFactsAreStrict(t *testing.T) {
	base := FunctionNilability{Schema: FactSchema, Params: []ParamSummary{{}}}
	effect := func(param int8, path FieldPath, state ResultState) FieldEffectSummary {
		return FieldEffectSummary{
			Param: param,
			Path: path,
			State: ResultSummary{State: uint8(state)},
		}
	}
	one := FieldPath{Fields: [maxFieldDepth]uint16{0}, Len: 1}
	two := FieldPath{Fields: [maxFieldDepth]uint16{1}, Len: 1}
	cases := map[string][]FieldEffectSummary{
		"missing parameter": {effect(1, one, ResultMayNil)},
		"empty path": {effect(0, FieldPath{}, ResultMayNil)},
		"nil with error": {effect(0, one, ResultNilWithError)},
		"bottom": {effect(0, one, ResultBottom)},
		"unsorted": {effect(0, two, ResultMayNil), effect(0, one, ResultMayNil)},
		"duplicate": {effect(0, one, ResultMayNil), effect(0, one, ResultMayNil)},
	}
	for name, effects := range cases {
		fact := base
		fact.FieldEffects = effects
		if _, err := fact.MarshalBinary(); err == nil {
			t.Errorf("%s: MarshalBinary() accepted %+v", name, effects)
		}
	}
	valid := base
	valid.FieldEffects = []FieldEffectSummary{
		effect(-1, one, ResultMayNil),
		effect(0, one, ResultNonNil),
	}
	encoded, err := valid.MarshalBinary()
	if err != nil {
		t.Fatalf("MarshalBinary() rejected valid field effects: %v", err)
	}
	var decoded FunctionNilability
	if err := decoded.UnmarshalBinary(encoded); err != nil || len(decoded.FieldEffects) != 2 {
		t.Errorf("UnmarshalBinary() = %v, %+v", err, decoded.FieldEffects)
	}
}
