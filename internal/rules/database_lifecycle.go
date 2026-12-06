package rules

import (
	"go/ast"
	"go/types"
	"strings"

	"golang.org/x/tools/go/types/typeutil"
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
// DB.BeginTx, and Conn.BeginTx, including methods promoted by embedding, and
// sqlx transactions from the Beginx and BeginTxx methods of sqlx.DB and
// sqlx.Conn.
func databaseBeginCall(info *types.Info, call *ast.CallExpr, result types.Type) bool {
	signature, _ := types.Unalias(info.TypeOf(call.Fun)).(*types.Signature)
	if signature != nil &&
		pgxTransactionResults(signature.Results()) &&
		strings.HasPrefix(strings.ToLower(calledName(call)), "begin") {
		return namedReceiver(result, pgxPackagePath, "Tx")
	}
	selector, _ := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	function, _ := selectionObject(info.Selections[selector]).(*types.Func)
	if function == nil || function.Pkg() == nil {
		return false
	}
	switch function.Pkg().Path() {
	case databaseSQLPackagePath:
		return namedReceiver(result, databaseSQLPackagePath, "Tx") &&
			sqlBeginMethod(function.Name(), declaredReceiver(function), len(call.Args))
	case sqlxPackagePath:
		receiver := declaredReceiver(function)
		return namedReceiver(result, sqlxPackagePath, "Tx") &&
			(function.Name() == "Beginx" || function.Name() == "BeginTxx") &&
			(namedReceiver(receiver, sqlxPackagePath, "DB") ||
				namedReceiver(receiver, sqlxPackagePath, "Conn"))
	}
	return false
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

const pgxpoolPackagePath = "github.com/jackc/pgx/v5/pgxpool"

// databaseCapKind says how the connection cap of a pool constructor is set.
type databaseCapKind uint8

const (
	// databaseCapNone marks a constructor of one dedicated connection.
	databaseCapNone databaseCapKind = iota
	// databaseCapSetter marks a *sql.DB-like result capped with
	// SetMaxOpenConns.
	databaseCapSetter
	// databaseCapConfig marks a constructor whose configuration argument
	// carries MaxConns.
	databaseCapConfig
	// databaseCapConnectionString marks a constructor whose connection
	// string carries pool_max_conns.
	databaseCapConnectionString
)

// databaseConstructor describes a function that opens database
// connections.
type databaseConstructor struct {
	// pool is true when the result is a connection pool rather than one
	// dedicated connection.
	pool bool
	// wraps is true when the constructor wraps a pool the caller already
	// opened, such as sqlx.NewDb, so it creates no connections itself.
	wraps bool
	capKind databaseCapKind
	// configArgument is the index of the configuration or connection
	// string argument for databaseCapConfig and databaseCapConnectionString.
	configArgument int
}

// databaseConstructors lists the functions, keyed by package path and name,
// that open database connections.
var databaseConstructors = map[string]databaseConstructor{
	databaseSQLPackagePath + ".Open": {pool: true, capKind: databaseCapSetter},
	databaseSQLPackagePath + ".OpenDB": {pool: true, capKind: databaseCapSetter},
	"github.com/jackc/pgx/v5/stdlib.OpenDB": {pool: true, capKind: databaseCapSetter},
	"github.com/jmoiron/sqlx.Open": {pool: true, capKind: databaseCapSetter},
	"github.com/jmoiron/sqlx.Connect": {pool: true, capKind: databaseCapSetter},
	"github.com/jmoiron/sqlx.MustConnect": {pool: true, capKind: databaseCapSetter},
	"github.com/jmoiron/sqlx.MustOpen": {pool: true, capKind: databaseCapSetter},
	"github.com/jmoiron/sqlx.ConnectContext": {pool: true, capKind: databaseCapSetter},
	"github.com/jmoiron/sqlx.NewDb": {pool: true, wraps: true, capKind: databaseCapSetter},
	"github.com/jackc/pgx/v4/stdlib.OpenDB": {pool: true, capKind: databaseCapSetter},
	pgxpoolPackagePath +
		".New": {pool: true, capKind: databaseCapConnectionString, configArgument: 1},
	pgxpoolPackagePath +
		".NewWithConfig": {pool: true, capKind: databaseCapConfig, configArgument: 1},
	"github.com/jackc/pgx/v4/pgxpool.Connect": {
		pool: true,
		capKind: databaseCapConnectionString,
		configArgument: 1,
	},
	"github.com/jackc/pgx/v4/pgxpool.ConnectConfig": {
		pool: true,
		capKind: databaseCapConfig,
		configArgument: 1,
	},
	pgxPackagePath + ".Connect": {},
	pgxPackagePath + ".ConnectConfig": {},
	"github.com/jackc/pgx/v4.Connect": {},
	"github.com/jackc/pgx/v4.ConnectConfig": {},
}

// databaseConstructorCall returns the constructor a call invokes.
func databaseConstructorCall(info *types.Info, call *ast.CallExpr) (databaseConstructor, bool) {
	function, _ := typeutil.Callee(info, call).(*types.Func)
	if function == nil || function.Pkg() == nil || function.Signature().Recv() != nil {
		return databaseConstructor{}, false
	}
	constructor, found := databaseConstructors[function.Pkg().Path() + "." + function.Name()]
	return constructor, found
}
