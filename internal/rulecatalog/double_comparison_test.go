package rulecatalog_test

import (
	"go/ast"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

// doubleComparisonInput adapts clippy's double_comparisons fixture to Go and
// adds operand orders, float operands and near misses.
const doubleComparisonInput = `package sample

func next() int {
	return 0
}

func fn(ok bool, a, b int, s, t string, f, g float64, values []int) {
	_ = a == b || a < b
	_ = a < b || a == b
	_ = a == b || a > b
	_ = a > b || a == b
	_ = a <= b && a >= b
	_ = a >= b && a <= b
	_ = a < b || a > b
	_ = a == b || b > a
	_ = b == a || a < b
	_ = s == t || s < t
	_ = f == g || f < g
	_ = f <= g && f >= g
	_ = values[0] == b || values[0] < b
	_ = a <= b && b <= a
	_ = a >= b && b >= a
	_ = a == b || /* or less */ a < b

	_ = f < g || f > g
	_ = a == b || a <= b
	_ = a <= b || a >= b
	_ = a == b && a < b
	_ = a == b || a < 1
	_ = next() == b || next() < b
	_ = a != b || a < b
	_ = ok || a < b
	_ = a < b || ok
	_ = a == b || b == a
}
`

const doubleComparisonFixed = `package sample

func next() int {
	return 0
}

func fn(ok bool, a, b int, s, t string, f, g float64, values []int) {
	_ = a <= b
	_ = a <= b
	_ = a >= b
	_ = a >= b
	_ = a == b
	_ = a == b
	_ = a != b
	_ = b >= a
	_ = a <= b
	_ = s <= t
	_ = f <= g
	_ = f == g
	_ = values[0] <= b
	_ = a == b
	_ = a == b
	_ = a == b || /* or less */ a < b

	_ = f < g || f > g
	_ = a == b || a <= b
	_ = a <= b || a >= b
	_ = a == b && a < b
	_ = a == b || a < 1
	_ = next() == b || next() < b
	_ = a != b || a < b
	_ = ok || a < b
	_ = a < b || ok
	_ = a == b || b == a
}
`

func TestDoubleComparisonReportsMergeableComparisons(t *testing.T) {
	t.Parallel()

	result := runOnePedanticRule(t, "double-comparison", doubleComparisonInput)
	want := []string{
		"a == b || a < b",
		"a < b || a == b",
		"a == b || a > b",
		"a > b || a == b",
		"a <= b && a >= b",
		"a >= b && a <= b",
		"a < b || a > b",
		"a == b || b > a",
		"b == a || a < b",
		"s == t || s < t",
		"f == g || f < g",
		"f <= g && f >= g",
		"values[0] == b || values[0] < b",
		"a <= b && b <= a",
		"a >= b && b >= a",
		"a == b || /* or less */ a < b",
	}
	assertRuleRanges(
		t,
		doubleComparisonInput,
		result,
		"double-comparison",
		"double-comparison",
		want,
	)
	merged := []string{
		"<=",
		"<=",
		">=",
		">=",
		"==",
		"==",
		"!=",
		">=",
		"<=",
		"<=",
		"<=",
		"==",
		"<=",
		"==",
		"==",
		"<=",
	}
	for index, diagnostic := range result.Files[0].Diagnostics {
		commented := index == len(want) - 1
		if diagnostic.Message !=
			"these two comparisons are one " + merged[index] + " comparison" ||
			len(diagnostic.Fixes) == 1 == commented ||
			!commented &&
				(diagnostic.Fixes[0].Name != "merge-comparisons" ||
					diagnostic.Fixes[0].Safety != rules.FixSafe) {
			t.Fatalf("double-comparison diagnostic[%d] = %#v", index, diagnostic)
		}
	}
	if applied := applyAllSafeFixes(t, result); applied != doubleComparisonFixed {
		t.Fatalf("fixed source =\n%s", applied)
	}
}

func TestDoubleComparisonRejectsUnexpectedInput(t *testing.T) {
	t.Parallel()

	rule := rules.NewDoubleComparisonRule().(rules.TypesRule)
	if _, err := rule.RunTypes(nil, &ast.BinaryExpr{}); err == nil {
		t.Fatal("double-comparison accepted a missing context")
	}
}
