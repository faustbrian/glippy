package rules

import (
	"fmt"
	"go/ast"
	"go/types"
	"strings"
)

const testifyErrorEqualityID = "testify-error-equality"

// testifyEqualities compare two values for equality.
var testifyEqualities = map[string]bool{
	"Equal": true,
	"EqualValues": true,
	"Exactly": true,
	"NotEqual": true,
	"NotEqualValues": true,
}

type testifyErrorEqualityRule struct{}

// NewTestifyErrorEqualityRule constructs the rule for testify equality
// assertions on errors.
func NewTestifyErrorEqualityRule() Rule {
	return testifyErrorEqualityRule{}
}

func (testifyErrorEqualityRule) Metadata() Metadata {
	return Metadata{
		ID: testifyErrorEqualityID,
		Summary: "detects testify equality assertions on errors",
		Documentation: "assert.Equal(t, ErrNotFound, err) compares errors with ObjectsAreEqual, which fails as soon as the code wraps the error with fmt.Errorf(\"load: %w\", err), although the test means to check that the error is ErrNotFound. assert.ErrorIs follows the wrap chain. Comparing an error with nil through Equal also prints a less useful message than NoError or Error. The rule is adapted from golangci-lint's testifylint error-is-as and error-nil checks, for equality assertions. It reports a call to Equal, EqualValues, Exactly, NotEqual or NotEqualValues, or their f variants, of testify's assert or require package or of their Assertions, whose two compared values both have interface types that implement error, such as error itself, or one of which is nil and the other such an error. Only the equality form of testifylint's error-nil check is ported, and the check of two errors compared by value is glippy's own: testifylint's error-is-as reports misuse of Error, NoError and True with errors.Is instead.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeCallExpr},
		Categories: []Category{CategorySuspicious, CategoryCorrectness},
		KnownLimitations: []string{
			"Errors compared as any or another interface that does not implement error, values of concrete error types, which cannot hold a wrapped error, and values of type parameters constrained by error, which may be instantiated with one, are not reported.",
			"testifylint's other error checks, such as Nil(t, err), Error(t, err, target), True(t, errors.Is(err, target)) and ErrorIs(t, err, nil), are not ported.",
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

func (testifyErrorEqualityRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	call, _ := node.(*ast.CallExpr)
	if call == nil || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"%s requires a call expression and type information",
			testifyErrorEqualityID,
		)
	}
	info := ctx.Info()
	name, arguments := testifyAssertionCall(info, call)
	if !testifyEqualities[strings.TrimSuffix(name, "f")] || len(arguments) < 2 {
		return nil, nil
	}
	first, second := arguments[0], arguments[1]
	firstNil, secondNil := nilOrInterfaceNil(info, first), nilOrInterfaceNil(info, second)
	firstError := !firstNil && errorInterfaceValue(info, first)
	secondError := !secondNil && errorInterfaceValue(info, second)
	var finding Finding
	switch {
	case firstError && secondError:
		help := "use ErrorIs for a sentinel, ErrorAs for an error type, or EqualError when only the message matters"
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
		help := "use NoError, which reports the error itself when the assertion fails"
		if strings.HasPrefix(name, "Not") {
			help = "use Error, which states that an error was expected"
		}
		finding = Finding{
			MessageKey: "testify-error-nil",
			Message: fmt.Sprintf("%s compares an error with nil", name),
			Help: help,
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

// nilOrInterfaceNil reports whether an expression is nil, untyped or converted to
// an interface, such as error(nil).
func nilOrInterfaceNil(info *types.Info, expression ast.Expr) bool {
	expression = ast.Unparen(expression)
	if info.Types[expression].IsNil() {
		return true
	}
	conversion, _ := expression.(*ast.CallExpr)
	return conversion != nil &&
		info.Types[conversion.Fun].IsType() &&
		types.IsInterface(info.Types[conversion.Fun].Type) &&
		len(conversion.Args) == 1 &&
		info.Types[ast.Unparen(conversion.Args[0])].IsNil()
}

// errorInterfaceValue reports whether an expression's static type is an
// interface that implements error, so that it may hold a wrapped error. A
// concrete error type cannot hold one, and comparing it with nil boxes a
// typed nil that is never equal to nil.
func errorInterfaceValue(info *types.Info, expression ast.Expr) bool {
	type_ := info.TypeOf(expression)
	if _, parameter := type_.(*types.TypeParam); parameter {
		// A type parameter may be instantiated with a concrete type.
		return false
	}
	return type_ != nil && types.IsInterface(type_) && implementsError(type_)
}
