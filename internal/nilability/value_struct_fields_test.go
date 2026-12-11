package nilability

import (
	"strings"
	"testing"
)

// TestValueStructFields covers field paths rooted at struct values: a
// value receiver's or parameter's fields demanded of its callers, a
// struct result's field shape, and a field read from a local copy of a
// composite literal.
func TestValueStructFields(t *testing.T) {
	solved, pkg := solveTest(
		t,
		`
type leaf struct{ p *int }

type node struct {
	child *leaf
	next *node
}

func (n node) read() *int { return n.child.p }

func readParam(n node) *int { return n.child.p }

func forwardValue(n node) *int { return readParam(n) }

func reportedZeroReceiver() *int { return (node{}).read() }

func reportedZeroLocal() *int {
	var n node
	return n.read()
}

func reportedLoaded(p *node) *int {
	p.child = nil
	return readParam(*p)
}

func reportedForwardedValue() *int { return forwardValue(node{}) }

func silentSetReceiver() *int { return (node{child: &leaf{}}).read() }

func silentSetLocal() *int {
	n := node{child: &leaf{}}
	return n.read()
}

func silentUnknownValue(n node) *int { return n.read() }

func zero() node {
	var n node
	return n
}

func built() node { return node{child: &leaf{}} }

func reportedZeroResult() *int {
	n := zero()
	return n.child.p
}

func reportedZeroResultField() *int { return zero().child.p }

func silentBuiltResult() *int {
	n := built()
	return n.child.p
}

func silentBuiltResultField() *int { return built().child.p }

type wrapper struct{ inner *node }

func nilNode() *node { return nil }

func copyNil(x *node) {
	inner := nilNode()
	local := wrapper{inner: inner}
	x.next = local.inner
}

func copySet(x *node) {
	local := wrapper{inner: &node{}}
	x.next = local.inner
}

func reportedCopiedNil() *leaf {
	b := &node{}
	copyNil(b)
	return b.next.child
}

func silentCopiedSet() *leaf {
	b := &node{}
	copySet(b)
	return b.next.child
}

type failure struct{}

func (*failure) Error() string { return "" }

func decode(b []byte) (node, error) {
	if c {
		return node{}, &failure{}
	}
	return node{child: &leaf{p: new(int)}}, nil
}

func silentGuardedDecode(b []byte) int {
	v, err := decode(b)
	if err != nil {
		return 0
	}
	return *v.child.p
}

func silentGuardedMethod(b []byte) *int {
	v, err := decode(b)
	if err != nil {
		return nil
	}
	return v.read()
}

func reportedBeforeCheck(b []byte) *int {
	v, err := decode(b)
	read := v.read()
	if err != nil {
		return nil
	}
	return read
}

func checkedCopy() node {
	n := zero()
	if n.child == nil {
		panic("unset")
	}
	return n
}

func silentCheckedCopy() { print(checkedCopy().child.p) }

func silentCheckedMethod() *int {
	n := zero()
	if n.child == nil {
		panic("unset")
	}
	return n.read()
}

func silentNestedWrite() int {
	n := &node{child: &leaf{}}
	v := *n
	n.child.p = new(int)
	return *v.child.p
}

func broken(d *int) bool { return d == nil }

func partial(d *int) node {
	if broken(d) {
		return node{}
	}
	return node{child: &leaf{}}
}

func silentPartial() { print(partial(new(int)).child.p) }

func fill(n *node) { n.child = &leaf{} }

func silentFieldStoreOnCopy() {
	n := zero()
	n.child = &leaf{}
	print(n.child.p)
}

func silentAddressTaken() {
	n := zero()
	fill(&n)
	print(n.child.p)
}

type job struct {
	kind int
	a *leaf
	b *node
}

func decodeA() (job, error) { return job{kind: 1, a: &leaf{}}, nil }

func decodeB() (job, error) {
	if c {
		return job{}, &failure{}
	}
	return job{kind: 2, b: &node{}}, nil
}

func decodeJob(kind int) (job, error) {
	switch kind {
	case 1:
		return decodeA()
	case 2:
		return decodeB()
	}
	return job{}, &failure{}
}

func silentTaggedUnion(kind int) {
	j, err := decodeJob(kind)
	if err != nil {
		return
	}
	switch j.kind {
	case 1:
		print(j.a.p)
	case 2:
		print(j.b.child)
	}
}

func mustNil() (job, error) {
	if c {
		return job{}, &failure{}
	}
	if c {
		return job{kind: 1}, nil
	}
	return job{kind: 2, b: &node{}}, nil
}

func reportedMustNil() {
	j, err := mustNil()
	if err != nil {
		return
	}
	print(j.a.p)
}

func silentTwoStores() {
	n := zero()
	n = built()
	print(n.child.p)
}
`,
		Config{},
	)
	checkedProbes := 0
	for name := range pkg.Members {
		function := pkg.Func(name)
		if function == nil {
			continue
		}
		sinks := Analyze(function, solved).Sinks()
		switch {
		case strings.HasPrefix(name, "silent"):
			checkedProbes++
			if len(sinks) != 0 {
				t.Errorf("%s: %v", name, sinkLabels(sinks))
			}
		case strings.HasPrefix(name, "reported"):
			checkedProbes++
			if len(sinks) != 1 {
				t.Errorf("%s: %v, want one sink", name, sinkLabels(sinks))
			}
		}
	}
	if checkedProbes != 25 {
		t.Errorf("checked %d probes, want 25", checkedProbes)
	}
	read := summaryOf(t, solved, pkg, "readParam").FieldDemands
	if len(read) != 1 || read[0].Param != 0 || read[0].Path.Len != 1 {
		t.Errorf("readParam: field demands %+v, want its parameter's child", read)
	}
	child := FieldPath{Len: 1}
	if shapes := summaryOf(t, solved, pkg, "zero").Shapes;
		len(shapes) != 1 ||
			len(shapes[0]) != 2 ||
			shapes[0][0].Path != child ||
			shapes[0][0].Result.State != ResultMayNil {
		t.Errorf("zero: shapes %+v, want child and next may be nil", shapes)
	}
	if shapes := summaryOf(t, solved, pkg, "built").Shapes; len(shapes) != 1 {
		t.Errorf("built: shapes %+v, want one result's", shapes)
	} else if _, nilable := shapes[0].entry(child); nilable {
		t.Errorf("built: shapes %+v, want child set", shapes)
	}
	if shapes := summaryOf(t, solved, pkg, "decodeJob").Shapes;
		len(shapes) == 2 && len(shapes[0]) != 0 {
		for _, entry := range shapes[0] {
			if entry.Result.State == ResultMayNil {
				t.Errorf(
					"decodeJob: shapes %+v, want no variant field may-nil",
					shapes,
				)
			}
		}
	}
	effects := summaryOf(t, solved, pkg, "copyNil").FieldEffects
	if len(effects) != 1 || effects[0].Result.State != ResultMayNil {
		t.Errorf("copyNil: field effects %+v, want next may be nil", effects)
	}
	if effects := summaryOf(t, solved, pkg, "readParam").FieldEffects; len(effects) != 0 {
		t.Errorf("readParam: field effects %+v, want none", effects)
	}
}
