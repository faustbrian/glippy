package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"slices"
	"strings"

	"github.com/faustbrian/glippy/internal/sqlscan"
)

type checkThenInsertRaceRule struct{}

// NewCheckThenInsertRaceRule constructs the rule that reports inserts made
// only after a lookup found no row.
func NewCheckThenInsertRaceRule() Rule {
	return checkThenInsertRaceRule{}
}

func (checkThenInsertRaceRule) Metadata() Metadata {
	return Metadata{
		ID: "check-then-insert-race",
		Summary: "detects inserts that run only after a lookup on the same table found no row",
		Documentation: "Looking for a row and inserting it when the lookup returns pgx.ErrNoRows or sql.ErrNoRows is a race: two concurrent requests, or a redelivered message, both see no row and both insert. The result is a duplicate booking or charge, or a unique-violation error the caller does not expect. This rule reports an INSERT INTO a table, without ON CONFLICT, that runs only when the error of an earlier SELECT from the same table in the same function is ErrNoRows: inside an if statement whose condition proves that error is ErrNoRows, or after an if statement that returns whenever it is not. Constant SQL text is read; functions that take an advisory lock, lock a table, lock a row of another table with FOR UPDATE or FOR NO KEY UPDATE, or run a serializable transaction are skipped. Use INSERT ... ON CONFLICT, or serialize the check and the insert.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireControlFlow,
		Categories: []Category{CategoryCorrectness},
		KnownLimitations: []string{
			"Query text is read through querySources and internal/sqlscan, only from constant query arguments of pgx, database/sql and wrapper calls, including named constants such as sqlc-generated queries; queries built at run time are not checked.",
			"The insert must sit in the body of an if statement whose condition proves, through errors.Is, == or an && operand, that the lookup's Scan error is pgx.ErrNoRows or sql.ErrNoRows, or after an if statement in the same block that returns whenever that error is not ErrNoRows; the error must not be reassigned in between. Switch cases, empty scans, inserts made by a helper and checks in another function are not followed.",
			"SELECT EXISTS and SELECT count(*) existence checks are out of scope, because they return a row either way.",
			"A function is skipped when it mentions pgx.Serializable or sql.LevelSerializable, runs a query that calls a blocking pg_advisory function, names the SERIALIZABLE isolation level or starts a statement with LOCK, or locks a row of another table with FOR UPDATE or FOR NO KEY UPDATE without SKIP LOCKED. A pg_try_advisory function, a shared FOR SHARE or FOR KEY SHARE lock and SKIP LOCKED do not serialize, even when a try-lock result is checked, and a lock or isolation level set by a caller, including TxOptions passed to pgx.BeginTxFunc around a function literal, is not seen; such functions report.",
			"Generated files and packages with type errors are excluded.",
		},
		Examples: []Example{
			{
				Title: "Let the database resolve the race",
				Incorrect: "err := tx.QueryRow(ctx, \"SELECT id FROM bookings WHERE key = $1\", key).Scan(&id)\nif errors.Is(err, pgx.ErrNoRows) {\n\t_, err = tx.Exec(ctx, \"INSERT INTO bookings (key) VALUES ($1)\", key)\n}",
				Correct: "_, err := tx.Exec(ctx, \"INSERT INTO bookings (key) VALUES ($1) ON CONFLICT (key) DO NOTHING\", key)",
			},
		},
	}
}

type sqlTableCheck struct {
	table []string
	position token.Pos
	// lookupError is the error variable the lookup's Scan result is
	// assigned to, and assigned the position after that assignment.
	lookupError types.Object
	assigned token.Pos
}

type guardedInsert struct {
	call *ast.CallExpr
	lookupError types.Object
	guard token.Pos
}

func (checkThenInsertRaceRule) RunControlFlow(ctx *ControlFlowContext) ([]Finding, error) {
	if ctx == nil || ctx.Body() == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"check-then-insert-race requires a complete control-flow context",
		)
	}
	info := ctx.Info()
	body := ctx.Body()
	serialized, lockedTables := serializedFunction(info, body)
	if serialized {
		return nil, nil
	}
	checks := make([]sqlTableCheck, 0)
	inserts := make([]guardedInsert, 0)
	ast.PreorderStack(
		body,
		nil,
		func(node ast.Node, stack []ast.Node) bool {
			switch node := node.(type) {
			case *ast.FuncLit:
				return false
			case *ast.CallExpr:
				if table, found := sqlCallTable(info, node, sqlSelectTable); found {
					lookupError, assigned := lookupErrorObject(
						info,
						body,
						node,
						stack,
					)
					checks = append(
						checks,
						sqlTableCheck{
							table: table,
							position: node.Pos(),
							lookupError: lookupError,
							assigned: assigned,
						},
					)
				}
			case *ast.IfStmt:
				if tested := provesErrNoRows(info, node.Cond); tested != nil {
					for _, call := range guardedInserts(info, node.Body) {
						inserts = append(
							inserts,
							guardedInsert{
								call: call,
								lookupError: tested,
								guard: node.Cond.Pos(),
							},
						)
					}
				}
			case *ast.BlockStmt:
				for index, statement := range node.List {
					tested := returningErrNoRowsGuard(info, statement)
					if tested == nil {
						continue
					}
					remainder := &ast.BlockStmt{List: node.List[index + 1:]}
					for _, call := range guardedInserts(info, remainder) {
						inserts = append(
							inserts,
							guardedInsert{
								call: call,
								lookupError: tested,
								guard: statement.Pos(),
							},
						)
					}
				}
			}
			return true
		},
	)
	findings := make([]Finding, 0)
	reported := make(map[token.Pos]bool)
	for _, insert := range inserts {
		table, _ := sqlCallTable(info, insert.call, sqlInsertTable)
		if reported[insert.call.Pos()] ||
			lockedOtherTable(lockedTables, table) ||
			!precededByCheck(info, body, checks, table, insert) {
			continue
		}
		reported[insert.call.Pos()] = true
		range_, err := ctx.Range(insert.call)
		if err != nil {
			return nil, err
		}
		findings = append(
			findings,
			Finding{
				MessageKey: "check-then-insert-race",
				Message: fmt.Sprintf(
					"insert into %s after a lookup found no row races with concurrent inserts",
					strings.Join(table, "."),
				),
				Range: range_,
				Help: "use INSERT ... ON CONFLICT, or take a lock or serializable transaction around the check and the insert",
			},
		)
	}
	return findings, nil
}

// lookupErrorObject returns the error variable that receives the result of
// the lookup call's Scan, and the position after that assignment. It
// accepts err := q.QueryRow(...).Scan(...) and row := q.QueryRow(...)
// followed by err := row.Scan(...).
func lookupErrorObject(
	info *types.Info,
	body *ast.BlockStmt,
	call *ast.CallExpr,
	stack []ast.Node,
) (types.Object, token.Pos) {
	var assignment *ast.AssignStmt
	for index := len(stack) - 1; index >= 0 && assignment == nil; index-- {
		assignment, _ = stack[index].(*ast.AssignStmt)
	}
	if assignment == nil || len(assignment.Rhs) != 1 {
		return nil, token.NoPos
	}
	if ast.Unparen(assignment.Rhs[0]) == call && len(assignment.Lhs) == 1 {
		row := info.ObjectOf(identifierExpression(assignment.Lhs[0]))
		var scanned *ast.AssignStmt
		ast.Inspect(
			body,
			func(node ast.Node) bool {
				candidate, _ := node.(*ast.AssignStmt)
				if scanned != nil || candidate == nil || len(candidate.Rhs) != 1 {
					return scanned == nil
				}
				scan, _ := ast.Unparen(candidate.Rhs[0]).(*ast.CallExpr)
				selector, _ := ast.Unparen(scanFunction(scan)).(*ast.SelectorExpr)
				if row != nil &&
					selector != nil &&
					selector.Sel.Name == "Scan" &&
					info.ObjectOf(identifierExpression(selector.X)) == row {
					scanned = candidate
				}
				return scanned == nil
			},
		)
		if scanned == nil {
			return nil, token.NoPos
		}
		assignment = scanned
	}
	target := identifierExpression(assignment.Lhs[len(assignment.Lhs) - 1])
	if target == nil || target.Name == "_" {
		return nil, token.NoPos
	}
	return info.ObjectOf(target), assignment.End()
}

func scanFunction(call *ast.CallExpr) ast.Expr {
	if call == nil {
		return nil
	}
	return call.Fun
}

func identifierExpression(expression ast.Expr) *ast.Ident {
	identifier, _ := ast.Unparen(expression).(*ast.Ident)
	return identifier
}

// sqlCallTable returns the table that the constant query of a recognized
// database call names, when the query's first statement parses with the
// given reader.
func sqlCallTable(
	info *types.Info,
	call *ast.CallExpr,
	read func(*sqlscan.Script, *sqlscan.Query) ([]string, bool),
) ([]string, bool) {
	source, found := callQuerySource(info, call)
	if !found {
		return nil, false
	}
	script := sqlscan.Scan(source.Text)
	if len(script.Statements) == 0 || script.Statements[0].Query == nil {
		return nil, false
	}
	return read(script, script.Statements[0].Query)
}

// sqlSelectTable returns the first table of a SELECT statement's FROM
// clause.
func sqlSelectTable(script *sqlscan.Script, query *sqlscan.Query) ([]string, bool) {
	from := query.Clause(sqlscan.ClauseFrom)
	if query.Kind != sqlscan.QuerySelect || from == nil {
		return nil, false
	}
	return leadingName(script, from.Body)
}

// sqlInsertTable returns the target of an INSERT statement without an ON
// CONFLICT clause.
func sqlInsertTable(script *sqlscan.Script, query *sqlscan.Query) ([]string, bool) {
	if query.Kind != sqlscan.QueryInsert || query.Clause(sqlscan.ClauseOnConflict) != nil {
		return nil, false
	}
	target := script.TargetName(query)
	return target, target != nil
}

// leadingName returns the possibly qualified name at the start of body,
// such as app.orders in FROM app.orders o.
func leadingName(script *sqlscan.Script, body sqlscan.Range) ([]string, bool) {
	var name []string
	for end := body.Start + 1; end <= body.End; end += 2 {
		parts, found := script.Column(sqlscan.Range{Start: body.Start, End: end})
		if !found {
			break
		}
		name = parts
	}
	return name, name != nil
}

// sameSQLTable reports whether two table names refer to the same table,
// treating an unqualified name as matching any schema.
func sameSQLTable(first, second []string) bool {
	return slices.Equal(first, second) ||
		(len(first) == 1 || len(second) == 1) &&
			first[len(first) - 1] == second[len(second) - 1]
}

func guardedInserts(info *types.Info, body *ast.BlockStmt) []*ast.CallExpr {
	result := make([]*ast.CallExpr, 0)
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			if _, nested := node.(*ast.FuncLit); nested {
				return false
			}
			if call, ok := node.(*ast.CallExpr); ok && insertCall(info, call) {
				result = append(result, call)
			}
			return true
		},
	)
	return result
}

// returningErrNoRowsGuard returns the error variable that statement tests
// when it is an if statement without else that returns whenever the error
// is not ErrNoRows, so the statements after it in the same block run only
// when that lookup found no row.
func returningErrNoRowsGuard(info *types.Info, statement ast.Stmt) types.Object {
	guard, _ := statement.(*ast.IfStmt)
	if guard == nil || guard.Else != nil || len(guard.Body.List) == 0 {
		return nil
	}
	if _, returns := guard.Body.List[len(guard.Body.List) - 1].(*ast.ReturnStmt); !returns {
		return nil
	}
	return negatesErrNoRows(info, guard.Cond)
}

// provesErrNoRows returns the error variable that condition, when true,
// proves equal to pgx.ErrNoRows or sql.ErrNoRows: errors.Is(err, ErrNoRows),
// err == ErrNoRows, or either operand of an && conjunction.
func provesErrNoRows(info *types.Info, condition ast.Expr) types.Object {
	switch condition := ast.Unparen(condition).(type) {
	case *ast.BinaryExpr:
		switch condition.Op {
		case token.LAND:
			if tested := provesErrNoRows(info, condition.X); tested != nil {
				return tested
			}
			return provesErrNoRows(info, condition.Y)
		case token.EQL:
			return errNoRowsComparison(info, condition)
		}
	case *ast.CallExpr:
		return errorsIsErrNoRows(info, condition)
	}
	return nil
}

// negatesErrNoRows returns the error variable that condition, when false,
// proves equal to ErrNoRows: !errors.Is(err, ErrNoRows), err != ErrNoRows,
// or either operand of an || disjunction.
func negatesErrNoRows(info *types.Info, condition ast.Expr) types.Object {
	switch condition := ast.Unparen(condition).(type) {
	case *ast.UnaryExpr:
		if condition.Op == token.NOT {
			return provesErrNoRows(info, condition.X)
		}
	case *ast.BinaryExpr:
		switch condition.Op {
		case token.LOR:
			if tested := negatesErrNoRows(info, condition.X); tested != nil {
				return tested
			}
			return negatesErrNoRows(info, condition.Y)
		case token.NEQ:
			return errNoRowsComparison(info, condition)
		}
	}
	return nil
}

// errNoRowsComparison returns the variable that a comparison sets against
// ErrNoRows.
func errNoRowsComparison(info *types.Info, comparison *ast.BinaryExpr) types.Object {
	switch {
	case referencesErrNoRows(info, comparison.Y):
		return info.ObjectOf(identifierExpression(comparison.X))
	case referencesErrNoRows(info, comparison.X):
		return info.ObjectOf(identifierExpression(comparison.Y))
	}
	return nil
}

// errorsIsErrNoRows returns the variable that errors.Is(variable, ErrNoRows)
// tests.
func errorsIsErrNoRows(info *types.Info, call *ast.CallExpr) types.Object {
	selector, _ := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if selector == nil || len(call.Args) != 2 || !referencesErrNoRows(info, call.Args[1]) {
		return nil
	}
	function, _ := info.ObjectOf(selector.Sel).(*types.Func)
	if function == nil ||
		function.Pkg() == nil ||
		function.Pkg().Path() != "errors" ||
		function.Name() != "Is" {
		return nil
	}
	return info.ObjectOf(identifierExpression(call.Args[0]))
}

// referencesErrNoRows reports whether expression is pgx.ErrNoRows or
// sql.ErrNoRows, written with its package qualifier.
func referencesErrNoRows(info *types.Info, expression ast.Expr) bool {
	selector, _ := ast.Unparen(expression).(*ast.SelectorExpr)
	return selector != nil && errNoRowsObject(info.ObjectOf(selector.Sel))
}

func insertCall(info *types.Info, call *ast.CallExpr) bool {
	_, found := sqlCallTable(info, call, sqlInsertTable)
	return found
}

// precededByCheck reports whether an earlier lookup of the insert's table
// assigned the error variable that the insert's guard tests, and nothing
// assigned that variable between the lookup and the guard.
func precededByCheck(
	info *types.Info,
	body *ast.BlockStmt,
	checks []sqlTableCheck,
	table []string,
	insert guardedInsert,
) bool {
	for _, check := range checks {
		if check.position < insert.call.Pos() &&
			check.lookupError != nil &&
			check.lookupError == insert.lookupError &&
			sameSQLTable(check.table, table) &&
			!assignedBetweenPositions(
				info,
				body,
				check.lookupError,
				check.assigned,
				insert.guard,
			) {
			return true
		}
	}
	return false
}

// assignedBetweenPositions reports whether an assignment to object ends
// after start and before end.
func assignedBetweenPositions(
	info *types.Info,
	body *ast.BlockStmt,
	object types.Object,
	start, end token.Pos,
) bool {
	assigned := false
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			assignment, _ := node.(*ast.AssignStmt)
			if assignment == nil || assigned {
				return !assigned
			}
			for _, target := range assignment.Lhs {
				assigned = assigned ||
					info.ObjectOf(identifierExpression(target)) == object &&
						start < assignment.End() &&
						assignment.End() < end
			}
			return !assigned
		},
	)
	return assigned
}

func errNoRowsObject(object types.Object) bool {
	variable, _ := object.(*types.Var)
	return variable != nil &&
		variable.Pkg() != nil &&
		variable.Name() == "ErrNoRows" &&
		(variable.Pkg().Path() == "github.com/jackc/pgx/v5" ||
			variable.Pkg().Path() == databaseSQLPackagePath)
}

// serializedFunction reports whether body visibly serializes its work with
// a serializable isolation level, an advisory lock or a table lock, and
// returns the tables that its SELECT ... FOR UPDATE or FOR NO KEY UPDATE queries
// lock.
func serializedFunction(info *types.Info, body *ast.BlockStmt) (bool, [][]string) {
	serialized := false
	locked := make([][]string, 0)
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			if call, isCall := node.(*ast.CallExpr); isCall {
				if source, found := callQuerySource(info, call); found {
					script := sqlscan.Scan(source.Text)
					serialized = serialized || serializingSQL(script)
					locked = append(locked, lockedSelectTables(script)...)
				}
			}
			identifier, _ := node.(*ast.Ident)
			object := info.ObjectOf(identifier)
			serialized = serialized ||
				object != nil &&
					object.Pkg() != nil &&
					(object.Pkg().Path() == "github.com/jackc/pgx/v5" &&
						object.Name() == "Serializable" ||
						object.Pkg().Path() == databaseSQLPackagePath &&
							object.Name() == "LevelSerializable")
			return !serialized
		},
	)
	return serialized, locked
}

// serializingSQL reports whether script takes a blocking advisory lock,
// locks a table, with or without the TABLE keyword, or sets the
// serializable isolation level. pg_try_advisory functions return false
// instead of waiting, so they serialize nothing unless the caller checks
// the result, which the rule does not follow.
func serializingSQL(script *sqlscan.Script) bool {
	statementStart := true
	for _, token := range script.Tokens {
		word := sqlscan.Normalize(token)
		if token.Kind == sqlscan.TokenWord &&
			(strings.HasPrefix(word, "pg_advisory") ||
				word == "serializable" ||
				statementStart && word == "lock") {
			return true
		}
		statementStart = token.Kind == sqlscan.TokenSemicolon
	}
	return false
}

// lockedSelectTables returns the FROM tables of the SELECT statements in
// script that take an exclusive row lock with FOR UPDATE or FOR NO KEY
// UPDATE. FOR SHARE and FOR KEY SHARE locks are shared, so two callers
// both hold them at once, and SKIP LOCKED skips a locked row instead of
// waiting; neither serializes the check and the insert.
func lockedSelectTables(script *sqlscan.Script) [][]string {
	tables := make([][]string, 0)
	for _, statement := range script.Statements {
		var clause *sqlscan.Clause
		if statement.Query != nil {
			clause = statement.Query.Clause(sqlscan.ClauseLock)
		}
		if clause == nil ||
			clause.Lock == nil ||
			clause.Lock.SkipLocked ||
			!strings.EqualFold(clause.Lock.Strength, "UPDATE") &&
				!strings.EqualFold(clause.Lock.Strength, "NO KEY UPDATE") {
			continue
		}
		if table, found := sqlSelectTable(script, statement.Query); found {
			tables = append(tables, table)
		}
	}
	return tables
}

// lockedOtherTable reports whether the function locks rows of a table other
// than the insert's. A FOR UPDATE lock on a parent row, such as the account
// the booking belongs to, serializes the check and the insert; a lock on
// the looked-up table itself does not, because a missing row takes no lock.
func lockedOtherTable(locked [][]string, table []string) bool {
	for _, candidate := range locked {
		if !sameSQLTable(candidate, table) {
			return true
		}
	}
	return false
}
