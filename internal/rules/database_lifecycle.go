package rules

import (
	"go/ast"
	"go/types"
)

const (
	pgxPackagePath = "github.com/jackc/pgx/v5"
	pgxpoolPackagePath = "github.com/jackc/pgx/v5/pgxpool"
)

// importsDatabaseLifecyclePackage reports whether a package can hold a
// database/sql or pgx v5 transaction without the type crossing a package
// boundary first. Pool-only packages receive pgx.Tx without importing pgx.
func importsDatabaseLifecyclePackage(package_ *types.Package) bool {
	return packageImports(package_, databaseSQLPackagePath) ||
		packageImports(package_, pgxPackagePath) ||
		packageImports(package_, pgxpoolPackagePath)
}

// transactionCompletionArguments maps each supported transaction package to
// the argument count of its Commit and Rollback methods. pgx lifecycle
// methods take a context argument; database/sql methods do not.
var transactionCompletionArguments = map[string]int{databaseSQLPackagePath: 0, pgxPackagePath: 1}

// databaseBeginCall reports whether call starts a transaction whose result
// type is an owned database/sql.Tx or pgx v5 Tx.
func databaseBeginCall(info *types.Info, call *ast.CallExpr, result types.Type) bool {
	selector, _ := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if selector == nil {
		return false
	}
	selection := info.Selections[selector]
	function, _ := selectionObject(selection).(*types.Func)
	if function == nil || function.Pkg() == nil {
		return false
	}
	receiver := selection.Recv()
	switch function.Pkg().Path() {
	case databaseSQLPackagePath:
		return namedReceiver(result, databaseSQLPackagePath, "Tx") &&
			sqlBeginMethod(function.Name(), receiver, len(call.Args))
	case pgxPackagePath, pgxpoolPackagePath:
		return namedReceiver(result, pgxPackagePath, "Tx") &&
			pgxBeginMethod(function.Name(), receiver, len(call.Args))
	default:
		return false
	}
}

func sqlBeginMethod(name string, receiver types.Type, arguments int) bool {
	databaseReceiver := namedReceiver(receiver, databaseSQLPackagePath, "DB")
	connectionReceiver := namedReceiver(receiver, databaseSQLPackagePath, "Conn")
	return name == "Begin" && databaseReceiver && arguments == 0 ||
		name == "BeginTx" && (databaseReceiver || connectionReceiver) && arguments == 2
}

func pgxBeginMethod(name string, receiver types.Type, arguments int) bool {
	connectionReceiver := namedReceiver(receiver, pgxPackagePath, "Conn") ||
		namedReceiver(receiver, pgxpoolPackagePath, "Pool") ||
		namedReceiver(receiver, pgxpoolPackagePath, "Conn")
	savepointReceiver := namedReceiver(receiver, pgxPackagePath, "Tx") ||
		namedReceiver(receiver, pgxpoolPackagePath, "Tx")
	return name == "Begin" && (connectionReceiver || savepointReceiver) && arguments == 1 ||
		name == "BeginTx" && connectionReceiver && arguments == 2
}
