package rulecatalog_test

import (
	"go/ast"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

// yodaConditionInput adapts Staticcheck's ST1017 fixture
// CheckYodaConditions and adds operand shapes and near misses.
const yodaConditionInput = `package sample

const maxSize = 10

func fn(x string, y int, z float64) {
	if "" == x {
	}
	if 0 == y {
	}
	if 0 > y {
	}
	if "" == "" {
	}

	if "" == "" || 0 == y {
	}
	if -1 != y {
	}
	if (1 << 3) == y {
	}
	if 1.5 == z {
	}
	if maxSize == y {
	}
	if len("abc") == y {
	}
	if y == 0 {
	}
	if x != "" {
	}
}
`

func TestYodaConditionReportsStaticcheckPositives(t *testing.T) {
	t.Parallel()

	result := runOnePedanticRule(t, "yoda-condition", yodaConditionInput)
	assertRuleRanges(
		t,
		yodaConditionInput,
		result,
		"yoda-condition",
		"yoda-condition",
		[]string{`"" == x`, "0 == y", "0 == y", "-1 != y", "(1 << 3) == y", "1.5 == z"},
	)
	for index, diagnostic := range result.Files[0].Diagnostics {
		if diagnostic.Message != "don't use Yoda conditions" ||
			len(diagnostic.Fixes) != 1 ||
			diagnostic.Fixes[0].Name != "swap-yoda-operands" ||
			diagnostic.Fixes[0].Safety != rules.FixSafe {
			t.Fatalf("yoda-condition diagnostic[%d] = %#v", index, diagnostic)
		}
	}
	applied := applyAllSafeFixes(t, result)
	for _, want := range
		[]string{
			`if x == "" {`,
			"if y == 0 {",
			`if "" == "" || y == 0 {`,
			"if y != -1 {",
			"if y == (1 << 3) {",
			"if z == 1.5 {",
			"if maxSize == y {",
			`if len("abc") == y {`,
		} {
		if !strings.Contains(applied, want) {
			t.Fatalf("fixed source misses %q:\n%s", want, applied)
		}
	}
}

func TestYodaConditionRejectsUnexpectedInput(t *testing.T) {
	t.Parallel()

	rule := rules.NewYodaConditionRule().(rules.TypesRule)
	if _, err := rule.RunTypes(nil, &ast.BinaryExpr{}); err == nil {
		t.Fatal("yoda-condition accepted a missing context")
	}
}
