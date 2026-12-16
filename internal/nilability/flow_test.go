package nilability

import (
	"strings"
	"fmt"
	"maps"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"slices"
	"testing"

	"golang.org/x/tools/go/ssa"
	"golang.org/x/tools/go/ssa/ssautil"
)

const testPrelude = `package p

type T struct{ f int; next *T }

func (t *T) M() {}

type I interface{ M() }

// cached is set outside initialization, so its state is Unknown.
var cached *T
func setCached() { cached = &T{} }
var c bool
`

// buildTestPackage type-checks and builds one package from source.
func buildTestPackage(t *testing.T, source string) *ssa.Package {
	t.Helper()
	return buildTestPackageMode(t, source, ssa.SanityCheckFunctions)
}

// buildTestPackageMode builds a test package in an SSA builder mode, such
// as debug mode, which some rules make the whole run use.
func buildTestPackageMode(t *testing.T, source string, mode ssa.BuilderMode) *ssa.Package {
	t.Helper()
	fileSet := token.NewFileSet()
	file, err := parser.ParseFile(fileSet, "p.go", source, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	pkg, _, err := ssautil.BuildPackage(
		&types.Config{Importer: importer.Default()},
		fileSet,
		types.NewPackage("example.com/p", "p"),
		[]*ast.File{file},
		mode,
	)
	if err != nil {
		t.Fatal(err)
	}
	return pkg
}

// testSink is a sink whose operand is nilable just before it.
type testSink struct {
	kind SinkKind
	value Value
}

var testSinkNames = map[SinkKind]string{
	SinkLoad: "load",
	SinkStore: "store",
	SinkFieldAddr: "field",
	SinkIndexAddr: "index",
	SinkSlice: "slice",
	SinkCallValue: "call",
	SinkInvoke: "invoke",
	SinkMapUpdate: "map-update",
	SinkClose: "close",
}

// analyzeTest solves function f of body and lists, in block order, every
// sink whose operand is nilable just before it.
func analyzeTest(t *testing.T, body string) ([]testSink, *flow) {
	t.Helper()
	pkg := buildTestPackage(t, testPrelude + body)
	function := pkg.Func("f")
	if function == nil {
		t.Fatal("no function f")
	}
	solved := newFlow(function, testResolver{})
	if solved.exceeded {
		t.Fatal("the fixed point exceeded its visit limit")
	}
	sinks := make([]testSink, 0)
	for _, block := range function.Blocks {
		for _, instruction := range block.Instrs {
			for _, sink := range sinksOf(instruction) {
				if !nilCapable(sink.operand.Type()) {
					continue
				}
				if value := solved.at(sink.operand, instruction); value.Nilable() {
					sinks = append(
						sinks,
						testSink{kind: sink.kind, value: value},
					)
				}
			}
		}
	}
	return sinks, solved
}

func expectSinks(t *testing.T, sinks []testSink, want ...string) {
	t.Helper()
	got := make([]string, 0, len(sinks))
	detail := make([]string, 0, len(sinks))
	for _, sink := range sinks {
		got = append(got, testSinkNames[sink.kind] + ":" + sink.value.State.String())
		detail = append(detail, fmt.Sprint(sink.value.Origins))
	}
	if !slices.Equal(got, want) {
		t.Errorf("sinks = %v\nwant %v\norigins %v", got, want, detail)
	}
}

func hasOrigin(sink testSink, kind OriginKind) bool {
	return slices.ContainsFunc(
		sink.value.Origins,
		func(origin Origin) bool {
			return origin.Kind == kind
		},
	)
}

const field = "field"

func TestFlowNilLiteralAndParameters(t *testing.T) {
	sinks, _ := analyzeTest(t, `func f() int { var p *T; return p.f }`)
	expectSinks(t, sinks, field + ":may-nil")
	if !hasOrigin(sinks[0], LiteralNil) {
		t.Error("missing literal nil origin")
	}
	sinks, _ = analyzeTest(t, `func f(p *T, q *T) int { return p.f + q.f }`)
	expectSinks(t, sinks, field + ":may-nil", field + ":may-nil")
	for index, sink := range sinks {
		if len(sink.value.Origins) != 1 ||
			sink.value.Origins[0] !=
				(Origin{
					Kind: Parameter,
					Index: index,
					Pos: sink.value.Origins[0].Pos,
				}) ||
			!sink.value.Origins[0].Pos.IsValid() {
			t.Errorf("sink %d origins = %v", index, sink.value.Origins)
		}
	}
	sinks, _ = analyzeTest(t, `func f(p *T) int { if p == nil { return 0 }; return p.f }`)
	expectSinks(t, sinks)
	sinks, solved := analyzeTest(t, `func (t *T) g() int { return t.f }; func f() {}`)
	expectSinks(t, sinks)
	named := solved.function.Pkg.Pkg.Scope().Lookup("T").Type().(*types.Named)
	for method := range named.Methods() {
		if method.Name() != "g" {
			continue
		}
		receiver := newFlow(solved.function.Prog.FuncValue(method), testResolver{})
		value := receiver.function.Params[0]
		access := receiver.function.Blocks[0].Instrs[0]
		if got := receiver.at(value, access);
			got.State != MayNil ||
				got.Origins[0].Kind != Parameter ||
				got.Origins[0].Index != -1 ||
				!got.Origins[0].Pos.IsValid() {
			t.Errorf("receiver state = %+v", got)
		}
	}
}

func TestFlowCheckedNilBranch(t *testing.T) {
	result, _ := analyzeTest(
		t,
		`func f() int { p := &T{}; if p == nil { return p.f }; return 0 }`,
	)
	expectSinks(t, result, field + ":may-nil")
	if !hasOrigin(result[0], CheckedNil) {
		t.Error("a dereference on the nil branch must say the value was compared with nil")
	}
	result, _ = analyzeTest(t, `func f(p *T) int { if p == nil { return p.f }; return 0 }`)
	expectSinks(t, result, field + ":may-nil")
}

func TestFlowSinkRefinesWhatItDominates(t *testing.T) {
	result, _ := analyzeTest(
		t,
		`func f() int { var p *T; if c { p = &T{} }; a := p.f; return a + p.f }`,
	)
	expectSinks(t, result, field + ":may-nil")
}

func TestFlowEarlyReturnsAndPanics(t *testing.T) {
	result, _ := analyzeTest(t, `func f(p *T) int { if p == nil { panic("nil") }; return p.f }`)
	expectSinks(t, result)
	result, _ = analyzeTest(
		t,
		`func f() int { p := cached; if p == nil { return 0 }; return p.f }`,
	)
	expectSinks(t, result)
}

func TestFlowLoopsReachAFixedPoint(t *testing.T) {
	result, _ := analyzeTest(
		t,
		`func f(n int) int { var p *T; for i := 0; i < n; i++ { p = &T{} }; return p.f }`,
	)
	expectSinks(t, result, field + ":may-nil")
	result, _ = analyzeTest(
		t,
		`func f(n int) int { p := &T{}; for i := 0; i < n; i++ { p = &T{next: p} }; return p.f }`,
	)
	expectSinks(t, result)
}

func TestFlowConjunctionsAndDisjunctions(t *testing.T) {
	result, _ := analyzeTest(
		t,
		`func f() bool { var p *T; if c { p = &T{} }; return p != nil && p.f > 0 }`,
	)
	expectSinks(t, result)
	result, _ = analyzeTest(
		t,
		`func f() bool { var p *T; if c { p = &T{} }; return p == nil || p.f > 0 }`,
	)
	expectSinks(t, result)
	result, _ = analyzeTest(
		t,
		`func f() bool { var p *T; if c { p = &T{} }; return p == nil && p.f > 0 }`,
	)
	expectSinks(t, result, field + ":may-nil")
}

func TestFlowMapReads(t *testing.T) {
	result, _ := analyzeTest(t, `func f(m map[int]*T) int { return m[1].f }`)
	expectSinks(t, result, field + ":may-nil")
	if !hasOrigin(result[0], MapRead) {
		t.Error("missing map read origin")
	}
	result, _ = analyzeTest(
		t,
		`func f(m map[int]*T) int { v, ok := m[1]; if !ok { return 0 }; return v.f }`,
	)
	expectSinks(t, result)
	result, _ = analyzeTest(t, `func f(m map[int]*T) int { v, ok := m[1]; _ = ok; return v.f }`)
	expectSinks(t, result, field + ":may-nil")
	result, _ = analyzeTest(
		t,
		`func f(m map[int]*T) (int, bool) { v, ok := m[1]; return v.f, ok }`,
	)
	expectSinks(t, result, field + ":nil-with-error")
	result, _ = analyzeTest(
		t,
		`func f(m map[int]*T) int { v, ok := m[1]; if ok { return 0 }; return v.f }`,
	)
	expectSinks(t, result, field + ":may-nil")
	if !hasOrigin(result[0], GuardFailed) {
		t.Error("a failed ok must be named")
	}
}

func TestFlowOkComparisonsAndPresentKeys(t *testing.T) {
	for _, guard := range
		[]string{
			"ok == true",
			"ok != false",
			"true == ok",
			"false != ok",
			"!(ok == false)",
		} {
		result, _ := analyzeTest(
			t,
			"func f(m map[int]*T) int { v, ok := m[1]; if " +
				guard +
				" { return v.f }; return 0 }",
		)
		expectSinks(t, result)
	}
	result, _ := analyzeTest(
		t,
		`func f(m map[int]*T) int { v, ok := m[1]; if ok == false { return v.f }; return 0 }`,
	)
	expectSinks(t, result, field + ":may-nil")
	// The compared bool can be a nil comparison or of a named bool type.
	result, _ = analyzeTest(
		t,
		`func f(m map[int]*T) int { p := m[1]; if (p != nil) == true { return p.f }; return 0 }`,
	)
	expectSinks(t, result)
	result, _ = analyzeTest(
		t,
		`type flag bool
func f(m map[int]*T) int { v, ok := m[1]; if flag(ok) == true { return v.f }; return 0 }`,
	)
	expectSinks(t, result)
	// A present key means the map itself is not nil.
	result, _ = analyzeTest(t, `func f(m map[int]*T) { _, ok := m[1]; if ok { m[2] = nil } }`)
	expectSinks(t, result)
	result, _ = analyzeTest(t, `func f(m map[int]*T) { _, ok := m[1]; if !ok { m[2] = nil } }`)
	expectSinks(t, result, "map-update:may-nil")
}

func TestFlowOtherSinks(t *testing.T) {
	cases := []struct {
		name, body string
		want string
	}{
		{"load", `func f() T { var p *T; return *p }`, "load"},
		{"store", `func f() { var p *int; *p = 1 }`, "store"},
		{"array index", `func f() int { var p *[2]int; return p[1] }`, "index"},
		{"array slice", `func f() []int { var p *[2]int; return p[:] }`, "slice"},
		{"function value", `func f() { var g func(); g() }`, "call"},
		{"interface method", `func f() { var i I; i.M() }`, "invoke"},
		{"map write", `func f() { var m map[int]int; m[1] = 1 }`, "map-update"},
		{"close", `func f() { var ch chan int; close(ch) }`, "close"},
	}
	for _, test := range cases {
		t.Run(
			test.name,
			func(t *testing.T) {
				result, _ := analyzeTest(t, test.body)
				expectSinks(t, result, test.want + ":may-nil")
			},
		)
	}
}

func TestFlowAt(t *testing.T) {
	_, solved := analyzeTest(t, `func f(p *T) int { if p == nil { return 0 }; return p.f }`)
	function := solved.function
	parameter := function.Params[0]
	var access *ssa.FieldAddr
	for _, block := range function.Blocks {
		for _, instruction := range block.Instrs {
			if found, ok := instruction.(*ssa.FieldAddr); ok {
				access = found
			}
		}
	}
	if got := solved.at(parameter, function.Blocks[0].Instrs[0]); got.State != MayNil {
		t.Errorf("at entry the parameter is %s", got.State)
	}
	if got := solved.at(parameter, access); got.State != NonNil {
		t.Errorf("after the check the parameter is %s", got.State)
	}
	// A dereference makes the operand non-nil for what follows it.
	_, solved = analyzeTest(t, `func f(p *T) int { a := p.f; return a + p.f }`)
	accesses := make([]ssa.Instruction, 0, 2)
	for _, instruction := range solved.function.Blocks[0].Instrs {
		if _, ok := instruction.(*ssa.FieldAddr); ok {
			accesses = append(accesses, instruction)
		}
	}
	parameter = solved.function.Params[0]
	if solved.at(parameter, accesses[0]).State != MayNil ||
		solved.at(parameter, accesses[1]).State != NonNil {
		t.Error("the first access must refine the parameter for the second")
	}
}

func TestFlowTypeSwitch(t *testing.T) {
	_, solved := analyzeTest(
		t,
		`func f(v any) int {
	switch typed := v.(type) {
	case *T:
		return typed.f
	case I:
		typed.M()
	case nil:
		return 1
	}
	return 0
}`,
	)
	states := make(map[string]State)
	for _, block := range solved.function.Blocks {
		for _, instruction := range block.Instrs {
			switch instruction := instruction.(type) {
			case *ssa.FieldAddr:
				states["concrete"] = solved.at(instruction.X, instruction).State
			case *ssa.Call:
				if instruction.Call.IsInvoke() {
					states["interface"] = solved.
						at(instruction.Call.Value, instruction).
						State
				}
			}
		}
	}
	if states["concrete"] != Unknown || states["interface"] != NonNil {
		t.Errorf(
			"arm states = %v, want a concrete arm Unknown (N10) and an interface arm non-nil",
			states,
		)
	}
}

func TestFlowUntrackedValues(t *testing.T) {
	cases := map[string]string{
		"slices are never nil (N7)": `func f() int { var s []int; return len(append(s, 1)) + s[0] }`,
		"address-taken locals are unknown (N9)": `func fill(p **T) {}; func f() int { var p *T; fill(&p); return p.f }`,
		"field reads after a call are unknown (N11)": `func g(*T) {}; func f(v *T) int { if v == nil { return 0 }; v.next = nil; g(v); return v.next.f }`,
		"loads are unknown": `func f(p **T) int { if p == nil { return 0 }; return (*p).f }`,
	}
	for name, body := range cases {
		t.Run(
			name,
			func(t *testing.T) {
				sinks, _ := analyzeTest(t, body)
				expectSinks(t, sinks)
			},
		)
	}
}

// TestFlowLocalsCapturedByReadingLiterals covers an address-taken local
// that only literals reading it capture: a goroutine, deferred call or call
// of such a literal cannot change it, so a later load still reads the
// value stored before, while a literal that writes it leaves it unknown.
func TestFlowLocalsCapturedByReadingLiterals(t *testing.T) {
	cases := map[string]struct {
		body string
		want []string
	}{
		"goroutine reads it": {
			`func f(done chan int) int { var p *T; go func() { done <- p.f }(); <-done; return p.f }`,
			[]string{field + ":may-nil"},
		},
		"deferred literal reads it": {
			`func f() int { var p *T; defer func() { _ = p }(); return p.f }`,
			[]string{field + ":may-nil"},
		},
		"called literal reads it": {
			`func f() int { var p *T; read := func() *T { return p }; _ = read(); return p.f }`,
			[]string{field + ":may-nil"},
		},
		"goroutine writes it": {
			`func f(done chan int) int { var p *T; go func() { p = &T{}; done <- 1 }(); <-done; return p.f }`,
			nil,
		},
		"nested literal captures it": {
			`func f(done chan int) int { var p *T; go func() { func() { p = &T{} }(); done <- 1 }(); <-done; return p.f }`,
			nil,
		},
		"address passed on": {
			`func fill(p **T) {}; func f() int { var p *T; go func() { _ = p }(); fill(&p); return p.f }`,
			nil,
		},
		"stored after the goroutine": {
			`func f() int { var p *T; go func() { _ = p }(); p = &T{}; return p.f }`,
			nil,
		},
		"stored on one path after the goroutine": {
			`func f(c bool) int { var p *T; go func() { _ = p }(); if c { p = &T{} }; return p.f }`,
			nil,
		},
		"missed map read the goroutine reads": {
			`func f(m map[string]*T, done chan int) int { p, _ := m["k"]; go func() { done <- p.f }(); <-done; return p.f }`,
			[]string{field + ":may-nil"},
		},
		"range-over-func body reads it": {
			`func f() int { seq := func(yield func() bool) { yield() }; var p *T; for range seq { _ = p }; return p.f }`,
			[]string{field + ":may-nil"},
		},
		"nested literal only reads it": {
			`func f(done chan int) int { var p *T; go func() { func() { _ = p }() }(); return p.f }`,
			nil,
		},
		"bound method value of it": {
			`type M map[string]int; func (m *M) Set() { *m = M{} }; func f() int { var m M; set := m.Set; go set(); return m["k"] }`,
			nil,
		},
	}
	for name, test := range cases {
		t.Run(
			name,
			func(t *testing.T) {
				sinks, _ := analyzeTest(t, test.body)
				expectSinks(t, sinks, test.want...)
			},
		)
	}
}

func TestFlowGuardPhis(t *testing.T) {
	cases := []struct {
		name, body string
		want []string
	}{
		{
			"one guard phi covers both edges",
			`func f(m map[int]*T) int {
	var r *T
	var ok bool
	if c {
		r, ok = cached, true
	} else {
		r, ok = m[1]
	}
	if !ok {
		return 0
	}
	return r.f
}`,
			nil,
		},
		{
			"a guard stored in a field and loaded back on one edge",
			`type H struct {
	v  *T
	ok bool
}

func f(m map[int]*T) int {
	o := &H{}
	var r *T
	var ok bool
	if c {
		o.v, o.ok = m[1]
		r, ok = o.v, o.ok
	} else {
		r, ok = m[2]
	}
	if !ok {
		return 0
	}
	return r.f
}`,
			nil,
		},
		{
			"different guards through a guard phi",
			`func f(m map[int]*T) int {
	var r *T
	var ok bool
	if c {
		r, ok = m[1]
	} else {
		r, ok = m[2]
	}
	if !ok {
		return 0
	}
	return r.f
}`,
			nil,
		},
		{
			"a nested failed guard makes the merge may-nil",
			`func f(m map[int]*T) int {
	var r *T
	if c {
		r = cached
	} else {
		var ok bool
		r, ok = m[1]
		if ok {
			r = r.next
		}
	}
	return r.f
}`,
			[]string{field + ":may-nil"},
		},
		{
			"a used guard that does not dominate the merge",
			`func f(m map[int]*T) int {
	var r *T
	if c {
		r = cached
	} else {
		var ok bool
		r, ok = m[1]
		println(ok)
	}
	return r.f
}`,
			[]string{field + ":may-nil"},
		},
		{
			"different used guards without a guard phi",
			`func f(m map[int]*T) int {
	var r *T
	if c {
		var ok bool
		r, ok = m[1]
		println(ok)
	} else {
		var ok bool
		r, ok = m[2]
		println(ok)
	}
	return r.f
}`,
			[]string{field + ":may-nil"},
		},
		{
			// ok starts false and only the first branch sets it, so the
			// check rules the other branch out (N51).
			"different guards ruled out by a flag that starts false",
			`func f(m map[int]*T) int {
	var r *T
	var ok bool
	if c {
		r, ok = m[1]
	} else {
		r, _ = m[2]
	}
	if !ok {
		return 0
	}
	return r.f
}`,
			nil,
		},
	}
	for _, test := range cases {
		t.Run(
			test.name,
			func(t *testing.T) {
				sinks, _ := analyzeTest(t, test.body)
				expectSinks(t, sinks, test.want...)
			},
		)
	}
}

func TestFlowFactsHoldOnlyWhereTheyDominate(t *testing.T) {
	cases := []struct {
		name, body string
		want []string
	}{
		{
			"a dominating check holds after a later merge",
			"func f(p *T) int { if p == nil { return 0 }; if c { println() }; return p.f }",
			nil,
		},
		{
			"a check before a loop holds in its body",
			"func f(m map[int]*T, n int) int { s := 0; p := m[1]; if p == nil { return 0 }; for s < n { s += p.f }; return s }",
			nil,
		},
		{
			"an ok check before a loop holds in its body",
			"func f(m map[int]*T, n int) int { s := 0; v, ok := m[1]; if !ok { return 0 }; for s < n { s += v.f }; return s }",
			nil,
		},
		{
			"a shared dominating guard wins over a Phi that carries it",
			`func f(m map[int]*T) int {
	var b bool
	v, ok := m[0]
	if c {
		b = ok
	} else {
		v = &T{}
		b = true
	}
	if b {
		println()
	}
	if ok {
		return v.f
	}
	return 0
}`,
			nil,
		},
		{
			"a comma-ok loop guarded by its own ok",
			"func f(m map[int]*T) int { s := 0; v, ok := m[0]; for ok { s += v.f; v, ok = m[s] }; return s }",
			nil,
		},
		{
			"a comma-ok loop with another Phi sharing the entry guard",
			`func f(m map[int]*T) int {
	var first bool
	s := 0
	v, ok := m[0]
	first = ok
	for ok {
		s += v.f
		first = s > 3
		v, ok = m[s]
	}
	if first {
		println()
	}
	return s
}`,
			nil,
		},
		{
			"a loop Phi whose back edge is a guarded merge",
			`func f(m map[int]*T) int {
	s := 0
	v, ok := m[0]
	for ok {
		s += v.f
		w, found := m[s]
		if c {
			v = w
		} else {
			v = &T{}
		}
		ok = found
	}
	return s
}`,
			nil,
		},
		{
			"comma-ok in a loop",
			`func f(m map[int]*T, n int) int {
	s := 0
	for i := 0; i < n; i++ {
		v, ok := m[i]
		if !ok {
			continue
		}
		s += v.f
	}
	return s
}`,
			nil,
		},
		{
			"a failed guard checked again",
			`func f(m map[int]*T) int { v, ok := m[1]; if !ok { println() }; if ok { return v.f }; return 0 }`,
			nil,
		},
		{
			"a guard failed on one path is unchecked after the merge",
			`func f(m map[int]*T) int { v, ok := m[1]; if !ok { println() }; return v.f }`,
			[]string{field + ":nil-with-error"},
		},
		{
			"a nil check that falls through refines nothing after the merge",
			`func f() int { p := cached; if p == nil { println() }; return p.f }`,
			nil,
		},
		{
			"a sink does not refine a value redefined around the loop",
			`func f(n int) int { s := 0; p := &T{}; for i := 0; i < n; i++ { s += p.f; p = nil }; return s }`,
			[]string{field + ":may-nil"},
		},
		{
			"a sink refines a loop value that stays the same",
			`func f(n int, p *T) int { s := 0; for i := 0; i < n; i++ { s += p.f; s += p.f }; return s }`,
			[]string{field + ":may-nil"},
		},
		{
			"a guard from the loop header is not kept",
			`func f(m map[int]*T) int {
	r := &T{}
	for i := 0; ; i++ {
		v, ok := m[i]
		if c {
			if ok {
				return r.f
			}
			return 0
		}
		r = v
	}
}`,
			[]string{field + ":may-nil"},
		},
		{
			"a deferred function value is still called later",
			`func f() { var g func(); defer g(); g() }`,
			[]string{"call:may-nil", "call:may-nil"},
		},
	}
	for _, test := range cases {
		t.Run(
			test.name,
			func(t *testing.T) {
				sinks, _ := analyzeTest(t, test.body)
				expectSinks(t, sinks, test.want...)
			},
		)
	}
}

func TestFlowCaseNilArm(t *testing.T) {
	_, solved := analyzeTest(
		t,
		`func g(any) {}
func f(v any) {
	switch v.(type) {
	case nil:
		g(v)
	}
}`,
	)
	for _, block := range solved.function.Blocks {
		for _, instruction := range block.Instrs {
			call, isCall := instruction.(*ssa.Call)
			if !isCall ||
				call.Call.StaticCallee() == nil ||
				call.Call.StaticCallee().Name() != "g" {
				continue
			}
			got := solved.at(solved.function.Params[0], call)
			if got.State != MayNil || !hasOrigin(testSink{value: got}, CheckedNil) {
				t.Errorf("in the case nil arm v is %+v", got)
			}
			return
		}
	}
	t.Fatal("no call of g")
}

func TestFlowPhiOperandMustCarryTheExpectedGuard(t *testing.T) {
	_, solved := analyzeTest(
		t,
		"func f(m map[int]*T) int { s := 0; v, ok := m[0]; for ok { s += v.f; v, ok = m[s] }; return s }",
	)
	var access *ssa.FieldAddr
	var header *ssa.Phi
	for _, block := range solved.function.Blocks {
		for _, instruction := range block.Instrs {
			if found, isAccess := instruction.(*ssa.FieldAddr); isAccess {
				access = found
				header, _ = found.X.(*ssa.Phi)
			}
		}
	}
	if header == nil {
		t.Fatal("the access does not read a loop Phi")
	}
	// Give the Phi the entry ok as its guard, which its back edge does not
	// carry, as if its guard had not settled.
	entryOK := header.Edges[0].(*ssa.Extract)
	solved.guards[header] = guardOf(extractOf(entryOK.Tuple, 1))
	// Correlating the edges proves the loop safe without the Phi's guard,
	// so turn it off to check the guarded join alone.
	solved.correlating = maxCorrelatingDepth
	solved.defs = make(map[ssa.Value]Value)
	solved.guardedReads = nil
	solved.solve()
	if got := solved.at(header, access); got.State != MayNil {
		t.Errorf("a Phi operand with an unexpected guard gives %+v", got)
	}
}

// TestGuardShapes checks Phi guards over small CFG shapes: each solves within
// its limit, reaches the same definitions whatever the block order, is a
// fixed point, and refines as expected.
func TestGuardShapes(t *testing.T) {
	cases := []struct {
		name, body string
		want []string
	}{
		{
			// The flag cleared on one branch rules that branch out where
			// the loop checks it, so v is the read its ok guards (N51).
			"a loop that clears ok without reassigning v",
			`func f(m map[int]*T) int {
	s := 0
	v, ok := m[0]
	for ok {
		s += v.f
		if s > 9 {
			ok = false
		} else {
			v, ok = m[s]
		}
	}
	return s
}`,
			nil,
		},
		{
			// The ok the loop checks is, on its back edge, the ok of the
			// merge after the branch, which rules out the cleared branch.
			"the same loop with a statement after the branch",
			`func f(m map[int]*T) int {
	s := 0
	v, ok := m[0]
	for ok {
		s += v.f
		if s > 9 {
			ok = false
		} else {
			v, ok = m[s]
		}
		s++
	}
	return s
}`,
			nil,
		},
		{
			// Where ok is set to true, v is the read the loop's ok checked.
			"a loop that sets ok without reassigning v",
			`func f(m map[int]*T) int {
	s := 0
	v, ok := m[0]
	for ok {
		s += v.f
		if s > 9 {
			ok = true
		} else {
			v, ok = m[s]
		}
		if s > 20 {
			return s
		}
	}
	return s
}`,
			nil,
		},
		{
			// The checked ok is, on the edge that brings the read, the
			// read's own ok.
			"a guard Phi checked after a shared guard merge",
			`func f(m map[int]*T) int { r, ok := m[1]; if c { r, ok = cached, true }; if !ok { return 0 }; return r.f }`,
			nil,
		},
		{
			"reassignment in both branches",
			`func f(m map[int]*T) int { v, ok := m[0]; if c { v, ok = m[1] } else { v, ok = m[2] }; if ok { return v.f }; return 0 }`,
			nil,
		},
		{
			"nested loops",
			`func f(m map[int]*T, n int) int {
	s := 0
	v, ok := m[0]
	for i := 0; i < n; i++ {
		for ok {
			s += v.f
			v, ok = m[s]
		}
		v, ok = m[i]
	}
	return s
}`,
			nil,
		},
		{
			"a pointer conversion keeps its operand's guard",
			`type P *T
func f(m map[int]*T) int { v, ok := m[0]; var p P; if c { p = P(v) } else { p = P(&T{}) }; if ok { return p.f }; return 0 }`,
			nil,
		},
		{
			"an interface conversion keeps its operand's guard",
			`type J interface{ I; N() }
func f(a any) {
	x, ok := a.(J)
	var i I
	if c {
		i = x
	} else {
		i = &T{}
	}
	if ok {
		i.M()
	}
}`,
			nil,
		},
		{
			"checking a guard that is not the value's",
			`func f(m map[int]*T) int { v, ok := m[0]; w, found := m[1]; if c { v = w; println(found) }; if ok { return v.f }; return 0 }`,
			// v is nil where ok or found failed; checking ok leaves found.
			[]string{field + ":nil-with-error"},
		},
	}
	for _, test := range cases {
		t.Run(
			test.name,
			func(t *testing.T) {
				sinks, solved := analyzeTest(t, test.body)
				expectSinks(t, sinks, test.want...)
				final := maps.Clone(solved.defs)
				solved.solve()
				if !defsEqual(final, solved.defs) {
					t.Error("solving again changed a definition")
				}
				order := solved.order
				solved.order = slices.Clone(order)
				slices.Reverse(solved.order[1:])
				solved.defs = make(map[ssa.Value]Value)
				solved.guardedReads = nil
				solved.solve()
				solved.order = order
				if solved.exceeded || !defsEqual(final, solved.defs) {
					t.Error("the definitions depend on the block order")
				}
			},
		)
	}
}

func defsEqual(left, right map[ssa.Value]Value) bool {
	return maps.EqualFunc(
		left,
		right,
		func(a, b Value) bool {
			return a.Equal(b)
		},
	)
}

func TestFlowRepeatedMapReadSpanIsBounded(t *testing.T) {
	body := func(branches int) string {
		var source strings.Builder
		source.WriteString(
			"func f(m map[string]*T, n int) int {\n\tif m[\"k\"] == nil {\n\t\treturn 0\n\t}\n",
		)
		for index := range branches {
			fmt.Fprintf(&source, "\tif n == %d {\n\t\tn++\n\t}\n", index)
		}
		source.WriteString("\treturn m[\"k\"].f\n}\n")
		return source.String()
	}
	near, _ := analyzeTest(t, body(10))
	expectSinks(t, near)
	far, _ := analyzeTest(t, body(maxRepeatSpan))
	expectSinks(t, far, "field:may-nil")
}
