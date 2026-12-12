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
	"InDeltaMapValues": true,
	"InDeltaSlice": true,
	"InEpsilon": true,
	"InEpsilonSlice": true,
	"IsNotType": true,
	"IsType": true,
	"JSONEq": true,
	"NotEqual": true,
	"NotEqualValues": true,
	"NotSame": true,
	"Same": true,
	"WithinDuration": true,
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
		Documentation: "testify's comparisons, such as assert.Equal(t, expected, actual), take the expected value first, and the failure message labels the two values that way. Passing a literal or constant as the actual value and the computed value as the expected one makes Equal and its relatives print a misleading failure, expected: <the result>, actual: <the literal>, and makes InEpsilon measure the relative error against the wrong value. The rule is adapted from golangci-lint's testifylint expected-actual check. It reports a call to Equal, EqualValues, Exactly, EqualExportedValues, NotEqual, NotEqualValues, Same, NotSame, InDelta, InDeltaSlice, InDeltaMapValues, InEpsilon, InEpsilonSlice, IsType, IsNotType, WithinDuration, JSONEq or YAMLEq, or their f variants, of testify's assert or require package or of their Assertions, whose actual argument is a constant, nil, or a composite literal or conversion built only from them, and whose expected argument is not.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeCallExpr},
		Categories: []Category{CategorySuspicious, CategoryMaintainability},
		KnownLimitations: []string{
			"Only constants, nil, and composite literals, address-taken composite literals and conversions built from them, including map keys, count as expected values. testifylint also counts any composite literal, time.Date, and a value, its dereference or its len whose name matches its expected-name pattern such as want; in turn this rule counts conversions to any type and constant builtin calls, which testifylint does not.",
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
	call, _ := node.(*ast.CallExpr)
	if call == nil || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"%s requires a call expression and type information",
			testifyExpectedActualID,
		)
	}
	info := ctx.Info()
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
				"%s takes the expected value first, but a fixed value is passed as the actual one",
				name,
			),
			Range: range_,
			Help: "swap the arguments so the expected value comes before the actual one, as testify's failure messages and tolerances assume",
		},
	}, nil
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
		type_ := info.TypeOf(expression)
		// An elided literal in []*map[K]V{{...}} has the pointer type.
		if pointer, ok := type_.Underlying().(*types.Pointer); ok {
			type_ = pointer.Elem()
		}
		_, isMap := type_.Underlying().(*types.Map)
		for _, element := range expression.Elts {
			if pair, ok := element.(*ast.KeyValueExpr); ok {
				// A struct literal's keys are field names.
				if isMap && !expectedLikeValue(info, pair.Key) {
					return false
				}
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
