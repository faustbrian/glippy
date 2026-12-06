package rules

import (
	"go/ast"
	"slices"
	"strings"

	"github.com/faustbrian/glippy/internal/sqlscan"
)

// sqlShellOperand reports whether the query is the parenthesized operand of
// a shell, as in (SELECT a FROM t) ORDER BY a, or of a WITH clause, as in
// WITH c AS (...) (SELECT a FROM c) ORDER BY a: the parent's trailing ORDER
// BY, LIMIT, OFFSET, FETCH, and locking clauses apply to it.
func sqlShellOperand(query *sqlscan.Query) bool {
	if query.Role != sqlscan.RoleSubquery ||
		query.Parent == nil ||
		query.Parent.Clause(sqlscan.ClauseSetOperation) != nil {
		return false
	}
	if query.Open == query.Parent.Start {
		return true
	}
	with := query.Parent.Clause(sqlscan.ClauseWith)
	return with != nil && query.Open == with.End
}

// sqlShellLevels returns the query levels that share one row set with the
// query: the innermost operand of the shells it wraps, then each shell up
// through the outermost shell that wraps the query.
func sqlShellLevels(query *sqlscan.Query) []*sqlscan.Query {
	level := query
	if operand := query.Operand(); operand != nil {
		level = operand
	}
	levels := []*sqlscan.Query{level}
	for sqlShellOperand(level) {
		level = level.Parent
		levels = append(levels, level)
	}
	return levels
}

// sqlOrdering returns the ORDER BY clause that orders the query's rows: the
// first one among the query and the shells around or inside it. PostgreSQL
// allows one ORDER BY per shell chain and applies it to the innermost query.
func sqlOrdering(query *sqlscan.Query) *sqlscan.Clause {
	for _, level := range sqlShellLevels(query) {
		if order := level.Clause(sqlscan.ClauseOrderBy); order != nil {
			return order
		}
	}
	return nil
}

// sqlRowChain is one row set a query returns: a query level that is not the
// operand of a shell, with the shells it wraps, and the clauses that page
// through its rows.
type sqlRowChain struct {
	// Top is the outermost level of the chain.
	Top *sqlscan.Query
	// Levels runs from the innermost operand up to Top.
	Levels []*sqlscan.Query
	// Limit is the first LIMIT or FETCH clause that restricts the rows,
	// ignoring LIMIT ALL, LIMIT NULL, and LIMIT 0.
	Limit *sqlscan.Clause
	// LimitLevel is the level that holds Limit.
	LimitLevel *sqlscan.Query
	// Offset is the first OFFSET clause other than OFFSET 0.
	Offset *sqlscan.Clause
	// OffsetLevel is the level that holds Offset.
	OffsetLevel *sqlscan.Query
	// Order is the ORDER BY clause of the chain, or nil.
	Order *sqlscan.Clause
}

// sqlRowChains returns the SELECT row sets of the statement that LIMIT,
// OFFSET, or FETCH pages through, in source order.
func sqlRowChains(script *sqlscan.Script, statement *sqlscan.Statement) []sqlRowChain {
	var chains []sqlRowChain
	statement.Query.Walk(
		func(query *sqlscan.Query) {
			if sqlShellOperand(query) {
				return
			}
			levels := sqlShellLevels(query)
			if levels[0].Kind != sqlscan.QuerySelect {
				return
			}
			chain := sqlRowChain{Top: query, Levels: levels, Order: sqlOrdering(query)}
			for _, level := range levels {
				for _, clause := range level.Clauses {
					body := strings.ToUpper(script.Text(clause.Body))
					switch {
					case chain.Limit == nil &&
						clause.Kind == sqlscan.ClauseLimit &&
						body != "ALL" &&
						body != "NULL" &&
						body != "0",
						chain.Limit == nil &&
							clause.Kind == sqlscan.ClauseFetch:
						chain.Limit, chain.LimitLevel = clause, level
					case chain.Offset == nil &&
						clause.Kind == sqlscan.ClauseOffset &&
						body != "0" &&
						body != "0 ROW" &&
						body != "0 ROWS":
						chain.Offset, chain.OffsetLevel = clause, level
					}
				}
			}
			if chain.Limit != nil || chain.Offset != nil {
				chains = append(chains, chain)
			}
		},
	)
	return chains
}

// sqlArbitraryRowsHarmless reports a row set whose choice of rows does not
// change the result: an EXISTS operand, a SELECT of literals only, as in
// SELECT 1 FROM t WHERE ... LIMIT 1, and a SELECT that returns one row,
// because it has no FROM or only aggregates without GROUP BY.
func sqlArbitraryRowsHarmless(script *sqlscan.Script, chain sqlRowChain) bool {
	if chain.Top.Open > 0 && script.Tokens[chain.Top.Open - 1].Is("EXISTS") {
		return true
	}
	inner := chain.Levels[0]
	if inner.Clause(sqlscan.ClauseSetOperation) != nil {
		return false
	}
	selectClause := inner.Clause(sqlscan.ClauseSelect)
	if selectClause == nil || len(selectClause.Items) == 0 {
		return false
	}
	if inner.Clause(sqlscan.ClauseFrom) == nil {
		return true
	}
	return sqlLiteralItems(script, selectClause) ||
		inner.Clause(sqlscan.ClauseGroupBy) == nil && sqlAggregateItems(inner, selectClause)
}

// sqlLiteralItems reports whether every SELECT item is a single literal.
func sqlLiteralItems(script *sqlscan.Script, selectClause *sqlscan.Clause) bool {
	for _, item := range selectClause.Items {
		token := script.Tokens[item.Start]
		if item.End - item.Start != 1 ||
			token.Kind != sqlscan.TokenNumber &&
				token.Kind != sqlscan.TokenString &&
				!token.Is("TRUE") &&
				!token.Is("FALSE") &&
				!token.Is("NULL") {
			return false
		}
	}
	return true
}

// sqlAggregateItems reports whether every SELECT item is exactly one call
// of an aggregate without OVER, so the level returns one row.
func sqlAggregateItems(query *sqlscan.Query, selectClause *sqlscan.Clause) bool {
	for _, item := range selectClause.Items {
		if !slices.ContainsFunc(
			query.Calls,
			func(call *sqlscan.Call) bool {
				return call.Range == item &&
					call.Over == nil &&
					sqlAggregates[call.Name]
			},
		) {
			return false
		}
	}
	return true
}

// sqlAggregates holds the PostgreSQL general-purpose and statistical
// aggregate functions that return one row for any number of input rows.
var sqlAggregates = map[string]bool{
	"any_value": true,
	"array_agg": true,
	"avg": true,
	"bit_and": true,
	"bit_or": true,
	"bit_xor": true,
	"bool_and": true,
	"bool_or": true,
	"count": true,
	"every": true,
	"json_agg": true,
	"json_arrayagg": true,
	"json_object_agg": true,
	"json_objectagg": true,
	"jsonb_agg": true,
	"jsonb_object_agg": true,
	"max": true,
	"min": true,
	"range_agg": true,
	"range_intersect_agg": true,
	"string_agg": true,
	"sum": true,
	"xmlagg": true,
	"corr": true,
	"covar_pop": true,
	"covar_samp": true,
	"stddev": true,
	"stddev_pop": true,
	"stddev_samp": true,
	"variance": true,
	"var_pop": true,
	"var_samp": true,
}

// sqlOneRowLimit reports a LIMIT 1, FETCH FIRST ROW ONLY, or FETCH FIRST 1
// ROWS ONLY clause.
func sqlOneRowLimit(script *sqlscan.Script, clause *sqlscan.Clause) bool {
	body := strings.Fields(strings.ToUpper(script.Text(clause.Body)))
	if clause.Kind == sqlscan.ClauseLimit {
		return len(body) == 1 && body[0] == "1"
	}
	if len(body) > 1 && body[1] == "1" {
		body = slices.Delete(body, 1, 2)
	}
	return len(body) >= 2 && (body[1] == "ROW" || body[1] == "ROWS")
}

// sqlSkipLocked reports a FOR ... SKIP LOCKED clause on the level itself: a
// queue claim that takes any unlocked rows on purpose. A nil level has none.
func sqlSkipLocked(level *sqlscan.Query) bool {
	if level == nil {
		return false
	}
	return slices.ContainsFunc(
		level.Clauses,
		func(clause *sqlscan.Clause) bool {
			return clause.Kind == sqlscan.ClauseLock && clause.Lock.SkipLocked
		},
	)
}

// runSQLPagingRule runs a paging rule and reports one finding per query
// position: several paged levels of one query text, such as the subqueries
// of one sqlc constant, give one finding, the first.
func runSQLPagingRule(
	ctx *TypesContext,
	node ast.Node,
	key string,
	check func(*sqlscan.Script, *sqlscan.Statement) []sqlQueryFinding,
) ([]Finding, error) {
	findings, err := runSQLContentRule(ctx, node, key, check)
	return slices.CompactFunc(
		findings,
		func(left Finding, right Finding) bool {
			return left.Range == right.Range
		},
	), err
}
