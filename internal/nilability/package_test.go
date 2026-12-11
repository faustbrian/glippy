package nilability

import (
	"go/types"
	"slices"
	"testing"

	"golang.org/x/tools/go/ssa"
)

// solveTest solves a test package and returns it with its SSA package.
func solveTest(t *testing.T, body string, config Config) (*Package, *ssa.Package) {
	t.Helper()
	pkg := buildTestPackage(t, testPrelude + body)
	return NewPackage(pkg, config), pkg
}

func summaryOf(t *testing.T, solved *Package, pkg *ssa.Package, name string) Summary {
	t.Helper()
	object, isFunc := pkg.Pkg.Scope().Lookup(name).(*types.Func)
	if !isFunc {
		t.Fatalf("no function %s", name)
	}
	summary, found := solved.Summary(object)
	if !found {
		t.Fatalf("no summary for %s", name)
	}
	return summary
}

func TestSummaryResults(t *testing.T) {
	body := `
func literal() *T { return nil }
func fresh() *T { return &T{} }
func either() *T { if c { return nil }; return &T{} }
func identity(p *T) *T { return p }
func second(p, q *T) *T { if c { return p }; return q }
func orCached(p *T) *T { if c { return p }; return cached }
func fetch() (*T, error) { if c { return nil, errFailed }; return &T{}, nil }
func forward() (*T, error) { return fetch() }
func forwardChecked() (*T, error) { x, err := fetch(); if err != nil { return nil, err }; return x, nil }
func forwardNamed() (*T, error) { x, err := fetch(); return x, err }
func lookup(m map[int]*T) (*T, bool) { v, ok := m[1]; return v, ok }
func mapRead(m map[int]*T) *T { return m[1] }
func nilWithNilError() (*T, error) { return nil, nil }
func never() *T { panic("no") }
func slice() []int { return nil }
type cache struct { val *T; err error }
func viaFields(c *cache) (*T, error) { c.val, c.err = fetch(); return c.val, c.err }
func wrap(err error) error { if err == nil { return nil }; return failed{} }
func wrapOther(p *T, err error) error { if err == nil { return nil }; return failed{} }
func wrapInverted(err error) error { if err != nil { return nil }; return errFailed }
func wrapAssumed(err error) error { assumeNil(err); return nil }
func assumeNil(any) bool { return true }
func derefAssumed(p *T) *T { assumeNil(p); _ = p.f; return nil }
type failed struct{}
func (failed) Error() string { return "" }
var errFailed error = failed{}
`
	solved, pkg := solveTest(
		t,
		body,
		Config{
			Declared: func(function *types.Func) (Declared, bool) {
				if function.Name() != "assumeNil" {
					return Declared{}, false
				}
				return Declared{
					AssumesOnlyIf: []Condition{{Param: 0, Holds: ConditionNil}},
				}, true
			},
		},
	)
	cases := map[string]Result{
		"literal": {State: ResultMayNil, Reason: ReturnsNilLiteral},
		"fresh": {State: ResultNonNil},
		"either": {State: ResultMayNil, Reason: ReturnsNilLiteral},
		"identity": {
			State: ResultFromParams,
			Params: 0b10,
			Floor: NonNil,
			Reason: ReturnsParameter,
		},
		"second": {
			State: ResultFromParams,
			Params: 0b110,
			Floor: NonNil,
			Reason: ReturnsParameter,
		},
		"orCached": {
			State: ResultFromParams,
			Params: 0b10,
			Floor: Unknown,
			Reason: ReturnsParameter,
		},
		"fetch": {State: ResultNilWithError, Guards: 1 << 1, Reason: ReturnsGuardedByError},
		"forward": {
			State: ResultNilWithError,
			Guards: 1 << 1,
			Reason: ReturnsGuardedByError,
		},
		"forwardChecked": {
			State: ResultNilWithError,
			Guards: 1 << 1,
			Reason: ReturnsGuardedByError,
		},
		"viaFields": {
			State: ResultNilWithError,
			Guards: 1 << 1,
			Reason: ReturnsGuardedByError,
		},
		"forwardNamed": {
			State: ResultNilWithError,
			Guards: 1 << 1,
			Reason: ReturnsGuardedByError,
		},
		"lookup": {
			State: ResultNilWithError,
			Guards: 1 << 1,
			Reason: ReturnsGuardedByError,
		},
		"mapRead": {State: ResultMayNil, Reason: ReturnsMapRead},
		"nilWithNilError": {State: ResultMayNil, Reason: ReturnsNilLiteral},
		"never": {State: ResultNonNil},
		"slice": {State: ResultNonNil},
		"wrap": {
			State: ResultFromParams,
			Params: 0b10,
			Floor: NonNil,
			Reason: ReturnsParameter,
		},
		"wrapOther": {
			State: ResultFromParams,
			Params: 0b100,
			Floor: NonNil,
			Reason: ReturnsParameter,
		},
		"wrapInverted": {State: ResultMayNil, Reason: ReturnsNilLiteral},
		"wrapAssumed": {State: ResultMayNil, Reason: ReturnsNilLiteral},
		// A dereference after a discarded assertion that p is nil does not
		// end what runs, since the assertion may not have held.
		"derefAssumed": {State: ResultMayNil, Reason: ReturnsNilLiteral},
	}
	for name, want := range cases {
		got := summaryOf(t, solved, pkg, name).Results[0]
		got.reasons = 0
		if got != want {
			t.Errorf("%s result 0 = %+v, want %+v", name, got, want)
		}
	}
}

func TestSummaryDemands(t *testing.T) {
	body := `
func deref(p *T) int { return p.f }
func checked(p *T) int { if p == nil { return 0 }; return p.f }
func passOn(p *T) int { return deref(p) }
func (t *T) field() int { return t.f }
func tolerant(p *T) bool { return p == nil }
`
	solved, pkg := solveTest(t, body, Config{})
	if got := summaryOf(t, solved, pkg, "deref").Params[0];
		!got.Demands.Has(SinkFieldAddr) || got.Reason != DereferencesParameter {
		t.Errorf("deref parameter = %+v", got)
	}
	if got := summaryOf(t, solved, pkg, "checked").Params[0]; got.Demands != 0 {
		t.Errorf("checked parameter = %+v", got)
	}
	if got := summaryOf(t, solved, pkg, "passOn").Params[0];
		!got.Demands.Has(SinkDemandedParam) || got.Reason != PassesToDemandedParameter {
		t.Errorf("passOn parameter = %+v", got)
	}
	if got := summaryOf(t, solved, pkg, "tolerant").Params[0]; got.Demands != 0 {
		t.Errorf("tolerant parameter = %+v", got)
	}
	method := pkg.Pkg.Scope().Lookup("T").Type().(*types.Named)
	for function := range method.Methods() {
		if function.Name() == "field" {
			summary, _ := solved.Summary(function)
			if !summary.Receiver.Demands.Has(SinkFieldAddr) {
				t.Errorf("receiver demands = %+v", summary.Receiver)
			}
		}
	}
}

func TestSummaryCallers(t *testing.T) {
	body := `
func deref(p *T) int { return p.f }
func identity(p *T) *T { return p }
func caller() int { return deref(nil) }
func through() int { return identity(nil).f }
`
	solved, pkg := solveTest(t, body, Config{})
	for name, want := range
		map[string]string{
			"caller": "passed to a parameter that must not be nil:may-nil",
			"through": accessed + ":may-nil",
		} {
		got := sinkLabels(solved.Function(pkg.Func(name)).Sinks())
		if !slices.Equal(got, []string{want}) {
			t.Errorf("%s sinks = %v", name, got)
		}
	}
}

func TestSummaryRecursion(t *testing.T) {
	body := `
func countdown(p *T, n int) *T { if n == 0 { return p }; return countdown(p, n-1) }
func even(p *T, n int) *T { if n == 0 { return nil }; return odd(p, n-1) }
func odd(p *T, n int) *T { if n == 0 { return p }; return even(p, n-1) }
func spin(p *T) int { return spin(p) + p.f }
func loop() *T { return loop() }
`
	solved, pkg := solveTest(t, body, Config{})
	cases := map[string]Result{
		"countdown": {
			State: ResultFromParams,
			Params: 0b10,
			Floor: NonNil,
			Reason: ReturnsParameter,
		},
		"even": {State: ResultMayNil, Reason: ReturnsNilLiteral},
		"odd": {State: ResultMayNil, Reason: ReturnsCalleeResult},
		"loop": {State: ResultNonNil},
	}
	for name, want := range cases {
		got := summaryOf(t, solved, pkg, name).Results[0]
		got.reasons = 0
		if got != want {
			t.Errorf("%s result 0 = %+v, want %+v", name, got, want)
		}
	}
	if got := summaryOf(t, solved, pkg, "spin").Params[0]; !got.Demands.Has(SinkFieldAddr) {
		t.Errorf("spin parameter = %+v", got)
	}
	if stats := solved.Statistics(); stats != (Statistics{}) {
		t.Errorf("statistics = %+v", stats)
	}
}

func TestSummaryLimits(t *testing.T) {
	body := `
func big(p *T) *T { if c { return nil }; return p }
func even(p *T, n int) *T { if n == 0 { return nil }; return odd(p, n-1) }
func odd(p *T, n int) *T { if n == 0 { return p }; return even(p, n-1) }
`
	solved, pkg := solveTest(t, body, Config{MaxInstructions: 3})
	got := summaryOf(t, solved, pkg, "big").Results[0]
	if got.State != ResultUnknown ||
		got.Reason != ExceedsLimit ||
		solved.Statistics().TooLarge == 0 {
		t.Errorf("an over-limit function gives %+v, %+v", got, solved.Statistics())
	}
	if sinks := solved.Function(pkg.Func("big")).Sinks(); len(sinks) != 0 {
		t.Errorf("an over-limit function has sinks %v", sinkLabels(sinks))
	}
	solved, pkg = solveTest(t, body, Config{MaxPasses: 1})
	if got := summaryOf(t, solved, pkg, "even").Results[0];
		got.State != ResultUnknown || got.Reason != ExceedsLimit {
		t.Errorf("an unsettled component gives %+v", got)
	}
	// The recursive component needs a pass that changes nothing, so one pass
	// settles neither of its functions; big calls nothing and needs one.
	if solved.Statistics().NotSettled != 2 {
		t.Errorf("statistics = %+v", solved.Statistics())
	}
}

func TestSummaryPrecedence(t *testing.T) {
	body := `
func declared(p *T) (*T, error) { return nil, nil }
func plain() *T { return nil }
`
	pkg := buildTestPackage(t, testPrelude + body)
	declaredObject := pkg.Pkg.Scope().Lookup("declared").(*types.Func)
	config := Config{
		Declared: func(function *types.Func) (Declared, bool) {
			if function != declaredObject {
				return Declared{}, false
			}
			return Declared{
				Results: map[int]Result{0: {State: ResultNonNil}},
				Params: map[int]Param{0: {Demands: Demands(0).With(SinkLoad)}},
			}, true
		},
		Dependency: func(function *types.Func) (Summary, bool) {
			if function.Name() == "Dep" {
				return Summary{Results: []Result{{State: ResultNonNil}}}, true
			}
			return Summary{}, false
		},
	}
	solved := NewPackage(pkg, config)
	summary, _ := solved.Summary(declaredObject)
	if summary.Results[0].State != ResultNonNil ||
		summary.Results[0].Reason != DeclaredByModel {
		t.Errorf("a declared result = %+v", summary.Results[0])
	}
	if summary.Results[1].State != ResultMayNil ||
		summary.Results[1].Reason != ReturnsNilLiteral {
		t.Errorf("an undeclared result keeps its inferred summary: %+v", summary.Results[1])
	}
	if !summary.Params[0].Demands.Has(SinkLoad) {
		t.Errorf("a declared demand = %+v", summary.Params[0])
	}
	external := types.NewPackage("example.com/q", "q")
	errorType := types.Universe.Lookup("error").Type()
	pointer := types.NewPointer(types.Typ[types.Int])
	make_ := func(name string, results ...types.Type) *types.Func {
		vars := make([]*types.Var, len(results))
		for index, result := range results {
			vars[index] = types.NewParam(0, external, "", result)
		}
		signature := types.NewSignatureType(
			nil,
			nil,
			nil,
			nil,
			types.NewTuple(vars...),
			false,
		)
		return types.NewFunc(0, external, name, signature)
	}
	dependency, _ := solved.Summary(make_("Dep", pointer))
	if dependency.Results[0].State != ResultNonNil {
		t.Errorf("a dependency fact = %+v", dependency)
	}
	conventional, found := solved.Summary(make_("Parse", pointer, errorType))
	if !found ||
		conventional.Results[0] !=
			(Result{
				State: ResultNilWithError,
				Guards: 1 << 1,
				Reason: FollowsConvention,
			}) {
		t.Errorf("the convention gives %+v", conventional)
	}
	if _, found := solved.Summary(make_("Get", pointer)); found {
		t.Error("a function with no summary, model or convention must be unknown")
	}
}

func TestExportedFacts(t *testing.T) {
	body := `
func Exported(p *T) *T { return p }
func unexported() *T { return nil }
type hidden struct{}
func (hidden) Method() *T { return nil }
func (hidden) method() *T { return nil }
func Outer() func() *T { return func() *T { return nil } }
`
	solved, _ := solveTest(t, body, Config{})
	exports, err := solved.Export()
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(exports))
	for _, export := range exports {
		names = append(names, export.Object.Name())
		if _, err := export.Fact.MarshalBinary(); err != nil {
			t.Errorf("%s fact: %v", export.Object.Name(), err)
		}
	}
	slices.Sort(names)
	if !slices.Equal(names, []string{"Exported", "M", "Method", "Outer"}) {
		t.Errorf("exported facts for %v", names)
	}
}
