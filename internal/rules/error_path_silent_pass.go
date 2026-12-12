package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
)

const errorPathSilentPassID = "error-path-silent-pass"

type errorPathSilentPassRule struct{}

// NewErrorPathSilentPassRule constructs the rule for test error checks that
// let a non-nil error pass.
func NewErrorPathSilentPassRule() Rule {
	return errorPathSilentPassRule{}
}

func (errorPathSilentPassRule) Metadata() Metadata {
	return Metadata{
		ID: errorPathSilentPassID,
		Summary: "detects test error checks that never report a non-nil error as a failure",
		Documentation: "In a test, if err != nil { return } ends the test, or the subtest, as a pass, and continue moves a table loop to the next case, so an unexpected error is never reported; t.Log records it where nobody looks. Some tests do this on purpose, such as a case that either of two layers may reject, so the rule is in the restriction preset. It reports, in a function or function literal in a _test.go file that takes a *testing.T, *testing.B or testing.TB, an if statement whose condition compares a value of an error type with nil using != and whose body holds only bare returns, continue statements and calls to the test's Log or Logf.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFuncDecl},
		Categories: []Category{CategorySuspicious},
		KnownLimitations: []string{
			"Only the if statement's own body is checked; its else branch and later uses of the error do not change the report.",
			"A body that skips with t.Skip or fails the test is not reported, and neither is one that returns a value, including a bare return from a function with an error result, breaks out of a loop, or calls anything other than Log or Logf.",
			"Function literals passed to (*testing.F).Fuzz are not checked, because a fuzz target returns to reject an input it cannot use. Named functions passed to Fuzz, and helpers a fuzz target calls, are still checked.",
			"Error checks in closures that take no test, such as goroutine bodies, are not checked.",
			"No fix is offered, because whether the error is expected or should fail the test is a test decision.",
		},
		Examples: []Example{
			{
				Title: "Fail on an unexpected error",
				Incorrect: "got, err := Parse(in)\nif err != nil {\n\treturn\n}",
				Correct: "got, err := Parse(in)\nif err != nil {\n\tt.Fatal(err)\n}",
			},
		},
	}
}

func (errorPathSilentPassRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	declaration, _ := node.(*ast.FuncDecl)
	if declaration == nil || ctx == nil || ctx.Info() == nil || ctx.File() == nil {
		return nil, fmt.Errorf(
			"%s requires a function declaration and type information",
			errorPathSilentPassID,
		)
	}
	if declaration.Body == nil || !isTestFilePath(ctx.File().Path()) {
		return nil, nil
	}
	info := ctx.Info()
	findings := make([]Finding, 0)
	var findingErr error
	fuzzTargets := make(map[*ast.FuncLit]bool)
	var visit func(body *ast.BlockStmt, function *ast.FuncType)
	visit = func(body *ast.BlockStmt, function *ast.FuncType) {
		testing := functionTestingParameter(info, function) != nil
		// A bare return in a function with a named error result returns
		// the error to the caller.
		returnsError := false
		if function.Results != nil {
			for _, field := range function.Results.List {
				returnsError = returnsError ||
					implementsError(info.TypeOf(field.Type))
			}
		}
		ast.Inspect(
			body,
			func(node ast.Node) bool {
				if findingErr != nil {
					return false
				}
				switch value := node.(type) {
				case *ast.CallExpr:
					if testingCallTo(info, value, "Fuzz") {
						for _, argument := range value.Args {
							if literal, ok := ast.Unparen(
								argument,
							).(*ast.FuncLit);
								ok {
								fuzzTargets[literal] = true
							}
						}
					}
				case *ast.FuncLit:
					// A fuzz target returns to reject an input it cannot use,
					// as the Go fuzzing tutorial does.
					if !fuzzTargets[value] {
						visit(value.Body, value.Type)
					}
					return false
				case *ast.IfStmt:
					if !testing ||
						returnsError && blockHasBareReturn(value.Body) ||
						!silentErrorCheck(info, value) {
						return true
					}
					range_, err := ctx.Range(value.Cond)
					if err != nil {
						findingErr = err
						return false
					}
					findings = append(
						findings,
						Finding{
							MessageKey: errorPathSilentPassID,
							Message: "a non-nil error here is never reported as a test failure",
							Range: range_,
							Help: "fail with t.Fatal or t.Error, skip with t.Skip when the case cannot run, or say in a comment why the error is expected",
						},
					)
				}
				return true
			},
		)
	}
	visit(declaration.Body, declaration.Type)
	return findings, findingErr
}

// silentErrorCheck reports whether an if statement tests an error against
// nil with != and its body only returns without values, continues, or
// logs through the testing package.
func silentErrorCheck(info *types.Info, statement *ast.IfStmt) bool {
	comparison, _ := ast.Unparen(statement.Cond).(*ast.BinaryExpr)
	if comparison == nil || comparison.Op != token.NEQ || len(statement.Body.List) == 0 {
		return false
	}
	operand := comparison.X
	if isNilIdentifier(info, comparison.X) {
		operand = comparison.Y
	} else if !isNilIdentifier(info, comparison.Y) {
		return false
	}
	if !implementsError(info.TypeOf(operand)) {
		return false
	}
	for _, item := range statement.Body.List {
		switch value := item.(type) {
		case *ast.ReturnStmt:
			if len(value.Results) != 0 {
				return false
			}
		case *ast.BranchStmt:
			if value.Tok != token.CONTINUE {
				return false
			}
		case *ast.ExprStmt:
			if !testingLogCall(info, value.X) {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// blockHasBareReturn reports whether a block holds a return without results.
func blockHasBareReturn(body *ast.BlockStmt) bool {
	for _, statement := range body.List {
		if value, ok := statement.(*ast.ReturnStmt); ok && len(value.Results) == 0 {
			return true
		}
	}
	return false
}

// testingCallTo reports whether a call calls the named method of the
// testing package.
func testingCallTo(info *types.Info, call *ast.CallExpr, name string) bool {
	selector, _ := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if selector == nil {
		return false
	}
	method, _ := info.Uses[selector.Sel].(*types.Func)
	if method == nil {
		return false
	}
	called, ok := testingMethod(method)
	return ok && called == name
}

// implementsError reports whether a type is, or implements, error.
func implementsError(type_ types.Type) bool {
	errorInterface := errorType.Underlying().(*types.Interface)
	return type_ != nil && types.Implements(type_, errorInterface)
}

// testingLogCall reports whether an expression calls Log or Logf of the
// testing package.
func testingLogCall(info *types.Info, expression ast.Expr) bool {
	call, _ := ast.Unparen(expression).(*ast.CallExpr)
	return call != nil &&
		(testingCallTo(info, call, "Log") || testingCallTo(info, call, "Logf"))
}
