package nilability

import (
	"golang.org/x/tools/go/ssa/ssautil"
	"golang.org/x/tools/go/ssa"
	"go/token"
	"go/parser"
	"go/importer"
	"go/ast"
	"fmt"
	"go/types"
	"slices"
	"strings"
	"testing"
)

// orderBodies are packages whose summaries once depended on which function
// of a component was visited first.
var orderBodies = []string{
	`
func fa(p *T, n int) *T { if n == 0 { return p }; return fb(p, n-1) }
func fb(p *T, n int) *T { if n == 0 { return nil }; x, err := fc(n); if err != nil { return nil }; return fa(x, n-1) }
func fc(n int) (*T, error) { if n > 1 { return nil, nil }; return &T{}, nil }
func fd(p *T) int { return fa(p, 1).f + fe(p) }
func fe(p *T) int { if p == nil { return fd(&T{}) }; return p.f }
`,
	`
type failed struct{}
func (failed) Error() string { return "" }
func check(n int) error { _, err := load(n-1); if err != nil { return err }; return failed{} }
func load(n int) (*T, error) { if n == 0 { return &T{}, nil }; return nil, check(n) }
func use() int { x, err := load(3); if err != nil { return 0 }; return x.f }
`,
	`
type failedError struct{}
func (failedError) Error() string { return "" }
var errFailed error = failedError{}
func h(n int) (*T, error) { if n > 0 { _, _ = k(n-1) }; if c { return nil, errFailed }; return &T{}, nil }
func g(p *T, n int) (*T, error) { if n == 0 { return p, nil }; return h(n) }
func k(n int) (*T, error) { x, err := g(nil, n); return x, err }
func use() int { x, err := k(3); if err != nil { return 0 }; return x.f }
`,
	`
type failedError struct{}
func (failedError) Error() string { return "" }
var errFailed error = failedError{}
func r(p *T, n int) (*T, error) { x := p; if n > 0 { x = s(n) }; return x, errFailed }
func s(n int) *T { if n == 0 { return &T{} }; _, _ = r(nil, n-1); return nil }
func use() int { x, err := r(nil, 1); if err != nil { return 0 }; return x.f }
`,
	`
func a(n int) *T { if n == 0 { return nil }; _ = b(nil, n-1); return nil }
func b(p *T, n int) int { x := p; if n > 0 { x = a(n) }; return x.f }
`,
	`
func refinedA(n int) (*T, bool) { if n == 0 { return nil, true }; if c { return &T{}, false }; v, ok := refinedB(n - 1); if v == nil { return v, ok }; return v, ok }
func refinedB(n int) (*T, bool) { return refinedA(n) }
func use() int { if v, ok := refinedA(1); !ok { return v.f }; return 0 }
`,
	`
func spinA() (*T, bool) { v, ok := spinB(); if v == nil { return v, ok }; return v, ok }
func spinB() (*T, bool) { return spinA() }
`,
	`
type U struct{ f *int }
func Store(p *U) *int { p.f = loop(p); return nil }
func loop(p *U) *int { Store(p); return loop(p) }
`,
}

func TestSummaryShapes(t *testing.T) {
	params := make([]string, 64)
	for index := range params {
		params[index] = fmt.Sprintf("p%d", index)
	}
	body := `
func falseOk() (*T, bool) { if c { return nil, false }; return &T{}, true }
type myError error
type failedError struct{}
func (failedError) Error() string { return "" }
var errFailed error = failedError{}
func plainFetch() (*T, error) { if c { return nil, errFailed }; return &T{}, nil }
func wrap() (*T, error) { x, err := plainFetch(); return x, error(myError(err)) }
func wide(` +
		strings.Join(params, ", ") +
		` *T) *T { return p63 }
func generic[V any](v V) V { return v }
func callsGeneric() *T { return generic[*T](nil) }
func (t *T) self(n int) *T { if n == 0 { return t }; g := t.self; return g(n-1) }
func thunk(t *T, n int) *T { if n == 0 { return t }; return (*T).self(t, n-1) }
func closure(p *T) *T { f := func() *T { return p }; return f() }
`
	solved, pkg := solveTest(t, body, Config{})
	cases := map[string]ResultState{
		"falseOk": ResultNilWithError,
		"wrap": ResultNilWithError,
		"wide": ResultUnknown,
		"generic": ResultUnknown,
		"thunk": ResultFromParams,
	}
	for name, want := range cases {
		if got := summaryOf(t, solved, pkg, name).Results[0].State; got != want {
			t.Errorf("%s result 0 is %s, want %s", name, got, want)
		}
	}
	method := pkg.Pkg.Scope().Lookup("T").Type().(*types.Named)
	for function := range method.Methods() {
		if function.Name() == "self" {
			summary, _ := solved.Summary(function)
			if summary.Results[0].State != ResultFromParams ||
				summary.Results[0].Params != 1 {
				t.Errorf(
					"self through a bound method value = %+v",
					summary.Results[0],
				)
			}
		}
	}
	if stats := solved.Statistics(); stats != (Statistics{}) {
		t.Errorf("statistics = %+v", stats)
	}
}

func TestSummaryResolvesInterfaceConvention(t *testing.T) {
	body := `
type Reader interface{ Read() (*T, error) }
func use(r Reader) int { x, err := r.Read(); if err != nil { return 0 }; return x.f }
func discard(r Reader) int { x, _ := r.Read(); return x.f }
`
	solved, pkg := solveTest(t, body, Config{})
	if sinks := solved.Function(pkg.Func("use")).Sinks(); len(sinks) != 0 {
		t.Errorf("a checked interface result reports %v", sinkLabels(sinks))
	}
	got := sinkLabels(solved.Function(pkg.Func("discard")).Sinks())
	if !slices.Contains(got, accessed + ":may-nil") {
		t.Errorf("a discarded interface error gives %v", got)
	}
}

func TestDeclaredOverOtherSources(t *testing.T) {
	pkg := buildTestPackage(t, testPrelude)
	external := types.NewPackage("example.com/q", "q")
	pointer := types.NewPointer(types.Typ[types.Int])
	errorType := types.Universe.Lookup("error").Type()
	signature := types.NewSignatureType(
		nil,
		nil,
		nil,
		types.NewTuple(types.NewParam(0, external, "p", pointer)),
		types.NewTuple(
			types.NewParam(0, external, "", pointer),
			types.NewParam(0, external, "", errorType),
		),
		false,
	)
	conventional := types.NewFunc(0, external, "Parse", signature)
	fromFact := types.NewFunc(0, external, "Load", signature)
	solved := NewPackage(
		pkg,
		Config{
			Dependency: func(function *types.Func) (Summary, bool) {
				if function != fromFact {
					return Summary{}, false
				}
				return Summary{
					Results: []Result{
						{State: ResultMayNil},
						{State: ResultMayNil},
					},
					Params: []Param{{}},
				}, true
			},
			Declared: func(*types.Func) (Declared, bool) {
				return Declared{
					Results: map[int]Result{1: {State: ResultNonNil}},
					Params: map[int]Param{
						0: {Demands: Demands(0).With(SinkLoad)},
					},
				}, true
			},
		},
	)
	for _, function := range []*types.Func{conventional, fromFact} {
		summary, _ := solved.Summary(function)
		if summary.Results[1].State != ResultNonNil ||
			!summary.Params[0].Demands.Has(SinkLoad) {
			t.Errorf("%s: declared entries not applied: %+v", function.Name(), summary)
		}
	}
	parse, _ := solved.Summary(conventional)
	load, _ := solved.Summary(fromFact)
	if parse.Results[0].Reason != FollowsConvention || load.Results[0].State != ResultMayNil {
		t.Errorf(
			"undeclared entries must come from the next source: %+v, %+v",
			parse.Results[0],
			load.Results[0],
		)
	}
}

func TestExportedFactContents(t *testing.T) {
	solved, _ := solveTest(t, `func Identity(p *T) *T { return p }`, Config{})
	exports, err := solved.Export()
	if err != nil {
		t.Fatal(err)
	}
	for _, export := range exports {
		if export.Object.Name() != "Identity" {
			continue
		}
		want := ResultSummary{
			State: uint8(ResultFromParams),
			Params: 0b10,
			Floor: uint8(NonNil),
			Reason: uint8(ReturnsParameter),
		}
		if len(export.Fact.Results) != 1 || export.Fact.Results[0] != want {
			t.Errorf("Identity fact = %+v", export.Fact)
		}
		return
	}
	t.Error("no fact for Identity")
}

func TestSolvedMixedOriginsDemandAndReport(t *testing.T) {
	body := `
func mk() *T { return nil }
func b(p *T, n int) int { x := p; if n > 0 { x = mk() }; return x.f }
`
	solved, pkg := solveTest(t, body, Config{})
	if got := summaryOf(t, solved, pkg, "b").Params[0]; !got.Demands.Has(SinkFieldAddr) {
		t.Errorf(
			"a parameter that reaches a sink with another nil source has no demand: %+v",
			got,
		)
	}
	if got := sinkLabels(solved.Function(pkg.Func("b")).Sinks());
		!slices.Equal(got, []string{accessed + ":may-nil"}) {
		t.Errorf("sinks = %v", got)
	}
}

func TestGuardedResultKeepsParameters(t *testing.T) {
	body := `
type failedError struct{}
func (failedError) Error() string { return "" }
var errFailed error = failedError{}
func load() (*T, error) { if c { return nil, errFailed }; return &T{}, nil }
func g(p *T, n int) (*T, error) { if n == 0 { return p, nil }; return load() }
func withNil() int { x, err := g(nil, 1); if err != nil { return 0 }; return x.f }
func withValue() int { x, err := g(&T{}, 1); if err != nil { return 0 }; return x.f }
`
	solved, pkg := solveTest(t, body, Config{})
	got := summaryOf(t, solved, pkg, "g").Results[0]
	if got.State != ResultNilWithError || got.Guards != 0b10 || got.Params != 0b10 {
		t.Errorf("g result 0 = %+v", got)
	}
	if sinks := sinkLabels(solved.Function(pkg.Func("withNil")).Sinks());
		!slices.Equal(sinks, []string{accessed + ":may-nil"}) {
		t.Errorf("a nil argument to a guarded parameter result gives %v", sinks)
	}
	if sinks := solved.Function(pkg.Func("withValue")).Sinks(); len(sinks) != 0 {
		t.Errorf("a non-nil argument with a checked error gives %v", sinkLabels(sinks))
	}
	fact, err := NewFact(summaryOf(t, solved, pkg, "g"))
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := fact.MarshalBinary()
	if err != nil {
		t.Fatal(err)
	}
	var decoded FunctionNilability
	if err := decoded.UnmarshalBinary(encoded);
		err != nil || decoded.Results[0].Params != 0b10 {
		t.Errorf(
			"a guarded result with parameters does not round-trip: %v %+v",
			err,
			decoded,
		)
	}
}

func TestOverLimitMemberOfACycle(t *testing.T) {
	body := `
func small(p *T, n int) *T { if n == 0 { return p }; return large(p, n-1) }
func large(p *T, n int) *T {
	q := p
	if n > 1 { q = &T{f: n} }
	if n > 2 { q = &T{f: n + 1} }
	if n > 3 { q = &T{f: n + 2} }
	if n > 4 { q = &T{f: n + 3} }
	return small(q, n-1)
}
`
	pkg := buildTestPackage(t, testPrelude + body)
	limit := instructionCount(pkg.Func("small")) + 1
	if instructionCount(pkg.Func("large")) <= limit {
		t.Fatal("the fixture's large function is not over the limit")
	}
	solved := NewPackage(pkg, Config{MaxInstructions: limit})
	large := summaryOf(t, solved, pkg, "large").Results[0]
	if large.State != ResultUnknown || large.Reason != ExceedsLimit {
		t.Errorf("the over-limit member = %+v", large)
	}
	if got := summaryOf(t, solved, pkg, "small").Results[0];
		got.State != ResultFromParams || got.Floor != Unknown {
		t.Errorf("its analyzed peer, which may return the over-limit result, is %+v", got)
	}
	if stats := solved.Statistics(); stats != (Statistics{TooLarge: 1}) {
		t.Errorf("statistics = %+v", stats)
	}
}

func TestInstructionCountIgnoresDebugReferences(t *testing.T) {
	source := testPrelude + "func f(p *T) int { x := p.f; y := x + 1; return y }\n"
	counts := make([]int, 0, 2)
	for _, mode := range []ssa.BuilderMode{0, ssa.GlobalDebug} {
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
		counts = append(counts, instructionCount(pkg.Func("f")))
	}
	if counts[0] != counts[1] {
		t.Errorf("instruction counts %v differ between build modes", counts)
	}
}
