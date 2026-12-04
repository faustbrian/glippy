package rules

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
)

type testFailureOmitsValueRule struct{}

// NewTestFailureOmitsValueRule constructs the rule for test failures that
// hide an unexpected non-empty value.
func NewTestFailureOmitsValueRule() Rule {
	return testFailureOmitsValueRule{}
}

func (testFailureOmitsValueRule) Metadata() Metadata {
	return Metadata{
		ID: "test-failure-omits-value",
		Summary: "detects test failures for unexpected non-empty values that do not show the value",
		Documentation: "A test that fails because a slice, map, string, or channel is unexpectedly non-empty usually needs the unexpected contents to diagnose the failure. Reporting only a fixed message forces a rerun with extra logging. Including the value in the failure message, for example with %v, shows what was left over.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetPedantic},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeIfStmt},
		Categories: []Category{CategoryMaintainability},
		KnownLimitations: []string{
			"Only a direct len comparison that proves the value non-empty, such as len(value) != 0, len(value) > 0, or len(value) >= 1, guards the failure.",
			"The checked value must be built from identifiers, field selections, dereferences, and index expressions without calls; any use of its root variable anywhere in the branch counts as showing the value.",
			"Only direct Error, Errorf, Fatal, and Fatalf calls from the standard testing package are recognized; assertion libraries and custom helpers are not.",
			"A value that must stay out of test output, such as a secret, is a deliberate exception and should carry a reasoned suppression.",
			"No fix is offered because choosing the message and the formatting verb is a readability decision.",
		},
		Examples: []Example{
			{
				Title: "Show the leftover items",
				Incorrect: "if len(items) != 0 { t.Fatal(\"unexpected items\") }",
				Correct: "if len(items) != 0 { t.Fatalf(\"unexpected items: %v\", items) }",
			},
		},
	}
}

func (testFailureOmitsValueRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	statement, ok := node.(*ast.IfStmt)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"test-failure-omits-value requires an if statement and type information",
		)
	}
	info := ctx.Info()
	checked := nonEmptyLengthOperand(info, statement.Cond)
	if checked == nil {
		return nil, nil
	}
	root := callFreeValueRoot(info, checked)
	if root == nil || expressionUsesObject(info, statement.Body, root) {
		return nil, nil
	}
	failure := firstTestingFailureCall(info, statement.Body)
	if failure == nil {
		return nil, nil
	}
	range_, err := ctx.Range(failure)
	if err != nil {
		return nil, err
	}
	return []Finding{
		{
			MessageKey: "test-failure-omits-value",
			Message: "test failure for an unexpected non-empty value does not show the value",
			Range: range_,
			Help: "include the value in the failure message, for example with %v",
		},
	}, nil
}

// nonEmptyLengthOperand returns the operand of a built-in len call when the
// condition is true exactly when that operand is non-empty.
func nonEmptyLengthOperand(info *types.Info, condition ast.Expr) ast.Expr {
	comparison, _ := ast.Unparen(condition).(*ast.BinaryExpr)
	if comparison == nil {
		return nil
	}
	if operand := builtinLenOperand(info, comparison.X); operand != nil {
		if lengthComparisonProvesNonEmpty(comparison.Op, constantInt(info, comparison.Y)) {
			return operand
		}
		return nil
	}
	if operand := builtinLenOperand(info, comparison.Y); operand != nil {
		if lengthComparisonProvesNonEmpty(
			mirroredComparison(comparison.Op),
			constantInt(info, comparison.X),
		) {
			return operand
		}
	}
	return nil
}

func builtinLenOperand(info *types.Info, expression ast.Expr) ast.Expr {
	call, _ := ast.Unparen(expression).(*ast.CallExpr)
	if call == nil || len(call.Args) != 1 || call.Ellipsis.IsValid() {
		return nil
	}
	identifier, _ := ast.Unparen(call.Fun).(*ast.Ident)
	if identifier == nil || info.Uses[identifier] != types.Universe.Lookup("len") {
		return nil
	}
	return call.Args[0]
}

// constantInt reports the exact integer value of a constant expression. It
// returns -1 when the expression is not a representable integer constant.
func constantInt(info *types.Info, expression ast.Expr) int64 {
	value := info.Types[expression].Value
	if value == nil || value.Kind() != constant.Int {
		return -1
	}
	exact, ok := constant.Int64Val(value)
	if !ok || exact < 0 {
		return -1
	}
	return exact
}

func lengthComparisonProvesNonEmpty(operator token.Token, bound int64) bool {
	switch {
	case operator == token.NEQ && bound == 0:
		return true
	case operator == token.GTR && bound == 0:
		return true
	case operator == token.GEQ && bound == 1:
		return true
	default:
		return false
	}
}

func mirroredComparison(operator token.Token) token.Token {
	switch operator {
	case token.LSS:
		return token.GTR
	case token.LEQ:
		return token.GEQ
	case token.GTR:
		return token.LSS
	case token.GEQ:
		return token.LEQ
	default:
		return operator
	}
}

// callFreeValueRoot returns the variable at the root of an expression built
// only from identifiers, selections, dereferences, and index expressions.
func callFreeValueRoot(info *types.Info, expression ast.Expr) types.Object {
	switch value := ast.Unparen(expression).(type) {
	case *ast.Ident:
		variable, _ := info.ObjectOf(value).(*types.Var)
		if variable == nil {
			return nil
		}
		return variable
	case *ast.SelectorExpr:
		if selection := info.Selections[value];
			selection == nil || selection.Kind() != types.FieldVal {
			return nil
		}
		return callFreeValueRoot(info, value.X)
	case *ast.StarExpr:
		return callFreeValueRoot(info, value.X)
	case *ast.IndexExpr:
		if !callFree(value.Index) {
			return nil
		}
		return callFreeValueRoot(info, value.X)
	default:
		return nil
	}
}

func callFree(expression ast.Expr) bool {
	free := true
	ast.Inspect(
		expression,
		func(current ast.Node) bool {
			if _, call := current.(*ast.CallExpr); call {
				free = false
			}
			return free
		},
	)
	return free
}

// firstTestingFailureCall returns the first direct Error, Errorf, Fatal, or
// Fatalf call from the testing package among the branch's statements.
func firstTestingFailureCall(info *types.Info, body *ast.BlockStmt) *ast.CallExpr {
	for _, statement := range body.List {
		expression, _ := statement.(*ast.ExprStmt)
		if expression == nil {
			continue
		}
		call, _ := ast.Unparen(expression.X).(*ast.CallExpr)
		if call != nil && isTestingFailureCall(info, call) {
			return call
		}
	}
	return nil
}

func isTestingFailureCall(info *types.Info, call *ast.CallExpr) bool {
	selector, _ := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if selector == nil {
		return false
	}
	selection := info.Selections[selector]
	if selection == nil || selection.Kind() != types.MethodVal {
		return false
	}
	function, _ := selection.Obj().(*types.Func)
	if function == nil || function.Pkg() == nil || function.Pkg().Path() != "testing" {
		return false
	}
	switch function.Name() {
	case "Error", "Errorf", "Fatal", "Fatalf":
		return true
	default:
		return false
	}
}
