package nilability

import (
	"slices"
	"go/types"
	"testing"
)

// TestNilCheckHelpers covers conditions inferred for functions that return
// one bool: a parameter non-nil at every return that can give true, or
// false, is non-nil after a call that gave it, in the same package and
// through the fact another package reads.
func TestNilCheckHelpers(t *testing.T) {
	body := `
type Context interface{ Done() <-chan struct{} }
func provided(ctx Context) bool { return ctx != nil }
func missing(ctx Context) bool {
	if ctx == nil {
		return true
	}
	return false
}
func isNil(value any) bool {
	if value == nil {
		return true
	}
	return false
}
func sometimes(ctx Context, c bool) bool {
	if c {
		return true
	}
	return ctx != nil
}
func use(ctx Context) { ctx.Done() }
func usable(ctx Context, err error) bool { return ctx != nil && err == nil }
func ready(ctx Context, a, b bool) bool {
	ok := a && b
	ctx.Done()
	return ok
}
func either(ctx Context, other Context) bool { return ctx != nil || other != nil }
func silentUsable(fail bool) {
	var ctx Context
	if c {
		ctx = impl{}
	}
	var err error
	if fail {
		err = failure{}
	}
	if !usable(ctx, err) {
		return
	}
	use(ctx)
}
func reportedEither() {
	var ctx Context
	if c {
		ctx = impl{}
	}
	if !either(ctx, impl{}) {
		return
	}
	use(ctx)
}
func check(err error) {
	if err != nil {
		panic(err)
	}
}
func recovered(err error) {
	defer func() { _ = recover() }()
	if err != nil {
		panic(err)
	}
}
func sometimesCheck(err error) {
	if err != nil && c {
		panic(err)
	}
}
type failure struct{}
func (failure) Error() string { return "" }
func load(fail bool) (*T, error) {
	if fail {
		return nil, failure{}
	}
	return &T{}, nil
}
func silentChecked(fail bool) int {
	value, err := load(fail)
	check(err)
	return value.f
}
func reportedSometimesChecked(fail bool) int {
	value, err := load(fail)
	sometimesCheck(err)
	return value.f
}
func silentProvided() {
	var ctx Context
	if c {
		ctx = impl{}
	}
	if !provided(ctx) {
		return
	}
	use(ctx)
}
func silentMissing() {
	var ctx Context
	if c {
		ctx = impl{}
	}
	if missing(ctx) {
		return
	}
	use(ctx)
}
func silentLocalInterfaceHelper() {
	var ctx Context
	if c {
		ctx = impl{}
	}
	if isNil(ctx) {
		return
	}
	use(ctx)
}
func silentInterfaceHelper(ctx Context) {
	if isNil(ctx) {
		return
	}
	use(ctx)
}
type impl struct{}
func (impl) Done() <-chan struct{} { return nil }
func reportedPointerThroughInterface() int {
	var value *T
	if c {
		value = &T{}
	}
	if isNil(value) {
		return 0
	}
	return value.f
}
func reportedSometimes() {
	var ctx Context
	if c {
		ctx = impl{}
	}
	if !sometimes(ctx, c) {
		return
	}
	use(ctx)
}
`
	solved, pkg := solveTest(t, body, Config{})
	for name, want := range map[string]int{"check": 1, "sometimesCheck": 0, "recovered": 0} {
		summary := summaryOf(t, solved, pkg, name)
		if len(summary.ReturnsOnlyIf) != want {
			t.Errorf(
				"%s returns-only-if = %v, want %d",
				name,
				summary.ReturnsOnlyIf,
				want,
			)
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
		if got := len(decoded.Summary().ReturnsOnlyIf); got != want {
			t.Errorf("%s fact returns-only-if = %d, want %d", name, got, want)
		}
	}
	for name, want := range
		map[string]struct {
			trueOnlyIf, falseOnlyIf int
		}{
			"provided": {1, 0},
			"missing": {0, 1},
			"isNil": {0, 1},
			"sometimes": {0, 0},
			"usable": {1, 0},
			"either": {0, 0},
			"ready": {1, 1},
		} {
		summary := summaryOf(t, solved, pkg, name)
		// Conditions on bool parameters are checked below; these count
		// only the non-nil ones.
		summary.TrueOnlyIf = nilConditions(summary.TrueOnlyIf)
		summary.FalseOnlyIf = nilConditions(summary.FalseOnlyIf)
		for _, condition := range append(summary.TrueOnlyIf, summary.FalseOnlyIf...) {
			if condition !=
				(Condition{Param: 0, Holds: ConditionNonNil, Inferred: true}) {
				t.Errorf(
					"%s condition = %+v, want parameter 0 non-nil",
					name,
					condition,
				)
			}
		}
		if len(summary.TrueOnlyIf) != want.trueOnlyIf ||
			len(summary.FalseOnlyIf) != want.falseOnlyIf {
			t.Errorf(
				"%s conditions = %v / %v, want %d / %d",
				name,
				summary.TrueOnlyIf,
				summary.FalseOnlyIf,
				want.trueOnlyIf,
				want.falseOnlyIf,
			)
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
		round := decoded.Summary()
		round.TrueOnlyIf = nilConditions(round.TrueOnlyIf)
		round.FalseOnlyIf = nilConditions(round.FalseOnlyIf)
		if len(round.TrueOnlyIf) != want.trueOnlyIf ||
			len(round.FalseOnlyIf) != want.falseOnlyIf {
			t.Errorf(
				"%s fact conditions = %v / %v",
				name,
				round.TrueOnlyIf,
				round.FalseOnlyIf,
			)
		}
	}
	for name, reported := range
		map[string]bool{
			"silentProvided": false,
			"silentMissing": false,
			"silentInterfaceHelper": false,
			"silentLocalInterfaceHelper": false,
			"reportedPointerThroughInterface": true,
			"reportedSometimes": true,
			"silentChecked": false,
			"silentUsable": false,
			"reportedEither": true,
			"reportedSometimesChecked": true,
		} {
		sinks := solved.Function(pkg.Func(name)).Sinks()
		if got := len(sinks) != 0; got != reported {
			t.Errorf(
				"%s reports %v, want %v: %v",
				name,
				got,
				reported,
				sinkLabels(sinks),
			)
		}
	}
}

func TestConditionFactsRejectInvalidEntries(t *testing.T) {
	base := FunctionNilability{
		Schema: FactSchema,
		Results: []ResultSummary{{State: uint8(ResultNonNil)}},
		Params: []ParamSummary{{}, {}},
	}
	for name, conditions := range
		map[string][]ConditionSummary{
			"unsorted kinds": {{Kind: WhenTrue, Param: 0}, {Kind: WhenFalse, Param: 0}},
			"duplicate": {{Kind: WhenTrue, Param: 1}, {Kind: WhenTrue, Param: 1}},
			"bad kind": {{Kind: maxConditionKind, Param: 0}},
			"missing parameter": {{Kind: WhenReturns, Param: 2}},
			"below the receiver": {{Kind: WhenReturns, Param: -2}},
		} {
		fact := base
		fact.Conditions = conditions
		if _, err := fact.MarshalBinary(); err == nil {
			t.Errorf("%s: MarshalBinary() accepted %v", name, conditions)
		}
	}
	twoResults := base
	twoResults.Results = append(twoResults.Results, ResultSummary{State: uint8(ResultNonNil)})
	twoResults.Conditions = []ConditionSummary{{Kind: WhenTrue, Param: 0}}
	if _, err := twoResults.MarshalBinary(); err != nil {
		t.Errorf("MarshalBinary() rejected a bool condition beside another result: %v", err)
	}
	noResults := base
	noResults.Results = nil
	for _, kind := range []ConditionKind{WhenTrue, WhenTrueTrue, WhenFalseFalse} {
		noResults.Conditions = []ConditionSummary{{Kind: kind, Param: 0}}
		if _, err := noResults.MarshalBinary(); err == nil {
			t.Errorf(
				"MarshalBinary() accepted bool condition kind %d with no result",
				kind,
			)
		}
	}
	unsupported := Summary{
		Results: []Result{{State: ResultNonNil}},
		Params: []Param{{}},
		TrueOnlyIf: []Condition{{Param: 0, Holds: ConditionNil, Inferred: true}},
	}
	if _, err := NewFact(unsupported); err == nil {
		t.Error("NewFact() accepted an inferred true-only-if nil condition")
	}
	mixed := Summary{
		Results: []Result{{State: ResultNonNil}},
		Params: []Param{{}, {}},
		TrueOnlyIf: []Condition{
			{Param: 0, Holds: ConditionTrue, Inferred: true},
			{Param: 1, Holds: ConditionNonNil, Inferred: true},
		},
	}
	fact, err := NewFact(mixed)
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
	round := decoded.Summary().TrueOnlyIf
	if len(round) != 2 ||
		!slices.Contains(round, mixed.TrueOnlyIf[0]) ||
		!slices.Contains(round, mixed.TrueOnlyIf[1]) {
		t.Errorf("mixed conditions round trip = %v, want %v", round, mixed.TrueOnlyIf)
	}
	twoResults.Conditions = []ConditionSummary{{Kind: WhenReturns, Param: 0}}
	if _, err := twoResults.MarshalBinary(); err != nil {
		t.Errorf("MarshalBinary() rejected a returns condition on two results: %v", err)
	}
}

func TestDeclaredKeepsInferredFalseConditions(t *testing.T) {
	inferred := Summary{
		Results: []Result{{State: ResultNonNil}},
		Params: []Param{{}},
		FalseOnlyIf: []Condition{{Param: 0, Holds: ConditionNonNil, Inferred: true}},
	}
	declared := Declared{
		TrueOnlyIf: []Condition{{Param: 0, Holds: ConditionNil}},
	}.apply(inferred)
	if len(declared.FalseOnlyIf) != 1 || len(declared.TrueOnlyIf) != 1 {
		t.Errorf("declared summary = %+v / %+v", declared.TrueOnlyIf, declared.FalseOnlyIf)
	}
}

// TestMustHelperWrappers covers helpers that rely on another call to stop
// on a non-nil error: a wrapper of a modeled require.NoError and a chained
// check infer their condition, while a wrapper of a discarded assertion,
// which only assumes the error is nil, does not.
func TestMustHelperWrappers(t *testing.T) {
	body := `
type TB interface{ FailNow() }
func requireNoError(t TB, err error) {}
func assertNoError(t TB, err error) bool { return err == nil }
func mustOK(t TB, err error) { requireNoError(t, err) }
func assumed(t TB, err error) { assertNoError(t, err) }
func assumedTwice(t TB, err error) {
	assertNoError(t, err)
	assertNoError(t, err)
}
func assertNil(t TB, object any) bool { return object == nil }
func assumedError(t TB, err error) { assertNil(t, err) }
func assumedPointer(t TB, p *T) { assertNil(t, p) }
func checkedThenAsserted(t TB, err error) {
	if err != nil {
		panic(err)
	}
	assertNoError(t, err)
}
func assumedCaptured(t TB, err error) {
	read := func() { _ = err }
	_ = read
	assertNil(t, err)
}
func check(err error) {
	if err != nil {
		panic(err)
	}
}
func must2(err error) { check(err) }
`
	solved, pkg := solveTest(
		t,
		body,
		Config{
			Declared: func(function *types.Func) (Declared, bool) {
				switch function.Name() {
				case "requireNoError":
					return Declared{
						ReturnsOnlyIf: []Condition{
							{Param: 1, Holds: ConditionNil},
						},
					}, true
				case "assertNil":
					return Declared{
						AssumesOnlyIf: []Condition{
							{Param: 1, Holds: ConditionNil},
						},
					}, true
				case "assertNoError":
					return Declared{
						AssumesOnlyIf: []Condition{
							{Param: 1, Holds: ConditionNil},
						},
					}, true
				}
				return Declared{}, false
			},
		},
	)
	for name, want := range
		map[string][]Condition{
			"mustOK": {{Param: 1, Holds: ConditionNil, Inferred: true}},
			"must2": {{Param: 0, Holds: ConditionNil, Inferred: true}},
			"assumed": nil,
			"assumedTwice": nil,
			"assumedError": nil,
			"assumedPointer": nil,
			"assumedCaptured": nil,
			"checkedThenAsserted": {{Param: 1, Holds: ConditionNil, Inferred: true}},
		} {
		got := summaryOf(t, solved, pkg, name).ReturnsOnlyIf
		inferred := make([]Condition, 0, len(got))
		for _, condition := range got {
			if condition.Inferred {
				inferred = append(inferred, condition)
			}
		}
		if len(inferred) != len(want) || len(want) > 0 && inferred[0] != want[0] {
			t.Errorf("%s returns-only-if = %+v, want %+v", name, inferred, want)
		}
	}
}

func TestDiscardingHelperReason(t *testing.T) {
	body := `
type failure struct{}
func (failure) Error() string { return "" }
func load(fail bool) (*T, error) {
	if fail {
		return nil, failure{}
	}
	return &T{}, nil
}
func helper(fail bool) *T {
	value, _ := load(fail)
	return value
}
func withMapRead(m map[string]*T, fail bool) *T {
	if fail {
		value, _ := load(true)
		return value
	}
	return m["k"]
}
func mixed(fail bool) *T {
	if c {
		return nil
	}
	value, _ := load(fail)
	return value
}
`
	solved, pkg := solveTest(t, body, Config{})
	for name, want := range
		map[string]Reason{
			"helper": ReturnsDiscardedResult,
			"mixed": ReturnsNilLiteral,
			"withMapRead": ReturnsCalleeResult,
		} {
		if got := summaryOf(t, solved, pkg, name).Results[0].Reason; got != want {
			t.Errorf("%s reason = %v, want %v", name, got, want)
		}
	}
}

// nilConditions keeps the conditions on a parameter's nilness.
func nilConditions(conditions []Condition) []Condition {
	var kept []Condition
	for _, condition := range conditions {
		if condition.Holds == ConditionNil || condition.Holds == ConditionNonNil {
			kept = append(kept, condition)
		}
	}
	return kept
}

// TestBoolParameterConditions checks the inferred conditions on bool
// parameters and that they survive a fact (DEVELOP-7338).
func TestBoolParameterConditions(t *testing.T) {
	body := `
func both(a, b bool) bool { return a && b }
func notA(a bool, p *T) bool { return !a }
func either(a, b bool) bool { return a || b }
func sometimes(p *T, c bool) bool {
	if c {
		return true
	}
	return p != nil
}
`
	solved, pkg := solveTest(t, body, Config{})
	want := map[string][2][]Condition{
		"both": {
			{
				{Param: 0, Holds: ConditionTrue, Inferred: true},
				{Param: 1, Holds: ConditionTrue, Inferred: true},
			},
			nil,
		},
		"notA": {
			{{Param: 0, Holds: ConditionFalse, Inferred: true}},
			{{Param: 0, Holds: ConditionTrue, Inferred: true}},
		},
		"either": {
			nil,
			{
				{Param: 0, Holds: ConditionFalse, Inferred: true},
				{Param: 1, Holds: ConditionFalse, Inferred: true},
			},
		},
		"sometimes": {nil, {{Param: 1, Holds: ConditionFalse, Inferred: true}}},
	}
	for name, conditions := range want {
		summary := summaryOf(t, solved, pkg, name)
		fact, err := NewFact(summary)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		encoded, err := fact.MarshalBinary()
		if err != nil {
			t.Fatal(err)
		}
		var decoded FunctionNilability
		if err := decoded.UnmarshalBinary(encoded); err != nil {
			t.Fatal(err)
		}
		for _, got := range []Summary{summary, decoded.Summary()} {
			if !slices.Equal(got.TrueOnlyIf, conditions[0]) ||
				!slices.Equal(got.FalseOnlyIf, conditions[1]) {
				t.Errorf(
					"%s conditions = %v / %v, want %v / %v",
					name,
					got.TrueOnlyIf,
					got.FalseOnlyIf,
					conditions[0],
					conditions[1],
				)
			}
		}
	}
}
