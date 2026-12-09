package rules

import (
	"fmt"
	"go/ast"
)

const nonFailingAssertionHelperID = "non-failing-assertion-helper"

type nonFailingAssertionHelperRule struct{}

// NewNonFailingAssertionHelperRule constructs the rule for assertion
// helpers that can never fail the test.
func NewNonFailingAssertionHelperRule() Rule {
	return nonFailingAssertionHelperRule{}
}

func (nonFailingAssertionHelperRule) Metadata() Metadata {
	return Metadata{
		ID: nonFailingAssertionHelperID,
		Summary: "detects assertion helpers that can never fail the test",
		Documentation: "A helper named like an assertion, such as assertEqual or requireNoError, tells every test that calls it that a mismatch fails the test. When its body has no path to a failure, such as a comparison whose t.Errorf was dropped or a helper that returns nothing, every test that relies on it passes whatever the code does. The rule checks functions and methods whose names start with assert, require, must, check, expect or verify followed by an upper-case letter or nothing, that take a *testing.T, *testing.B, *testing.F or testing.TB parameter and return nothing, with the same failure-path analysis as never-failing-test.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFuncDecl},
		Categories: []Category{CategorySuspicious},
		KnownLimitations: []string{
			"A helper that returns a result is not reported, because its caller may check the result, as with a checkX helper that returns a bool.",
			"A helper that can skip the test, or that calls TempDir, Setenv, Chdir or ArtifactDir, which fail when the environment does, is not reported, so a requireDocker helper that skips is left alone.",
			"The analysis is never-failing-test's, made stricter: every in-package function or method the helper calls is followed, with or without a testing value, and any other call, such as one to another package or through a function value, counts as able to fail, as does a type assertion without the comma-ok form, so a helper that fails through a harness method or a panicking callee is not reported.",
			"Helpers in non-test files, such as a testutil package, are checked too.",
			"No fix is offered, because the missing check is a test decision.",
		},
		Examples: []Example{
			{
				Title: "Report the mismatch",
				Incorrect: "func assertEqual(t *testing.T, got, want int) {\n\tt.Helper()\n\tif got != want {\n\t\tt.Logf(\"got %d, want %d\", got, want)\n\t}\n}",
				Correct: "func assertEqual(t *testing.T, got, want int) {\n\tt.Helper()\n\tif got != want {\n\t\tt.Errorf(\"got %d, want %d\", got, want)\n\t}\n}",
			},
		},
	}
}

func (nonFailingAssertionHelperRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	declaration, _ := node.(*ast.FuncDecl)
	if declaration == nil || ctx == nil || ctx.Info() == nil || ctx.PackageSyntax() == nil {
		return nil, fmt.Errorf(
			"%s requires a function declaration, type information and package syntax",
			nonFailingAssertionHelperID,
		)
	}
	if declaration.Body == nil ||
		declaration.Type.Results != nil ||
		!testHelperName(declaration.Name.Name) ||
		!hasTestingParameter(ctx, declaration.Type) {
		return nil, nil
	}
	outcome := newTestFailureAnalysis(ctx, true).body(declaration.Body)
	if outcome.fails || outcome.setupFails || outcome.skips {
		return nil, nil
	}
	range_, err := ctx.Range(declaration.Name)
	if err != nil {
		return nil, err
	}
	return []Finding{
		{
			MessageKey: nonFailingAssertionHelperID,
			Message: fmt.Sprintf(
				"%s is named as an assertion but can never fail the test: it calls no Error, Fatal or Fail, directly or through another helper",
				declaration.Name.Name,
			),
			Range: range_,
			Help: "report the mismatch with t.Error or t.Fatal, or rename the helper if it does not assert",
		},
	}, nil
}

func hasTestingParameter(ctx *TypesContext, function *ast.FuncType) bool {
	for _, field := range function.Params.List {
		if testingContextType(ctx.Info().TypeOf(field.Type)) != "" {
			return true
		}
	}
	return false
}
