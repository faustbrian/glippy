package rules

import (
	"go/ast"

	"github.com/faustbrian/glippy/internal/sqlscan"
)

type unorderedPagingRule struct{}

// NewUnorderedPagingRule constructs the rule for constant SQL OFFSET paging
// without ORDER BY.
func NewUnorderedPagingRule() Rule {
	return unorderedPagingRule{}
}

func (unorderedPagingRule) Metadata() Metadata {
	return Metadata{
		ID: "unordered-paging",
		Summary: "detects constant SQL OFFSET without ORDER BY",
		Documentation: "OFFSET skips the first rows of a result, and PostgreSQL documents that without ORDER BY those rows come in an unspecified order, so each page is drawn from a different ordering and pages repeat or skip rows as plans, parallel workers, and data change. The rule reads compile-time constant SQL passed to pgx v5 and database/sql query methods, to wrappers with the same method shape, and in sqlc-generated query constants, and reports a SELECT at any level whose OFFSET is not 0 or NULL when neither it nor a parenthesized shell around or inside it has ORDER BY. An EXISTS operand, a subquery whose parent only counts its rows with count(*), FOR ... SKIP LOCKED on any level of the shell chain, a SELECT that reads one subquery with its own ORDER BY and has no set operation, GROUP BY, DISTINCT, aggregate, or window call, a SELECT of literals only, and a SELECT that returns one row, without FROM or with only aggregates and no GROUP BY, are not reported, reading SELECT items without their output names, because the rows skipped make no difference to the result. LIMIT or FETCH without OFFSET belongs to the restriction rule unordered-limit. The restriction rule offset-paging reports a different defect: the cost of skipping rows with any OFFSET, ordered or not, where this rule reports rows chosen in no defined order.",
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
			"A query that can return at most one row for another reason, such as a filter on a unique key, is still reported when it has an OFFSET.",
			"Whether ORDER BY breaks ties is not checked here; the restriction rule paging-order-without-tiebreaker reports an ORDER BY that does not end in a key column.",
			"Several paged levels in one query text, such as the subqueries of one sqlc constant, give one finding, for the first of them.",
			"Scripts with unterminated constants or comments, unbalanced parentheses, or an unclosed CASE are skipped.",
		},
		Examples: []Example{
			{
				Title: "Order the rows before paging",
				Incorrect: "rows, err := pool.Query(ctx, \"SELECT id, name FROM users LIMIT $1 OFFSET $2\", size, start)",
				Correct: "rows, err := pool.Query(ctx, \"SELECT id, name FROM users ORDER BY name, id LIMIT $1 OFFSET $2\", size, start)",
			},
		},
	}
}

func (unorderedPagingRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	return runSQLPagingRule(ctx, node, "unordered-paging", unorderedOffsets)
}

func unorderedOffsets(script *sqlscan.Script, statement *sqlscan.Statement) []sqlQueryFinding {
	var found []sqlQueryFinding
	for _, chain := range sqlRowChains(script, statement) {
		if chain.Offset == nil ||
			chain.Order != nil ||
			sqlOrderedSource(script, chain.Levels[0]) ||
			sqlArbitraryRowsHarmless(script, chain) {
			continue
		}
		found = append(
			found,
			sqlQueryFinding{
				message: "OFFSET without ORDER BY skips rows of an arbitrary order, so pages can repeat or miss rows",
				help: "add an ORDER BY that ends in a unique column, such as the primary key, before paging",
			},
		)
	}
	return found
}
