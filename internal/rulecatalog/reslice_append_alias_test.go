package rulecatalog_test

import (
	"go/ast"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

const resliceAppendAliasInput = `package sample

import _ "unsafe"

var global []int

func packageVariable(i int) int {
	b := append(global[:i], 1)
	return len(global) + len(b)
}

//go:linkname nanotime runtime.nanotime
func nanotime() int64

func use(...int) {}

func define(a []int, i int) int {
	b := append(a[:i], 9)
	return a[i] + b[0]
}

func declaration(a []int, i int) []int {
	var b = append(a[1:i], 1, 2)
	_ = b
	return a
}

func assignment(a []int, i int) ([]int, int) {
	var b []int
	b = append(a[:i], a[i+1:]...)
	return b, a[0]
}

func array() int {
	var arr [4]int
	b := append(arr[:2], 7)
	return arr[2] + len(b)
}

func loop(a []int) {
	for i := range 3 {
		use(a[i])
		b := append(a[:i], 0)
		use(b...)
	}
}

func closure(a []int) func() int {
	b := append(a[:1], 5)
	use(b...)
	return func() int { return a[1] }
}

func elementWrite(a []int) []int {
	b := append(a[:1], 5)
	a[1] = 0
	return b
}

func sameVariable(a []int, i int) []int {
	a = append(a[:i], a[i+1:]...)
	return a
}

func omittedHigh(a []int, i int) int {
	b := append(a[i:], 1)
	return len(a) + len(b)
}

func lengthHigh(a []int) int {
	b := append(a[:len(a)], 1)
	return len(a) + len(b)
}

func fullSlice(a []int, i int) int {
	b := append(a[:i:i], 1)
	return len(a) + len(b)
}

func noValues(a []int, i int) int {
	b := append(a[:i])
	return len(a) + len(b)
}

func lengthOnly(a []int, i int) int {
	b := append(a[:i], 1)
	return len(a) + cap(a) + len(b)
}

func notReadAfter(a []int, i int) []int {
	b := append(a[:i], 1)
	return b
}

func overwrittenAfter(a []int, i int) []int {
	b := append(a[:i], 1)
	a = nil
	return b
}

func shadowed(a []int, i int) []int {
	b := append(a[:i], 1)
	{
		a := []int{1}
		use(a...)
	}
	return b
}

func blank(a []int, i int) int {
	_ = append(a[:i], 1)
	return len(a)
}

func readBefore(a []int, i int) []int {
	use(a...)
	b := append(a[:i], 1)
	return b
}

func otherCall(a []int, i int) int {
	b := append(clone(a)[:i], 1)
	return len(a) + len(b)
}

func clone(a []int) []int { return a }

var packageLevel = func(a []int) int {
	b := append(a[:1], 1)
	return len(a) + len(b)
}
`

func TestResliceAppendAliasReportsLaterReadsOfTheBase(t *testing.T) {
	t.Parallel()

	result := runRulesOnSource(t, resliceAppendAliasInput, "reslice-append-alias")
	assertRuleRanges(
		t,
		resliceAppendAliasInput,
		result,
		"reslice-append-alias",
		"reslice-append-alias",
		[]string{
			"append(a[:i], 9)",
			"append(a[1:i], 1, 2)",
			"append(a[:i], a[i+1:]...)",
			"append(arr[:2], 7)",
			"append(a[:i], 0)",
			"append(a[:1], 5)",
			"append(a[:1], 5)",
		},
	)
	related := []string{
		"a[i] + b[0]",
		"a\n}\n\nfunc assignment",
		"a[0]\n}",
		"arr[2]",
		"a[i])\n\t\tb :=",
		"a[1] }",
		"a[1] = 0",
	}
	for index, diagnostic := range result.Files[0].Diagnostics {
		name := "a"
		if index == 3 {
			name = "arr"
		}
		start := strings.Index(resliceAppendAliasInput, related[index])
		if strings.Count(resliceAppendAliasInput, related[index]) != 1 ||
			!strings.HasPrefix(
				diagnostic.Message,
				"append writes into the backing array of ",
			) ||
			len(diagnostic.Related) != 1 ||
			diagnostic.Related[0].Label != "still used here" ||
			diagnostic.Related[0].Range.Start != start ||
			diagnostic.Related[0].Range.End != start + len(name) {
			t.Fatalf("reslice-append-alias diagnostic[%d] = %#v", index, diagnostic)
		}
	}
	if got := result.Files[0].Diagnostics[3].Message;
		got != "append writes into the backing array of arr, which is still used" {
		t.Fatalf("reslice-append-alias message = %q", got)
	}
}

func TestResliceAppendAliasRejectsUnexpectedInput(t *testing.T) {
	t.Parallel()

	rule := rules.NewResliceAppendAliasRule().(rules.TypesRule)
	if _, err := rule.RunTypes(nil, &ast.FuncDecl{}); err == nil {
		t.Fatal("reslice-append-alias accepted a missing context")
	}
}
