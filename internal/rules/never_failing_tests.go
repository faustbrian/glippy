package rules

import (
	"fmt"
	"go/ast"
)

const (
	neverFailingTestID = "never-failing-test"
	compileOnlyTestKey = "compile-only-test"
)

type neverFailingTestRule struct{}

// NewNeverFailingTestRule constructs the restriction rule for tests that
// have no path to a failure.
func NewNeverFailingTestRule() Rule {
	return neverFailingTestRule{}
}

func (neverFailingTestRule) Metadata() Metadata {
	return Metadata{
		ID: neverFailingTestID,
		Summary: "detects tests that have no path to a failure",
		Documentation: "A test that never calls Error, Fatal or Fail, directly or through a helper, passes whatever the code under test returns: it only shows that the code compiles and does not panic or hang. Coding agents often write such tests, with names that promise a check the body never makes, and mutation testing reports every mutant in the code they run as surviving. This is the Go form of PHPUnit's risky tests and jest's expect-expect. A test whose body only declares or assigns to the blank identifier, such as var _ Interface = (*Type)(nil), and runs nothing that can fail at run time, such as a call, a type assertion or an index, gets its own message: the compiler already checks it, so it belongs at package level. Some tests rely on an oracle outside the testing API, the race detector, a panic in the code under test, or the test timeout; this rule is in the opt-in restriction preset so those can be suppressed with the reason.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFuncDecl},
		Categories: []Category{CategorySuspicious, CategoryMaintainability},
		KnownLimitations: []string{
			"A test can fail when its body, including function literals in it, calls Error, Errorf, Fail, FailNow, Fatal or Fatalf on a testing value, as a method or a method expression, calls panic, os.Exit, runtime.Goexit, log.Fatal or log.Panic, calls a function value, such as a table field, a closure assigned to a variable or a method value, or a method of an interface other than the testing package's, since which function runs is not known, reads a function-typed variable or field declared outside the body, such as a package-level hook, or passes a testing value anywhere other than to an in-package function whose declared parameter, before any instantiation, is a testing type and which cannot fail, such as an assertion library, a helper taking an interface, a mock controller, a struct, or a conversion. Functions and methods declared in _test.go files are followed whatever they receive, in-package functions in other files are followed when they receive a testing value, and named functions passed to Run, Cleanup and Fuzz are followed; a recursive helper is assumed to fail.",
			"Code under test is not followed unless it receives a testing value, so a test whose only oracle is a panic in the code under test, a third-party logger's Fatal, the race detector or the timeout is reported; suppress it with the reason.",
			"TempDir, Setenv, Chdir and ArtifactDir fail only when the environment does, so they do not count as a check.",
			"Only Test functions in _test.go files are checked. A test counts as able to fail when any of its subtests can, and subtests are not reported on their own, because whether a subtest fails through state it captures from its parent test cannot be decided reliably. Tests that start with an unconditional skip are left to unconditionally-skipped-test.",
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
	if paths.body(declaration.Body).fails {
		return nil, nil
	}
	return neverFailingFinding(ctx, declaration)
}

func neverFailingFinding(ctx *TypesContext, declaration *ast.FuncDecl) ([]Finding, error) {
	name := declaration.Name.Name
	range_, err := ctx.Range(declaration.Name)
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
	if compileOnlyBody(ctx.Info(), declaration.Body) {
		finding.MessageKey = compileOnlyTestKey
		finding.Message = name +
			" only checks what the compiler already checks: its body assigns to the blank identifier and runs nothing"
		finding.Help = "move the compile-time assertions to package level, such as var _ Interface = (*Type)(nil), and delete the test"
	}
	return []Finding{finding}, nil
}
