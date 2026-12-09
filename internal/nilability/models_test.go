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
// in docs/research/nilability-divergences.md. Functions named silent* must
// produce no sink, and functions named reported* at least one.
func TestDivergences(t *testing.T) {
	entries, err := os.ReadDir("testdata")
	if err != nil {
		t.Fatal(err)
	}
	resolver := testResolver{
		"join": {
			Results: []Result{{State: ResultFromParams, Params: 0b10, Floor: NonNil}},
			Params: []Param{{}},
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
