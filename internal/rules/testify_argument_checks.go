package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"strings"
)

const (
	testifyExpectedActualID = "testify-expected-actual"
	testifyErrorEqualityID = "testify-error-equality"
)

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

// testifyEqualities compare two values for equality.
var testifyEqualities = map[string]bool{
	"Equal": true,
	"EqualValues": true,
	"Exactly": true,
	"NotEqual": true,
	"NotEqualValues": true,
}

type testifyExpectedActualRule struct{}

type testifyErrorEqualityRule struct{}

// NewTestifyExpectedActualRule constructs the rule for testify comparisons
// whose expected and actual arguments are swapped.
func NewTestifyExpectedActualRule() Rule {
	return testifyExpectedActualRule{}
}

// NewTestifyErrorEqualityRule constructs the rule for testify equality
// assertions on errors.
func NewTestifyErrorEqualityRule() Rule {
	return testifyErrorEqualityRule{}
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

func (testifyErrorEqualityRule) Metadata() Metadata {
	return Metadata{
		ID: testifyErrorEqualityID,
		Summary: "detects testify equality assertions on errors",
		Documentation: "assert.Equal(t, ErrNotFound, err) compares errors with ObjectsAreEqual, which fails as soon as the code wraps the error with fmt.Errorf(\"load: %w\", err), although the test means to check that the error is ErrNotFound. assert.ErrorIs follows the wrap chain. Comparing an error with nil through Equal also prints a less useful message than NoError or Error. This is golangci-lint's testifylint error-is-as and error-nil checks for equality assertions. The rule reports a call to Equal, EqualValues, Exactly, NotEqual or NotEqualValues, or their f variants, of testify's assert or require package or of their Assertions, whose two compared values both have types that implement error, or one of which is nil and the other an error.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeCallExpr},
		Categories: []Category{CategorySuspicious, CategoryCorrectness},
		KnownLimitations: []string{
			"Errors compared as any or another interface that does not implement error are not reported.",
			"No fix is offered, because ErrorIs and Equal differ for errors that are equal but not in each other's chain, such as two values of a comparable struct error type.",
		},
		Examples: []Example{
			{
				Title: "Check the error chain",
				Incorrect: "assert.Equal(t, ErrNotFound, err)",
				Correct: "assert.ErrorIs(t, err, ErrNotFound)",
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

func (testifyErrorEqualityRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	call, info, err := testifyCallContext(ctx, node, testifyErrorEqualityID)
	if err != nil || call == nil {
		return nil, err
	}
	name, arguments := testifyAssertionCall(info, call)
	if !testifyEqualities[strings.TrimSuffix(name, "f")] || len(arguments) < 2 {
		return nil, nil
	}
	first, second := arguments[0], arguments[1]
	firstNil, secondNil := info.Types[first].IsNil(), info.Types[second].IsNil()
	firstError := !firstNil && implementsError(info.TypeOf(first))
	secondError := !secondNil && implementsError(info.TypeOf(second))
	var finding Finding
	switch {
	case firstError && secondError:
		help := "use ErrorIs, which follows the wrap chain, or EqualError when only the message matters"
		if strings.HasPrefix(name, "Not") {
			help = "use NotErrorIs, which follows the wrap chain"
		}
		finding = Finding{
			MessageKey: testifyErrorEqualityID,
			Message: fmt.Sprintf(
				"%s compares two errors by value, which fails once the code wraps the error",
				name,
			),
			Help: help,
		}
	case firstNil && secondError || secondNil && firstError:
		replacement := "NoError"
		if strings.HasPrefix(name, "Not") {
			replacement = "Error"
		}
		finding = Finding{
			MessageKey: "testify-error-nil",
			Message: fmt.Sprintf("%s compares an error with nil", name),
			Help: "use " +
				replacement +
				", which reports the error itself when the assertion fails",
		}
	default:
		return nil, nil
	}
	range_, err := ctx.Range(call)
	if err != nil {
		return nil, err
	}
	finding.Range = range_
	return []Finding{finding}, nil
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
