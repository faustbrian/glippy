package rules

import (
	"errors"
	"go/ast"
	"slices"
	"strings"

	"github.com/faustbrian/glippy/internal/sqlscan"
)

type pagingOrderWithoutTiebreakerRule struct{}

// NewPagingOrderWithoutTiebreakerRule constructs the rule for constant SQL
// paging whose ORDER BY does not end in a key column.
func NewPagingOrderWithoutTiebreakerRule() Rule {
	return pagingOrderWithoutTiebreakerRule{}
}

func (pagingOrderWithoutTiebreakerRule) Metadata() Metadata {
	keyColumns := StringsOption([]string{"id"})
	return Metadata{
		ID: "paging-order-without-tiebreaker",
		Summary: "detects constant SQL paging whose ORDER BY does not end in a key column",
		Documentation: "PostgreSQL returns rows that tie on every ORDER BY term in an unspecified order, and its LIMIT documentation warns that different LIMIT and OFFSET values then select inconsistent subsets of the rows. ORDER BY created_at LIMIT 50 OFFSET 50 can repeat or skip rows that share a timestamp across a page boundary. The rule reads compile-time constant SQL passed to pgx v5 and database/sql query methods, to wrappers with the same method shape, and in sqlc-generated query constants, and reports a SELECT with ORDER BY and LIMIT, OFFSET, or FETCH whose last ORDER BY term is not a column named in key-columns, by default id, written bare or qualified. A positional term such as ORDER BY 1 is read as the SELECT item it names, without its output name. random() as the last term, an ORDER BY that covers every DISTINCT ON expression, every GROUP BY item, or every SELECT DISTINCT item, FETCH ... WITH TIES without OFFSET, an EXISTS operand, a subquery its parent only counts, FOR ... SKIP LOCKED on any level of the shell chain, and a SELECT that returns one row are not reported. The rule cannot see which columns are unique, so it is in the opt-in restriction preset.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: querySourceNodes,
		RunOnGenerated: true,
		Categories: []Category{CategorySuspicious},
		Options: []OptionMetadata{
			{
				Name: "key-columns",
				Summary: "column names that are unique in their tables, compared with the last part of the last ORDER BY term as PostgreSQL folds it, so write unquoted names in lower case",
				Kind: OptionStrings,
				Default: &keyColumns,
			},
		},
		KnownLimitations: []string{
			"Only compile-time constant SQL is read; queries built at run time are not.",
			"SQL reaches the rule only through pgx v5 and database/sql query methods, methods with their names and parameter shapes, and sqlc-generated query constants.",
			"Uniqueness is judged by column name only: a unique column missing from key-columns is reported, and a key-columns name that is not unique in a joined table is trusted.",
			"An output alias, such as ORDER BY user_key for u.id AS user_key, is not resolved and is reported.",
			"A unique combination of several ORDER BY terms, such as a composite key, is not recognised unless its last column is in key-columns.",
			"Several paged levels in one query text, such as the subqueries of one sqlc constant, give one finding, for the first of them.",
			"Scripts with unterminated constants or comments, unbalanced parentheses, or an unclosed CASE are skipped.",
		},
		Examples: []Example{
			{
				Title: "End the paging order in a unique column",
				Incorrect: "rows, err := pool.Query(ctx, \"SELECT id, title FROM posts ORDER BY created_at DESC LIMIT $1 OFFSET $2\", size, start)",
				Correct: "rows, err := pool.Query(ctx, \"SELECT id, title FROM posts ORDER BY created_at DESC, id DESC LIMIT $1 OFFSET $2\", size, start)",
			},
		},
	}
}

func (pagingOrderWithoutTiebreakerRule) RunTypes(
	ctx *TypesContext,
	node ast.Node,
) ([]Finding, error) {
	keys, found := ctx.StringsOption("key-columns")
	if !found {
		return nil, errors.New(
			"paging-order-without-tiebreaker requires the key-columns option",
		)
	}
	if slices.Contains(keys, "") {
		return nil, errors.New(
			"paging-order-without-tiebreaker key-columns has an empty entry",
		)
	}
	return runSQLPagingRule(
		ctx,
		node,
		"paging-order-without-tiebreaker",
		func(script *sqlscan.Script, statement *sqlscan.Statement) []sqlQueryFinding {
			return pagingWithoutTiebreaker(script, statement, keys)
		},
	)
}

func pagingWithoutTiebreaker(
	script *sqlscan.Script,
	statement *sqlscan.Statement,
	keys []string,
) []sqlQueryFinding {
	var found []sqlQueryFinding
	for _, chain := range sqlRowChains(script, statement) {
		if chain.Order == nil ||
			len(chain.Order.Items) == 0 ||
			sqlWithTies(script, chain) ||
			sqlArbitraryRowsHarmless(script, chain) ||
			sqlOrderCoversGroups(script, chain) {
			continue
		}
		last := sqlOrderTerm(script, chain, chain.Order.Items[len(chain.Order.Items) - 1])
		if sqlRandomTerm(chain.Levels, last) {
			continue
		}
		if parts, ok := script.Column(last);
			ok && slices.Contains(keys, parts[len(parts) - 1]) {
			continue
		}
		found = append(
			found,
			sqlQueryFinding{
				message: "ORDER BY ends in " +
					script.Text(last) +
					", which may not be unique, so rows that tie can move between pages",
				help: "end ORDER BY with a unique column, such as the primary key, or add the column to key-columns when it is unique",
			},
		)
	}
	return found
}

// sqlOrderTerm returns the expression of an ORDER BY item, reading a
// positional term such as ORDER BY 2 as the SELECT item it names.
func sqlOrderTerm(script *sqlscan.Script, chain sqlRowChain, item sqlscan.Range) sqlscan.Range {
	return sqlPositionalItem(script, chain.Levels[0], script.OrderExpression(item))
}

// sqlWithTies reports FETCH ... WITH TIES without OFFSET, which returns
// every row that ties with the last one, so no tie is split.
func sqlWithTies(script *sqlscan.Script, chain sqlRowChain) bool {
	if chain.Offset != nil || chain.Limit == nil || chain.Limit.Kind != sqlscan.ClauseFetch {
		return false
	}
	body := strings.Fields(strings.ToUpper(script.Text(chain.Limit.Body)))
	return len(body) >= 2 && body[len(body) - 2] == "WITH" && body[len(body) - 1] == "TIES"
}

// sqlRandomTerm reports an ORDER BY term that is a call of random(), which
// asks for an arbitrary order on purpose.
func sqlRandomTerm(levels []*sqlscan.Query, term sqlscan.Range) bool {
	for _, level := range levels {
		for _, call := range level.Calls {
			if call.Range == term && call.Name == "random" {
				return true
			}
		}
	}
	return false
}

// sqlOrderCoversGroups reports an ORDER BY that names every GROUP BY item,
// or every item of a SELECT DISTINCT, since each output row then has its
// own combination of ORDER BY values.
func sqlOrderCoversGroups(script *sqlscan.Script, chain sqlRowChain) bool {
	inner := chain.Levels[0]
	if inner.Clause(sqlscan.ClauseSetOperation) != nil {
		return false
	}
	var keys []sqlscan.Range
	selectClause := inner.Clause(sqlscan.ClauseSelect)
	switch group := inner.Clause(sqlscan.ClauseGroupBy); {
	case selectClause != nil && len(selectClause.DistinctOn) > 0:
		keys = selectClause.DistinctOn
	case group != nil:
		for _, item := range group.Items {
			keys = append(keys, sqlPositionalItem(script, inner, item))
		}
	case selectClause != nil && selectClause.Distinct:
		for _, item := range selectClause.Items {
			keys = append(keys, sqlItemExpression(script, item))
		}
	}
	if len(keys) == 0 {
		return false
	}
	for _, key := range keys {
		if !slices.ContainsFunc(
			chain.Order.Items,
			func(item sqlscan.Range) bool {
				return sameSQLExpression(
					script,
					sqlOrderTerm(script, chain, item),
					key,
				)
			},
		) {
			return false
		}
	}
	return true
}
