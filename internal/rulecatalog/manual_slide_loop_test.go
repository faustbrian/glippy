package rulecatalog_test

import (
	"go/ast"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

func TestManualSlideLoopReportsStaticcheckShapeWithSuggestions(t *testing.T) {
	t.Parallel()

	input := `package sample

type buffer []byte

const negative = -1

func run(bs []int, data buffer, n, offset int) {
	for i := 0; i < n; i++ {
		bs[i] = bs[offset+i]
	}
	for i := 0; i < (n); i++ {
		data[i] = data[(offset + i)]
	}
	var i int
	for i = 0; i < n; i++ {
		bs[i] = bs[offset+i]
	}
	for i += 0; i < n; i++ {
		bs[i] = bs[offset+i]
	}
	for j := 0; j < negative; j++ {
		bs[j] = bs[offset+j]
	}
	for j := 0; j < n; j++ {
		bs[j] = bs[negative+j]
	}
	for j := 0; j < n; j++ {
		bs[j] = bs[offset+j] // keep
	}
labeled:
	for j := 0; j < n; j++ {
		bs[j] = bs[offset+j]
	}
	if n > 100 {
		goto labeled
	}
}

func generic[T ~[]int](bs T, n, offset int) {
	for i := 0; i < n; i++ {
		bs[i] = bs[offset+i]
	}
}

func shadowed(bs []int, n, offset int) {
	copy := 0
	_ = copy
	for i := 0; i < n; i++ {
		bs[i] = bs[offset+i]
	}
}
`
	reviewed := func(header, text string) manualLoopCase {
		return manualLoopCase{
			header: header,
			fix: "replace-slide-loop",
			safety: rules.FixSuggestion,
			text: text,
		}
	}
	want := []manualLoopCase{
		reviewed("for i := 0; i < n; i++ {", "copy(bs[:n], bs[offset:])"),
		reviewed("for i := 0; i < (n); i++ {", "copy(data[:n], data[offset:])"),
		{header: "for i = 0; i < n; i++ {"},
		{header: "for i += 0; i < n; i++ {"},
		{header: "for j := 0; j < negative; j++ {"},
		{header: "for j := 0; j < n; j++ {"},
		{header: "for j := 0; j < n; j++ {", fix: "replace-slide-loop", withheld: true},
		{header: "for j := 0; j < n; j++ {"},
		reviewed("for i := 0; i < n; i++ {", "copy(bs[:n], bs[offset:])"),
		{header: "for i := 0; i < n; i++ {"},
	}
	result := checkManualLoopDiagnostics(t, "manual-slide-loop", input, want)

	if safeOnly, applied := applyManualLoopFixes(t, result, false); applied != 0 {
		t.Fatalf("manual-slide-loop applied %d safe fixes\n%s", applied, safeOnly)
	}
	all, applied := applyManualLoopFixes(t, result, true)
	if applied != 3 {
		t.Fatalf("manual-slide-loop applied %d fixes\n%s", applied, all)
	}
	requireManualLoopCompiles(t, "manual-slide-loop", all, len(want) - 3)
}

func TestManualSlideLoopIgnoresNearMisses(t *testing.T) {
	t.Parallel()

	input := `package sample

type state struct {
	i int
	bs []int
}

func run[T ~[]int | ~[8]int](bs, other []int, arr [8]int, mixed T, s state, n, offset, i, j int) {
	for i := 1; i < n; i++ {
		bs[i] = bs[offset+i]
	}
	for ; i < n; i++ {
		bs[i] = bs[offset+i]
	}
	for s.i = 0; s.i < n; s.i++ {
		bs[s.i] = bs[offset+s.i]
	}
	for i := 0; i <= n; i++ {
		bs[i] = bs[offset+i]
	}
	for i := 0; i < len(bs); i++ {
		bs[i] = bs[offset+i]
	}
	for i := 0; i < i; i++ {
		bs[i] = bs[offset+i]
	}
	for i := 0; i < n; i++ {
		bs[i] = bs[offset+i]
		bs[i] = bs[offset+i]
	}
	for i := 0; i < n; i++ {
		bs[0] = bs[offset+i]
	}
	for i := 0; i < n; i++ {
		s.bs[i] = s.bs[offset+i]
	}
	for i := 0; i < n; i++ {
		bs[i] = 0
	}
	for i := 0; i < n; i++ {
		bs[i] = other[offset+i]
	}
	for i := 0; i < n; i++ {
		bs[i] = s.bs[offset+i]
	}
	for i := 0; i < n; i++ {
		bs[i] = bs[i]
	}
	for i := 0; i < n; i++ {
		bs[i] = bs[1+i]
	}
	for i := 0; i < n; i++ {
		bs[i] = bs[i+i]
	}
	for i := 0; i < n; i++ {
		bs[i] = bs[i+offset]
	}
	for i := 0; i < n; i++ {
		bs[i] = bs[offset+j]
	}
	for i := 0; i < n; i++ {
		bs[i] = bs[offset-i]
	}
	for i := 0; i < n; i++ {
		arr[i] = arr[offset+i]
	}
	for i := 0; i < n; i++ {
		mixed[i] = mixed[offset+i]
	}
}
`
	checkManualLoopDiagnostics(t, "manual-slide-loop", input, nil)
}

func TestManualSlideLoopSuggestionKeepsBehaviorWithinBounds(t *testing.T) {
	t.Parallel()

	program := `package main

import "fmt"

func main() {
	bs := []int{1, 2, 3, 4, 5, 6}
	n, offset := 3, 2
	for i := 0; i < n; i++ {
		bs[i] = bs[offset+i]
	}
	none := 0
	for i := 0; i < none; i++ {
		bs[i] = bs[offset+i]
	}
	fmt.Println(bs)
}
`
	requireManualLoopKeepsBehavior(t, "manual-slide-loop", program, 2)
}

func TestManualSlideLoopHonorsSuppressionsGeneratedFilesAndTypeErrors(t *testing.T) {
	t.Parallel()

	requireManualLoopPolicy(
		t,
		"manual-slide-loop",
		"\tfor i := 0; i < n; i++ {\n\t\tbs[i] = bs[offset+i]\n\t}\n",
	)
}

func TestManualSlideLoopMetadata(t *testing.T) {
	t.Parallel()

	requireManualLoopMetadata(
		t,
		"manual-slide-loop",
		[]rules.NodeKind{rules.NodeForStmt},
		[]rules.FixMetadata{{Name: "replace-slide-loop", Safety: rules.FixSuggestion}},
	)
}

func TestManualSlideLoopRejectsMissingContextAndForeignPositions(t *testing.T) {
	t.Parallel()

	requireManualLoopRuleErrors(
		t,
		rules.NewManualSlideLoopRule().(rules.TypesRule),
		&ast.ForStmt{},
		"package sample\n\nfunc run(bs []int, n, offset int) {\n\tfor i := 0; i < n; i++ {\n\t\tbs[i] = bs[offset+i]\n\t}\n}\n",
	)
}

func BenchmarkManualSlideLoopPackageAnalysis(b *testing.B) {
	benchmarkPedanticExpressionRule(
		b,
		"manual-slide-loop",
		"package sample\nfunc run(bs []int, n, offset int) {\n\tfor i := 0; i < n; i++ {\n\t\tbs[i] = bs[offset+i]\n\t}\n}\n",
	)
}
