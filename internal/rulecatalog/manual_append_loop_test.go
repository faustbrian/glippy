package rulecatalog_test

import (
	"go/ast"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

func TestManualAppendLoopReportsStaticcheckShapesWithSuggestions(t *testing.T) {
	t.Parallel()

	input := `package sample

type bag struct {
	items []int
}

type outer struct {
	bag
}

func values() []int { return nil }

func run(a, b []int, s bag, o outer, p *bag, m map[string][]int, k string, grid [][]int) {
	for _, v := range a {
		b = append(b, v)
	}
	for i := range a {
		b = append(b, a[i])
	}
	for i := range a {
		v := a[i]
		b = append(b, v)
	}
	for _, v := range a {
		s.items = append(s.items, v)
	}
	for i := range s.items {
		o.items = append(o.items, s.items[i])
	}
	for _, v := range values() {
		b = append(b, v)
	}
	for _, v := range a {
		p.items = append(p.items, v)
	}
	for _, v := range a {
		(*p).items = append((*p).items, v)
	}
	for _, v := range a {
		m[k] = append(m[k], v)
	}
	for _, v := range a {
		grid[0] = append(grid[0], v)
	}
	var v int
	for _, v = range a {
		b = append(b, v)
	}
	for _, v := range a {
		b = append(b, v) // keep
	}
labeled:
	for _, v := range a {
		b = append(b, v)
	}
	if len(a) > 100 {
		goto labeled
	}
	_ = v
}
`
	reviewed := func(header, text string) manualLoopCase {
		return manualLoopCase{
			header: header,
			fix: "replace-append-loop",
			safety: rules.FixSuggestion,
			text: text,
		}
	}
	want := []manualLoopCase{
		reviewed("for _, v := range a {", "b = append(b, a...)"),
		reviewed("for i := range a {", "b = append(b, a...)"),
		reviewed("for i := range a {", "b = append(b, a...)"),
		reviewed("for _, v := range a {", "s.items = append(s.items, a...)"),
		reviewed("for i := range s.items {", "o.items = append(o.items, s.items...)"),
		{header: "for _, v := range values() {"},
		{header: "for _, v := range a {"},
		{header: "for _, v := range a {"},
		{header: "for _, v := range a {"},
		{header: "for _, v := range a {"},
		{header: "for _, v = range a {"},
		{header: "for _, v := range a {", fix: "replace-append-loop", withheld: true},
		{header: "for _, v := range a {"},
	}
	result := checkManualLoopDiagnostics(t, "manual-append-loop", input, want)

	if safeOnly, applied := applyManualLoopFixes(t, result, false); applied != 0 {
		t.Fatalf("manual-append-loop applied %d safe fixes\n%s", applied, safeOnly)
	}
	all, applied := applyManualLoopFixes(t, result, true)
	if applied != 5 {
		t.Fatalf("manual-append-loop applied %d fixes\n%s", applied, all)
	}
	requireManualLoopCompiles(t, "manual-append-loop", all, len(want) - 5)
}

func TestManualAppendLoopIgnoresNearMisses(t *testing.T) {
	t.Parallel()

	input := `package sample

type T struct {
	F string
}

type adder struct{}

func (adder) add(values []int, value int) []int { return values }

func values() []int { return nil }

func use(int) {}

func run(a, b, c []int, ints []int, anys []any, t []T, m2 map[string][]T, grid [][]int, nested [][]int, m map[string]int, x int, ad adder) {
	for _, v := range ints {
		anys = append(anys, v)
	}
	for _, v := range a {
		b = append(c, v)
	}
	for _, v := range a {
		b = append(b, v+1)
	}
	for _, tt := range t {
		m2[tt.F] = append(m2[tt.F], tt)
	}
	for i := range a {
		grid[i] = append(grid[i], a[i])
	}
	for i := range values() {
		b = append(b, values()[i])
	}
	bar := func() map[int][]int { return nil }
	for i := range a {
		bar()[0] = append(bar()[0], a[i])
	}
	for _, v := range m {
		c = append(c, v)
	}
	for _ = range a {
		b = append(b, 0)
	}
	for _, v := range a {
		b = append(b, v)
		b = append(b, v)
	}
	for _, v := range a {
		use(v)
	}
	for i, v := range a {
		b = append(b, a[i]+v)
	}
	for range a {
		b = append(b, 1)
	}
	for i := range a {
		use(a[i])
	}
	for i := range a {
		b = append(b, i)
	}
	for i := range a {
		b = append(b, c[i])
	}
	for i := range a {
		x = a[i]
		b = append(b, x)
	}
	for i := range a {
		v := c[i]
		b = append(b, v)
	}
	for i := range a {
		v := a[i]
		use(v)
	}
	for i := range a {
		v := a[i]
		b = append(b, x+v)
	}
	for i := range a {
		v := a[i]
		use(v)
		b = append(b, v)
	}
	for _, v := range nested {
		b = append(b, v...)
	}
	for _, v := range a {
		b = ad.add(b, v)
	}
	for i := range a[1:] {
		b = append(b, a[1:][i])
	}
}
`
	checkManualLoopDiagnostics(t, "manual-append-loop", input, nil)
}

func TestManualAppendLoopSuggestionKeepsBehaviorForDistinctSlices(t *testing.T) {
	t.Parallel()

	program := `package main

import "fmt"

type bag struct {
	items []string
}

func main() {
	names := []string{"a"}
	extra := []string{"b", "c"}
	for _, name := range extra {
		names = append(names, name)
	}
	var none []string
	for i := range none {
		names = append(names, none[i])
	}
	var b bag
	for i := range names {
		item := names[i]
		b.items = append(b.items, item)
	}
	fmt.Println(names, len(names), b.items, len(b.items))
}
`
	requireManualLoopKeepsBehavior(t, "manual-append-loop", program, 3)
}

func TestManualAppendLoopHonorsSuppressionsGeneratedFilesAndTypeErrors(t *testing.T) {
	t.Parallel()

	requireManualLoopPolicy(
		t,
		"manual-append-loop",
		"\tfor _, v := range x {\n\t\ty = append(y, v)\n\t}\n",
	)
}

func TestManualAppendLoopMetadata(t *testing.T) {
	t.Parallel()

	requireManualLoopMetadata(
		t,
		"manual-append-loop",
		[]rules.NodeKind{rules.NodeRangeStmt},
		[]rules.FixMetadata{{Name: "replace-append-loop", Safety: rules.FixSuggestion}},
	)
}

func TestManualAppendLoopRejectsMissingContextAndForeignPositions(t *testing.T) {
	t.Parallel()

	requireManualLoopRuleErrors(
		t,
		rules.NewManualAppendLoopRule().(rules.TypesRule),
		&ast.RangeStmt{},
		"package sample\n\nfunc run(x, y []int) {\n\tfor _, v := range x {\n\t\ty = append(y, v)\n\t}\n}\n",
	)
}

func BenchmarkManualAppendLoopPackageAnalysis(b *testing.B) {
	benchmarkPedanticExpressionRule(
		b,
		"manual-append-loop",
		"package sample\nfunc run(x, y []int) []int {\n\tfor _, v := range x {\n\t\ty = append(y, v)\n\t}\n\treturn y\n}\n",
	)
}
