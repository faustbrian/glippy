package rules

import (
	"strings"

	"github.com/faustbrian/glippy/internal/sqlscan"
)

// sqlValueSubquery reports whether the query is a parenthesized subquery
// used as a value, a row source, or an IN or EXISTS operand, rather than the
// operand of a parenthesized statement or set operation.
func sqlValueSubquery(script *sqlscan.Script, query *sqlscan.Query) bool {
	if query.Role != sqlscan.RoleSubquery || query.Open == query.Parent.Start {
		return false
	}
	before := script.Tokens[query.Open - 1]
	for _, word := range []string{"UNION", "INTERSECT", "EXCEPT", "ALL", "DISTINCT"} {
		if before.Is(word) {
			return false
		}
	}
	return true
}

// sqlOrdering returns the ORDER BY clause that orders the query's rows: its
// own, or that of the query a parenthesized shell wraps.
func sqlOrdering(query *sqlscan.Query) *sqlscan.Clause {
	if order := query.Clause(sqlscan.ClauseOrderBy); order != nil {
		return order
	}
	if operand := query.Operand(); operand != nil {
		return operand.Clause(sqlscan.ClauseOrderBy)
	}
	return nil
}

// sqlSkipLocked reports a FOR ... SKIP LOCKED clause on the query or the
// query its shell wraps: a queue claim that takes any unlocked rows.
func sqlSkipLocked(query *sqlscan.Query) bool {
	levels := []*sqlscan.Query{query}
	if operand := query.Operand(); operand != nil {
		levels = append(levels, operand)
	}
	for _, level := range levels {
		for _, clause := range level.Clauses {
			if clause.Kind == sqlscan.ClauseLock && clause.Lock.SkipLocked {
				return true
			}
		}
	}
	return false
}

// sqlLimiting returns the first LIMIT, OFFSET, or FETCH clause of the query
// that restricts its rows, ignoring LIMIT ALL, LIMIT NULL, and OFFSET 0.
func sqlLimiting(script *sqlscan.Script, query *sqlscan.Query) *sqlscan.Clause {
	for _, clause := range query.Clauses {
		body := strings.ToUpper(script.Text(clause.Body))
		switch clause.Kind {
		case sqlscan.ClauseLimit:
			if body != "ALL" && body != "NULL" {
				return clause
			}
		case sqlscan.ClauseOffset:
			if body != "0" && body != "0 ROWS" && body != "0 ROW" {
				return clause
			}
		case sqlscan.ClauseFetch:
			return clause
		}
	}
	return nil
}

// sqlConstantSelect reports whether every SELECT list item of the query, or
// of the query its shell wraps, is a single literal, as in SELECT 1 FROM t
// WHERE ... LIMIT 1: any row gives the same result.
func sqlConstantSelect(script *sqlscan.Script, query *sqlscan.Query) bool {
	if operand := query.Operand(); operand != nil {
		query = operand
	}
	selectClause := query.Clause(sqlscan.ClauseSelect)
	if selectClause == nil || len(selectClause.Items) == 0 {
		return false
	}
	for _, item := range selectClause.Items {
		if item.End - item.Start != 1 {
			return false
		}
		token := script.Tokens[item.Start]
		if token.Kind != sqlscan.TokenNumber &&
			token.Kind != sqlscan.TokenString &&
			!token.Is("TRUE") &&
			!token.Is("FALSE") &&
			!token.Is("NULL") {
			return false
		}
	}
	return true
}
