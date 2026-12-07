package rules

import (
	"go/ast"
	"go/types"
)

// builtinLengthOperand returns the argument of a call to the predeclared len
// when that argument is a plain variable or a chain of field selections on
// one, so that evaluating it twice yields the same value.
func builtinLengthOperand(info *types.Info, expression ast.Expr) (ast.Expr, bool) {
	call, ok := ast.Unparen(expression).(*ast.CallExpr)
	if !ok || len(call.Args) != 1 || call.Ellipsis.IsValid() {
		return nil, false
	}
	name, ok := ast.Unparen(call.Fun).(*ast.Ident)
	if !ok {
		return nil, false
	}
	if _, builtin := info.Uses[name].(*types.Builtin); !builtin || name.Name != "len" {
		return nil, false
	}
	operand := ast.Unparen(call.Args[0])
	if plainVariableRoot(info, operand) == nil {
		return nil, false
	}
	return operand, true
}

// plainVariableRoot returns the variable at the root of an identifier or a
// chain of field selections, or nil for any other expression.
func plainVariableRoot(info *types.Info, expression ast.Expr) *types.Var {
	switch typed := ast.Unparen(expression).(type) {
	case *ast.Ident:
		variable, _ := info.Uses[typed].(*types.Var)
		return variable
	case *ast.SelectorExpr:
		selection := info.Selections[typed]
		if selection == nil {
			variable, _ := info.Uses[typed.Sel].(*types.Var)
			return variable
		}
		if selection.Kind() == types.FieldVal {
			return plainVariableRoot(info, typed.X)
		}
	}
	return nil
}
