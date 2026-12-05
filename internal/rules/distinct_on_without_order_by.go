package rules

import (
	"go/ast"

	"github.com/faustbrian/glippy/internal/sqlscan"
)

type distinctOnWithoutOrderByRule struct{}

// NewDistinctOnWithoutOrderByRule constructs the rule for constant SQL
// DISTINCT ON whose ORDER BY does not choose the row each group keeps.
func NewDistinctOnWithoutOrderByRule() Rule {
	return distinctOnWithoutOrderByRule{}
}

func (distinctOnWithoutOrderByRule) Metadata() Metadata {
	return Metadata{
		ID: "distinct-on-without-order-by",
		Summary: "detects constant SQL DISTINCT ON whose ORDER BY does not choose the kept row",
		Documentation: "SELECT DISTINCT ON (expressions) keeps the first row of each group, and PostgreSQL documents that the first row is unpredictable unless ORDER BY sorts each group so the desired row comes first. That takes an ORDER BY that starts with the DISTINCT ON expressions and continues with more terms. The rule reads compile-time constant SQL passed to pgx v5 and database/sql query methods, to wrappers with the same method shape, and in sqlc-generated query constants, and reports DISTINCT ON at a query level without ORDER BY, or whose ORDER BY has no term beyond the DISTINCT ON expressions.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: querySourceNodes,
		RunOnGenerated: true,
		Categories: []Category{CategorySuspicious},
		KnownLimitations: []string{
			"Only compile-time constant SQL is read; queries built at run time are not.",
			"SQL reaches the rule only through pgx v5 and database/sql query methods, methods with their names and parameter shapes, and sqlc-generated query constants.",
			"Extra ORDER BY terms are trusted to break ties; an extra term that is not unique within a group is not reported.",
			"An ORDER BY whose leading terms differ from the DISTINCT ON expressions fails in PostgreSQL itself and is not checked here.",
			"Scripts with unterminated constants or comments, unbalanced parentheses, or an unclosed CASE are skipped.",
		},
		Examples: []Example{
			{
				Title: "Say which row each group keeps",
				Incorrect: "rows, err := pool.Query(ctx, \"SELECT DISTINCT ON (customer_id) customer_id, id FROM orders ORDER BY customer_id\")",
				Correct: "rows, err := pool.Query(ctx, \"SELECT DISTINCT ON (customer_id) customer_id, id FROM orders ORDER BY customer_id, created_at DESC, id DESC\")",
			},
		},
	}
}

func (distinctOnWithoutOrderByRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	return runSQLContentRule(ctx, node, "distinct-on-without-order-by", unorderedDistinctOn)
}

func unorderedDistinctOn(script *sqlscan.Script, statement *sqlscan.Statement) []sqlQueryFinding {
	var found []sqlQueryFinding
	statement.Query.Walk(
		func(query *sqlscan.Query) {
			selectClause := query.Clause(sqlscan.ClauseSelect)
			if selectClause == nil || len(selectClause.DistinctOn) == 0 {
				return
			}
			order := sqlOrdering(query)
			switch {
			case order == nil:
				found = append(
					found,
					sqlQueryFinding{
						message: "DISTINCT ON without ORDER BY keeps an arbitrary row of each group",
						help: "add an ORDER BY that starts with the DISTINCT ON expressions and then orders each group so the row to keep comes first",
					},
				)
			case len(order.Items) <= len(selectClause.DistinctOn):
				found = append(
					found,
					sqlQueryFinding{
						message: "ORDER BY has no term after the DISTINCT ON expressions, so each group keeps an arbitrary row",
						help: "add ORDER BY terms after the DISTINCT ON expressions that put the row to keep first, ending in a unique column",
					},
				)
			}
		},
	)
	return found
}
