package nilability

import (
	"os"
	"slices"
	"strings"
	"testing"

	"golang.org/x/tools/go/ssa"
)

func TestModelConditions(t *testing.T) {
	resolver := testResolver{
		"fetch": guardedFetch["fetch"],
		"must": {ReturnsOnlyIf: []Condition{{Param: 0, Holds: ConditionNil}}},
		"notNil": {ReturnsOnlyIf: []Condition{{Param: 0, Holds: ConditionNonNil}}},
		"isTrue": {ReturnsOnlyIf: []Condition{{Param: 0, Holds: ConditionTrue}}},
		"check": {TrueOnlyIf: []Condition{{Param: 0, Holds: ConditionNil}}},
		"assume": {AssumesOnlyIf: []Condition{{Param: 0, Holds: ConditionNil}}},
		"fatal": {NoReturn: true},
		"I.M": {NoReturn: true},
	}
	decls := fetchDecl +
		`
func must(err error) {}
func notNil(v any) {}
func isTrue(ok bool) {}
func check(err error) bool { return err == nil }
func assume(err error) bool { return err == nil }
func fatal() {}
`
	cases := []struct {
		name, body string
		want []string
	}{
		{
			"returns only if nil",
			`func f() int { x, err := fetch(); must(err); return x.f }`,
			nil,
		},
		{
			"returns only if non-nil through an interface",
			`func f() int { var p *T; if c { p = &T{} }; notNil(p); return p.f }`,
			nil,
		},
		{
			"returns only if true",
			`func f(m map[int]*T) int { v, ok := m[1]; isTrue(ok); return v.f }`,
			nil,
		},
		{
			"true only if",
			`func f() int { x, err := fetch(); if check(err) { return x.f }; return 0 }`,
			nil,
		},
		{
			"true only if, false edge",
			`func f() int { x, err := fetch(); if !check(err) { return x.f }; return 0 }`,
			[]string{accessed + ":nil-with-error"},
		},
		{
			"assumes when discarded",
			`func f() int { x, err := fetch(); assume(err); return x.f }`,
			nil,
		},
		{
			"assumes not when used",
			`func f() int { x, err := fetch(); if assume(err) { return 1 }; return x.f }`,
			[]string{accessed + ":nil-with-error"},
		},
		{
			"no return ends the branch",
			`func f() int { x, err := fetch(); if err != nil { fatal() }; return x.f }`,
			nil,
		},
		{
			"no return through an interface",
			`func f(i I) int { x, err := fetch(); if err != nil { i.M() }; return x.f }`,
			nil,
		},
		{
			"nothing after no return runs",
			`func f() int { var p *T; fatal(); return p.f }`,
			nil,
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
	result := analyzeFunction(
		t,
		decls + `func f() int { var p *T; fatal(); return p.f }`,
		resolver,
	)
	for _, block := range result.flow.function.Blocks {
		for _, instruction := range block.Instrs {
			if access, isAccess := instruction.(*ssa.FieldAddr); isAccess {
				if got := result.At(access.X, access); got.State != Bottom {
					t.Errorf(
						"after a call that never returns the value is %s",
						got.State,
					)
				}
			}
		}
	}
}

// TestGenericPointerFieldStores checks that a nil stored through a
// type-parameter pointer to the same struct counts as a write of the
// field, so a later read is not forwarded as the earlier non-nil value
// (DEVELOP-7108).
func TestGenericPointerFieldStores(t *testing.T) {
	body := `func f[P interface{ *T }](x *T, p P) *T {
	x.next = &T{}
	(*p).next = nil
	return x.next
}`
	result := analyzeFunction(t, body, testResolver{})
	var last *ssa.UnOp
	for _, block := range result.flow.function.Blocks {
		for _, instruction := range block.Instrs {
			if load, isLoad := instruction.(*ssa.UnOp); isLoad {
				if _, isField := load.X.(*ssa.FieldAddr); isField {
					last = load
				}
			}
		}
	}
	if last == nil {
		t.Fatal("no field load")
	}
	if got := result.At(last, last).State; got == NonNil {
		t.Errorf("x.next after a nil store through p is %s, want not non-nil", got)
	}
}

func TestPromotedMethodExpression(t *testing.T) {
	resolver := testResolver{
		"Inner.self": {
			Results: []Result{{State: ResultFromParams, Params: 1, Floor: NonNil}},
		},
	}
	body := `type Inner struct{ f int }
func (i *Inner) self() *Inner { return i }
type Outer struct{ *Inner }
func f() int { return (*Outer).self(&Outer{}).f }`
	result := analyzeFunction(t, body, resolver)
	for _, block := range result.flow.function.Blocks {
		for _, instruction := range block.Instrs {
			if access, isAccess := instruction.(*ssa.FieldAddr); isAccess {
				if got := result.At(access.X, access).State; got != Unknown {
					t.Errorf(
						"a promoted method's receiver is not the outer value: %s",
						got,
					)
				}
			}
		}
	}
}

// TestDivergences runs each divergence's testdata case, named after its ID
// in internal-docs/research/nilability-divergences.md. Functions named silent* must
// produce no sink, and functions named reported* at least one.
func TestDivergences(t *testing.T) {
	entries, err := os.ReadDir("testdata")
	if err != nil {
		t.Fatal(err)
	}
	resolver := testResolver{
		"join": {
			Results: []Result{
				{
					State: ResultFromParams,
					Params: 0b10,
					Floor: NonNil,
					AllParams: true,
				},
			},
			Params: []Param{{}},
		},
		"as": {
			Params: []Param{{}},
			TrueOnlyIf: []Condition{{Param: 0, Holds: ConditionPointeeNonNil}},
		},
		"asAny": {
			Params: []Param{{}},
			TrueOnlyIf: []Condition{{Param: 0, Holds: ConditionPointeeNonNil}},
		},
		"decode": {
			Params: []Param{{}},
			NilErrorOnlyIf: []Condition{{Param: 0, Holds: ConditionPointeeNonNil}},
		},
		"load": {
			Params: []Param{{}},
			NilErrorOnlyIf: []Condition{{Param: 0, Holds: ConditionPointeeNonNil}},
		},
	}
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasPrefix(name, "N") || !strings.HasSuffix(name, ".go") {
			continue
		}
		t.Run(
			strings.TrimSuffix(name, ".go"),
			func(t *testing.T) {
				source, err := os.ReadFile("testdata/" + name)
				if err != nil {
					t.Fatal(err)
				}
				pkg := buildTestPackage(t, string(source))
				checked := 0
				for _, member := range pkg.Members {
					function, isFunction := member.(*ssa.Function)
					if !isFunction {
						continue
					}
					sinks := Analyze(function, resolver).Sinks()
					switch {
					case strings.HasPrefix(function.Name(), "silent"):
						checked++
						if len(sinks) != 0 {
							t.Errorf(
								"%s: %v",
								function.Name(),
								sinkLabels(sinks),
							)
						}
					case strings.HasPrefix(function.Name(), "reported"):
						checked++
						if len(sinks) == 0 {
							t.Errorf(
								"%s reports nothing",
								function.Name(),
							)
						}
					}
				}
				if checked == 0 {
					t.Error("no silent or reported function")
				}
			},
		)
	}
}

func TestModelConditionEdges(t *testing.T) {
	resolver := testResolver{
		"fetch": guardedFetch["fetch"],
		"isFalse": {ReturnsOnlyIf: []Condition{{Param: 0, Holds: ConditionFalse}}},
		"T.valid": {ReturnsOnlyIf: []Condition{{Param: -1, Holds: ConditionNonNil}}},
		"noError": {ReturnsOnlyIf: []Condition{{Param: 0, Holds: ConditionNil}}},
		"isError": {ReturnsOnlyIf: []Condition{{Param: 0, Holds: ConditionNonNil}}},
		"fatal": {NoReturn: true},
	}
	decls := fetchDecl +
		`
type myErr struct{ code int }
func (*myErr) Error() string { return "" }
func parse() *myErr { return nil }
func isFalse(missing bool) {}
func (t *T) valid() {}
func noError(err error) {}
func isError(err error) {}
func fatal() {}
`
	cases := []struct {
		name, body string
		want []string
	}{
		{
			"returns only if false",
			`func f(m map[int]*T) int { v, ok := m[1]; isFalse(!ok); return v.f }`,
			nil,
		},
		{
			"receiver condition",
			`func f() int { var p *T; if c { p = &T{} }; p.valid(); return p.f }`,
			nil,
		},
		{
			"an error parameter does not see through a typed nil",
			`func f() int { var e *myErr; if c { e = &myErr{} }; isError(e); return e.code }`,
			[]string{accessed + ":may-nil"},
		},
		{
			"a deferred no-return call ends nothing",
			`func f() int { var p *T; if c { p = &T{} }; defer fatal(); return p.f }`,
			[]string{accessed + ":may-nil"},
		},
		{
			"a no-return goroutine ends nothing",
			`func f() int { var p *T; if c { p = &T{} }; go fatal(); return p.f }`,
			[]string{accessed + ":may-nil"},
		},
		{
			"a branch on a conversion does not refine its operand",
			`func f() int { var p *T; if c { p = &T{} }; if any(p) != nil { return p.f }; return 0 }`,
			[]string{accessed + ":may-nil"},
		},
		{
			"no error through an error parameter refines the error",
			`func f() int { x, err := fetch(); noError(err); return x.f }`,
			nil,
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
}

func TestRangeKeyWrites(t *testing.T) {
	cases := map[string]string{
		"a map update": `func f(m map[string]*T) int { n := 0; for k := range m { m["x"] = nil; n += m[k].f }; return n }`,
		"a call": `func evict(m map[string]*T, k string) { delete(m, k) }
func f(m map[string]*T) int { n := 0; for k := range m { evict(m, k); n += m[k].f }; return n }`,
		"a call through another reference": `type cache struct{ items map[string]*T }
func (c *cache) evict(k string) { delete(c.items, k) }
func f(c *cache) int { n := 0; items := c.items; for k := range items { c.evict(k); n += items[k].f }; return n }`,
		"a channel handoff": `func f(m map[string]*T, ch chan string, done chan bool) int { n := 0; for k := range m { ch <- k; <-done; n += m[k].f }; return n }`,
		"a float key that can be NaN": `func f(m map[float64]*T) int { n := 0; for k := range m { n += m[k].f }; return n }`,
		"clear": `func f(m map[string]*T) int { n := 0; for k := range m { clear(m); n += m[k].f }; return n }`,
		"a merged map": `func f(a, b map[string]*T) int { m := a; if c { m = b }; n := 0; for k := range m { n += m[k].f }; return n }`,
	}
	for name, body := range cases {
		t.Run(
			name,
			func(t *testing.T) {
				got := sinkLabels(analyzeFunction(t, body, testResolver{}).Sinks())
				if !slices.Equal(got, []string{accessed + ":may-nil"}) {
					t.Errorf("sinks = %v", got)
				}
			},
		)
	}
	silent := analyzeFunction(
		t,
		`func f(m map[string]*T) int { n := 0; for k := range m { if len(m) > 0 { n += m[k].f } }; return n }`,
		testResolver{},
	)
	if got := sinkLabels(silent.Sinks()); len(got) != 0 {
		t.Errorf("len does not write the map: %v", got)
	}
}

func TestVariadicMustBeBuiltInPlace(t *testing.T) {
	resolver := testResolver{
		"join": {
			Results: []Result{{State: ResultFromParams, Params: 0b10, Floor: NonNil}},
			Params: []Param{{}},
		},
	}
	decls := "func join(ps ...*T) *T { return nil }\n"
	for body, want := range
		map[string]State{
			`func f() int { var ps [2]*T; return join(ps[:]...).f }`: Unknown,
			`func f() int { var ps [2]*T; ps[0] = &T{}; return join(ps[:]...).f }`: Unknown,
			`func f() int { var ps [2]*T; if c { ps[0] = &T{}; ps[1] = &T{} }; return join(ps[:]...).f }`: Unknown,
			`func f() int { return join(&T{}, &T{}).f }`: NonNil,
			`func f() int { var varargs [2]*T; if c { varargs[0] = &T{}; varargs[1] = &T{} }; return join(varargs[:]...).f }`: Unknown,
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
