package rulecatalog_test

import (
	"go/ast"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

// yodaConditionInput adapts Staticcheck's ST1017 fixture
// CheckYodaConditions (the first four comparisons) and adds operand shapes
// and near misses written for this rule.
const yodaConditionInput = `package sample

import "fmt"

const maxSize = 10

func fn(x string, y int, z float64, b bool) {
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
	if 0 == 0 == b {
	}
	if "" == fmt.Sprint(0 == y) {
	}
	if 2 /* two */ == y {
	}
	if 3 == len(
		x,
	) {
	}
	if maxSize == y {
	}
	if len("abc") == y {
	}
	if x != "" {
	}
}
`

const yodaConditionFixed = `package sample

import "fmt"

const maxSize = 10

func fn(x string, y int, z float64, b bool) {
	if x == "" {
	}
	if y == 0 {
	}
	if 0 > y {
	}
	if "" == "" {
	}

	if "" == "" || y == 0 {
	}
	if y != -1 {
	}
	if y == (1 << 3) {
	}
	if z == 1.5 {
	}
	if b == (0 == 0) {
	}
	if "" == fmt.Sprint(y == 0) {
	}
	if y /* two */ == 2 {
	}
	if len(x) == 3 {
	}
	if maxSize == y {
	}
	if len("abc") == y {
	}
	if x != "" {
	}
}
`

func TestYodaConditionReportsStaticcheckPositives(t *testing.T) {
	t.Parallel()

	result := runOnePedanticRule(t, "yoda-condition", yodaConditionInput)
	want := []string{
		`"" == x`,
		"0 == y",
		"0 == y",
		"-1 != y",
		"(1 << 3) == y",
		"1.5 == z",
		"0 == 0 == b",
		`"" == fmt.Sprint(0 == y)`,
		"0 == y",
		"2 /* two */ == y",
		"3 == len(\n\t\tx,\n\t)",
	}
	diagnostics := result.Files[0].Diagnostics
	if len(diagnostics) != len(want) {
		t.Fatalf("yoda-condition diagnostics = %#v", diagnostics)
	}
	for index, diagnostic := range diagnostics {
		reported := yodaConditionInput[diagnostic.Range.Start:diagnostic.Range.End]
		if diagnostic.RuleID != "yoda-condition" ||
			diagnostic.MessageKey != "yoda-condition" ||
			reported != want[index] {
			t.Fatalf(
				"yoda-condition diagnostic[%d] covers %q, want %q",
				index,
				reported,
				want[index],
			)
		}
	}
	for index, diagnostic := range result.Files[0].Diagnostics {
		nested := index == 7
		if diagnostic.Message != "don't use Yoda conditions" ||
			len(diagnostic.Fixes) == 1 == nested ||
			!nested &&
				(diagnostic.Fixes[0].Name != "swap-yoda-operands" ||
					diagnostic.Fixes[0].Safety != rules.FixSafe) {
			t.Fatalf("yoda-condition diagnostic[%d] = %#v", index, diagnostic)
		}
	}
	if applied := applyAllSafeFixes(t, result); applied != yodaConditionFixed {
		t.Fatalf("fixed source =\n%s", applied)
	}
}

func TestYodaConditionRejectsUnexpectedInput(t *testing.T) {
	t.Parallel()

	rule := rules.NewYodaConditionRule().(rules.TypesRule)
	if _, err := rule.RunTypes(nil, &ast.BinaryExpr{}); err == nil {
		t.Fatal("yoda-condition accepted a missing context")
	}
}
