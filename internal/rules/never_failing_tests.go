package rules

import (
	"fmt"
	"go/ast"
	"go/types"
)

const (
	neverFailingTestID = "never-failing-test"
	compileOnlyTestKey = "compile-only-test"
)

type neverFailingTestRule struct{}

// NewNeverFailingTestRule constructs the restriction rule for tests and
// subtests that have no path to a failure.
func NewNeverFailingTestRule() Rule {
	return neverFailingTestRule{}
}

func (neverFailingTestRule) Metadata() Metadata {
	return Metadata{
		ID: neverFailingTestID,
		Summary: "detects tests and subtests that have no path to a failure",
		Documentation: "A test that never calls Error, Fatal or Fail, directly or through a helper, passes whatever the code under test returns: it only shows that the code compiles and does not panic or hang. Coding agents often write such tests, with names that promise a check the body never makes, and mutation testing reports every mutant in the code they run as surviving. This is the Go form of PHPUnit's risky tests and jest's expect-expect. A test whose body only declares or assigns to the blank identifier, such as var _ Interface = (*Type)(nil), and runs nothing that can fail at run time, such as a call, a type assertion or an index, gets its own message: the compiler already checks it, so it belongs at package level. Some tests rely on an oracle outside the testing API, the race detector, a panic in the code under test, or the test timeout; this rule is in the opt-in restriction preset so those can be suppressed with the reason.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFuncDecl},
		Categories: []Category{CategorySuspicious, CategoryMaintainability},
		KnownLimitations: []string{
			"A test or subtest can fail when its body, including function literals in it, calls Error, Errorf, Fail, FailNow, Fatal or Fatalf on a testing value, calls panic, os.Exit, log.Fatal or log.Panic, reads a function-typed variable or field declared outside the body, such as a closure the parent test built, calls anything with a receiver or argument read from a local variable declared outside the body, other than one of a basic type, such as an assertion object or harness a subtest captures from its parent, or passes a testing value anywhere other than to an in-package function whose declared parameter, before any instantiation, is a testing type and which cannot fail, such as an assertion library, a helper taking an interface, a mock controller, a struct, or a conversion. In-package functions that receive a testing value, named functions passed to Run, Cleanup and Fuzz, and in-package methods of a struct with a testing field, such as a harness, are followed; a recursive helper is assumed to fail.",
			"Other functions the test calls are not followed, so a test that relies on an in-package helper which panics on a mismatch, but receives no testing value, is reported.",
			"TempDir, Setenv, Chdir and ArtifactDir fail only when the environment does, so they do not count as a check.",
			"Only Test functions in _test.go files and the function literals they pass to t.Run are checked; a subtest is reported only when its test can fail, so a test with no failure path is reported once. Tests that start with an unconditional skip are left to unconditionally-skipped-test.",
			"No fix is offered, because what the test should check is a test decision.",
		},
		Examples: []Example{
			{
				Title: "Check the result the test computes",
				Incorrect: "func TestTotal(t *testing.T) {\n\t_, _ = Total(items)\n}",
				Correct: "func TestTotal(t *testing.T) {\n\tgot, err := Total(items)\n\tif err != nil || got != 30 {\n\t\tt.Fatalf(\"Total() = %d, %v, want 30\", got, err)\n\t}\n}",
			},
		},
	}
}

func (neverFailingTestRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	declaration, _ := node.(*ast.FuncDecl)
	if declaration == nil ||
		ctx == nil ||
		ctx.Info() == nil ||
		ctx.File() == nil ||
		ctx.PackageSyntax() == nil {
		return nil, fmt.Errorf(
			"%s requires a function declaration, type information and package syntax",
			neverFailingTestID,
		)
	}
	if !testFunction(ctx, declaration) {
		return nil, nil
	}
	info := ctx.Info()
	paths := newTestFailureAnalysis(ctx, false)
	if unconditionalSkip(info, declaration.Body) != nil {
		return nil, nil
	}
	if !paths.body(declaration.Body).fails {
		return neverFailingFinding(
			ctx,
			declaration.Name,
			declaration.Name.Name,
			declaration.Body,
		)
	}
	findings := make([]Finding, 0)
	var findingErr error
	ast.Inspect(
		declaration.Body,
		func(node ast.Node) bool {
			call, _ := node.(*ast.CallExpr)
			if findingErr != nil || call == nil || len(call.Args) != 2 {
				return findingErr == nil
			}
			literal, _ := ast.Unparen(call.Args[1]).(*ast.FuncLit)
			function, _ := restrictionCallObject(info, call).(*types.Func)
			if literal == nil || function == nil || !subtestRun(function) {
				return true
			}
			if unconditionalSkip(info, literal.Body) != nil ||
				paths.body(literal.Body).fails {
				return true
			}
			found, err := neverFailingFinding(
				ctx,
				call.Fun,
				"this subtest",
				literal.Body,
			)
			findings = append(findings, found...)
			findingErr = err
			return false
		},
	)
	return findings, findingErr
}

// subtestRun reports whether the function is (*testing.T).Run.
func subtestRun(function *types.Func) bool {
	name, ok := testingMethod(function)
	receiver := function.Type().(*types.Signature).Recv()
	return ok && name == "Run" && testingContextType(receiver.Type()) == "T"
}

func neverFailingFinding(
	ctx *TypesContext,
	at ast.Node,
	name string,
	body *ast.BlockStmt,
) ([]Finding, error) {
	range_, err := ctx.Range(at)
	if err != nil {
		return nil, err
	}
	finding := Finding{
		MessageKey: neverFailingTestID,
		Message: name +
			" has no path to a failure: it never calls Error, Fatal or Fail, directly or through a helper, so it passes unless the code panics",
		Range: range_,
		Help: "check the results the test computes, or suppress the finding with the reason when the race detector, a panic or the timeout is the test's oracle",
	}
	if compileOnlyBody(ctx.Info(), body) {
		finding.MessageKey = compileOnlyTestKey
		finding.Message = name +
			" only checks what the compiler already checks: its body assigns to the blank identifier and runs nothing"
		finding.Help = "move the compile-time assertions to package level, such as var _ Interface = (*Type)(nil), and delete the test"
	}
	return []Finding{finding}, nil
}
