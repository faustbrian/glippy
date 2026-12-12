package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"strings"
)

const testifyExpectedActualID = "testify-expected-actual"

// testifyExpectedFirst take the expected value first and the actual value
// second, after the testing value.
var testifyExpectedFirst = map[string]bool{
	"Equal": true,
	"EqualExportedValues": true,
	"EqualValues": true,
	"Exactly": true,
	"InDelta": true,
	"InEpsilon": true,
	"JSONEq": true,
	"NotEqual": true,
	"NotEqualValues": true,
	"NotSame": true,
	"Same": true,
	"YAMLEq": true,
}

type testifyExpectedActualRule struct{}

// NewTestifyExpectedActualRule constructs the rule for testify comparisons
// whose expected and actual arguments are swapped.
func NewTestifyExpectedActualRule() Rule {
	return testifyExpectedActualRule{}
}

func (testifyExpectedActualRule) Metadata() Metadata {
	return Metadata{
		ID: testifyExpectedActualID,
		Summary: "detects testify comparisons with the expected and actual values swapped",
		Documentation: "testify's comparisons, such as assert.Equal(t, expected, actual), take the expected value first, and the failure message labels the two values that way. Passing a literal or constant as the actual value and the computed value as the expected one prints a misleading failure: expected: <the result>, actual: <the literal>. This is golangci-lint's testifylint expected-actual check. The rule reports a call to Equal, EqualValues, Exactly, EqualExportedValues, NotEqual, NotEqualValues, Same, NotSame, InDelta, InEpsilon, JSONEq or YAMLEq, or their f variants, of testify's assert or require package or of their Assertions, whose actual argument is a constant, nil, or a composite literal or conversion built only from them, and whose expected argument is not.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeCallExpr},
		Categories: []Category{CategorySuspicious, CategoryMaintainability},
		KnownLimitations: []string{
			"Only constants, nil, and composite literals, address-taken composite literals and conversions built from them count as expected values; a variable named want or expected does not.",
			"No fix is offered, although swapping the arguments is usually right, because the arguments may have side effects whose order the swap changes.",
		},
		Examples: []Example{
			{
				Title: "Pass the expected value first",
				Incorrect: "assert.Equal(t, got, 3)",
				Correct: "assert.Equal(t, 3, got)",
			},
		},
	}
}

func (testifyExpectedActualRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	call, info, err := testifyCallContext(ctx, node, testifyExpectedActualID)
	if err != nil || call == nil {
		return nil, err
	}
	name, arguments := testifyAssertionCall(info, call)
	base := strings.TrimSuffix(name, "f")
	if !testifyExpectedFirst[base] ||
		len(arguments) < 2 ||
		!expectedLikeValue(info, arguments[1]) ||
		expectedLikeValue(info, arguments[0]) {
		return nil, nil
	}
	range_, err := ctx.Range(arguments[1])
	if err != nil {
		return nil, err
	}
	return []Finding{
		{
			MessageKey: testifyExpectedActualID,
			Message: fmt.Sprintf(
				"%s takes the expected value first, but the constant is passed as the actual value, so a failure labels the two values the wrong way round",
				name,
			),
			Range: range_,
			Help: "swap the arguments so the expected value comes before the actual one",
		},
	}, nil
}

// testifyCallContext validates a types context for the testify rules and
// returns the call node.
func testifyCallContext(
	ctx *TypesContext,
	node ast.Node,
	id string,
) (*ast.CallExpr, *types.Info, error) {
	call, _ := node.(*ast.CallExpr)
	if call == nil || ctx == nil || ctx.Info() == nil {
		return nil, nil, fmt.Errorf(
			"%s requires a call expression and type information",
			id,
		)
	}
	return call, ctx.Info(), nil
}

// expectedLikeValue reports whether an expression reads as an expected
// value: a constant, nil, or a composite literal, an address-taken one or
// a conversion built only from them.
func expectedLikeValue(info *types.Info, expression ast.Expr) bool {
	expression = ast.Unparen(expression)
	value := info.Types[expression]
	if value.Value != nil || value.IsNil() {
		return true
	}
	switch expression := expression.(type) {
	case *ast.UnaryExpr:
		literal, ok := ast.Unparen(expression.X).(*ast.CompositeLit)
		return ok && expression.Op == token.AND && expectedLikeValue(info, literal)
	case *ast.CompositeLit:
		for _, element := range expression.Elts {
			if pair, ok := element.(*ast.KeyValueExpr); ok {
				element = pair.Value
			}
			if !expectedLikeValue(info, element) {
				return false
			}
		}
		return true
	case *ast.CallExpr:
		return info.Types[expression.Fun].IsType() &&
			len(expression.Args) == 1 &&
			expectedLikeValue(info, expression.Args[0])
	}
	return false
}
