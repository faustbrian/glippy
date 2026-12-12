package rules

import (
	"fmt"
	"go/ast"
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
		Documentation: "assert.Equal(t, ErrNotFound, err) compares errors with ObjectsAreEqual, which fails as soon as the code wraps the error with fmt.Errorf(\"load: %w\", err), although the test means to check that the error is ErrNotFound. assert.ErrorIs follows the wrap chain. Comparing an error with nil through Equal also prints a less useful message than NoError or Error. The rule is adapted from golangci-lint's testifylint error-is-as and error-nil checks, for equality assertions. It reports a call to Equal, EqualValues, Exactly, NotEqual or NotEqualValues, or their f variants, of testify's assert or require package or of their Assertions, whose two compared values both have types that implement error, or one of which is nil and the other an error.",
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
