package rules

import "github.com/faustbrian/glippy/internal/sqlscan"

// sqlShellOperand reports whether the query is the parenthesized operand of
// a shell, as in (SELECT a FROM t) ORDER BY a: the parent's trailing ORDER
// BY, LIMIT, OFFSET, FETCH, and locking clauses apply to it.
func sqlShellOperand(query *sqlscan.Query) bool {
	return query.Role == sqlscan.RoleSubquery &&
		query.Parent != nil &&
		query.Open == query.Parent.Start &&
		query.Parent.Clause(sqlscan.ClauseSetOperation) == nil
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
