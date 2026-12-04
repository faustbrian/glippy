package rulecatalog_test

import (
	"go/ast"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

const ifReturnConditionPositives = `package sample

type flag bool

type holder struct{ count func() int }

func fn() bool { return true }

func ch() <-chan bool { return nil }

func ptr() *bool { return new(bool) }

func plain(x bool) bool {
	if x {
		return true
	}
	return false
}

func call() bool {
	if fn() {
		return false
	}
	return true
}

func equal(a, b int) bool {
	if a != b {
		return false
	}
	return true
}

func notEqual(a, b float64) bool {
	if a == b {
		return false
	}
	return true
}

func less(a, b string) bool {
	if a < b {
		return false
	}
	return true
}

func lessEqual(a, b uint) bool {
	if a <= b {
		return false
	}
	return true
}

func greaterEqual(a, b int) bool {
	if a >= b {
		return false
	}
	return true
}

func greater(a, b int) bool {
	if a > b {
		return false
	}
	return true
}

func length(x string) bool {
	if len(x) > 0 {
		return false
	}
	return true
}

func capacity(x []int) bool {
	if cap(x) > 0 {
		return false
	}
	return true
}

func lengthOne(x []int) bool {
	if len(x) > 1 {
		return false
	}
	return true
}

func lengthBound(x []int, n int) bool {
	if len(x) > n {
		return false
	}
	return true
}

func minimum(a, b int) bool {
	if min(a, b) > 0 {
		return false
	}
	return true
}

func method(h holder) bool {
	if h.count() > 0 {
		return false
	}
	return true
}

func shadowed(len func(string) int, x string) bool {
	if len(x) > 0 {
		return false
	}
	return true
}

func float(a, b float64) bool {
	if a < b {
		return false
	}
	return true
}

func generic[T int | float64](a, b T) bool {
	if a > b {
		return false
	}
	return true
}

func negation() bool {
	if !fn() {
		return false
	}
	return true
}

func receive() bool {
	if <-ch() {
		return false
	}
	return true
}

func star() bool {
	if *ptr() {
		return false
	}
	return true
}

func index(x []bool) bool {
	if x[0] {
		return false
	}
	return true
}

func paren(a, b int) bool {
	if (a == b) {
		return false
	}
	return true
}

func parenthesizedResults(x bool) bool {
	if x {
		return (true)
	}
	return (false)
}

func constant() bool {
	if 1 > 2 {
		return true
	}
	return false
}

func named(x flag) flag {
	if x {
		return true
	}
	return false
}

func untyped() flag {
	if 1 > 2 {
		return false
	}
	return true
}

func iface(x bool) any {
	if x {
		return true
	}
	return false
}

func trailing(x bool) bool {
	y := x // keep
	if y {
		return true
	}
	return false
}

func literal() func(bool) bool {
	return func(x bool) bool {
		if x {
			return true
		}
		return false
	}
}

func multiline(a int) bool {
	if a ==
		1 {
		return true
	}
	return false
}

func mismatch(x bool) flag {
	if x {
		return true
	}
	return false
}

func dynamic(x flag) any {
	if x {
		return false
	}
	return true
}

func labeledIf(x bool) bool {
	goto check
check:
	if x {
		return true
	}
	return false
}

func labeledReturn(x, y bool) bool {
	if y {
		goto done
	}
	_ = x
	if x {
		return true
	}
done:
	return false
}
`

func TestIfReturnConditionReportsBooleanLiteralReturnsWithSafeFixes(t *testing.T) {
	t.Parallel()

	result := runOnePedanticRule(t, "if-return-condition", ifReturnConditionPositives)
	want := []struct {
		condition string
		returned string
		fixed bool
	}{
		{condition: "x", returned: "x", fixed: true},
		{condition: "fn()", returned: "!fn()", fixed: true},
		{condition: "a != b", returned: "a == b", fixed: true},
		{condition: "a == b", returned: "a != b", fixed: true},
		{condition: "a < b", returned: "a >= b", fixed: true},
		{condition: "a <= b", returned: "a > b", fixed: true},
		{condition: "a >= b", returned: "a < b", fixed: true},
		{condition: "a > b", returned: "a <= b", fixed: true},
		{condition: "len(x) > 0", returned: "len(x) == 0", fixed: true},
		{condition: "cap(x) > 0", returned: "cap(x) == 0", fixed: true},
		{condition: "len(x) > 1", returned: "len(x) <= 1", fixed: true},
		{condition: "len(x) > n", returned: "len(x) <= n", fixed: true},
		{condition: "min(a, b) > 0", returned: "min(a, b) <= 0", fixed: true},
		{condition: "h.count() > 0", returned: "h.count() <= 0", fixed: true},
		{condition: "len(x) > 0", returned: "len(x) <= 0", fixed: true},
		{condition: "a < b", returned: "!(a < b)", fixed: true},
		{condition: "a > b", returned: "!(a > b)", fixed: true},
		{condition: "!fn()", returned: "fn()", fixed: true},
		{condition: "<-ch()", returned: "!<-ch()", fixed: true},
		{condition: "*ptr()", returned: "!*ptr()", fixed: true},
		{condition: "x[0]", returned: "!x[0]", fixed: true},
		{condition: "(a == b)", returned: "!(a == b)", fixed: true},
		{condition: "x", returned: "x", fixed: true},
		{condition: "1 > 2", returned: "1 > 2", fixed: true},
		{condition: "x", returned: "x", fixed: true},
		{condition: "1 > 2", returned: "1 <= 2", fixed: true},
		{condition: "x", returned: "x", fixed: true},
		{condition: "y", returned: "y", fixed: true},
		{condition: "x", returned: "x", fixed: true},
		{condition: "a ==\n\t\t1", returned: "a ==\n\t\t1", fixed: true},
		{condition: "x", returned: "x, converted to flag"},
		{condition: "x", returned: "!x, converted to bool"},
		{condition: "x", returned: "x"},
		{condition: "x", returned: "x"},
	}
	diagnostics := result.Files[0].Diagnostics
	if len(result.Files) != 1 || len(diagnostics) != len(want) {
		t.Fatalf("if-return-condition result = %#v", result)
	}
	searchFrom := 0
	for index, diagnostic := range diagnostics {
		expected := want[index]
		header := "if " + expected.condition + " {"
		start := strings.Index(ifReturnConditionPositives[searchFrom:], header)
		if start < 0 {
			t.Fatalf("missing condition %q", expected.condition)
		}
		start += searchFrom
		searchFrom = start + len(header)
		end := searchFrom + strings.Index(ifReturnConditionPositives[searchFrom:], "}") + 1
		negated := strings.Contains(
			ifReturnConditionPositives[searchFrom:end],
			"return false",
		)
		message := "if statement returns true when its condition holds and false otherwise"
		if negated {
			message = "if statement returns false when its condition holds and true otherwise"
		}
		if diagnostic.RuleID != "if-return-condition" ||
			diagnostic.MessageKey != "if-return-condition" ||
			diagnostic.Message != message ||
			diagnostic.Help != "return " + expected.returned ||
			diagnostic.Range.Start != start ||
			diagnostic.Range.End != end ||
			len(diagnostic.WithheldFixes) != 0 {
			t.Fatalf("if-return-condition diagnostic[%d] = %#v", index, diagnostic)
		}
		if !expected.fixed {
			if len(diagnostic.Fixes) != 0 {
				t.Fatalf(
					"if-return-condition diagnostic[%d] has fixes %#v",
					index,
					diagnostic,
				)
			}
			continue
		}
		final := end + strings.Index(ifReturnConditionPositives[end:], "return ")
		finalEnd := final + strings.Index(ifReturnConditionPositives[final:], "\n")
		if len(diagnostic.Fixes) != 1 ||
			diagnostic.Fixes[0].Name != "return-condition" ||
			diagnostic.Fixes[0].Safety != rules.FixSafe ||
			len(diagnostic.Fixes[0].Edits) != 1 ||
			diagnostic.Fixes[0].Edits[0].NewText != "return " + expected.returned ||
			diagnostic.Fixes[0].Edits[0].Range.Start != start ||
			diagnostic.Fixes[0].Edits[0].Range.End != finalEnd {
			t.Fatalf("if-return-condition fix[%d] = %#v", index, diagnostic.Fixes)
		}
	}
}

func TestIfReturnConditionFixedSourceCompilesAndKeepsResults(t *testing.T) {
	t.Parallel()

	result := runOnePedanticRule(t, "if-return-condition", ifReturnConditionPositives)
	fixed := applySafeFixes(t, result)
	for _, want := range
		[]string{
			"func plain(x bool) bool {\n\treturn x\n}",
			"func call() bool {\n\treturn !fn()\n}",
			"func length(x string) bool {\n\treturn len(x) == 0\n}",
			"func float(a, b float64) bool {\n\treturn !(a < b)\n}",
			"func negation() bool {\n\treturn fn()\n}",
			"func named(x flag) flag {\n\treturn x\n}",
			"func trailing(x bool) bool {\n\ty := x // keep\n\treturn y\n}",
			"\treturn func(x bool) bool {\n\t\treturn x\n\t}",
			"func parenthesizedResults(x bool) bool {\n\treturn x\n}",
		} {
		if !strings.Contains(fixed, want) {
			t.Fatalf("fixed source lacks %q:\n%s", want, fixed)
		}
	}
	// runOnePedanticRule fails on any type error, so the fixed package compiles.
	second := runOnePedanticRule(t, "if-return-condition", fixed)
	if len(second.Files[0].Diagnostics) != 4 {
		t.Fatalf("fixed if-return-condition result = %#v", second)
	}
}

func TestIfReturnConditionIgnoresNearMisses(t *testing.T) {
	t.Parallel()

	input := `package sample

const a = true

const b = false

func fn() bool { return true }

func series(x, y bool) bool {
	if x {
		return true
	}
	if y {
		return true
	}
	return false
}

func same(x bool) bool {
	if x {
		return true
	}
	return true
}

func and(x, y bool) bool {
	if x && y {
		return true
	}
	return false
}

func or(x, y bool) bool {
	if x || y {
		return false
	}
	return true
}

func withElse(x bool) bool {
	_ = x
	if x {
		return true
	} else {
		return false
	}
}

func initializer() bool {
	if x := fn(); x {
		return true
	}
	return false
}

func longer(x bool) bool {
	if x {
		println()
		return true
	}
	return false
}

func notReturn(x bool) bool {
	if x {
		panic(1)
	}
	return false
}

func multiple(x bool) (bool, error) {
	if x {
		return true, nil
	}
	return false, nil
}

func constants(x bool) bool {
	if x {
		return a
	}
	return b
}

func shadow(x bool) bool {
	const true = false
	if x {
		return true
	}
	return false
}

func parenthesizedAnd(x, y bool) bool {
	if (x && y) {
		return true
	}
	return false
}

func oneLine(x int) bool { if x > 0 /* keep */ { return true }; return false }

func oneLineAfter(x int) bool { if x > 0 { return true }; return false /* keep */ }

func numbers(x bool) int {
	if x {
		return 1
	}
	return 2
}

func nonLiteral(x, y bool) bool {
	if x {
		return y
	}
	return false
}

func commentInside(x int) bool {
	if x > 0 /* positive */ {
		return true
	}
	return false
}

func commentAbove(x int) bool {
	// positive
	if x > 0 {
		return true
	}
	return false
}

func commentBetween(x int) bool {
	if x > 0 {
		return true
	}
	// otherwise
	return false
}

func commentAfter(x int) bool {
	if x > 0 {
		return true
	}
	return false // otherwise
}

func commentBeforeBrace(x int) bool {
	if x > 0 {
		return true
	}
	return false
	// done
}

func caseBody(x bool) bool {
	switch {
	default:
		if x {
			return true
		}
		return false
	}
}

func notIf(x bool) bool {
	println()
	return x
}

func finalPanic(x bool) bool {
	if x {
		return true
	}
	panic(1)
}

func single() bool {
	return false
}
`
	result := runOnePedanticRule(t, "if-return-condition", input)
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 0 {
		t.Fatalf("if-return-condition negative result = %#v", result)
	}
}

func TestIfReturnConditionLeavesIfAsLogicalOperatorFindingsAlone(t *testing.T) {
	t.Parallel()

	input := `package sample

func literal(x bool) bool {
	if x {
		return true
	}
	return false
}

func logical(x, y bool) bool {
	if x {
		return y
	}
	return false
}

func multiple(x bool) (bool, error) {
	if x {
		return true, nil
	}
	return false, nil
}
`
	logical := runOnePedanticRule(t, "if-as-logical-operator", input)
	condition := runOnePedanticRule(t, "if-return-condition", input)
	if len(logical.Files[0].Diagnostics) != 2 ||
		len(condition.Files[0].Diagnostics) != 1 ||
		condition.Files[0].Diagnostics[0].Range.Start >=
			logical.Files[0].Diagnostics[0].Range.Start {
		t.Fatalf(
			"if-as-logical-operator = %#v, if-return-condition = %#v",
			logical.Files[0].Diagnostics,
			condition.Files[0].Diagnostics,
		)
	}
}

func TestIfReturnConditionMetadata(t *testing.T) {
	t.Parallel()

	assertS1RuleMetadata(
		t,
		"if-return-condition",
		rules.RequireTypes,
		[]rules.NodeKind{rules.NodeBlockStmt},
		[]rules.Category{rules.CategoryStyle, rules.CategoryComplexity},
		[]string{"return-condition"},
	)
}

func TestIfReturnConditionRejectsUnexpectedInput(t *testing.T) {
	t.Parallel()

	rule := rules.NewIfReturnConditionRule().(rules.TypesRule)
	if findings, err := rule.RunTypes(nil, nil); err == nil || findings != nil {
		t.Fatalf("RunTypes(nil, nil) = %#v, %v", findings, err)
	}
	if findings, err := rule.RunTypes(nil, &ast.BlockStmt{}); err == nil || findings != nil {
		t.Fatalf("RunTypes(nil, block) = %#v, %v", findings, err)
	}
}

func BenchmarkIfReturnConditionPackageAnalysis(b *testing.B) {
	benchmarkPedanticExpressionRule(
		b,
		"if-return-condition",
		"package sample\nfunc run(x int) bool {\n\tif x > 0 {\n\t\treturn true\n\t}\n\treturn false\n}\n",
	)
}
