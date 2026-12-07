package rulecatalog_test

import (
	"go/ast"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

const divisionByLengthInput = `package sample

import (
	"os"
	"strings"
)

type ring struct{ slots []int }

var shared []int

func average(values []int, total int) int {
	return total / len(values)
}

func slot(r *ring, n int) int {
	return r.slots[n % len(r.slots)]
}

func assign(names map[string]int, text string, n int) {
	n /= len(names)
	n %= len(text)
}

func global(n int) int {
	return n % (len(shared))
}

func closure(values []int) func(int) int {
	return func(n int) int { return n / len(values) }
}

func checked(values []int, total int) int {
	if len(values) == 0 {
		return 0
	}
	return total / len(values)
}

func positive(values []int, total int) int {
	if len(values) > 0 {
		return total / len(values)
	}
	return 0
}

func counted(values []int, total int) int {
	n := len(values)
	_ = n
	return total / len(values)
}

func ranged(values []int) int {
	total := 0
	for index := range values {
		total += index % len(values)
	}
	return total
}

func loop(values []int) {
	for i := 0; i < len(values); i++ {
		_ = i % len(values)
	}
}

func array(fixed [4]int, pointer *[3]int, n int) int {
	return n / len(fixed) + n % len(pointer) + n / len("text")
}

func floats(values []float64, total float64) float64 {
	return total / float64(len(values))
}

func channel(updates chan int, n int) int {
	return n / len(updates)
}

func call(next func() []int, n int) int {
	return n / len(next())
}

func other(values, others []int, n int) int {
	if len(others) == 0 {
		return 0
	}
	return n / len(values)
}

func multiply(values []int, n int) int {
	return n * len(values)
}

func plain(n, count int) int {
	return n / count
}

func named(name string, total int) int {
	if name == "" {
		return 0
	}
	return total % len(name)
}

func titled(title string, total int) int {
	if "" != title {
		return total % len(title)
	}
	return 0
}

func qualified(n int, builder *strings.Builder) int {
	return n / len(os.Args) + n / builder.Len()
}

func literal(n int) int {
	modes := []string{"a", "b"}
	var sizes = map[string]int{"a": 1}
	return n % len(modes) + n % len(sizes)
}

func emptied(n int, more []string) int {
	kinds := []string{"a"}
	kinds = more
	empty := []string{}
	taken := []string{"a"}
	_ = &taken
	listed := []string{"a"}
	for _, listed = range [][]string{} {
	}
	return n % len(kinds) + n % len(empty) + n % len(taken) + n % len(listed)
}

func rangeDelete(counts map[string]int, n int) int {
	for key := range counts {
		delete(counts, key)
		n += n % len(counts)
	}
	return n
}

func rangeClear(items []int, n int) int {
	for range items {
		clear(items)
		n += n / len(items)
	}
	return n
}

func rangeAssign(rows []int, n int) int {
	for range rows {
		rows = rows[:0]
		n += n / len(rows)
	}
	return n
}

func deletedLiteral(n int) int {
	labels := map[string]int{"a": 1}
	delete(labels, "a")
	return n % len(labels)
}
`

func TestDivisionByLengthReportsUncheckedDivisors(t *testing.T) {
	t.Parallel()

	result := runOnePedanticRule(t, "division-by-length", divisionByLengthInput)
	assertRuleRanges(
		t,
		divisionByLengthInput,
		result,
		"division-by-length",
		"division-by-length",
		[]string{
			"total / len(values)",
			"n % len(r.slots)",
			"n /= len(names)",
			"n %= len(text)",
			"n % (len(shared))",
			"n / len(values)",
			"n / len(values)",
			"n / len(os.Args)",
			"n % len(sizes)",
			"n % len(kinds)",
			"n % len(empty)",
			"n % len(taken)",
			"n % len(listed)",
			"n % len(counts)",
			"n / len(items)",
			"n / len(rows)",
			"n % len(labels)",
		},
	)
	diagnostics := result.Files[0].Diagnostics
	if diagnostics[0].Message !=
		"total / len(values) panics with a division by zero when values is empty" ||
		diagnostics[2].Message !=
			"n /= len(names) panics with a division by zero when names is empty" ||
		len(diagnostics[0].Fixes) != 0 {
		t.Fatalf("division-by-length diagnostics = %#v", diagnostics)
	}
}

func TestDivisionByLengthRejectsUnexpectedInput(t *testing.T) {
	t.Parallel()

	rule := rules.NewDivisionByLengthRule().(rules.TypesRule)
	if _, err := rule.RunTypes(nil, &ast.FuncDecl{}); err == nil {
		t.Fatal("division-by-length accepted a missing context")
	}
}
