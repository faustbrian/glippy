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
	target, ok := resolveMethodCall(info, call)
	if !ok {
		return querySource{}, false
	}
	index, ok := queryArguments[target.path][target.typeName][target.method]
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
		Method: target.qualifiedName(),
		Constant: namedConstant(info, argument),
	}, true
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
