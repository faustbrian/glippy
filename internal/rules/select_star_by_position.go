package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"slices"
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
			"A result variable is followed from its assignment to the next assignment to it, in source order, and when it is assigned more than once only reads inside the assigning statement's own block count, so a read that a loop reaches after a later reassignment, or a read after the block of a branch that reassigned it, is not seen; a closure defined earlier that reads the variable is not followed either.",
			"A bare `*` is not reported when every FROM item is a common table expression, a derived table, or a function call, whose columns the query fixes, and `t.*` is not reported when t names one; a function declared to return a table's row type, such as SETOF users, is treated as fixed too.",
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
	sources := sqlFromSources(script, query)
	for _, clause := range query.Clauses {
		if clause.Kind != sqlscan.ClauseSelect && clause.Kind != sqlscan.ClauseReturning {
			continue
		}
		for _, item := range clause.Items {
			if !sqlStarItem(script, item) ||
				!sqlStarReadsTable(script, clause, item, sources) {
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

// sqlFromSource is one item of a FROM clause: the name it is referred to by
// and whether the query itself fixes its columns.
type sqlFromSource struct {
	name string
	fixed bool
}

// sqlStarReadsTable reports whether a * item can expand to the columns of a
// table. RETURNING * always does. A bare * does when any FROM item is a
// table, and name.* when name is the table or alias of a FROM item that is
// not a common table expression, derived table, or function call.
func sqlStarReadsTable(
	script *sqlscan.Script,
	clause *sqlscan.Clause,
	item sqlscan.Range,
	sources []sqlFromSource,
) bool {
	if clause.Kind == sqlscan.ClauseReturning {
		return true
	}
	qualifier := ""
	if item.End - item.Start > 1 {
		name := item.End - 3
		// (u).* expands the row of u.
		if script.Tokens[name].Kind == sqlscan.TokenRightParen &&
			name - 2 >= item.Start &&
			script.Tokens[name - 2].Kind == sqlscan.TokenLeftParen {
			name--
		}
		qualifier = sqlscan.Normalize(script.Tokens[name])
	}
	for _, source := range sources {
		if qualifier == "" && !source.fixed {
			return true
		}
		if qualifier != "" && source.name == qualifier {
			return !source.fixed
		}
	}
	return false
}

var sqlJoinWords = map[string]bool{
	"ON": true,
	"USING": true,
	"JOIN": true,
	"INNER": true,
	"LEFT": true,
	"RIGHT": true,
	"FULL": true,
	"OUTER": true,
	"CROSS": true,
	"NATURAL": true,
	"TABLESAMPLE": true,
	"WITH": true,
}

// sqlFromSources splits the FROM clause of query at top-level commas and
// JOIN keywords and classifies each item. A common table expression visible
// from the query, a parenthesized subquery, and a function call such as
// unnest or generate_series have columns the query fixes; any other item is
// a table. The items of a parenthesized join are classified one by one.
func sqlFromSources(script *sqlscan.Script, query *sqlscan.Query) []sqlFromSource {
	from := query.Clause(sqlscan.ClauseFrom)
	if from == nil {
		return nil
	}
	reader := sqlFromReader{
		script: script,
		query: query,
		tables: map[string]bool{},
		subqueries: map[int]bool{},
	}
	for level := query; level != nil; level = level.Parent {
		for _, child := range level.Children {
			if child.Role == sqlscan.RoleCommonTable {
				reader.tables[child.Name] = true
			}
		}
	}
	for _, child := range query.Children {
		reader.subqueries[child.Open] = true
	}
	return reader.items(from.Body.Start, from.Body.End)
}

// sqlFromReader classifies the items of one query's FROM clause.
type sqlFromReader struct {
	script *sqlscan.Script
	query *sqlscan.Query
	tables map[string]bool
	subqueries map[int]bool
}

// items classifies the FROM items between start and end, splitting at commas
// and JOIN keywords at the depth of start.
func (r sqlFromReader) items(start int, end int) []sqlFromSource {
	var sources []sqlFromSource
	depth := r.script.Tokens[start].Depth
	itemStart := true
	for index := start; index < end; {
		if itemStart {
			itemStart = false
			var found []sqlFromSource
			index, end, found = r.item(index, end)
			sources = append(sources, found...)
			continue
		}
		token := r.script.Tokens[index]
		if token.Depth == depth &&
			(token.Kind == sqlscan.TokenComma ||
				token.Kind == sqlscan.TokenWord &&
					strings.EqualFold(token.Text, "JOIN")) {
			itemStart = true
		}
		index++
	}
	return sources
}

// item classifies the FROM item starting at index and returns the index
// after its alias, the end of the FROM items, which ROWS FROM extends, and
// the item's sources.
func (r sqlFromReader) item(index int, end int) (int, int, []sqlFromSource) {
	tokens := r.script.Tokens
	word := func(at int, text string) bool {
		return at < end &&
			tokens[at].Kind == sqlscan.TokenWord &&
			strings.EqualFold(tokens[at].Text, text)
	}
	if word(index, "LATERAL") || word(index, "ONLY") {
		index++
	}
	var source sqlFromSource
	var joined []sqlFromSource
	switch {
	case index < end && tokens[index].Kind == sqlscan.TokenLeftParen:
		open := index
		index = sqlSkipParens(r.script, index, end)
		source.fixed = true
		if !r.subqueries[open] {
			// A parenthesized join is a table when any of its items is.
			joined = r.items(open + 1, index - 1)
			source.fixed = !slices.ContainsFunc(
				joined,
				func(item sqlFromSource) bool {
					return !item.fixed
				},
			)
		}
	case word(index, "ROWS") &&
		index + 1 < len(tokens) &&
		strings.EqualFold(tokens[index + 1].Text, "FROM"):
		// The scanner starts a second FROM clause at ROWS FROM (...), so the
		// items after it belong to that clause.
		for _, clause := range r.query.Clauses {
			if clause.Kind == sqlscan.ClauseFrom && clause.Start == index + 1 {
				end = clause.Body.End
			}
		}
		source.fixed = true
		index = sqlSkipParens(r.script, index + 2, end)
	default:
		var last sqlscan.Token
		qualified := false
		for index < end &&
			(tokens[index].Kind == sqlscan.TokenWord ||
				tokens[index].Kind == sqlscan.TokenQuotedIdentifier) {
			last = tokens[index]
			index++
			if index >= end || tokens[index].Kind != sqlscan.TokenDot {
				break
			}
			qualified = true
			index++
		}
		source.name = sqlscan.Normalize(last)
		switch {
		case index < end && tokens[index].Kind == sqlscan.TokenLeftParen:
			source.fixed = true
			index = sqlSkipParens(r.script, index, end)
		case !qualified && r.tables[source.name]:
			source.fixed = true
		}
	}
	if word(index, "WITH") && word(index + 1, "ORDINALITY") {
		index += 2
	}
	if word(index, "AS") {
		index++
	}
	if index < end &&
		(tokens[index].Kind == sqlscan.TokenQuotedIdentifier ||
			tokens[index].Kind == sqlscan.TokenWord &&
				!sqlJoinWords[strings.ToUpper(tokens[index].Text)]) {
		source.name = sqlscan.Normalize(tokens[index])
		index++
	}
	return index, end, append([]sqlFromSource{source}, joined...)
}

// sqlSkipParens returns the index after the parenthesized group that opens
// at index. Scripts with unbalanced parentheses are never classified.
func sqlSkipParens(script *sqlscan.Script, index int, end int) int {
	depth := 0
	for index < end {
		switch script.Tokens[index].Kind {
		case sqlscan.TokenLeftParen:
			depth++
		case sqlscan.TokenRightParen:
			depth--
		}
		index++
		if depth == 0 {
			break
		}
	}
	return index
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
			from := path[1].End()
			scope := ast.Node(body)
			if assignmentCount(ctx.Info(), body, result) > 1 {
				scope = enclosingBlock(path)
			}
			return resultReader(
				ctx.Info(),
				scope,
				result,
				from,
				nextAssignment(ctx.Info(), body, result, from),
			)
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

// assignmentCount counts the statements in body that assign result,
// including the one that declares it.
func assignmentCount(info *types.Info, body *ast.BlockStmt, result types.Object) int {
	count := 0
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			var lefts []ast.Expr
			switch statement := node.(type) {
			case *ast.AssignStmt:
				lefts = statement.Lhs
			case *ast.ValueSpec:
				for _, name := range statement.Names {
					lefts = append(lefts, name)
				}
			}
			for _, left := range lefts {
				if identifier, ok := left.(*ast.Ident);
					ok && info.ObjectOf(identifier) == result {
					count++
				}
			}
			return true
		},
	)
	return count
}

// enclosingBlock returns the innermost block, case clause, or select clause
// that holds the assignment at path[1]. A variable assigned in several places
// holds this query's rows only where this assignment's block runs on.
func enclosingBlock(path []ast.Node) ast.Node {
	// A function body always encloses the assignment.
	index := slices.IndexFunc(
		path[2:],
		func(node ast.Node) bool {
			_, block := node.(*ast.BlockStmt)
			_, caseClause := node.(*ast.CaseClause)
			_, commClause := node.(*ast.CommClause)
			return block || caseClause || commClause
		},
	)
	return path[2 + index]
}

// nextAssignment returns the position of the first assignment to result in
// body after from, or the end of body. A variable reused for another query
// holds that query's rows from there on.
func nextAssignment(
	info *types.Info,
	body *ast.BlockStmt,
	result types.Object,
	from token.Pos,
) token.Pos {
	next := body.End()
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			assign, ok := node.(*ast.AssignStmt)
			if !ok || assign.Pos() < from || assign.Pos() >= next {
				return true
			}
			for _, left := range assign.Lhs {
				if identifier, ok := left.(*ast.Ident);
					ok && info.ObjectOf(identifier) == result {
					next = assign.Pos()
				}
			}
			return true
		},
	)
	return next
}

// resultReader finds a positional read of the result variable in body
// between from and until.
func resultReader(
	info *types.Info,
	body ast.Node,
	result types.Object,
	from token.Pos,
	until token.Pos,
) string {
	reader := ""
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			call, ok := node.(*ast.CallExpr)
			if !ok || reader != "" {
				return reader == ""
			}
			if call.Pos() < from || call.Pos() >= until {
				return true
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
