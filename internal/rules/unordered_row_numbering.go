package rules

import (
	"fmt"
	"go/ast"

	"github.com/faustbrian/glippy/internal/sqlscan"
)

type unorderedRowNumberingRule struct{}

// NewUnorderedRowNumberingRule constructs the rule for constant SQL
// row_number() or ntile() over a window with neither PARTITION BY nor ORDER
// BY.
func NewUnorderedRowNumberingRule() Rule {
	return unorderedRowNumberingRule{}
}

func (unorderedRowNumberingRule) Metadata() Metadata {
	return Metadata{
		ID: "unordered-row-numbering",
		Summary: "detects constant SQL row_number() or ntile() over a window with neither PARTITION BY nor ORDER BY",
		Documentation: "row_number() OVER () and ntile(n) OVER () number the whole result in the order its rows arrive, and PostgreSQL leaves that order unspecified, so which row gets which number changes with plans, parallel workers, and data growth. Some code wants exactly that, such as giving each staged row a unique number while copying it, while other code reads the numbers as a position. The rule reads compile-time constant SQL passed to pgx v5 and database/sql query methods, to wrappers with the same method shape, and in sqlc-generated query constants, and reports row_number or ntile whose OVER window, including a named window from the WINDOW clause and the windows it builds on, has neither PARTITION BY nor ORDER BY. Because arbitrary numbering is often intended, the rule is in the opt-in restriction preset; window-without-order reports the same functions over a partitioned window without ORDER BY.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: querySourceNodes,
		RunOnGenerated: true,
		Categories: []Category{CategorySuspicious},
		KnownLimitations: []string{
			"Only compile-time constant SQL is read; queries built at run time are not.",
			"SQL reaches the rule only through pgx v5 and database/sql query methods, methods with their names and parameter shapes, and sqlc-generated query constants.",
			"Numbering that is meant to be arbitrary, such as unique numbers for staged rows, is still reported; suppress the finding where that is the intent.",
			"A window name that the query level's WINDOW clause does not define is not resolved, and the call is not reported.",
			"Scripts with unterminated constants or comments, unbalanced parentheses, or an unclosed CASE are skipped.",
		},
		Examples: []Example{
			{
				Title: "Number rows in a stated order",
				Incorrect: "rows, err := pool.Query(ctx, \"SELECT row_number() OVER (), id FROM orders\")",
				Correct: "rows, err := pool.Query(ctx, \"SELECT row_number() OVER (ORDER BY created_at, id), id FROM orders\")",
			},
		},
	}
}

func (unorderedRowNumberingRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	return runSQLContentRule(ctx, node, "unordered-row-numbering", unorderedRowNumbering)
}

func unorderedRowNumbering(_ *sqlscan.Script, statement *sqlscan.Statement) []sqlQueryFinding {
	var found []sqlQueryFinding
	statement.Query.Walk(
		func(query *sqlscan.Query) {
			for _, call := range query.Calls {
				if call.Over == nil ||
					!bareRowNumbering(
						call.Name,
						resolveWindow(query, call.Over),
					) {
					continue
				}
				found = append(
					found,
					sqlQueryFinding{
						message: fmt.Sprintf(
							"%s() over a window with neither PARTITION BY nor ORDER BY numbers rows in arbitrary order",
							call.Name,
						),
						help: "add ORDER BY to the window, ending in a unique column, or suppress the finding when any numbering will do",
					},
				)
			}
		},
	)
	return found
}
