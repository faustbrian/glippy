package rulecatalog_test

import (
	"go/ast"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

const inclusiveLengthLoopInput = `package sample

import (
	"fmt"
	"os"
	"runtime"
	"testing"
)

type holder struct{ items []int }

func sum(values []int) int {
	total := 0
	for i := 0; i <= len(values); i++ {
		total += values[i]
	}
	return total
}

func write(values []int) {
	for i := 1; i <= len(values); i += 1 {
		fmt.Println(i)
		values[i] = 0
	}
}

func text(word string) {
	for i := 0; len(word) >= i; i++ {
		fmt.Println(word[i])
	}
}

func field(h holder) {
	var i int
	for i = 0; i <= len(h.items); i++ {
		if h.items[i] > 0 {
		}
	}
}

func array(values [4]int) {
	for i := 0; i <= len(values); i++ {
		_ = values[i]
	}
}

func breakFirst(values []int) {
	for i := 0; i <= len(values); i++ {
		if i == len(values) {
			break
		}
		_ = values[i]
	}
}

func continueFirst(values []int) {
	for i := 0; i <= len(values); i++ {
		if i == len(values) {
			continue
		}
		_ = values[i]
	}
}

func returnFirst(values []int) {
	for i := 0; i <= len(values); i++ {
		if i == len(values) {
			return
		}
		_ = values[i]
	}
}

func exitFirst(values []int) {
	for i := 0; i <= len(values); i++ {
		if i == len(values) {
			os.Exit(1)
		}
		_ = values[i]
	}
}

func panicFirst(values []int) {
	for i := 0; i <= len(values); i++ {
		if i == len(values) {
			panic("end")
		}
		_ = values[i]
	}
}

func guarded(values []int) {
	for i := 0; i <= len(values); i++ {
		if i < len(values) {
			_ = values[i]
		}
		_ = i < len(values) && values[i] > 0
	}
}

func strict(values []int) {
	for i := 0; i < len(values); i++ {
		_ = values[i]
	}
	for i := 0; i <= len(values)-1; i++ {
		_ = values[i]
	}
}

func slicing(values []int) {
	for i := 0; i <= len(values); i++ {
		_ = values[i:]
		_ = values[:i]
	}
}

func otherIndex(values, others []int) {
	for i := 0; i <= len(values); i++ {
		_ = others[i]
		_ = values[i-1]
	}
}

func changedIndex(values []int) {
	for i := 0; i <= len(values); i++ {
		i++
		_ = values[i]
	}
	for i := 0; i <= len(values); i++ {
		values = append(values, 0)
		_ = values[i]
	}
}

func stepped(values []int) {
	for i := 0; i <= len(values); i += 2 {
		_ = values[i]
	}
	for i := len(values); i >= 0; i-- {
		_ = values[i]
	}
}

func closure(values []int) {
	for i := 0; i <= len(values); i++ {
		show := func() { _ = values[i] }
		_ = show
	}
}

func mapped(values map[int]int) {
	for i := 0; i <= len(values); i++ {
		_ = values[i]
	}
}

func called(next func() []int) {
	for i := 0; i <= len(next()); i++ {
		_ = next()[i]
	}
}

func shapes(values []int, ok bool, grid [][]int) {
	var i int
	for ; i <= len(values); i++ {
		_ = values[i]
	}
	for grid[0][0] = 0; grid[0][0] <= len(values); grid[0][0]++ {
	}
	for f := 0.0; f <= 1; f++ {
	}
	for i := 0; ok; i++ {
		_ = values[i]
	}
	for i := 0; i <= len(values); i++ {
		pointer := &i
		_ = pointer
		_ = values[i]
	}
	for i := 0; i <= len(values); i++ {
		for i = range values {
		}
		_ = values[i]
	}
}

func headers(rows, other []int) {
	for i := 0; i <= len(rows); i++ {
		for j := 0; j < 1; j++ {
		}
		for range other {
		}
		switch {
		}
		switch any(other).(type) {
		}
		select {
		default:
		}
	loop:
		for k := rows[i]; k < 0; k++ {
			break loop
		}
	}
}
func gotoFirst(values []int) {
	for i := 0; i <= len(values); i++ {
		if i == len(values) {
			goto done
		}
		_ = values[i]
	}
done:
	return
}

func testingFirst(t *testing.T, values []int) {
	for i := 0; i <= len(values); i++ {
		if i == len(values) {
			t.FailNow()
		}
		_ = values[i]
	}
	for i := 0; i <= len(values); i++ {
		if i == len(values) {
			t.SkipNow()
		}
		_ = values[i]
	}
	for i := 0; i <= len(values); i++ {
		if i == len(values) {
			t.Skip("end")
		}
		_ = values[i]
	}
	for i := 0; i <= len(values); i++ {
		if i == len(values) {
			t.Skipf("end %d", i)
		}
		_ = values[i]
	}
}

func goexitFirst(values []int) {
	for i := 0; i <= len(values); i++ {
		if i == len(values) {
			runtime.Goexit()
		}
		_ = values[i]
	}
}
`

func TestInclusiveLengthLoopReportsFinalIterationIndex(t *testing.T) {
	t.Parallel()

	result := runOnePedanticRule(t, "inclusive-length-loop", inclusiveLengthLoopInput)
	assertRuleRanges(
		t,
		inclusiveLengthLoopInput,
		result,
		"inclusive-length-loop",
		"inclusive-length-loop",
		[]string{"values[i]", "values[i]", "word[i]", "h.items[i]", "values[i]", "rows[i]"},
	)
	for _, diagnostic := range result.Files[0].Diagnostics {
		if len(diagnostic.Related) != 1 ||
			diagnostic.Related[0].Label != "the loop runs while i equals the length" ||
			len(diagnostic.Fixes) != 0 {
			t.Fatalf("inclusive-length-loop diagnostic = %#v", diagnostic)
		}
	}
	if got := result.Files[0].Diagnostics[0].Message;
		got != "values[i] is out of range on the last iteration, when i == len(values)" {
		t.Fatalf("message = %q", got)
	}
}

func TestInclusiveLengthLoopRejectsUnexpectedInput(t *testing.T) {
	t.Parallel()

	rule := rules.NewInclusiveLengthLoopRule().(rules.TypesRule)
	if _, err := rule.RunTypes(nil, &ast.ForStmt{}); err == nil {
		t.Fatal("inclusive-length-loop accepted a missing context")
	}
}
