package rules

import (
	"fmt"
	"go/ast"
	"go/types"
)

const (
	neverFailingTestID = "never-failing-test"
	compileOnlyTestKey = "compile-only-test"
	neverFailingSubtestKey = "never-failing-subtest"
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
			"Only Test functions in _test.go files are checked. A test counts as able to fail when any of its subtests can. In a test that can fail, a subtest function literal passed to Run is reported on its own when it has no failure path and every variable it uses from the code around it has a type that cannot hold a testing value or a function: numbers, strings, and pointers, slices, arrays, maps, channels and structs of them. A subtest that captures anything else, such as an assertion object, a suite, a harness or a closure, is not reported, since it may fail through it; only the outermost such subtest is reported. Tests and subtests that start with an unconditional skip are left to unconditionally-skipped-test.",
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
		return neverFailingSubtests(ctx, paths, declaration.Body)
	}
	return neverFailingFinding(ctx, declaration)
}

// neverFailingSubtests reports the outermost subtests of a test that can
// fail which have no failure path of their own and capture nothing from
// the code around them that could carry a testing value, through which
// they could fail the test instead.
func neverFailingSubtests(
	ctx *TypesContext,
	paths *testFailureAnalysis,
	body *ast.BlockStmt,
) ([]Finding, error) {
	info := ctx.Info()
	findings := make([]Finding, 0)
	var findingErr error
	var visit func(body *ast.BlockStmt)
	visit = func(body *ast.BlockStmt) {
		ast.Inspect(
			body,
			func(node ast.Node) bool {
				call, _ := node.(*ast.CallExpr)
				if findingErr != nil || call == nil {
					return findingErr == nil
				}
				literal := testingRunLiteral(info, call)
				if literal == nil {
					return true
				}
				if paths.body(literal.Body).fails ||
					unconditionalSkip(info, literal.Body) != nil ||
					!capturesOnlyTestingFreeValues(info, literal) {
					visit(literal.Body)
					return false
				}
				range_, err := ctx.Range(literal.Type)
				if err != nil {
					findingErr = err
					return false
				}
				findings = append(
					findings,
					Finding{
						MessageKey: neverFailingSubtestKey,
						Message: "this subtest has no path to a failure: it never calls Error, Fatal or Fail, directly or through a helper, and captures nothing that could, so it passes unless the code panics",
						Range: range_,
						Help: "check the results the subtest computes, or suppress the finding with the reason when the race detector, a panic or the timeout is its oracle",
					},
				)
				return false
			},
		)
	}
	visit(body)
	return findings, findingErr
}

// capturesOnlyTestingFreeValues reports whether every variable a function
// literal uses from the function around it has a type that cannot hold a
// testing value or a function, such as strings, numbers and structs,
// slices and maps of them, so that nothing it captures can fail the test.
func capturesOnlyTestingFreeValues(info *types.Info, literal *ast.FuncLit) bool {
	free := true
	ast.Inspect(
		literal.Body,
		func(node ast.Node) bool {
			identifier, _ := node.(*ast.Ident)
			if identifier == nil || !free {
				return free
			}
			variable, _ := info.Uses[identifier].(*types.Var)
			if variable == nil ||
				variable.IsField() ||
				variable.Parent() == nil ||
				variable.Pos() >= literal.Pos() && variable.Pos() < literal.End() ||
				variable.Pkg() != nil &&
					variable.Parent() == variable.Pkg().Scope() {
				return true
			}
			free = testingFreeType(variable.Type(), make(map[types.Type]bool))
			return free
		},
	)
	return free
}

// testingFreeType reports whether no value of the type can hold a testing
// value, a function or anything whose dynamic type is unknown.
func testingFreeType(type_ types.Type, seen map[types.Type]bool) bool {
	if seen[type_] {
		return true
	}
	seen[type_] = true
	if named, ok := types.Unalias(type_).(*types.Named);
		ok && named.Obj().Pkg() != nil && named.Obj().Pkg().Path() == "testing" {
		return false
	}
	switch value := types.Unalias(type_).Underlying().(type) {
	case *types.Basic:
		return value.Kind() != types.UnsafePointer
	case *types.Pointer:
		return testingFreeType(value.Elem(), seen)
	case *types.Slice:
		return testingFreeType(value.Elem(), seen)
	case *types.Array:
		return testingFreeType(value.Elem(), seen)
	case *types.Chan:
		return testingFreeType(value.Elem(), seen)
	case *types.Map:
		return testingFreeType(value.Key(), seen) && testingFreeType(value.Elem(), seen)
	case *types.Struct:
		for index := range value.NumFields() {
			if !testingFreeType(value.Field(index).Type(), seen) {
				return false
			}
		}
		return true
	}
	return false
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
