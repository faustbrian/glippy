package rules

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"strings"

	"github.com/faustbrian/glippy/internal/sqlscan"
	"golang.org/x/tools/go/types/typeutil"
)

type sqlValueInterpolationRule struct{}

// NewSQLValueInterpolationRule constructs the rule for string values spliced
// into SQL text where the statement expects a value.
func NewSQLValueInterpolationRule() Rule {
	return sqlValueInterpolationRule{}
}

func (sqlValueInterpolationRule) Metadata() Metadata {
	return securityMetadata(
		"sql-value-interpolation",
		"detects string values spliced into SQL text where a query parameter belongs",
		"A string spliced into SQL text with + or fmt.Sprintf becomes part of the statement, so a value containing a quote can end the literal and add SQL of its own. Pass values as query parameters ($1 for pgx, ? or $1 for database/sql) instead. The rule reports a non-constant string operand only where the statement expects a value: inside a quoted SQL literal, or right after a comparison operator, LIKE, ILIKE, IN (, VALUES (, LIMIT, or OFFSET. Table, schema, and column names spliced into the text, which parameters cannot replace, are not reported. gosec reports string-built queries as G201 and G202.",
		[]NodeKind{NodeCallExpr},
		[]string{
			"Query, QueryContext, QueryRow, QueryRowContext, Exec, ExecContext, Prepare, and PrepareContext on database/sql DB, Tx, and Conn, Query, QueryRow, Exec, and Prepare on pgx v5 Conn and Tx and pgxpool Pool, Conn, and Tx, and pgx Batch.Queue are recognized, and so is a method of any interface or concrete type shaped like them: Exec, Query, or QueryRow taking (context.Context, string, ...any) or (string, ...any), or ExecContext, QueryContext, or QueryRowContext taking (context.Context, string, ...any), where the string parameter may be any type whose underlying type is string. Methods of the Cassandra gocql drivers, whose CQL is not PostgreSQL, are not.",
			"The query is followed through +, fmt.Sprintf, and a local variable assigned with =, :=, and += in the same function, in source order; strings.Builder, helper functions, and assignments in other functions are not followed. A Sprintf format with explicit argument indexes such as %[1]s or a * width is kept whole as one operand rather than split.",
			"A variable that a function literal captures from an enclosing function is followed through that function's assignments before the literal. When the variable is also assigned at or after the start of the literal, inside it or later in the enclosing function, the literal may run after that assignment, so the variable stays one operand and nothing in it is reported.",
			"A value built into a variable that several queries in one function, or in function literals that capture it, use is reported once, at the first query in source order that reports it, and an operand that one query reaches twice is reported once.",
			"Operands that are not strings, %d and other numeric verbs, strconv results, pgx Identifier.Sanitize results, lib/pq QuoteLiteral and QuoteIdentifier results, strings.Repeat of a constant, and strings.Join with a constant separator of a local slice whose every element is placeholder text, such as \"$\" + strconv.Itoa(i), are not reported. A string operand after = that names an identifier, as in SET search_path = schema, is reported.",
			"Test files are not reported, because tests build DDL fixtures such as CREATE ROLE ... PASSWORD, which PostgreSQL does not accept as parameters.",
			"Generated files and packages with type errors are excluded.",
		},
		Example{
			Title: "Pass the value as a parameter",
			Incorrect: "rows, err := conn.Query(ctx, \"SELECT id FROM orders WHERE customer = '\"+customer+\"'\")",
			Correct: "rows, err := conn.Query(ctx, \"SELECT id FROM orders WHERE customer = $1\", customer)",
		},
	)
}

func (sqlValueInterpolationRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	call, ok := node.(*ast.CallExpr)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"sql-value-interpolation requires a call expression and type information",
		)
	}
	if isTestSourceFile(ctx) {
		return nil, nil
	}
	info := ctx.Info()
	query := sqlQueryArgument(info, call)
	if query == nil {
		return nil, nil
	}
	body := outermostFunctionBody(ctx.Syntax(), call)
	var holes []ast.Expr
	if body == nil {
		holes = sqlFragmentBuilder{
			info: info,
			call: call,
		}.reportedHoles(query, map[ast.Expr]bool{})
	} else {
		byCall := ctx.memoized(
			fmt.Sprintf("sql-value-interpolation:%d", body.Pos()),
			func() any {
				return sqlReportedHolesByCall(info, body)
			},
		).(map[*ast.CallExpr][]ast.Expr)
		holes = byCall[call]
	}
	findings := make([]Finding, 0)
	for _, hole := range holes {
		range_, err := ctx.Range(hole)
		if err != nil {
			return nil, err
		}
		findings = append(
			findings,
			Finding{
				MessageKey: "sql-value-interpolation",
				Message: "a string value is spliced into the SQL text, so a quote in it changes the statement",
				Range: range_,
				Help: "pass the value as a query parameter, such as $1, instead of building it into the SQL",
			},
		)
	}
	return findings, nil
}

// sqlQueryArgument returns the SQL text argument of a database call that
// querySources recognizes: a pgx or database/sql query method, or a wrapper
// method shaped like one.
func sqlQueryArgument(info *types.Info, call *ast.CallExpr) ast.Expr {
	index, _, ok := queryArgument(info, call)
	if !ok || index >= len(call.Args) {
		return nil
	}
	return call.Args[index]
}

type sqlFragment struct {
	text string
	hole ast.Expr
	verb byte
}

type sqlFragmentBuilder struct {
	info *types.Info
	body *ast.BlockStmt
	call *ast.CallExpr
	// enclosing lists the function bodies around body, innermost first,
	// each with the function literal inside it that holds the call.
	enclosing []sqlEnclosingBody
}

// declaringBody returns the function body, the query's own or an
// enclosing one, innermost first, that declares variable, or nil. A
// parameter or named result of a function literal is declared in the
// literal's signature, not in a body, so it has none.
func (b sqlFragmentBuilder) declaringBody(variable *types.Var) *ast.BlockStmt {
	if containsPosition(b.body, variable.Pos()) {
		return b.body
	}
	for _, outer := range b.enclosing {
		if containsPosition(outer.literal.Type, variable.Pos()) {
			return nil
		}
		if containsPosition(outer.body, variable.Pos()) {
			return outer.body
		}
	}
	return nil
}

// sqlEnclosingBody is a function body around the query's own body, with
// the function literal in it that contains the query call.
type sqlEnclosingBody struct {
	body *ast.BlockStmt
	literal *ast.FuncLit
}

const sqlFragmentDepth = 8

// fragments splits a query expression into constant text and the operands
// spliced between it.
func (b sqlFragmentBuilder) fragments(
	expression ast.Expr,
	depth int,
	partial map[*types.Var][]sqlFragment,
) []sqlFragment {
	expression = ast.Unparen(expression)
	if value := b.info.Types[expression].Value;
		value != nil && value.Kind() == constant.String {
		return []sqlFragment{{text: constant.StringVal(value)}}
	}
	if depth > sqlFragmentDepth {
		return []sqlFragment{{hole: expression, verb: 'v'}}
	}
	switch current := expression.(type) {
	case *ast.BinaryExpr:
		if current.Op == token.ADD && isStringType(b.info.TypeOf(current)) {
			result := make([]sqlFragment, 0)
			for _, operand := range flattenConcatenation(current) {
				result = append(result, b.fragments(operand, depth + 1, partial)...)
			}
			return result
		}
	case *ast.CallExpr:
		if format, arguments, ok := b.sprintf(current); ok {
			return b.formatFragments(current, format, arguments, depth, partial)
		}
	case *ast.Ident:
		variable, assigned := b.localAssignments(current)
		if prior, found := partial[variable]; found && variable != nil {
			return append([]sqlFragment(nil), prior...)
		}
		if assigned != nil {
			result := make([]sqlFragment, 0)
			for _, part := range assigned {
				if part.opaque != nil {
					result = []sqlFragment{{hole: part.opaque, verb: 'v'}}
					continue
				}
				if part.value == nil {
					result = result[:0]
					continue
				}
				scope := make(map[*types.Var][]sqlFragment, len(partial) + 1)
				for key, value := range partial {
					scope[key] = value
				}
				scope[variable] = append([]sqlFragment(nil), result...)
				next := b.fragments(part.value, depth + 1, scope)
				if part.reset {
					result = next
				} else {
					result = append(result, next...)
				}
			}
			return result
		}
	}
	return []sqlFragment{{hole: expression, verb: 'v'}}
}

// sprintf returns the constant format and arguments of a fmt.Sprintf call.
func (b sqlFragmentBuilder) sprintf(call *ast.CallExpr) (string, []ast.Expr, bool) {
	function, _ := typeutil.Callee(b.info, call).(*types.Func)
	if function == nil ||
		function.Pkg() == nil ||
		function.Pkg().Path() != "fmt" ||
		function.Name() != "Sprintf" ||
		len(call.Args) == 0 ||
		call.Ellipsis.IsValid() {
		return "", nil, false
	}
	value := b.info.Types[call.Args[0]].Value
	if value == nil || value.Kind() != constant.String {
		return "", nil, false
	}
	return constant.StringVal(value), call.Args[1:], true
}

// formatFragments splits a Printf format into text and verb holes. A format
// with explicit argument indexes or star widths is not split: the whole
// Sprintf call becomes one opaque operand.
func (b sqlFragmentBuilder) formatFragments(
	sprintf *ast.CallExpr,
	format string,
	arguments []ast.Expr,
	depth int,
	partial map[*types.Var][]sqlFragment,
) []sqlFragment {
	result := make([]sqlFragment, 0)
	var text strings.Builder
	next := 0
	for index := 0; index < len(format); index++ {
		if format[index] != '%' {
			text.WriteByte(format[index])
			continue
		}
		index++
		for index < len(format) &&
			strings.IndexByte("+-# 0123456789.", format[index]) >= 0 {
			index++
		}
		if index >= len(format) {
			break
		}
		verb := format[index]
		if verb == '%' {
			text.WriteByte('%')
			continue
		}
		if verb == '[' || verb == '*' {
			return []sqlFragment{{hole: sprintf, verb: 'v'}}
		}
		result = append(result, sqlFragment{text: text.String()})
		text.Reset()
		if next >= len(arguments) {
			continue
		}
		argument := ast.Unparen(arguments[next])
		next++
		if verb == 's' || verb == 'v' {
			inner := b.fragments(argument, depth + 1, partial)
			for position := range inner {
				if inner[position].hole != nil && inner[position].verb == 'v' {
					inner[position].verb = verb
				}
			}
			result = append(result, inner...)
			continue
		}
		result = append(result, sqlFragment{hole: argument, verb: verb})
	}
	return append(result, sqlFragment{text: text.String()})
}

// sqlAssignment is one assignment to a local query variable. A nil value
// clears the variable, reset replaces its text, and otherwise value is
// appended.
type sqlAssignment struct {
	value ast.Expr
	reset bool
	opaque ast.Expr
}

// localAssignments returns a local string variable declared in the
// enclosing function and its assignments in source order before the query
// call. An assignment the builder cannot follow becomes an opaque operand.
// A variable that a function literal captures from an enclosing function is
// followed through that function's assignments before the literal, unless
// it is assigned at or after the literal's start, because the literal may
// run after such an assignment; it then stays one opaque operand.
func (b sqlFragmentBuilder) localAssignments(identifier *ast.Ident) (*types.Var, []sqlAssignment) {
	variable, _ := b.info.Uses[identifier].(*types.Var)
	if variable == nil || b.body == nil || !isStringType(variable.Type()) {
		return variable, nil
	}
	body, cutoff := b.body, b.call.Pos()
	if !containsPosition(body, variable.Pos()) {
		body = nil
		for _, outer := range b.enclosing {
			if containsPosition(outer.body, variable.Pos()) {
				body, cutoff = outer.body, outer.literal.Pos()
				break
			}
		}
		if body == nil || sqlAssignedFrom(b.info, body, variable, cutoff) {
			return variable, nil
		}
	}
	assignments := sqlAssignmentsBefore(b.info, body, variable, cutoff)
	if len(assignments) == 0 {
		return variable, nil
	}
	return variable, assignments
}

func containsPosition(node ast.Node, position token.Pos) bool {
	return position >= node.Pos() && position <= node.End()
}

// sqlAssignedFrom reports whether body assigns variable at or after from.
func sqlAssignedFrom(
	info *types.Info,
	body *ast.BlockStmt,
	variable *types.Var,
	from token.Pos,
) bool {
	assigned := false
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			statement, ok := node.(*ast.AssignStmt)
			if assigned || !ok || statement.Pos() < from {
				return !assigned
			}
			for _, target := range statement.Lhs {
				name, ok := ast.Unparen(target).(*ast.Ident)
				if ok && info.ObjectOf(name) == variable {
					assigned = true
				}
			}
			return !assigned
		},
	)
	return assigned
}

// sqlAssignmentsBefore returns the declarations of and assignments to
// variable in body that start before cutoff, in source order.
func sqlAssignmentsBefore(
	info *types.Info,
	body *ast.BlockStmt,
	variable *types.Var,
	cutoff token.Pos,
) []sqlAssignment {
	assignments := make([]sqlAssignment, 0)
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			if node == nil || node.Pos() >= cutoff {
				return false
			}
			switch statement := node.(type) {
			case *ast.ValueSpec:
				for index, name := range statement.Names {
					if info.Defs[name] != variable {
						continue
					}
					switch {
					case len(statement.Values) == 0:
						assignments = append(assignments, sqlAssignment{})
					case len(statement.Names) == len(statement.Values):
						assignments = append(
							assignments,
							sqlAssignment{
								value: statement.Values[index],
								reset: true,
							},
						)
					default:
						assignments = append(
							assignments,
							sqlAssignment{opaque: name},
						)
					}
				}
			case *ast.AssignStmt:
				for index, target := range statement.Lhs {
					name, ok := ast.Unparen(target).(*ast.Ident)
					if !ok || info.ObjectOf(name) != variable {
						continue
					}
					switch {
					case len(statement.Lhs) != len(statement.Rhs):
						assignments = append(
							assignments,
							sqlAssignment{opaque: name},
						)
					case statement.Tok == token.ADD_ASSIGN:
						assignments = append(
							assignments,
							sqlAssignment{value: statement.Rhs[index]},
						)
					case statement.Tok == token.ASSIGN ||
						statement.Tok == token.DEFINE:
						assignments = append(
							assignments,
							sqlAssignment{
								value: statement.Rhs[index],
								reset: true,
							},
						)
					default:
						assignments = append(
							assignments,
							sqlAssignment{opaque: name},
						)
					}
				}
			}
			return true
		},
	)
	return assignments
}

// safeHole reports whether a spliced operand cannot carry SQL syntax.
func (b sqlFragmentBuilder) safeHole(fragment sqlFragment) bool {
	if strings.IndexByte("sqv", fragment.verb) < 0 {
		return true
	}
	expression := ast.Unparen(fragment.hole)
	type_ := b.info.TypeOf(expression)
	if type_ == nil || !isStringType(type_) && !isByteSliceType(type_) {
		return true
	}
	call, ok := expression.(*ast.CallExpr)
	if !ok {
		return false
	}
	function, _ := typeutil.Callee(b.info, call).(*types.Func)
	if function == nil || function.Pkg() == nil {
		return false
	}
	switch function.Pkg().Path() {
	case "strings":
		switch function.Name() {
		case "Repeat":
			return len(call.Args) == 2 && b.info.Types[call.Args[0]].Value != nil
		case "Join":
			return len(call.Args) == 2 &&
				b.info.Types[call.Args[1]].Value != nil &&
				b.placeholderList(call.Args[0])
		}
	case "strconv":
		return strings.HasPrefix(function.Name(), "Format") || function.Name() == "Itoa"
	case "github.com/jackc/pgx/v5":
		return function.Name() == "Sanitize"
	case "github.com/lib/pq":
		return function.Name() == "QuoteLiteral" || function.Name() == "QuoteIdentifier"
	}
	return false
}

func isStringType(type_ types.Type) bool {
	if type_ == nil {
		return false
	}
	basic, ok := type_.Underlying().(*types.Basic)
	return ok && basic.Info() & types.IsString != 0
}

// sqlValuePosition reports whether SQL text ending with prefix expects a
// value next: inside an unterminated string or dollar-quoted constant, or
// right after a comparison operator, LIKE, ILIKE, LIMIT, OFFSET, IN (, or
// VALUES (. The text is tokenized with sqlscan, so quotes inside comments,
// quoted identifiers, escape strings, and dollar-quoted constants do not
// change the state. A splice inside a comment or a quoted identifier is not
// a value.
func sqlValuePosition(prefix string) bool {
	tokens := sqlscan.Tokenize(prefix)
	significant := make([]sqlscan.Token, 0, len(tokens))
	for _, token := range tokens {
		if token.Unterminated {
			return token.Kind == sqlscan.TokenString ||
				token.Kind == sqlscan.TokenDollarString
		}
		if !token.Comment() {
			significant = append(significant, token)
		}
	}
	if len(significant) == 0 {
		return false
	}
	last := significant[len(significant) - 1]
	switch {
	case last.Kind == sqlscan.TokenOperator:
		switch last.Text {
		case "=", "<>", "!=", "<", ">", "<=", ">=":
			return true
		}
	case last.Is("LIKE"), last.Is("ILIKE"), last.Is("LIMIT"), last.Is("OFFSET"):
		return true
	case last.Kind == sqlscan.TokenLeftParen && len(significant) > 1:
		before := significant[len(significant) - 2]
		return before.Is("IN") || before.Is("VALUES")
	}
	return false
}

// flattenConcatenation returns the operands of a + chain in order, without
// recursion, so a long chain keeps its quote state.
func flattenConcatenation(expression *ast.BinaryExpr) []ast.Expr {
	operands := make([]ast.Expr, 0, 8)
	stack := []ast.Expr{expression}
	for len(stack) > 0 {
		current := ast.Unparen(stack[len(stack) - 1])
		stack = stack[:len(stack) - 1]
		if binary, ok := current.(*ast.BinaryExpr); ok && binary.Op == token.ADD {
			stack = append(stack, binary.Y, binary.X)
			continue
		}
		operands = append(operands, current)
	}
	return operands
}

// placeholderList reports whether a slice passed to strings.Join holds only
// placeholder text: every element assigned or appended in the function is
// constant or built only from safe operands, such as "$" + strconv.Itoa(i)
// or fmt.Sprintf("$%d", i).
func (b sqlFragmentBuilder) placeholderList(expression ast.Expr) bool {
	identifier, ok := ast.Unparen(expression).(*ast.Ident)
	if !ok || b.body == nil {
		return false
	}
	variable, _ := b.info.Uses[identifier].(*types.Var)
	if variable == nil {
		return false
	}
	body := b.declaringBody(variable)
	if body == nil {
		return false
	}
	safe := func(element ast.Expr) bool {
		for _, fragment := range b.fragments(element, 0, nil) {
			if fragment.hole != nil && !b.safeHole(fragment) {
				return false
			}
		}
		return true
	}
	elements := 0
	all := true
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			assignment, ok := node.(*ast.AssignStmt)
			if !ok || !all {
				return all
			}
			for index, target := range assignment.Lhs {
				var value ast.Expr
				if len(assignment.Lhs) == len(assignment.Rhs) {
					value = ast.Unparen(assignment.Rhs[index])
				}
				switch current := ast.Unparen(target).(type) {
				case *ast.Ident:
					if b.info.ObjectOf(current) != variable {
						continue
					}
					switch value := value.(type) {
					case *ast.CallExpr:
						builtin, _ := b.
							info.
							Uses[sqlCalleeIdentifier(
							value.Fun,
						)].(*types.Builtin)
						switch {
						case builtin != nil && builtin.Name() == "make":
						case builtin != nil &&
							builtin.Name() == "append" &&
							len(value.Args) > 0:
							for _, element := range value.Args[1:] {
								elements++
								all = all && safe(element)
							}
						default:
							all = false
						}
					case *ast.CompositeLit:
						for _, element := range value.Elts {
							elements++
							all = all && safe(element)
						}
					default:
						all = false
					}
				case *ast.IndexExpr:
					if base, ok := ast.Unparen(current.X).(*ast.Ident);
						ok && b.info.Uses[base] == variable {
						elements++
						all = all && value != nil && safe(value)
					}
				}
			}
			return all
		},
	)
	return all && elements > 0
}

func sqlCalleeIdentifier(expression ast.Expr) *ast.Ident {
	identifier, _ := ast.Unparen(expression).(*ast.Ident)
	return identifier
}

// sqlReportedHolesByCall walks the query calls of one top-level function
// body and the function literals inside it, in source order, and returns,
// per call, the operands it reports. An operand built into a variable that
// several queries use, including queries in function literals that capture
// it, is reported by the first query that reports it; one pass keeps the
// cost linear in the calls.
func sqlReportedHolesByCall(info *types.Info, body *ast.BlockStmt) map[*ast.CallExpr][]ast.Expr {
	byCall := map[*ast.CallExpr][]ast.Expr{}
	reported := map[ast.Expr]bool{}
	var walk func(*ast.BlockStmt, []sqlEnclosingBody)
	walk = func(current *ast.BlockStmt, enclosing []sqlEnclosingBody) {
		ast.Inspect(
			current,
			func(node ast.Node) bool {
				if literal, ok := node.(*ast.FuncLit); ok {
					inner := make([]sqlEnclosingBody, 0, len(enclosing) + 1)
					inner = append(
						inner,
						sqlEnclosingBody{body: current, literal: literal},
					)
					walk(literal.Body, append(inner, enclosing...))
					return false
				}
				call, ok := node.(*ast.CallExpr)
				if !ok {
					return true
				}
				query := sqlQueryArgument(info, call)
				if query == nil {
					return true
				}
				builder := sqlFragmentBuilder{
					info: info,
					body: current,
					call: call,
					enclosing: enclosing,
				}
				byCall[call] = builder.reportedHoles(query, reported)
				return true
			},
		)
	}
	walk(body, nil)
	return byCall
}

// reportedHoles returns the operands of query this call reports: each
// unsafe operand in a value position, once, unless it is already in
// reported, which it then joins.
func (b sqlFragmentBuilder) reportedHoles(query ast.Expr, reported map[ast.Expr]bool) []ast.Expr {
	holes := make([]ast.Expr, 0)
	var text strings.Builder
	for _, fragment := range b.fragments(query, 0, nil) {
		if fragment.hole == nil {
			text.WriteString(fragment.text)
			continue
		}
		unsafe := !b.safeHole(fragment) && sqlValuePosition(text.String())
		text.WriteString("x")
		if !unsafe || reported[fragment.hole] {
			continue
		}
		reported[fragment.hole] = true
		holes = append(holes, fragment.hole)
	}
	return holes
}
