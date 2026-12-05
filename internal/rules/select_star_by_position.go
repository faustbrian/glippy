package rules

import (
	"fmt"
	"go/ast"
	"go/types"
	"strings"

	"github.com/faustbrian/glippy/internal/sqlscan"
	"golang.org/x/tools/go/ast/astutil"
)

type selectStarByPositionRule struct{}

// NewSelectStarByPositionRule constructs the rule for constant SELECT * and
// RETURNING * results that are read by column position.
func NewSelectStarByPositionRule() Rule {
	return selectStarByPositionRule{}
}

func (selectStarByPositionRule) Metadata() Metadata {
	return Metadata{
		ID: "select-star-by-position",
		Summary: "detects constant SELECT * results that are read by column position",
		Documentation: "Scan and pgx.RowToStructByPos assign columns by position. When the query selects `*` or `t.*`, the column list is whatever the table has at run time, so a migration that adds, drops, or reorders a column makes the scan fail, or worse, silently swaps two values of the same type. The rule reads compile-time constant SQL passed to pgx v5 and database/sql query methods and to wrappers with the same method shape, and reports a query whose outermost SELECT list or RETURNING list contains `*` or `t.*` when its result is read by position in the same function: Scan on the returned row or rows, pgx.ForEachRow, or pgx.CollectRows, CollectOneRow, CollectExactlyOneRow, or AppendRows with RowToStructByPos, RowToAddrOfStructByPos, RowTo, or RowToAddrOf. Name-based mappers such as pgx.RowToStructByName are the fix.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeCallExpr},
		Categories: []Category{CategorySuspicious},
		KnownLimitations: []string{
			"Only compile-time constant SQL is read; queries built at run time are not.",
			"sqlc expands `*` into the column list when it generates code, so sqlc query constants never contain it and are not checked.",
			"The result must be read in the function that runs the query; rows returned to or scanned by another function are not followed.",
			"`*` over a common table expression or a derived table, whose columns the query itself fixes, is not reported.",
			"Scripts with unterminated constants or comments, unbalanced parentheses, or an unclosed CASE are skipped.",
		},
		Examples: []Example{
			{
				Title: "Name the columns",
				Incorrect: "err := conn.QueryRow(ctx, \"SELECT * FROM users WHERE id = $1\", id).Scan(&user.ID, &user.Email)",
				Correct: "err := conn.QueryRow(ctx, \"SELECT id, email FROM users WHERE id = $1\", id).Scan(&user.ID, &user.Email)",
			},
		},
	}
}

func (selectStarByPositionRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	call := node.(*ast.CallExpr)
	sources := querySources(ctx, call)
	if len(sources) == 0 || !strings.Contains(sources[0].Text, "*") {
		return nil, nil
	}
	reader := positionalReader(ctx, call)
	if reader == "" {
		return nil, nil
	}
	return runSQLContentRule(
		ctx,
		node,
		"select-star-by-position",
		func(script *sqlscan.Script, statement *sqlscan.Statement) []sqlQueryFinding {
			return starColumns(script, statement, reader)
		},
	)
}

func starColumns(
	script *sqlscan.Script,
	statement *sqlscan.Statement,
	reader string,
) []sqlQueryFinding {
	query := statement.Query
	if operand := query.Operand(); operand != nil {
		query = operand
	}
	if sqlStarOverFixedColumns(script, statement, query) {
		return nil
	}
	for _, clause := range query.Clauses {
		if clause.Kind != sqlscan.ClauseSelect && clause.Kind != sqlscan.ClauseReturning {
			continue
		}
		for _, item := range clause.Items {
			if !sqlStarItem(script, item) {
				continue
			}
			return []sqlQueryFinding{
				{
					message: fmt.Sprintf(
						"%s %s is read by position with %s, so a column added, dropped, or reordered by a migration breaks or swaps the scanned values",
						clause.Kind,
						script.Text(item),
						reader,
					),
					help: "list the columns the code reads, or map rows by name with pgx.RowToStructByName",
				},
			}
		}
	}
	return nil
}

// sqlStarItem reports a select or returning item that is * or name.*.
func sqlStarItem(script *sqlscan.Script, item sqlscan.Range) bool {
	last := script.Tokens[item.End - 1]
	if last.Kind != sqlscan.TokenOperator || last.Text != "*" {
		return false
	}
	return item.End - item.Start == 1 || script.Tokens[item.End - 2].Kind == sqlscan.TokenDot
}

// sqlStarOverFixedColumns reports a query whose FROM clause reads a common
// table expression or a derived table, whose columns the query itself lists.
func sqlStarOverFixedColumns(
	script *sqlscan.Script,
	statement *sqlscan.Statement,
	query *sqlscan.Query,
) bool {
	from := query.Clause(sqlscan.ClauseFrom)
	if from == nil {
		return false
	}
	for _, child := range query.Children {
		if child.Open >= from.Body.Start && child.Open < from.Body.End {
			return true
		}
	}
	tables := map[string]bool{}
	for _, child := range statement.Query.Children {
		if child.Role == sqlscan.RoleCommonTable {
			tables[child.Name] = true
		}
	}
	for index := from.Body.Start; index < from.Body.End; index++ {
		token := script.Tokens[index]
		if (token.Kind == sqlscan.TokenWord ||
			token.Kind == sqlscan.TokenQuotedIdentifier) &&
			tables[sqlscan.Normalize(token)] {
			return true
		}
	}
	return false
}

var pgxCollectFunctions = map[string]bool{
	"CollectRows": true,
	"CollectOneRow": true,
	"CollectExactlyOneRow": true,
	"AppendRows": true,
}

var pgxPositionalMappers = map[string]bool{
	"RowToStructByPos": true,
	"RowToAddrOfStructByPos": true,
	"RowTo": true,
	"RowToAddrOf": true,
}

// positionalReader names how the result of a query call is read by position
// in the enclosing function, or returns an empty string.
func positionalReader(ctx *TypesContext, call *ast.CallExpr) string {
	// The path always holds the call, its parent, and the file.
	path, _ := astutil.PathEnclosingInterval(ctx.Syntax(), call.Pos(), call.End())
	if selector, ok := path[1].(*ast.SelectorExpr); ok {
		if scan, ok := path[2].(*ast.CallExpr);
			ok && scan.Fun == selector && selector.Sel.Name == "Scan" {
			return "Scan"
		}
		return ""
	}
	result := assignedResult(ctx.Info(), path)
	if result == nil {
		return ""
	}
	for _, node := range path {
		var body *ast.BlockStmt
		switch function := node.(type) {
		case *ast.FuncDecl:
			body = function.Body
		case *ast.FuncLit:
			body = function.Body
		}
		if body != nil {
			return resultReader(ctx.Info(), body, result)
		}
	}
	return ""
}

// assignedResult returns the variable the call's first result is assigned to,
// as in rows, err := conn.Query(...).
func assignedResult(info *types.Info, path []ast.Node) types.Object {
	var left ast.Expr
	switch parent := path[1].(type) {
	case *ast.AssignStmt:
		if len(parent.Rhs) != 1 || len(parent.Lhs) == 0 {
			return nil
		}
		left = parent.Lhs[0]
	case *ast.ValueSpec:
		if len(parent.Values) != 1 || len(parent.Names) == 0 {
			return nil
		}
		left = parent.Names[0]
	default:
		return nil
	}
	identifier, ok := left.(*ast.Ident)
	if !ok {
		return nil
	}
	return info.ObjectOf(identifier)
}

// resultReader finds a positional read of the result variable in body.
func resultReader(info *types.Info, body *ast.BlockStmt, result types.Object) string {
	reader := ""
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			call, ok := node.(*ast.CallExpr)
			if !ok || reader != "" {
				return reader == ""
			}
			if selector, ok := call.Fun.(*ast.SelectorExpr);
				ok && selector.Sel.Name == "Scan" {
				if identifier, ok := selector.X.(*ast.Ident);
					ok && info.Uses[identifier] == result {
					reader = "Scan"
					return false
				}
			}
			name := pgxFunction(info, call.Fun)
			if name == "" || !passes(info, call.Args, result) {
				return true
			}
			switch {
			case name == "ForEachRow":
				reader = "pgx.ForEachRow"
			case pgxCollectFunctions[name]:
				if mapper := pgxFunction(info, call.Args[len(call.Args) - 1]);
					pgxPositionalMappers[mapper] {
					reader = "pgx." + mapper
				}
			}
			return true
		},
	)
	return reader
}

func passes(info *types.Info, arguments []ast.Expr, result types.Object) bool {
	for _, argument := range arguments {
		if identifier, ok := ast.Unparen(argument).(*ast.Ident);
			ok && info.Uses[identifier] == result {
			return true
		}
	}
	return false
}

// pgxFunction returns the name of the pgx v5 package function an expression
// names, through generic instantiation, or an empty string.
func pgxFunction(info *types.Info, expression ast.Expr) string {
	expression = ast.Unparen(expression)
	switch generic := expression.(type) {
	case *ast.IndexExpr:
		expression = generic.X
	case *ast.IndexListExpr:
		expression = generic.X
	}
	var identifier *ast.Ident
	switch value := expression.(type) {
	case *ast.SelectorExpr:
		identifier = value.Sel
	case *ast.Ident:
		identifier = value
	default:
		return ""
	}
	function, ok := info.Uses[identifier].(*types.Func)
	if !ok || function.Pkg() == nil || function.Pkg().Path() != pgxPackagePath {
		return ""
	}
	return function.Name()
}
