package rules

import (
	"go/ast"
	"go/token"
	"go/types"
	"strings"
)

// querySourceNodes are the node interests of a rule that reads query sources
// through querySources. Such a rule also sets RunOnGenerated, because sqlc
// writes its queries into generated files.
var querySourceNodes = []NodeKind{NodeCallExpr, NodeFile}

// querySource is one compile-time constant SQL text that reaches the
// database.
type querySource struct {
	// Text is the constant SQL text.
	Text string
	// Node is where findings about the text are reported: the query argument
	// of a call, or the value of an sqlc query constant.
	Node ast.Expr
	// Method names the recognized call, such as pgx.Conn.Exec. It is empty
	// for an sqlc query constant.
	Method string
	// Constant is the named constant holding the text, or nil when the
	// argument is a literal or a constant expression.
	Constant *types.Const
	// SQLCQuery is the query name from an sqlc constant's "-- name:" line and
	// SQLCFile the .sql file named by the generated file's "// source:" line.
	SQLCQuery string
	SQLCFile string
}

// Origin describes where the text comes from, for messages and help.
func (s querySource) Origin() string {
	if s.SQLCQuery != "" {
		origin := "sqlc query " + s.SQLCQuery
		if s.SQLCFile != "" {
			origin += " in " + s.SQLCFile
		}
		return origin
	}
	if s.Constant != nil {
		return "constant " + s.Constant.Name() + " passed to " + s.Method
	}
	return "query passed to " + s.Method
}

// queryArguments maps a package path, receiver type name, and method name to
// the index of the method's SQL text argument. database/sql Stmt and pgx
// prepared-statement execution take no SQL text, so they are absent.
var queryArguments = map[string]map[string]map[string]int{
	"database/sql": {
		"DB": sqlQueryArguments,
		"Tx": sqlQueryArguments,
		"Conn": sqlQueryArguments,
	},
	"github.com/jackc/pgx/v5": {
		"Conn": pgxQueryArguments,
		"Tx": pgxQueryArguments,
		"Batch": {"Queue": 0},
	},
	"github.com/jackc/pgx/v5/pgxpool": {
		"Pool": pgxQueryArguments,
		"Conn": pgxQueryArguments,
		"Tx": pgxQueryArguments,
	},
}

var sqlQueryArguments = map[string]int{
	"Exec": 0,
	"Query": 0,
	"QueryRow": 0,
	"Prepare": 0,
	"ExecContext": 1,
	"QueryContext": 1,
	"QueryRowContext": 1,
	"PrepareContext": 1,
}

var pgxQueryArguments = map[string]int{"Exec": 1, "Query": 1, "QueryRow": 1, "Prepare": 2}

// querySources returns the constant SQL texts that node supplies: the
// constant query argument of a recognized call outside generated files, or
// every sqlc query constant of an sqlc-generated file. Non-constant query
// text, such as a fmt.Sprintf result, supplies nothing.
func querySources(ctx *TypesContext, node ast.Node) []querySource {
	file := ctx.Syntax()
	switch value := node.(type) {
	case *ast.CallExpr:
		if file == nil || ast.IsGenerated(file) {
			return nil
		}
		if source, ok := callQuerySource(ctx.Info(), value); ok {
			return []querySource{source}
		}
	case *ast.File:
		return sqlcQuerySources(ctx.Info(), value)
	}
	return nil
}

// callQuerySource returns the constant query argument of a recognized
// database call.
func callQuerySource(info *types.Info, call *ast.CallExpr) (querySource, bool) {
	index, method, ok := queryArgument(info, call)
	if !ok || index >= len(call.Args) {
		return querySource{}, false
	}
	argument := call.Args[index]
	text, ok := constantString(info, argument)
	if !ok {
		return querySource{}, false
	}
	return querySource{
		Text: text,
		Node: argument,
		Method: method,
		Constant: namedConstant(info, argument),
	}, true
}

// queryArgument returns the index of the SQL argument of a database call and
// the call's name: a pgx or database/sql method from queryArguments, or a
// wrapper whose method has the name and parameters of one.
func queryArgument(info *types.Info, call *ast.CallExpr) (int, string, bool) {
	if target, ok := resolveMethodCall(info, call); ok {
		if index, ok := queryArguments[target.path][target.typeName][target.method]; ok {
			return index, target.qualifiedName(), true
		}
	}
	return wrapperQueryArgument(info, call)
}

// wrapperQueryArgument recognizes a method of any interface or concrete type
// shaped like pgx's or database/sql's query methods: Exec, Query, or
// QueryRow taking (context.Context, string, ...any) or (string, ...any), or
// ExecContext, QueryContext, or QueryRowContext taking
// (context.Context, string, ...any). The string parameter may have any type
// whose underlying type is string. It returns the SQL argument's index and
// the method's name.
func wrapperQueryArgument(info *types.Info, call *ast.CallExpr) (int, string, bool) {
	selector, _ := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if selector == nil {
		return 0, "", false
	}
	selection := info.Selections[selector]
	if selection == nil || selection.Kind() != types.MethodVal {
		return 0, "", false
	}
	function := selection.Obj().(*types.Func)
	index, ok := wrapperQueryIndex(function)
	if !ok {
		return 0, "", false
	}
	return index, wrapperName(function), true
}

// wrapperQueryIndex returns the index of the SQL parameter of a method
// shaped like a pgx or database/sql query method, as wrapperQueryArgument
// describes.
func wrapperQueryIndex(function *types.Func) (int, bool) {
	if function.Pkg() != nil && nonPostgresQueryPackages[function.Pkg().Path()] {
		return 0, false
	}
	signature := function.Signature()
	parameters := signature.Params()
	if signature.Recv() == nil ||
		!signature.Variadic() ||
		!emptyInterfaceSlice(parameters.At(parameters.Len() - 1).Type()) {
		return 0, false
	}
	index := -1
	switch name := function.Name(); {
	case parameters.Len() == 3 &&
		contextType(parameters.At(0).Type()) &&
		(wrapperMethods[name] || wrapperContextMethods[name]):
		index = 1
	case parameters.Len() == 2 && wrapperMethods[name]:
		index = 0
	}
	if index < 0 || !stringType(parameters.At(index).Type()) {
		return 0, false
	}
	return index, true
}

// nonPostgresQueryPackages declare query methods shaped like pgx's for
// languages other than PostgreSQL. Cassandra's CQL scans cleanly as SELECT,
// so rules about PostgreSQL semantics would misfire on it.
var nonPostgresQueryPackages = map[string]bool{
	"github.com/gocql/gocql": true,
	"github.com/apache/cassandra-gocql-driver/v2": true,
}

var wrapperMethods = map[string]bool{"Exec": true, "Query": true, "QueryRow": true}

var wrapperContextMethods = map[string]bool{
	"ExecContext": true,
	"QueryContext": true,
	"QueryRowContext": true,
}

// wrapperName names a wrapper method by its declaring type, such as
// postgres.Work.Exec, or by the method alone for an unnamed interface.
func wrapperName(function *types.Func) string {
	receiver := types.Unalias(function.Signature().Recv().Type())
	if pointer, ok := receiver.(*types.Pointer); ok {
		receiver = types.Unalias(pointer.Elem())
	}
	if named, ok := receiver.(*types.Named); ok && named.Obj().Pkg() != nil {
		return named.Obj().Pkg().Name() + "." + named.Obj().Name() + "." + function.Name()
	}
	return function.Name()
}

func contextType(type_ types.Type) bool {
	named, ok := types.Unalias(type_).(*types.Named)
	return ok &&
		named.Obj().Pkg() != nil &&
		named.Obj().Pkg().Path() == "context" &&
		named.Obj().Name() == "Context"
}

func stringType(type_ types.Type) bool {
	basic, ok := type_.Underlying().(*types.Basic)
	return ok && basic.Kind() == types.String
}

// emptyInterfaceSlice reports whether the type of a variadic parameter is
// []any. A variadic parameter's type is always a slice. A type parameter
// constrained by any is not the empty interface: its instances are concrete.
func emptyInterfaceSlice(type_ types.Type) bool {
	element := types.Unalias(type_.Underlying().(*types.Slice).Elem())
	if _, parameter := element.(*types.TypeParam); parameter {
		return false
	}
	interface_, ok := element.Underlying().(*types.Interface)
	return ok && interface_.Empty()
}

// sqlcQuerySources returns the query constants of a file sqlc generated: the
// top-level string constants whose value starts with "-- name:".
func sqlcQuerySources(info *types.Info, file *ast.File) []querySource {
	sqlFile, ok := sqlcSource(file)
	if !ok {
		return nil
	}
	var sources []querySource
	for _, declaration := range file.Decls {
		general, _ := declaration.(*ast.GenDecl)
		if general == nil || general.Tok != token.CONST {
			continue
		}
		for _, spec := range general.Specs {
			valueSpec := spec.(*ast.ValueSpec)
			for index, value := range valueSpec.Values {
				text, ok := constantString(info, value)
				if !ok || !strings.HasPrefix(text, sqlcNamePrefix) {
					continue
				}
				query, _, _ := strings.Cut(
					strings.TrimPrefix(text, sqlcNamePrefix),
					"\n",
				)
				fields := strings.Fields(query)
				sqlcQuery := valueSpec.Names[index].Name
				if len(fields) > 0 {
					sqlcQuery = fields[0]
				}
				sources = append(
					sources,
					querySource{
						Text: text,
						Node: value,
						Constant: namedConstant(
							info,
							valueSpec.Names[index],
						),
						SQLCQuery: sqlcQuery,
						SQLCFile: sqlFile,
					},
				)
			}
		}
	}
	return sources
}

const sqlcNamePrefix = "-- name:"

// sqlcSource reports whether sqlc generated the file and returns the query
// file its "// source:" header line names, if any.
func sqlcSource(file *ast.File) (string, bool) {
	if !ast.IsGenerated(file) {
		return "", false
	}
	generated := false
	sqlFile := ""
	for _, group := range file.Comments {
		if group.Pos() > file.Package {
			break
		}
		for _, comment := range group.List {
			text := comment.Text
			generated = generated ||
				strings.HasPrefix(text, "// Code generated by sqlc.")
			if name, ok := strings.CutPrefix(text, "// source:"); ok {
				sqlFile = strings.TrimSpace(name)
			}
		}
	}
	return sqlFile, generated
}

// namedConstant returns the constant an identifier or qualified identifier
// names, or nil.
func namedConstant(info *types.Info, expression ast.Expr) *types.Const {
	var identifier *ast.Ident
	switch value := ast.Unparen(expression).(type) {
	case *ast.Ident:
		identifier = value
	case *ast.SelectorExpr:
		identifier = value.Sel
	default:
		return nil
	}
	constant_, _ := info.ObjectOf(identifier).(*types.Const)
	return constant_
}

// methodTarget is the declared receiver type and method of a method call.
type methodTarget struct {
	path string
	packageName string
	typeName string
	method string
}

func (t methodTarget) qualifiedName() string {
	return t.packageName + "." + t.typeName + "." + t.method
}

// resolveMethodCall returns the named receiver type and method a call
// selects, through pointers and aliases, including methods of named
// interfaces.
func resolveMethodCall(info *types.Info, call *ast.CallExpr) (methodTarget, bool) {
	selector, _ := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if selector == nil {
		return methodTarget{}, false
	}
	selection := info.Selections[selector]
	if selection == nil || selection.Kind() != types.MethodVal {
		return methodTarget{}, false
	}
	// The object of a method value is always a method with a receiver.
	function := selection.Obj().(*types.Func)
	signature := function.Signature()
	receiver := types.Unalias(signature.Recv().Type())
	if pointer, ok := receiver.(*types.Pointer); ok {
		receiver = types.Unalias(pointer.Elem())
	}
	named, _ := receiver.(*types.Named)
	if named == nil || named.Obj() == nil || named.Obj().Pkg() == nil {
		return methodTarget{}, false
	}
	return methodTarget{
		path: named.Obj().Pkg().Path(),
		packageName: named.Obj().Pkg().Name(),
		typeName: named.Obj().Name(),
		method: function.Name(),
	}, true
}
