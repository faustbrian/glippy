package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"

	"golang.org/x/tools/go/ssa"
)

const tautologicalTestAssertionID = "tautological-test-assertion"

const testifyAssertPath = "github.com/stretchr/testify/assert"

// testifyComparisons are the testify assertions that compare their expected
// and actual arguments.
var testifyComparisons = map[string]bool{
	"Equal": true,
	"EqualValues": true,
	"Exactly": true,
	"NotEqual": true,
	"NotEqualValues": true,
}

// converting are the testify comparisons that convert one argument to the
// other's type before comparing.
var converting = map[string]bool{"EqualValues": true, "NotEqualValues": true}

// testifyBooleans are the testify assertions that check one boolean.
var testifyBooleans = map[string]bool{"True": true, "False": true}

// testingFailures are the testing methods that fail the running test.
var testingFailures = map[string]bool{
	"Error": true,
	"Errorf": true,
	"Fail": true,
	"FailNow": true,
	"Fatal": true,
	"Fatalf": true,
}

type tautologicalTestAssertionRule struct{}

// NewTautologicalTestAssertionRule constructs the rule for test assertions
// whose outcome is fixed before the test runs.
func NewTautologicalTestAssertionRule() Rule {
	return tautologicalTestAssertionRule{}
}

func (tautologicalTestAssertionRule) Metadata() Metadata {
	return Metadata{
		ID: tautologicalTestAssertionID,
		Summary: "detects test assertions whose outcome is fixed before the test runs",
		Documentation: "A test checks the code under test by comparing what it produced with what was expected. When both sides of the comparison are fixed before the test runs, as in a := 5; if a != 5 { t.Fatal() }, or are the same value, as in want := got; if got != want { t.Fatal() }, the check passes or fails whatever the code does. The rule reports, in a _test.go file, a comparison that guards a t.Error, t.Errorf, t.Fail, t.FailNow, t.Fatal or t.Fatalf call, and a testify Equal, EqualValues, Exactly, NotEqual, NotEqualValues, True or False assertion, whose operands are each a constant written with literals or a local variable that SSA proves holds such a constant at the check, or whose operands SSA proves are the same value.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireSSA,
		Categories: []Category{CategorySuspicious},
		KnownLimitations: []string{
			"A constant counts only when it is written with literals, true, false, nil and conversions of them, and no part of it depends on the target's word size: an int, uint or uintptr outside the 32-bit range, or the complement of a uint, a uintptr or a named or alias type, such as ^uint(0). Named constants, such as runtime.GOOS or a package's own constants, are not treated as fixed, since they may differ between builds; a conversion to a named or alias integer type whose underlying type differs between build-constrained files is not detected except in a complement, values and conversions of named or alias float and complex types are not fixed, and testify EqualValues on two constants of different types is not reported, since it converts by type size.",
			"A local variable counts only when every assignment to it in the function stores such a constant and SSA proves the check reads one of them: a variable whose address is taken, that a closure writes, or that a loop changes is not reported.",
			"A comparison whose two operands are spelled the same is left to identical-operands; a testify assertion with the same argument twice is reported. Two operands that are the same value are reported only for types whose values always equal themselves: booleans, integers, strings, pointers, channels, and structs and arrays of them. Floats, complex numbers, interfaces and type parameters are not, since NaN is unequal to itself and an interface may hold an uncomparable value.",
			"Only the then-branch of an if statement is checked for a failure call, and a failure call inside a closure does not count. Testify assertions are recognized by package path and name, as package functions or Assertions methods.",
			"No fix is offered, because what the check should compare is a test decision.",
		},
		Examples: []Example{
			{
				Title: "Compare what the code produced",
				Incorrect: "got := 5\nParse(\"5\")\nif got != 5 {\n\tt.Fatalf(\"got %d\", got)\n}",
				Correct: "got := Parse(\"5\")\nif got != 5 {\n\tt.Fatalf(\"got %d\", got)\n}",
			},
		},
	}
}

func (tautologicalTestAssertionRule) RequiresSSADebug() {}

func (tautologicalTestAssertionRule) RunSSA(ctx *SSAContext) ([]Finding, error) {
	if ctx == nil || ctx.Function() == nil || ctx.Syntax() == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"%s requires a complete SSA context",
			tautologicalTestAssertionID,
		)
	}
	if ctx.File() == nil || !isTestFilePath(ctx.File().Path()) {
		return nil, nil
	}
	check := fixedCheck{ctx: ctx, info: ctx.Info(), function: ctx.Function()}
	findings := make([]Finding, 0)
	var failure error
	inspectOwnedFunction(
		ctx.Function(),
		ctx.Syntax(),
		func(node ast.Node) {
			if failure != nil {
				return
			}
			at, message := check.node(node)
			if at == nil {
				return
			}
			range_, err := ctx.Range(at)
			if err != nil {
				failure = err
				return
			}
			findings = append(
				findings,
				Finding{
					MessageKey: tautologicalTestAssertionID,
					Message: message,
					Range: range_,
					Help: "compare the result of the code under test with the expected value",
				},
			)
		},
	)
	if failure != nil {
		return nil, failure
	}
	return findings, nil
}

const (
	fixedSidesMessage = "both sides of this check are fixed before the test runs, so its outcome never depends on the code under test"
	sameValueMessage = "both sides of this check are the same value, so its outcome never depends on the code under test"
	fixedValueMessage = "the value this assertion checks is fixed before the test runs, so its outcome never depends on the code under test"
)

// fixedCheck classifies the checks of one SSA function.
type fixedCheck struct {
	ctx *SSAContext
	info *types.Info
	function *ssa.Function
}

// node returns the expression to report and its message when the node is a
// check whose outcome is fixed, or nil.
func (c fixedCheck) node(node ast.Node) (ast.Expr, string) {
	switch value := node.(type) {
	case *ast.IfStmt:
		comparison, _ := ast.Unparen(value.Cond).(*ast.BinaryExpr)
		if comparison == nil ||
			!comparisonOperator(comparison.Op) ||
			!c.failsTest(value.Body) {
			return nil, ""
		}
		if types.ExprString(comparison.X) == types.ExprString(comparison.Y) {
			return nil, ""
		}
		if message := c.pair(comparison.X, comparison.Y); message != "" {
			return comparison, message
		}
	case *ast.CallExpr:
		name, arguments := c.testifyAssertion(value)
		switch {
		case testifyComparisons[name] && len(arguments) >= 2:
			if converting[name] &&
				!types.Identical(
					c.info.TypeOf(arguments[0]),
					c.info.TypeOf(arguments[1]),
				) &&
				c.fixed(arguments[0]) &&
				c.fixed(arguments[1]) {
				// EqualValues converts between types by their size, which
				// depends on the target, so two constants of different
				// types may compare differently between builds.
				return nil, ""
			}
			if message := c.pair(arguments[0], arguments[1]); message != "" {
				return value, message
			}
		case testifyBooleans[name] && len(arguments) >= 1 && c.fixed(arguments[0]):
			return value, fixedValueMessage
		}
	}
	return nil, ""
}

// pair returns the message for two compared operands that are both fixed
// or are the same value, or "".
func (c fixedCheck) pair(left, right ast.Expr) string {
	if c.fixed(left) && c.fixed(right) {
		return fixedSidesMessage
	}
	leftValue, leftAddress := c.function.ValueForExpr(left)
	rightValue, rightAddress := c.function.ValueForExpr(right)
	if leftValue == nil || leftAddress || rightAddress || leftValue != rightValue {
		return ""
	}
	if !reflexiveEquality(c.info.TypeOf(left)) {
		return ""
	}
	return sameValueMessage
}

// reflexiveEquality reports whether every value of the type equals itself:
// booleans, integers, strings, pointers and channels, and structs and
// arrays built only from them. A float or complex NaN is unequal to
// itself, an interface or type parameter may hold one, and comparing an
// interface that holds an uncomparable value panics.
func reflexiveEquality(type_ types.Type) bool {
	switch value := types.Unalias(type_).Underlying().(type) {
	case *types.Basic:
		return value.Info() & (types.IsBoolean | types.IsInteger | types.IsString) != 0 ||
			value.Kind() == types.UnsafePointer
	case *types.Pointer, *types.Chan:
		return true
	case *types.Array:
		return reflexiveEquality(value.Elem())
	case *types.Struct:
		for index := range value.NumFields() {
			if !reflexiveEquality(value.Field(index).Type()) {
				return false
			}
		}
		return true
	}
	return false
}

// fixed reports whether an operand is a constant written with literals, or
// a local variable, not of a named float or complex type, whose every
// assignment stores one and that SSA proves holds a constant where it is
// read.
func (c fixedCheck) fixed(expression ast.Expr) bool {
	expression = ast.Unparen(expression)
	if buildIndependentConstant(c.info, expression) {
		return true
	}
	identifier, _ := expression.(*ast.Ident)
	if identifier == nil {
		return false
	}
	variable, _ := c.info.Uses[identifier].(*types.Var)
	body := c.ctx.Syntax()
	if variable == nil ||
		variable.Pos() < body.Pos() ||
		variable.Pos() >= body.End() ||
		buildDependentPrecision(variable.Type()) {
		return false
	}
	value, address := c.function.ValueForExpr(identifier)
	if _, constant := value.(*ssa.Const); !constant || address {
		return false
	}
	return c.literalAssignments(body, variable)
}

// literalAssignments reports whether every declaration of and assignment
// to the variable in the function stores a literal constant or, for a var
// declaration without a value, its zero value.
func (c fixedCheck) literalAssignments(body ast.Node, variable *types.Var) bool {
	literal := true
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			switch value := node.(type) {
			case *ast.AssignStmt:
				for index, target := range value.Lhs {
					if c.names(target, variable) {
						literal = literal &&
							(value.Tok == token.ASSIGN ||
								value.Tok == token.DEFINE) &&
							len(value.Lhs) == len(value.Rhs) &&
							buildIndependentConstant(
								c.info,
								ast.Unparen(value.Rhs[index]),
							)
					}
				}
			case *ast.ValueSpec:
				for index, name := range value.Names {
					if c.info.Defs[name] == variable && len(value.Values) != 0 {
						literal = literal &&
							len(value.Names) == len(value.Values) &&
							buildIndependentConstant(
								c.info,
								ast.Unparen(value.Values[index]),
							)
					}
				}
			case *ast.IncDecStmt:
				literal = literal && !c.names(value.X, variable)
			case *ast.RangeStmt:
				literal = literal &&
					!c.names(value.Key, variable) &&
					!c.names(value.Value, variable)
			}
			return literal
		},
	)
	return literal
}

// names reports whether an expression is an identifier for the variable.
func (c fixedCheck) names(expression ast.Expr, variable *types.Var) bool {
	identifier, _ := ast.Unparen(expression).(*ast.Ident)
	return identifier != nil &&
		(c.info.Defs[identifier] == variable || c.info.Uses[identifier] == variable)
}

// failsTest reports whether a block calls a testing method that fails the
// test, outside any closure.
func (c fixedCheck) failsTest(block *ast.BlockStmt) bool {
	fails := false
	ast.Inspect(
		block,
		func(node ast.Node) bool {
			if _, closure := node.(*ast.FuncLit); closure || fails {
				return false
			}
			call, _ := node.(*ast.CallExpr)
			if call == nil {
				return true
			}
			selector, _ := ast.Unparen(call.Fun).(*ast.SelectorExpr)
			if selector == nil {
				return true
			}
			method, _ := c.info.Uses[selector.Sel].(*types.Func)
			if method == nil {
				return true
			}
			name, ok := testingMethod(method)
			fails = ok && testingFailures[name]
			return true
		},
	)
	return fails
}

// testifyAssertion returns the name of a testify assert or require call,
// as a package function or an Assertions method, and its arguments after
// the testing value, or "".
func (c fixedCheck) testifyAssertion(call *ast.CallExpr) (string, []ast.Expr) {
	return testifyAssertionCall(c.info, call)
}

// testifyAssertionCall returns the name of a testify assert or require
// call, as a package function or an Assertions method, and its arguments
// after the testing value, or "".
func testifyAssertionCall(info *types.Info, call *ast.CallExpr) (string, []ast.Expr) {
	selector, _ := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if selector == nil {
		return "", nil
	}
	function, _ := info.Uses[selector.Sel].(*types.Func)
	if function == nil || function.Pkg() == nil {
		return "", nil
	}
	path := function.Pkg().Path()
	if path != testifyAssertPath && path != testifyRequirePath {
		return "", nil
	}
	if function.Type().(*types.Signature).Recv() != nil {
		if selection := info.Selections[selector];
			selection != nil &&
				selection.Kind() == types.MethodExpr &&
				len(call.Args) != 0 {
			// (*assert.Assertions).True(is, x) passes the receiver first.
			return function.Name(), call.Args[1:]
		}
		return function.Name(), call.Args
	}
	if len(call.Args) == 0 {
		return "", nil
	}
	return function.Name(), call.Args[1:]
}

// buildIndependentConstant reports whether an expression is a constant written only
// with literals, true, false, nil, operators and conversions, so that it
// has the same value in every build.
func buildIndependentConstant(info *types.Info, expression ast.Expr) bool {
	value := info.Types[expression]
	if value.Value == nil && !value.IsNil() {
		return false
	}
	literal := true
	ast.Inspect(
		expression,
		func(node ast.Node) bool {
			if expression, ok := node.(ast.Expr);
				ok && targetSizedConstant(info, expression) {
				// Its value differs between 32-bit and 64-bit targets.
				literal = false
				return false
			}
			switch value := node.(type) {
			case nil, *ast.BasicLit, *ast.ParenExpr, *ast.UnaryExpr, *ast.BinaryExpr:
			case *ast.Ident:
				object := info.Uses[value]
				literal = literal &&
					object != nil &&
					object.Parent() == types.Universe &&
					!isTypeName(object)
			case *ast.CallExpr:
				// A conversion: only the operand is checked, except that a
				// named or alias float or complex type, which build-constrained
				// files may declare with different precisions, rounds
				// differently between builds.
				literal = literal &&
					info.Types[value.Fun].IsType() &&
					len(value.Args) == 1 &&
					!buildDependentPrecision(info.TypeOf(value.Fun)) &&
					buildIndependentConstant(info, ast.Unparen(value.Args[0]))
				return false
			default:
				literal = false
			}
			return literal
		},
	)
	return literal
}

// targetSizedConstant reports whether a constant expression's value depends
// on the target's word size: an int, uint or uintptr outside the 32-bit
// range, or the complement of a uint or uintptr, which is all ones in the
// target's width.
func targetSizedConstant(info *types.Info, expression ast.Expr) bool {
	if unary, _ := expression.(*ast.UnaryExpr); unary != nil && unary.Op == token.XOR {
		// A named or alias type may be declared with different widths in
		// build-constrained files, so only a predeclared fixed-width type's
		// complement is the same everywhere.
		basic, predeclared := info.TypeOf(unary.X).(*types.Basic)
		if !predeclared || basic.Kind() == types.Uint || basic.Kind() == types.Uintptr {
			return true
		}
	}
	return architectureSizedConstantValue(info.TypeOf(expression), info.Types[expression].Value)
}

// buildDependentPrecision reports whether a type is a named or alias type
// whose underlying type is a float or complex type, which build-constrained
// files may declare with different precisions.
func buildDependentPrecision(type_ types.Type) bool {
	if _, predeclared := type_.(*types.Basic); predeclared {
		return false
	}
	basic, _ := types.Unalias(type_).Underlying().(*types.Basic)
	return basic != nil && basic.Info() & (types.IsFloat | types.IsComplex) != 0
}

func isTypeName(object types.Object) bool {
	_, ok := object.(*types.TypeName)
	return ok
}
