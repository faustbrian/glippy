package rulecatalog_test

import (
	"go/ast"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

// identityOperationInput adapts clippy's identity_op fixture to Go: each
// positive leaves its non-literal operand unchanged, and the near misses
// change it, are owned by another rule, or use a named constant.
const identityOperationInput = `package sample

const zero = 0

type celsius float64

func fn(x int, y uint8, f float64, c celsius, s string, values []int) []int {
	_ = x + 0
	_ = 0 + x
	_ = x - 0
	_ = x * 1
	_ = 1 * x
	_ = x / 1
	_ = 0 | x
	_ = 0 ^ x
	_ = x << 0
	_ = x >> 0
	_ = x & -1
	_ = y & 0xff
	_ = 0xff & y
	_ = f - 0
	_ = f * 1.0
	_ = 1 * f
	_ = f / 1
	_ = c * 1
	_ = (x + 1) * 1
	_ = x + /* zero */ 0
	values[0] = values[x*1]

	_ = x | 0
	_ = x ^ 0
	_ = f + 0
	_ = 0 + f
	_ = 0 - x
	_ = 1 / x
	_ = x + zero
	_ = x * 2
	_ = y & 0x7f
	_ = x & 0xff
	_ = 1 + 0
	_ = s + ""
	_ = x % 1
	return values
}

func generic[T ~int](value T) T {
	return value + 0
}
`

const identityOperationFixed = `package sample

const zero = 0

type celsius float64

func fn(x int, y uint8, f float64, c celsius, s string, values []int) []int {
	_ = x
	_ = x
	_ = x
	_ = x
	_ = x
	_ = x
	_ = x
	_ = x
	_ = x
	_ = x
	_ = x
	_ = y
	_ = y
	_ = f
	_ = f
	_ = f
	_ = f
	_ = c
	_ = (x + 1)
	_ = x + /* zero */ 0
	values[0] = values[x]

	_ = x | 0
	_ = x ^ 0
	_ = f + 0
	_ = 0 + f
	_ = 0 - x
	_ = 1 / x
	_ = x + zero
	_ = x * 2
	_ = y & 0x7f
	_ = x & 0xff
	_ = 1 + 0
	_ = s + ""
	_ = x % 1
	return values
}

func generic[T ~int](value T) T {
	return value + 0
}
`

func TestIdentityOperationReportsLiteralIdentities(t *testing.T) {
	t.Parallel()

	result := runOnePedanticRule(t, "identity-operation", identityOperationInput)
	assertRuleRanges(
		t,
		identityOperationInput,
		result,
		"identity-operation",
		"identity-operation",
		[]string{
			"x + 0",
			"0 + x",
			"x - 0",
			"x * 1",
			"1 * x",
			"x / 1",
			"0 | x",
			"0 ^ x",
			"x << 0",
			"x >> 0",
			"x & -1",
			"y & 0xff",
			"0xff & y",
			"f - 0",
			"f * 1.0",
			"1 * f",
			"f / 1",
			"c * 1",
			"(x + 1) * 1",
			"x + /* zero */ 0",
			"x*1",
		},
	)
	for index, diagnostic := range result.Files[0].Diagnostics {
		commented := index == 19
		if diagnostic.Message != "this operation leaves its operand unchanged" ||
			len(diagnostic.Fixes) == 1 == commented ||
			!commented &&
				(diagnostic.Fixes[0].Name != "remove-identity-operation" ||
					diagnostic.Fixes[0].Safety != rules.FixSafe) {
			t.Fatalf("identity-operation diagnostic[%d] = %#v", index, diagnostic)
		}
	}
	if applied := applyAllSafeFixes(t, result); applied != identityOperationFixed {
		t.Fatalf("fixed source =\n%s", applied)
	}
}

func TestIdentityOperationRejectsUnexpectedInput(t *testing.T) {
	t.Parallel()

	rule := rules.NewIdentityOperationRule().(rules.TypesRule)
	if _, err := rule.RunTypes(nil, &ast.BinaryExpr{}); err == nil {
		t.Fatal("identity-operation accepted a missing context")
	}
}
