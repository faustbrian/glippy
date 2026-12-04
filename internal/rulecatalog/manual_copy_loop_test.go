package rulecatalog_test

import (
	"go/ast"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

const manualCopyLoopInput = `package sample

type holder struct {
	items []byte
	array [4]byte
}

type digest [4]byte

func slices(b1, b2 []byte, h holder, p *holder, grid [][]byte, values [][4]byte, pointers []*byte, other []*byte) {
	for i, v := range b1 {
		b2[i] = v
	}
	for i := range b1 {
		b2[i] = b1[i]
	}
	for i := 0; i < len(b1); i++ {
		b2[i] = b1[i]
	}
	for i := -0; i < len(b1); i++ {
		b2[i] = b1[i]
	}
	for i := range h.items {
		b2[i] = h.items[i]
	}
	for i := range grid[0] {
		b2[i] = grid[0][i]
	}
	for i, v := range b1 {
		p.items[i] = v
	}
	for i := range pointers {
		other[i] = pointers[i]
	}
	for i, v := range values[0] {
		b2[i] = v
	}
}

func arrays(b []byte, a4, b4 [4]byte, a8 [8]byte, d digest, h holder, p *holder, ap *[4]byte, cp *[4]byte, bp *[8]byte, m map[int][4]byte) {
	for i := range a4 {
		b4[i] = a4[i]
	}
	for i, v := range a4 {
		h.array[i] = v
	}
	for i := range a4 {
		a8[i] = a4[i]
	}
	for i := range a4 {
		d[i] = a4[i]
	}
	for i := range b {
		a4[i] = b[i]
	}
	for i := range a4 {
		b[i] = a4[i]
	}
	for i := range a4 {
		p.array[i] = a4[i]
	}
	for i := range ap {
		b4[i] = ap[i]
	}
	for i := range ap {
		bp[i] = ap[i]
	}
	for i := range ap {
		cp[i] = ap[i]
	}
	for i := range a8 {
		a4[i] = a8[i]
	}
	for i, v := range m[0] {
		b[i] = v
	}
	for i, v := range m[0] {
		a4[i] = v
	}
	for i := range a4 {
		b4[i] = a4[i] // keep
	}
	for i := range b {
		a4[i] = b[i] // keep
	}
	for i := range (*ap) {
		b4[i] = (*ap)[i]
	}
	for i, v := range *ap {
		b[i] = v
	}
	for i := 0; i < len(*ap); i++ {
		a8[i] = (*ap)[i]
	}
	var tmp [4]byte
	for i := range a4 {
		tmp[i] = a4[i]
	}
labeled:
	for i := range a4 {
		b4[i] = a4[i]
	}
again:
	for i := range b {
		a4[i] = b[i]
	}
	if len(b) > 100 {
		goto labeled
	}
	if len(b) > 200 {
		goto again
	}
	_ = d
}

func generic[T any](s, d []T, a, b [5]T, p *[5]T) {
	for i, v := range s {
		d[i] = v
	}
	for i := range a {
		b[i] = a[i]
	}
	for i := range p {
		b[i] = p[i]
	}
}
`

func TestManualCopyLoopReportsStaticcheckShapesWithFixes(t *testing.T) {
	t.Parallel()

	safe := func(header, text string) manualLoopCase {
		return manualLoopCase{
			header: header,
			fix: "replace-copy-loop",
			safety: rules.FixSafe,
			text: text,
		}
	}
	reviewed := func(header, text string) manualLoopCase {
		return manualLoopCase{
			header: header,
			fix: "replace-copy-loop-reviewed",
			safety: rules.FixSuggestion,
			text: text,
		}
	}
	want := []manualLoopCase{
		reviewed("for i, v := range b1 {", "copy(b2, b1)"),
		reviewed("for i := range b1 {", "copy(b2, b1)"),
		reviewed("for i := 0; i < len(b1); i++ {", "copy(b2, b1)"),
		reviewed("for i := -0; i < len(b1); i++ {", "copy(b2, b1)"),
		reviewed("for i := range h.items {", "copy(b2, h.items)"),
		reviewed("for i := range grid[0] {", "copy(b2, grid[0])"),
		reviewed("for i, v := range b1 {", "copy(p.items, b1)"),
		reviewed("for i := range pointers {", "copy(other, pointers)"),
		reviewed("for i, v := range values[0] {", "copy(b2, values[0][:])"),
		safe("for i := range a4 {", "copy(b4[:], a4[:])"),
		safe("for i, v := range a4 {", "h.array = a4"),
		safe("for i := range a4 {", "copy(a8[:], a4[:])"),
		safe("for i := range a4 {", "copy(d[:], a4[:])"),
		reviewed("for i := range b {", "copy(a4[:], b)"),
		reviewed("for i := range a4 {", "copy(b, a4[:])"),
		reviewed("for i := range a4 {", "p.array = a4"),
		reviewed("for i := range ap {", "copy(b4[:], ap[:])"),
		reviewed("for i := range ap {", "copy(bp[:], ap[:])"),
		reviewed("for i := range ap {", "*cp = *ap"),
		{header: "for i := range a8 {"},
		{header: "for i, v := range m[0] {"},
		{header: "for i, v := range m[0] {"},
		{header: "for i := range a4 {", fix: "replace-copy-loop", withheld: true},
		{header: "for i := range b {", fix: "replace-copy-loop-reviewed", withheld: true},
		reviewed("for i := range (*ap) {", "copy(b4[:], (*ap)[:])"),
		reviewed("for i, v := range *ap {", "copy(b, (*ap)[:])"),
		reviewed("for i := 0; i < len(*ap); i++ {", "copy(a8[:], (*ap)[:])"),
		safe("for i := range a4 {", "copy(tmp[:], a4[:])"),
		{header: "for i := range a4 {"},
		{header: "for i := range b {"},
		reviewed("for i, v := range s {", "copy(d, s)"),
		safe("for i := range a {", "copy(b[:], a[:])"),
		reviewed("for i := range p {", "copy(b[:], p[:])"),
	}
	result := checkManualLoopDiagnostics(t, "manual-copy-loop", manualCopyLoopInput, want)

	safeOnly, applied := applyManualLoopFixes(t, result, false)
	if applied != 6 {
		t.Fatalf("manual-copy-loop applied %d safe fixes\n%s", applied, safeOnly)
	}
	requireManualLoopCompiles(t, "manual-copy-loop", safeOnly, len(want) - 6)
	all, applied := applyManualLoopFixes(t, result, true)
	if applied != 26 {
		t.Fatalf("manual-copy-loop applied %d fixes\n%s", applied, all)
	}
	requireManualLoopCompiles(t, "manual-copy-loop", all, len(want) - 26)
}

func TestManualCopyLoopReportsArrayAssignmentWithoutFixWhenCopyIsShadowed(t *testing.T) {
	t.Parallel()

	input := `package sample

type pair struct {
	array [2]int
}

func run(a, b [2]int, p pair) {
	copy := 0
	_ = copy
	for i := range a {
		b[i] = a[i]
	}
	for i := range a {
		p.array[i] = a[i]
	}
}
`
	checkManualLoopDiagnostics(
		t,
		"manual-copy-loop",
		input,
		[]manualLoopCase{
			{header: "for i := range a {"},
			{
				header: "for i := range a {",
				fix: "replace-copy-loop",
				safety: rules.FixSafe,
				text: "p.array = a",
			},
		},
	)
}

func TestManualCopyLoopIgnoresNearMisses(t *testing.T) {
	t.Parallel()

	input := `package sample

type lengther struct{}

func (lengther) Len() int { return 0 }

func (lengther) Of([]byte) int { return 0 }

func source() []byte { return nil }

func nearMisses(src, dst, other []byte, grid [][]byte, wide []any, narrow [][4]byte, m map[int]byte, s string, runes []rune, i, j int, v byte, l lengther) {
	for i, v = range src {
		dst[i] = v
	}
	for range src {
		dst[0] = 0
	}
	for i, v := range src {
		dst[i] = v
		dst[i] = v
	}
	for i, v := range src {
		dst[0] = v + byte(i)
	}
	for i, v := range src {
		dst[i] = src[i] + v*0
	}
	for i, _ := range src {
		dst[i] = 0
	}
	for i := range src {
		dst[i] = other[i]
	}
	for i := range src {
		dst[i] = src[0]
	}
	for i := range src[1:] {
		dst[i] = src[1:][i]
	}
	for ; j < len(src); j++ {
		dst[j] = src[j]
	}
	for k := 1; k < len(src); k++ {
		dst[k] = src[k]
	}
	for k := ^0; k < len(src); k++ {
		dst[k] = src[k]
	}
	for k := i; k < len(src); k++ {
		dst[k] = src[k]
	}
	for k := 0; k <= len(src); k++ {
		dst[k] = src[k]
	}
	for k := 0; j < len(src); k++ {
		dst[k] = src[k]
	}
	for k := 0; k < len(src); k += 1 {
		dst[k] = src[k]
	}
	for k := 0; k < len(src); j++ {
		dst[k] = src[k]
	}
	for k := 0; k < j; k++ {
		dst[k] = src[k]
	}
	for k := 0; k < l.Len(); k++ {
		dst[k] = src[k]
	}
	for k := 0; k < len(src); k++ {
		_ = k
	}
	for k := 0; k < len(src); k++ {
		dst[k]++
	}
	for k := 0; k < l.Of(src); k++ {
		dst[k] = src[k]
	}
	for k := 0; k < len(src); k++ {
		dst[0] = src[k]
	}
	for k := 0; k < len(src); k++ {
		dst[k] = other[k]
	}
	for i := range source() {
		dst[i] = source()[i]
	}
	for i, v := range src {
		grid[i][i] = v
	}
	for i, v := range src {
		grid[v][i] = v
	}
	for i := range narrow {
		wide[i] = narrow[i]
	}
	for i, v := range src {
		m[i] = v
	}
	for i, v := range s {
		runes[i] = v
	}
	len := func([]byte) int { return 0 }
	for k := 0; k < len(src); k++ {
		dst[k] = src[k]
	}
}

func shadowed(src, dst []byte) {
	copy := func() {}
	_ = copy
	for i, v := range src {
		dst[i] = v
	}
}
`
	checkManualLoopDiagnostics(t, "manual-copy-loop", input, nil)
}

func TestManualCopyLoopSafeAndReviewedFixesKeepBehavior(t *testing.T) {
	t.Parallel()

	program := `package main

import "fmt"

type pair struct {
	left [3]int
	right [3]int
}

func main() {
	src := []int{1, 2, 3}
	dst := make([]int, 4)
	for i, v := range src {
		dst[i] = v
	}
	var a, b [3]int
	a = [3]int{4, 5, 6}
	for i := range a {
		b[i] = a[i]
	}
	var wide [5]int
	for i := 0; i < len(a); i++ {
		wide[i] = a[i]
	}
	var p pair
	p.left = [3]int{7, 8, 9}
	for i, v := range p.left {
		p.right[i] = v
	}
	fmt.Println(dst, b, wide, p)
}
`
	requireManualLoopKeepsBehavior(t, "manual-copy-loop", program, 4)
}

func TestManualCopyLoopHonorsSuppressionsGeneratedFilesAndTypeErrors(t *testing.T) {
	t.Parallel()

	requireManualLoopPolicy(
		t,
		"manual-copy-loop",
		"\tfor i, v := range x {\n\t\ty[i] = v\n\t}\n",
	)
}

func TestManualCopyLoopMetadata(t *testing.T) {
	t.Parallel()

	requireManualLoopMetadata(
		t,
		"manual-copy-loop",
		[]rules.NodeKind{rules.NodeRangeStmt, rules.NodeForStmt},
		[]rules.FixMetadata{
			{Name: "replace-copy-loop", Safety: rules.FixSafe},
			{Name: "replace-copy-loop-reviewed", Safety: rules.FixSuggestion},
		},
	)
}

func TestManualCopyLoopRejectsMissingContextAndForeignPositions(t *testing.T) {
	t.Parallel()

	requireManualLoopRuleErrors(
		t,
		rules.NewManualCopyLoopRule().(rules.TypesRule),
		&ast.RangeStmt{},
		"package sample\n\nfunc run(src, dst []byte) {\n\tfor i, v := range src {\n\t\tdst[i] = v\n\t}\n}\n",
	)
}

func BenchmarkManualCopyLoopPackageAnalysis(b *testing.B) {
	benchmarkPedanticExpressionRule(
		b,
		"manual-copy-loop",
		"package sample\nfunc run(src, dst []byte) {\n\tfor i, v := range src {\n\t\tdst[i] = v\n\t}\n}\n",
	)
}
