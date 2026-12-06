package rules

import (
	"go/ast"

	"github.com/faustbrian/glippy/internal/sqlscan"
)

type unorderedLimitRule struct{}

// NewUnorderedLimitRule constructs the rule for constant SQL LIMIT or FETCH
// without ORDER BY.
func NewUnorderedLimitRule() Rule {
	return unorderedLimitRule{}
}

func (unorderedLimitRule) Metadata() Metadata {
	return Metadata{
		ID: "unordered-limit",
		Summary: "detects constant SQL LIMIT or FETCH without ORDER BY",
		Documentation: "LIMIT and FETCH keep the first rows of a result, and PostgreSQL documents that without ORDER BY you get an unpredictable subset of the rows. A subquery written as (SELECT id FROM t WHERE ... LIMIT 1) picks an arbitrary row whenever more than one matches, and a capped list returns different rows between runs. The rule reads compile-time constant SQL passed to pgx v5 and database/sql query methods, to wrappers with the same method shape, and in sqlc-generated query constants, and reports a SELECT at any level, including subqueries and common table expressions, that has LIMIT or FETCH, no OFFSET, and no ORDER BY of its own or of a parenthesized shell around or inside it. LIMIT ALL, LIMIT NULL, and LIMIT 0 restrict nothing. An EXISTS operand, a subquery whose parent only counts its rows with count(*), FOR ... SKIP LOCKED on any level of the shell chain, a SELECT that reads one subquery with its own ORDER BY and does nothing that reorders it, a SELECT of literals only, and a SELECT that returns one row are not reported, reading SELECT items without their output names. A limit is often meant to take any matching rows, such as a batch of work or a lookup by a unique key, so the rule is in the opt-in restriction preset; OFFSET without ORDER BY is reported by unordered-paging.",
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
			"A filter on a unique key, which matches at most one row, is not recognised, so LIMIT 1 after it is still reported.",
			"A batch that is meant to take any matching rows, such as DELETE ... WHERE id IN (SELECT id ... LIMIT 1000), is still reported; suppress the finding where that is the intent.",
			"Several limited levels in one query text, such as the subqueries of one sqlc constant, give one finding, for the first of them.",
			"Scripts with unterminated constants or comments, unbalanced parentheses, or an unclosed CASE are skipped.",
		},
		Examples: []Example{
			{
				Title: "Say which row the subquery picks",
				Incorrect: "_, err := pool.Exec(ctx, \"UPDATE orders SET address_id = (SELECT id FROM addresses WHERE user_id = $1 LIMIT 1) WHERE id = $2\", user, order)",
				Correct: "_, err := pool.Exec(ctx, \"UPDATE orders SET address_id = (SELECT id FROM addresses WHERE user_id = $1 ORDER BY created_at DESC, id DESC LIMIT 1) WHERE id = $2\", user, order)",
			},
		},
	}
}

func (unorderedLimitRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	return runSQLPagingRule(ctx, node, "unordered-limit", unorderedLimits)
}

func unorderedLimits(script *sqlscan.Script, statement *sqlscan.Statement) []sqlQueryFinding {
	var found []sqlQueryFinding
	for _, chain := range sqlRowChains(script, statement) {
		if chain.Limit == nil ||
			chain.Offset != nil ||
			chain.Order != nil ||
			sqlOrderedSource(script, chain.Levels[0]) ||
			sqlArbitraryRowsHarmless(script, chain) {
			continue
		}
		keyword := "LIMIT"
		if chain.Limit.Kind == sqlscan.ClauseFetch {
			keyword = "FETCH"
		}
		finding := sqlQueryFinding{
			message: keyword +
				" without ORDER BY returns an arbitrary subset of the rows",
			help: "add an ORDER BY that ends in a unique column, such as the primary key, so the same rows come back every time",
		}
		if sqlOneRowLimit(script, chain.Limit) {
			finding.message = keyword +
				" of one row without ORDER BY picks an arbitrary row when more than one matches"
			finding.help = "add an ORDER BY that chooses the row, ending in a unique column, or filter on a unique key"
		}
		found = append(found, finding)
	}
	return found
}
