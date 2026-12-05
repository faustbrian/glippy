package rules

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"strings"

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
			"Query, QueryContext, QueryRow, QueryRowContext, Exec, ExecContext, Prepare, and PrepareContext on database/sql DB, Tx, and Conn, Query, QueryRow, Exec, and Prepare on pgx v5 Conn and Tx and pgxpool Pool, Conn, and Tx, and pgx Batch.Queue are recognized; wrappers and other libraries are not.",
			"The query is followed through +, fmt.Sprintf, and a local variable assigned with =, :=, and += in the same function, in source order; strings.Builder, helper functions, and assignments in other functions are not followed. A Sprintf format with explicit argument indexes such as %[1]s or a * width is kept whole as one operand rather than split.",
			"A value built into a variable that several queries in one function use is reported once, at the first query.",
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
	builder := sqlFragmentBuilder{
		info: info,
		body: enclosingFunctionBody(ctx.Syntax(), call),
		call: call,
	}
	fragments := builder.fragments(query, 0, nil)
	findings := make([]Finding, 0)
	var text strings.Builder
	for _, fragment := range fragments {
		if fragment.hole == nil {
			text.WriteString(fragment.text)
			continue
		}
		if builder.safeHole(fragment) ||
			!sqlValuePosition(text.String()) ||
			builder.reportedEarlier(fragment.hole) {
			text.WriteString("x")
			continue
		}
		text.WriteString("x")
		range_, err := ctx.Range(fragment.hole)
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

var sqlQueryMethodSets = map[string]map[string]map[string]int{
	"database/sql": {
		"DB": sqlInterpolationMethods,
		"Tx": sqlInterpolationMethods,
		"Conn": sqlInterpolationMethods,
	},
	"github.com/jackc/pgx/v5": {
		"Conn": pgxInterpolationMethods,
		"Tx": pgxInterpolationMethods,
		"Batch": {"Queue": 0},
	},
	"github.com/jackc/pgx/v5/pgxpool": {
		"Pool": pgxInterpolationMethods,
		"Conn": pgxInterpolationMethods,
		"Tx": pgxInterpolationMethods,
	},
}

// The value is the index of the query among the method's string parameters.
var sqlInterpolationMethods = map[string]int{
	"Query": 0,
	"QueryContext": 0,
	"QueryRow": 0,
	"QueryRowContext": 0,
	"Exec": 0,
	"ExecContext": 0,
	"Prepare": 0,
	"PrepareContext": 0,
}

var pgxInterpolationMethods = map[string]int{"Query": 0, "QueryRow": 0, "Exec": 0, "Prepare": 1}

// sqlQueryArgument returns the query argument of a recognized database call.
func sqlQueryArgument(info *types.Info, call *ast.CallExpr) ast.Expr {
	selector, _ := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if selector == nil {
		return nil
	}
	selection := info.Selections[selector]
	if selection == nil || selection.Kind() != types.MethodVal {
		return nil
	}
	function, _ := selection.Obj().(*types.Func)
	if function == nil {
		return nil
	}
	signature, _ := function.Type().(*types.Signature)
	if signature == nil || signature.Recv() == nil {
		return nil
	}
	receiver := types.Unalias(signature.Recv().Type())
	if pointer, ok := receiver.(*types.Pointer); ok {
		receiver = types.Unalias(pointer.Elem())
	}
	named, _ := receiver.(*types.Named)
	if named == nil || named.Obj().Pkg() == nil {
		return nil
	}
	position, found := sqlQueryMethodSets[named.Obj().Pkg().Path()][named.Obj().Name()][function.Name()]
	if !found {
		return nil
	}
	strings_ := 0
	for index := 0; index < signature.Params().Len() && index < len(call.Args); index++ {
		basic, _ := signature.Params().At(index).Type().Underlying().(*types.Basic)
		if basic == nil || basic.Kind() != types.String {
			continue
		}
		if strings_ == position {
			return call.Args[index]
		}
		strings_++
	}
	return nil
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
func (b sqlFragmentBuilder) localAssignments(identifier *ast.Ident) (*types.Var, []sqlAssignment) {
	variable, _ := b.info.Uses[identifier].(*types.Var)
	if variable == nil ||
		b.body == nil ||
		variable.Pos() < b.body.Pos() ||
		variable.Pos() > b.body.End() ||
		!isStringType(variable.Type()) {
		return variable, nil
	}
	assignments := make([]sqlAssignment, 0)
	ast.Inspect(
		b.body,
		func(node ast.Node) bool {
			if node == nil || node.Pos() >= b.call.Pos() {
				return false
			}
			switch statement := node.(type) {
			case *ast.ValueSpec:
				for index, name := range statement.Names {
					if b.info.Defs[name] != variable {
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
					if !ok || b.info.ObjectOf(name) != variable {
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
	if len(assignments) == 0 {
		return variable, nil
	}
	return variable, assignments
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

var sqlValueKeywords = []string{
	"LIKE",
	"ILIKE",
	"LIMIT",
	"OFFSET",
	"IN (",
	"VALUES (",
	"IN(",
	"VALUES(",
}

// sqlValuePosition reports whether SQL text ending with prefix expects a
// value next: inside an open single-quoted literal, or after a comparison
// operator or a value keyword.
func sqlValuePosition(prefix string) bool {
	if strings.Count(prefix, "'") % 2 == 1 {
		return true
	}
	trimmed := strings.TrimRight(prefix, " \t\r\n")
	for _, operator := range []string{"<>", "!=", "<=", ">=", "=", "<", ">"} {
		if strings.HasSuffix(trimmed, operator) {
			return true
		}
	}
	upper := strings.ToUpper(trimmed)
	for _, keyword := range sqlValueKeywords {
		if strings.HasSuffix(upper, keyword) {
			before := upper[:len(upper) - len(keyword)]
			if before == "" || !isSQLWordByte(before[len(before) - 1]) {
				return true
			}
		}
	}
	return false
}

func isSQLWordByte(character byte) bool {
	return character == '_' ||
		character >= 'A' && character <= 'Z' ||
		character >= 'a' && character <= 'z' ||
		character >= '0' && character <= '9'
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
	if variable == nil || variable.Pos() < b.body.Pos() || variable.Pos() > b.body.End() {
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
		b.body,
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

// reportedEarlier reports whether a hole outside the current call, built
// into a variable, is also reached by an earlier query call in the same
// function, which reports it instead.
func (b sqlFragmentBuilder) reportedEarlier(hole ast.Expr) bool {
	if b.body == nil || hole.Pos() >= b.call.Pos() && hole.End() <= b.call.End() {
		return false
	}
	found := false
	ast.Inspect(
		b.body,
		func(node ast.Node) bool {
			call, ok := node.(*ast.CallExpr)
			if found || !ok || call.Pos() >= b.call.Pos() {
				return !found && (node == nil || node.Pos() < b.call.Pos())
			}
			query := sqlQueryArgument(b.info, call)
			if query == nil {
				return true
			}
			earlier := sqlFragmentBuilder{info: b.info, body: b.body, call: call}
			for _, fragment := range earlier.fragments(query, 0, nil) {
				if fragment.hole == hole {
					found = true
				}
			}
			return !found
		},
	)
	return found
}

// enclosingFunctionBody returns the body of the innermost function
// declaration or literal in file that contains node.
func enclosingFunctionBody(file *ast.File, node ast.Node) *ast.BlockStmt {
	if file == nil {
		return nil
	}
	var body *ast.BlockStmt
	ast.Inspect(
		file,
		func(candidate ast.Node) bool {
			if candidate == nil ||
				candidate.Pos() > node.Pos() ||
				candidate.End() < node.End() {
				return false
			}
			switch function := candidate.(type) {
			case *ast.FuncDecl:
				body = function.Body
			case *ast.FuncLit:
				body = function.Body
			}
			return true
		},
	)
	return body
}
