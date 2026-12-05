package rules

import (
	"go/ast"
	"go/types"
	"strings"
)

const pgxPackagePath = "github.com/jackc/pgx/v5"

// transactionCompletionArguments maps each supported transaction package to
// the argument count of its Commit and Rollback methods. pgx lifecycle
// methods take a context argument; database/sql methods do not.
var transactionCompletionArguments = map[string]int{databaseSQLPackagePath: 0, pgxPackagePath: 1}

// CompletesTransaction reports whether a Commit or Rollback method declared
// in packagePath and called with the given argument count ends a
// database/sql or pgx v5 transaction.
func CompletesTransaction(packagePath string, arguments int) bool {
	expected, known := transactionCompletionArguments[packagePath]
	return known && arguments == expected
}

// declaredReceiver returns the receiver type a method was declared on, so a
// method promoted through an embedded field or interface still matches the
// type that declared it.
func declaredReceiver(method *types.Func) types.Type {
	return method.Signature().Recv().Type()
}

// databaseBeginCall reports whether call starts a transaction whose result
// type is an owned database/sql.Tx or pgx v5 Tx. Any function or method
// whose name starts with Begin and that returns (pgx.Tx, error) starts a
// pgx transaction, which covers pool and connection wrappers while leaving
// getters such as Tx or TxFromContext alone; database/sql transactions come from DB.Begin,
// DB.BeginTx, and Conn.BeginTx, including methods promoted by embedding.
func databaseBeginCall(info *types.Info, call *ast.CallExpr, result types.Type) bool {
	signature, _ := types.Unalias(info.TypeOf(call.Fun)).(*types.Signature)
	if signature != nil &&
		pgxTransactionResults(signature.Results()) &&
		strings.HasPrefix(strings.ToLower(calledName(call)), "begin") {
		return namedReceiver(result, pgxPackagePath, "Tx")
	}
	selector, _ := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	function, _ := selectionObject(info.Selections[selector]).(*types.Func)
	return function != nil &&
		function.Pkg() != nil &&
		function.Pkg().Path() == databaseSQLPackagePath &&
		namedReceiver(result, databaseSQLPackagePath, "Tx") &&
		sqlBeginMethod(function.Name(), declaredReceiver(function), len(call.Args))
}

// calledName returns the name of the function or method a call names
// directly, or the empty string for a call through a value.
func calledName(call *ast.CallExpr) string {
	switch function := ast.Unparen(call.Fun).(type) {
	case *ast.Ident:
		return function.Name
	case *ast.SelectorExpr:
		return function.Sel.Name
	default:
		return ""
	}
}

func pgxTransactionResults(results *types.Tuple) bool {
	return results.Len() == 2 &&
		namedReceiver(results.At(0).Type(), pgxPackagePath, "Tx") &&
		isErrorType(results.At(1).Type())
}

func sqlBeginMethod(name string, receiver types.Type, arguments int) bool {
	databaseReceiver := namedReceiver(receiver, databaseSQLPackagePath, "DB")
	connectionReceiver := namedReceiver(receiver, databaseSQLPackagePath, "Conn")
	return name == "Begin" && databaseReceiver && arguments == 0 ||
		name == "BeginTx" && (databaseReceiver || connectionReceiver) && arguments == 2
}
