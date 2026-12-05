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
		Documentation: "Looking for a row and inserting it when the lookup returns pgx.ErrNoRows or sql.ErrNoRows is a race: two concurrent requests, or a redelivered message, both see no row and both insert. The result is a duplicate booking or charge, or a unique-violation error the caller does not expect. This rule reports an INSERT INTO a table, without ON CONFLICT, that runs inside an if statement testing ErrNoRows after a SELECT from the same table in the same function. Constant SQL text is read; functions that take an advisory lock, lock the table, or run a serializable transaction are skipped. Use INSERT ... ON CONFLICT, or serialize the check and the insert.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireControlFlow,
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"Query text is read through querySources and internal/sqlscan, only from constant query arguments of pgx, database/sql and wrapper calls, including named constants such as sqlc-generated queries; queries built at run time are not checked.",
			"The insert must sit in the body of an if statement whose condition mentions pgx.ErrNoRows or sql.ErrNoRows, or after an if statement in the same block that returns when the error is not ErrNoRows; switch cases, empty scans, inserts made by a helper and checks in another function are not followed.",
			"A function is skipped when it mentions pgx.Serializable or sql.LevelSerializable, or runs a query that calls a pg_advisory function, names the SERIALIZABLE isolation level or runs LOCK TABLE; a lock or isolation level set by a caller is not seen, so such functions report.",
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
}

func (checkThenInsertRaceRule) RunControlFlow(ctx *ControlFlowContext) ([]Finding, error) {
	if ctx == nil || ctx.Body() == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"check-then-insert-race requires a complete control-flow context",
		)
	}
	info := ctx.Info()
	body := ctx.Body()
	if serializedFunction(info, body) {
		return nil, nil
	}
	checks := make([]sqlTableCheck, 0)
	inserts := make([]*ast.CallExpr, 0)
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.FuncLit:
				return false
			case *ast.CallExpr:
				if table, found := sqlCallTable(info, node, sqlSelectTable); found {
					checks = append(
						checks,
						sqlTableCheck{table: table, position: node.Pos()},
					)
				}
			case *ast.IfStmt:
				if mentionsErrNoRows(info, node.Cond) {
					inserts = append(
						inserts,
						guardedInserts(info, node.Body)...,
					)
				}
			case *ast.BlockStmt:
				for index, statement := range node.List {
					if returningErrNoRowsGuard(info, statement) {
						remainder := &ast.BlockStmt{
							List: node.List[index + 1:],
						}
						inserts = append(
							inserts,
							guardedInserts(info, remainder)...,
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
		table, _ := sqlCallTable(info, insert, sqlInsertTable)
		if reported[insert.Pos()] || !precededByCheck(checks, table, insert.Pos()) {
			continue
		}
		reported[insert.Pos()] = true
		range_, err := ctx.Range(insert)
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

// returningErrNoRowsGuard reports whether statement is an if statement
// without else that tests ErrNoRows and returns, so the statements after it
// in the same block run only for one outcome of the lookup. The early
// return of every other outcome makes the rest of the block conditional on
// the lookup having found no row.
func returningErrNoRowsGuard(info *types.Info, statement ast.Stmt) bool {
	guard, _ := statement.(*ast.IfStmt)
	if guard == nil ||
		guard.Else != nil ||
		len(guard.Body.List) == 0 ||
		!negatesErrNoRows(info, guard.Cond) {
		return false
	}
	_, returns := guard.Body.List[len(guard.Body.List) - 1].(*ast.ReturnStmt)
	return returns
}

// negatesErrNoRows reports whether condition is true when a lookup error is
// not ErrNoRows, as in !errors.Is(err, pgx.ErrNoRows) or
// err != sql.ErrNoRows.
func negatesErrNoRows(info *types.Info, condition ast.Expr) bool {
	switch condition := ast.Unparen(condition).(type) {
	case *ast.UnaryExpr:
		return condition.Op == token.NOT && mentionsErrNoRows(info, condition.X)
	case *ast.BinaryExpr:
		return condition.Op == token.NEQ && mentionsErrNoRows(info, condition)
	default:
		return false
	}
}

func insertCall(info *types.Info, call *ast.CallExpr) bool {
	_, found := sqlCallTable(info, call, sqlInsertTable)
	return found
}

func precededByCheck(checks []sqlTableCheck, table []string, position token.Pos) bool {
	for _, check := range checks {
		if check.position < position && sameSQLTable(check.table, table) {
			return true
		}
	}
	return false
}

// mentionsErrNoRows reports whether expression refers to pgx.ErrNoRows or
// sql.ErrNoRows.
func mentionsErrNoRows(info *types.Info, expression ast.Expr) bool {
	found := false
	ast.Inspect(
		expression,
		func(node ast.Node) bool {
			identifier, _ := node.(*ast.Ident)
			found = found ||
				identifier != nil && errNoRowsObject(info.ObjectOf(identifier))
			return !found
		},
	)
	return found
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
// a serializable isolation level, an advisory lock or a table lock.
func serializedFunction(info *types.Info, body *ast.BlockStmt) bool {
	serialized := false
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			if call, isCall := node.(*ast.CallExpr); isCall {
				if source, found := callQuerySource(info, call); found {
					serialized = serialized ||
						serializingSQL(sqlscan.Scan(source.Text))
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
	return serialized
}

// serializingSQL reports whether script takes an advisory lock, locks a
// table or sets the serializable isolation level.
func serializingSQL(script *sqlscan.Script) bool {
	for index, token := range script.Tokens {
		word := sqlscan.Normalize(token)
		if token.Kind == sqlscan.TokenWord &&
			(strings.HasPrefix(word, "pg_advisory") ||
				word == "serializable" ||
				word == "lock" &&
					index + 1 < len(script.Tokens) &&
					script.Tokens[index + 1].Is("table")) {
			return true
		}
	}
	return false
}
