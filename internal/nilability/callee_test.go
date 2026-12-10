package nilability

import (
	"go/token"
	"go/types"
	"slices"
	"strings"
	"testing"

	"golang.org/x/tools/go/ssa"
)

// testResolver resolves calls to functions and methods of the test package
// by name, from summaries the test declares.
type testResolver map[string]Summary

func (r testResolver) Resolve(call *ssa.CallCommon) (Callee, bool) {
	var object *types.Func
	if call.IsInvoke() {
		object = call.Method
	} else if callee := call.StaticCallee(); callee != nil {
		object, _ = callee.Object().(*types.Func)
	}
	if object == nil {
		return Callee{}, false
	}
	name := object.Name()
	if signature, _ := object.Type().(*types.Signature);
		signature != nil && signature.Recv() != nil {
		receiver := types.TypeString(
			signature.Recv().Type(),
			func(*types.Package) string {
				return ""
			},
		)
		name = strings.TrimPrefix(receiver, "*") + "." + name
	}
	summary, found := r[name]
	return Callee{Summary: summary, Object: object}, found
}

// analyzeFunction analyzes function f of body through the public API.
func analyzeFunction(t *testing.T, body string, resolver testResolver) *analyzed {
	t.Helper()
	function := buildTestPackage(t, testPrelude + body).Func("f")
	if function == nil {
		t.Fatal("no function f")
	}
	return Analyze(function, resolver).(*analyzed)
}

func sinkLabels(sinks []Sink) []string {
	names := make([]string, 0, len(sinks))
	for _, sink := range sinks {
		names = append(names, sink.Kind.String() + ":" + sink.Value.State.String())
	}
	return names
}

func sinkHasOrigin(sink Sink, kind OriginKind) bool {
	return slices.ContainsFunc(
		sink.Value.Origins,
		func(origin Origin) bool {
			return origin.Kind == kind
		},
	)
}

const fetchDecl = `
func fetch() (*T, error) { return nil, nil }
func lookup() (*T, bool) { return nil, false }
`

var guardedFetch = testResolver{
	"id": {
		Results: []Result{{State: ResultFromParams, Params: 0b10, Floor: NonNil}},
		Params: []Param{{}},
	},
	"fetch": {
		Results: []Result{
			{State: ResultNilWithError, Guards: 1 << 1},
			{State: ResultMayNil},
		},
	},
	"lookup": {
		Results: []Result{
			{State: ResultNilWithError, Guards: 1 << 1},
			{State: ResultUnknown},
		},
	},
}

const accessed = "used to access a field"

func TestCalleeErrorGuards(t *testing.T) {
	cases := []struct {
		name, body string
		want []string
		origin OriginKind
	}{
		{
			"checked",
			`func f() int { x, err := fetch(); if err != nil { return 0 }; return x.f }`,
			nil,
			0,
		},
		{
			"checked equal",
			`func f() int { x, err := fetch(); if err == nil { return x.f }; return 0 }`,
			nil,
			0,
		},
		{
			"unchecked",
			`func f() (int, error) { x, err := fetch(); return x.f, err }`,
			[]string{accessed + ":nil-with-error"},
			ErrorUnchecked,
		},
		{
			"discarded",
			`func f() int { x, _ := fetch(); return x.f }`,
			[]string{accessed + ":may-nil"},
			ErrorDiscarded,
		},
		{
			"failed",
			`func f() int { x, err := fetch(); if err != nil { return x.f }; return 0 }`,
			[]string{accessed + ":may-nil"},
			GuardFailed,
		},
		{
			"ok checked",
			`func f() int { x, ok := lookup(); if !ok { return 0 }; return x.f }`,
			nil,
			0,
		},
		{
			"ok failed",
			`func f() int { x, ok := lookup(); if ok { return 0 }; return x.f }`,
			[]string{accessed + ":may-nil"},
			GuardFailed,
		},
		{
			"error guard Phi",
			`func f() int { var r *T; var err error; if c { r = cached } else { r, err = fetch() }; if err != nil { return 0 }; return r.f }`,
			nil,
			0,
		},
		{
			"a wrapped result keeps its error guard",
			`func id(p *T) *T { return p }
func f() int { x, err := fetch(); var y *T; if c { y = id(x) } else { y = &T{} }; if err != nil { return 0 }; return y.f }`,
			nil,
			0,
		},
		{
			"error loop",
			`func f() int { s := 0; x, err := fetch(); for err == nil { s += x.f; x, err = fetch() }; return s }`,
			nil,
			0,
		},
	}
	for _, test := range cases {
		t.Run(
			test.name,
			func(t *testing.T) {
				sinks := analyzeFunction(
					t,
					fetchDecl + test.body,
					guardedFetch,
				).Sinks()
				if got := sinkLabels(sinks); !slices.Equal(got, test.want) {
					t.Fatalf("sinks = %v, want %v", got, test.want)
				}
				if test.origin != 0 && !sinkHasOrigin(sinks[0], test.origin) {
					t.Errorf(
						"missing origin %d: %v",
						test.origin,
						sinks[0].Value.Origins,
					)
				}
			},
		)
	}
}

func TestCalleeResults(t *testing.T) {
	resolver := testResolver{
		"id": {
			Results: []Result{{State: ResultFromParams, Params: 0b10, Floor: NonNil}},
			Params: []Param{{}},
		},
		"idOrUnknown": {
			Results: []Result{{State: ResultFromParams, Params: 0b10, Floor: Unknown}},
			Params: []Param{{}},
		},
		"T.self": {
			Results: []Result{{State: ResultFromParams, Params: 0b1, Floor: NonNil}},
		},
		"join": {
			Results: []Result{{State: ResultFromParams, Params: 0b10, Floor: NonNil}},
			Params: []Param{{}},
		},
		"maybe": {Results: []Result{{State: ResultMayNil, Reason: ReturnsNilLiteral}}},
		"never": {Results: []Result{{State: ResultNonNil}}},
		"unknown": {Results: []Result{{State: ResultUnknown}}},
		"use": {Params: []Param{{Demands: Demands(0).With(SinkLoad)}}},
		"T.use": {Receiver: Param{Demands: Demands(0).With(SinkFieldAddr)}},
	}
	decls := `
func id(p *T) *T { return p }
func idOrUnknown(p *T) *T { return p }
func (t *T) self() *T { return t }
func join(ps ...*T) *T { return nil }
func maybe() *T { return nil }
func never() *T { return &T{} }
func unknown() *T { return nil }
func use(p *T) {}
func (t *T) use() {}
`
	demanded := "passed to a parameter that must not be nil:may-nil"
	cases := []struct {
		name, body string
		want []string
	}{
		{
			"from params nil",
			`func f() int { return id(nil).f }`,
			[]string{accessed + ":may-nil"},
		},
		{"from params non-nil", `func f() int { return id(&T{}).f }`, nil},
		{"from params unknown floor", `func f() int { return idOrUnknown(&T{}).f }`, nil},
		{
			"from the receiver",
			`func f() int { var t *T; return t.self().f }`,
			[]string{accessed + ":may-nil"},
		},
		{
			"variadic in place",
			`func f() int { return join(&T{}, nil).f }`,
			[]string{accessed + ":may-nil"},
		},
		{"variadic non-nil", `func f() int { return join(&T{}, &T{}).f }`, nil},
		{"variadic empty is unknown", `func f() int { return join().f }`, nil},
		{"variadic spread", `func f(ps []*T) int { return join(ps...).f }`, nil},
		{
			"may-nil callee",
			`func f() int { return maybe().f }`,
			[]string{accessed + ":may-nil"},
		},
		{"non-nil callee", `func f() int { return never().f }`, nil},
		{"unknown callee", `func f() int { return unknown().f }`, nil},
		{
			"unresolved callee",
			`func g() *T { return nil }; func f() int { return g().f }`,
			nil,
		},
		{"demanded nil argument", `func f() { use(nil) }`, []string{demanded}},
		{"demanded receiver", `func f() { var t *T; t.use() }`, []string{demanded}},
		{"demanded checked argument", `func f() { use(&T{}) }`, nil},
	}
	for _, test := range cases {
		t.Run(
			test.name,
			func(t *testing.T) {
				got := sinkLabels(
					analyzeFunction(t, decls + test.body, resolver).Sinks(),
				)
				if !slices.Equal(got, test.want) {
					t.Errorf("sinks = %v, want %v", got, test.want)
				}
			},
		)
	}
	sink := analyzeFunction(t, decls + `func f() int { return maybe().f }`, resolver).Sinks()[0]
	origin := sink.Value.Origins[0]
	if origin.Kind != CalleeResult ||
		origin.Callee.Name() != "maybe" ||
		origin.Reason != ReturnsNilLiteral {
		t.Errorf("callee origin = %+v", origin)
	}
	demand := analyzeFunction(t, decls + `func f() { use(nil) }`, resolver).Sinks()[0]
	if demand.Callee == nil || demand.Callee.Name() != "use" || demand.Param != 0 {
		t.Errorf("demanded sink names %v parameter %d", demand.Callee, demand.Param)
	}
}

func TestParameterDemands(t *testing.T) {
	resolver := testResolver{"use": {Params: []Param{{Demands: Demands(0).With(SinkLoad)}}}}
	result := analyzeFunction(
		t,
		`func use(p *T) {}
func f(p *T, q *T, r *T) int { use(r); if q == nil { return 0 }; return p.f + q.f }`,
		resolver,
	)
	if len(result.Sinks()) != 0 {
		t.Errorf("parameter-only operands reported: %v", sinkLabels(result.Sinks()))
	}
	if !result.demands[0].Has(SinkFieldAddr) || !result.direct[0] {
		t.Errorf("parameter 0 demands = %v direct %v", result.demands[0], result.direct[0])
	}
	if _, found := result.demands[1]; found {
		t.Errorf("a checked parameter has demands %v", result.demands[1])
	}
	if !result.demands[2].Has(SinkDemandedParam) || result.direct[2] {
		t.Errorf(
			"a passed-on parameter has demands %v direct %v",
			result.demands[2],
			result.direct[2],
		)
	}
	receiver := analyzeFunction(
		t,
		`func (t *T) g() int { return t.f }; func f() {}`,
		testResolver{},
	)
	method := receiver.flow.function.Prog.FuncValue(
		receiver.flow.function.Pkg.Pkg.Scope().Lookup("T").Type().(*types.Named).Method(1),
	)
	if got := analyze(method, testResolver{}); !got.demands[-1].Has(SinkFieldAddr) {
		t.Errorf("receiver demands = %v", got.demands)
	}
}

func TestExplain(t *testing.T) {
	result := analyzeFunction(
		t,
		fetchDecl + `func f() int { x, _ := fetch(); return x.f }`,
		guardedFetch,
	)
	sinks := result.Sinks()
	if len(sinks) != 1 {
		t.Fatalf("sinks = %v", sinkLabels(sinks))
	}
	steps := result.Explain(sinks[0]).Steps
	texts := make([]string, 0, len(steps))
	for _, step := range steps {
		texts = append(texts, step.Text)
	}
	want := []string{
		"result 0 of example.com/p.fetch may be nil",
		"the error or ok result that guards the value was discarded",
		"the value is used to access a field",
	}
	if !slices.Equal(texts, want) {
		t.Errorf("steps = %q", texts)
	}
	if steps[len(steps) - 1].Pos == token.NoPos || steps[0].Pos == token.NoPos {
		t.Error("steps in this function need positions")
	}
	if Reason(200).String() != "invalid" || SinkKind(0).String() != "invalid" {
		t.Error("unexpected names for invalid codes")
	}
}

func TestExplainPositionsAndDemands(t *testing.T) {
	unchecked := analyzeFunction(
		t,
		fetchDecl + `func f() (int, error) { x, err := fetch(); return x.f, err }`,
		guardedFetch,
	)
	failed := analyzeFunction(
		t,
		fetchDecl +
			`func f() int { x, err := fetch(); if err != nil { return x.f }; return 0 }`,
		guardedFetch,
	)
	for name, result := range map[string]*analyzed{"unchecked": unchecked, "failed": failed} {
		sinks := result.Sinks()
		if len(sinks) != 1 {
			t.Fatalf("%s sinks = %v", name, sinkLabels(sinks))
		}
		for _, step := range result.Explain(sinks[0]).Steps {
			if step.Pos == token.NoPos {
				t.Errorf("%s step %q has no position", name, step.Text)
			}
		}
	}
	resolver := testResolver{
		"T.use": {Receiver: Param{Demands: Demands(0).With(SinkFieldAddr)}},
	}
	result := analyzeFunction(
		t,
		`func (t *T) use() {}
func f() { var t *T; t.use() }`,
		resolver,
	)
	steps := result.Explain(result.Sinks()[0]).Steps
	if last := steps[len(steps) - 1].Text;
		last !=
			"the value is passed to the receiver of (*example.com/p.T).use, which must not be nil" {
		t.Errorf("demand step = %q", last)
	}
}

func TestCalleeArgumentMapping(t *testing.T) {
	resolver := testResolver{
		"T.put": {Params: []Param{{Demands: Demands(0).With(SinkLoad)}}},
		"T.use": {Receiver: Param{Demands: Demands(0).With(SinkFieldAddr)}},
		"T.pick": {
			Results: []Result{{State: ResultFromParams, Params: 0b10, Floor: NonNil}},
			Params: []Param{{}},
		},
		"I.M": {Receiver: Param{Demands: Demands(0).With(SinkInvoke)}},
	}
	decls := `
func (t *T) put(p *T) {}
func (t *T) use() {}
func (t *T) pick(p *T) *T { return p }
`
	demanded := "passed to a parameter that must not be nil:may-nil"
	cases := []struct {
		name, body string
		want []string
	}{
		{
			"method expression parameter",
			`func f() { t := &T{}; (*T).put(t, nil) }`,
			[]string{demanded},
		},
		{
			"method expression receiver is not a parameter",
			`func f() { var t *T; (*T).put(t, &T{}) }`,
			nil,
		},
		{
			"method expression receiver demand",
			`func f() { (*T).use(nil) }`,
			[]string{demanded},
		},
		{
			"method expression result",
			`func f() int { return (*T).pick(&T{}, nil).f }`,
			[]string{accessed + ":may-nil"},
		},
		{
			"method expression result non-nil",
			`func f() int { return (*T).pick(nil, &T{}).f }`,
			nil,
		},
		{
			"bound method receiver demand",
			`func f() { var t *T; g := t.use; g() }`,
			[]string{demanded},
		},
		{
			"bound method parameter",
			`func f() { t := &T{}; g := t.put; g(nil) }`,
			[]string{demanded},
		},
	}
	for _, test := range cases {
		t.Run(
			test.name,
			func(t *testing.T) {
				got := sinkLabels(
					analyzeFunction(t, decls + test.body, resolver).Sinks(),
				)
				if !slices.Equal(got, test.want) {
					t.Errorf("sinks = %v, want %v", got, test.want)
				}
			},
		)
	}
	// An invoke call passes its receiver as the call value.
	invoke := analyzeFunction(t, `func f() { var i I; i.M() }`, resolver).Sinks()
	if got := sinkLabels(invoke);
		!slices.Equal(got, []string{"used to call a method:may-nil", demanded}) {
		t.Errorf("invoke sinks = %v", got)
	}
}

func TestCalleeResultStates(t *testing.T) {
	resolver := testResolver{
		"join": {
			Results: []Result{{State: ResultFromParams, Params: 0b10, Floor: NonNil}},
			Params: []Param{{}},
		},
		"idOrUnknown": {
			Results: []Result{{State: ResultFromParams, Params: 0b10, Floor: Unknown}},
			Params: []Param{{}},
		},
	}
	decls := `
func join(ps ...*T) *T { return nil }
func idOrUnknown(p *T) *T { return p }
`
	for body, want := range
		map[string]State{
			`func f(ps []*T) int { return join(ps...).f }`: Unknown,
			`func f() int { return join(&T{}, &T{}).f }`: NonNil,
			`func f() int { return join().f }`: Unknown,
			`func f() int { return idOrUnknown(&T{}).f }`: Unknown,
		} {
		result := analyzeFunction(t, decls + body, resolver)
		for _, block := range result.flow.function.Blocks {
			for _, instruction := range block.Instrs {
				if access, ok := instruction.(*ssa.FieldAddr); ok {
					if got := result.At(access.X, access).State; got != want {
						t.Errorf(
							"%s: result is %s, want %s",
							body,
							got,
							want,
						)
					}
				}
			}
		}
	}
}
