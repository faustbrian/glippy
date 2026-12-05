package rules

import (
	"fmt"
	"go/ast"
	"strings"

	"github.com/faustbrian/glippy/internal/sqlscan"
)

type unscopedDeleteUpdateRule struct{}

// NewUnscopedDeleteUpdateRule constructs the rule for constant DELETE and
// UPDATE statements without a WHERE clause.
func NewUnscopedDeleteUpdateRule() Rule {
	return unscopedDeleteUpdateRule{}
}

const unscopedOptOut = "glippy:allow-unscoped"

func (unscopedDeleteUpdateRule) Metadata() Metadata {
	return Metadata{
		ID: "unscoped-delete-update",
		Summary: "detects constant SQL DELETE and UPDATE statements without a WHERE clause",
		Documentation: "A DELETE or UPDATE without a WHERE clause changes every row of its table. It usually means a condition was dropped while the query was edited, and nothing fails until the statement runs against real data. The rule reads compile-time constant SQL passed to pgx v5 and database/sql query methods, to wrappers with the same method shape, and in sqlc-generated query constants, including DELETE and UPDATE inside WITH clauses. TRUNCATE, WHERE CURRENT OF, statements whose SQL carries a `-- glippy:allow-unscoped <reason>` comment, and test files, which reset whole tables of disposable databases on purpose, are not reported.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: querySourceNodes,
		RunOnGenerated: true,
		Categories: []Category{CategorySuspicious},
		KnownLimitations: []string{
			"Only compile-time constant SQL is read; queries built at run time are not.",
			"Test files are not checked, so a whole-table write in test code that also runs against a shared database is not reported.",
			"SQL reaches the rule only through pgx v5 and database/sql query methods, methods with their names and parameter shapes, and sqlc-generated query constants.",
			"A WHERE clause that is always true, such as WHERE true, counts as a WHERE clause here; always-true-filter reports it.",
			"Scripts with unterminated constants or comments, unbalanced parentheses, or an unclosed CASE are skipped.",
			"Findings in sqlc-generated files cannot be suppressed in the Go file; put the opt-out comment inside the query in its .sql file and regenerate.",
		},
		Examples: []Example{
			{
				Title: "Scope the statement",
				Incorrect: "_, err := conn.Exec(ctx, \"DELETE FROM sessions\")",
				Correct: "_, err := conn.Exec(ctx, \"DELETE FROM sessions WHERE expires_at < now()\")",
			},
		},
	}
}

func (unscopedDeleteUpdateRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	// Tests reset whole tables of disposable databases on purpose.
	if strings.HasSuffix(ctx.File().Path(), "_test.go") {
		return nil, nil
	}
	return runSQLContentRule(ctx, node, "unscoped-delete-update", unscopedStatements)
}

func unscopedStatements(script *sqlscan.Script, statement *sqlscan.Statement) []sqlQueryFinding {
	if sqlOptOut(statement, unscopedOptOut) {
		return nil
	}
	var found []sqlQueryFinding
	statement.Query.Walk(
		func(query *sqlscan.Query) {
			if query.Kind != sqlscan.QueryDelete && query.Kind != sqlscan.QueryUpdate ||
				query.Clause(sqlscan.ClauseWhere) != nil {
				return
			}
			effect := "deletes"
			if query.Kind == sqlscan.QueryUpdate {
				effect = "updates"
			}
			found = append(
				found,
				sqlQueryFinding{
					message: fmt.Sprintf(
						"%s on %s has no WHERE clause, so it %s every row",
						query.Kind,
						sqlTarget(script, query),
						effect,
					),
					help: "add the missing WHERE condition; when every row is intended, use TRUNCATE " +
						"or add a `-- " +
						unscopedOptOut +
						" <reason>` comment to the statement",
				},
			)
		},
	)
	return found
}
