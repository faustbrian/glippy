package rules

import (
	"go/ast"
	"go/types"

	"golang.org/x/tools/go/types/typeutil"
)

// sqlxTransactionHelperMethods lists the *sqlx.Tx methods that run no
// statement, so they still work after Commit or Rollback.
var sqlxTransactionHelperMethods = map[string]bool{
	"BindNamed": true,
	"DriverName": true,
	"Rebind": true,
	"Unsafe": true,
}

// ownedValueObject returns the object of the value an expression refers to
// for ownership tracking. An identifier refers to its own object. The
// embedded *sql.Tx of an *sqlx.Tx, tx.Tx, and the copy tx.Unsafe() returns
// share one database transaction with tx, so they refer to tx's object.
func ownedValueObject(info *types.Info, expression ast.Expr) types.Object {
	for {
		switch current := ast.Unparen(expression).(type) {
		case *ast.Ident:
			return info.ObjectOf(current)
		case *ast.SelectorExpr:
			selection := info.Selections[current]
			if selection == nil ||
				selection.Kind() != types.FieldVal ||
				len(selection.Index()) != 1 ||
				!selection.Obj().(*types.Var).Embedded() ||
				!namedReceiver(selection.Recv(), sqlxPackagePath, "Tx") {
				return nil
			}
			expression = current.X
		case *ast.CallExpr:
			selector, _ := ast.Unparen(current.Fun).(*ast.SelectorExpr)
			if selector == nil ||
				len(current.Args) != 0 ||
				sqlxTransactionMethod(info, selector) != "Unsafe" {
				return nil
			}
			expression = selector.X
		default:
			return nil
		}
	}
}

// sqlxTransactionMethod returns the name of the method a selector calls when
// it is declared by sqlx on *sqlx.Tx, or the empty string.
func sqlxTransactionMethod(info *types.Info, selector *ast.SelectorExpr) string {
	selection := info.Selections[selector]
	function, _ := selectionObject(selection).(*types.Func)
	if function == nil ||
		function.Pkg() == nil ||
		function.Pkg().Path() != sqlxPackagePath ||
		selection.Kind() != types.MethodVal ||
		!namedReceiver(declaredReceiver(function), sqlxPackagePath, "Tx") {
		return ""
	}
	return function.Name()
}

// sqlxMustBeginCall reports whether call is sqlx DB.MustBegin or
// DB.MustBeginTx, which panic instead of returning an acquisition error.
func sqlxMustBeginCall(info *types.Info, call *ast.CallExpr) bool {
	selector, _ := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	function, _ := selectionObject(info.Selections[selector]).(*types.Func)
	return function != nil &&
		function.Pkg() != nil &&
		function.Pkg().Path() == sqlxPackagePath &&
		(function.Name() == "MustBegin" || function.Name() == "MustBeginTx") &&
		namedReceiver(declaredReceiver(function), sqlxPackagePath, "DB")
}

// sqlxTransactionBorrow reports whether a call to a package-level sqlx
// function, such as sqlx.Get(tx, &value, query), only runs a statement on
// the transaction passed at argument index. These functions take the
// transaction as a query interface, such as sqlx.Queryer or sqlx.Execer,
// and neither complete nor keep it.
func sqlxTransactionBorrow(
	info *types.Info,
	call *ast.CallExpr,
	index int,
	object types.Object,
) bool {
	if object == nil ||
		!namedReceiver(object.Type(), sqlxPackagePath, "Tx") &&
			!namedReceiver(object.Type(), databaseSQLPackagePath, "Tx") {
		return false
	}
	function, _ := typeutil.Callee(info, call).(*types.Func)
	if function == nil ||
		function.Pkg() == nil ||
		function.Pkg().Path() != sqlxPackagePath ||
		function.Signature().Recv() != nil {
		return false
	}
	parameters := function.Signature().Params()
	if index >= parameters.Len() {
		return false
	}
	_, isInterface := parameters.At(index).Type().Underlying().(*types.Interface)
	return isInterface
}
