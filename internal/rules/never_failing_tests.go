package rules

import (
	"fmt"
	"go/ast"
	"go/token"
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
			"Only Test functions in _test.go files are checked. A test counts as able to fail when any of its subtests can. In a test that can fail, a subtest function literal passed to Run is reported on its own when it has no failure path, calls no function declared in a _test.go file, and only reads, without assigning to or taking the address of, explicitly or through a pointer method or by slicing an array, variables declared outside it whose types are numbers, booleans, strings, or arrays and structs of them; package variables count like local ones. A subtest that uses anything else, such as an assertion object, a suite, a harness, a closure, a pointer or a slice, is not reported, since it may fail or hand a result to the test through it. Of nested reportable subtests only the outermost is reported. A code path outside the test files that stores a testing value in its own package state is not seen. Tests that start with an unconditional skip are left to unconditionally-skipped-test, and subtests that do are not reported.",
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
// fail which have no failure path of their own and use nothing from the
// code around them through which they could fail the test or hand a
// result back to it.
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
				// A subtest that always skips never runs its own subtests.
				if unconditionalSkip(info, literal.Body) != nil {
					return false
				}
				if paths.body(literal.Body).fails ||
					!usesOnlyPlainOuterValues(ctx, paths, literal) {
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

// usesOnlyPlainOuterValues reports whether a subtest can neither fail the
// test nor hand it a result through anything declared outside it: every
// variable it uses from outside, including package variables, has a plain
// type, holding no testing value, function, interface or reference, and
// is only read, and it calls no function declared in a _test.go file,
// which may read package state the test set up. Calling a pointer method
// on an outer variable or slicing an outer array counts as a write, since
// both take its address.
func usesOnlyPlainOuterValues(
	ctx *TypesContext,
	paths *testFailureAnalysis,
	literal *ast.FuncLit,
) bool {
	outside := func(object types.Object) bool {
		return object.Pos() < literal.Pos() || object.Pos() >= literal.End()
	}
	written := make(map[*ast.Ident]bool)
	ast.Inspect(
		literal.Body,
		func(node ast.Node) bool {
			switch value := node.(type) {
			case *ast.AssignStmt:
				if value.Tok != token.DEFINE {
					for _, target := range value.Lhs {
						written[writtenVariable(paths.info, target)] = true
					}
				}
			case *ast.IncDecStmt:
				written[writtenVariable(paths.info, value.X)] = true
			case *ast.RangeStmt:
				if value.Tok == token.ASSIGN {
					written[writtenVariable(paths.info, value.Key)] = true
					written[writtenVariable(paths.info, value.Value)] = true
				}
			case *ast.UnaryExpr:
				if value.Op == token.AND {
					written[writtenVariable(paths.info, value.X)] = true
				}
			case *ast.SelectorExpr:
				if pointerMethodOnValue(paths.info, value) {
					written[writtenVariable(paths.info, value.X)] = true
				}
			case *ast.SliceExpr:
				if _, array := paths.info.TypeOf(value.X).Underlying().(*types.Array);
					array {
					written[writtenVariable(paths.info, value.X)] = true
				}
			}
			return true
		},
	)
	plain := true
	ast.Inspect(
		literal.Body,
		func(node ast.Node) bool {
			identifier, _ := node.(*ast.Ident)
			if identifier == nil || !plain {
				return plain
			}
			switch object := paths.info.Uses[identifier].(type) {
			case *types.Func:
				// Methods of generic types and helpers in another package's
				// export_test.go count by the file that declares them.
				plain = !isTestFilePath(
					ctx.
						fileSet.
						PositionFor(object.Origin().Pos(), false).
						Filename,
				)
			case *types.Var:
				if !object.IsField() && object.Parent() != nil && outside(object) {
					plain = !written[identifier] &&
						plainValueType(
							object.Type(),
							make(map[types.Type]bool),
						)
				}
			}
			return plain
		},
	)
	return plain
}

// pointerMethodOnValue reports whether a selector calls, or takes as a
// method value, a pointer-receiver method on an addressable value, which
// takes the value's address.
func pointerMethodOnValue(info *types.Info, selector *ast.SelectorExpr) bool {
	selection := info.Selections[selector]
	if selection == nil || selection.Kind() != types.MethodVal {
		return false
	}
	signature := selection.Obj().Type().(*types.Signature)
	_, pointerReceiver := signature.Recv().Type().(*types.Pointer)
	_, pointerValue := selection.Recv().Underlying().(*types.Pointer)
	return pointerReceiver && !pointerValue
}

// writtenVariable returns the variable an assigned or addressed expression
// writes through, such as rows for rows[i].n or Hits for counters.Hits.n,
// or nil.
func writtenVariable(info *types.Info, expression ast.Expr) *ast.Ident {
	for {
		switch value := expression.(type) {
		case *ast.Ident:
			return value
		case *ast.IndexExpr:
			expression = value.X
		case *ast.SelectorExpr:
			// counters.Hits names another package's variable.
			if identifier, ok := value.X.(*ast.Ident); ok {
				if _, imported := info.Uses[identifier].(*types.PkgName); imported {
					return value.Sel
				}
			}
			expression = value.X
		case *ast.StarExpr:
			expression = value.X
		case *ast.ParenExpr:
			expression = value.X
		default:
			return nil
		}
	}
}

// plainValueType reports whether a value of the type is copied whole and
// can hold no testing value, function, interface, pointer, slice, map or
// channel: numbers, booleans, strings, and arrays and structs of them.
func plainValueType(type_ types.Type, seen map[types.Type]bool) bool {
	if seen[type_] {
		return true
	}
	seen[type_] = true
	switch value := types.Unalias(type_).Underlying().(type) {
	case *types.Basic:
		return value.Kind() != types.UnsafePointer
	case *types.Array:
		return plainValueType(value.Elem(), seen)
	case *types.Struct:
		for index := range value.NumFields() {
			if !plainValueType(value.Field(index).Type(), seen) {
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
