package rules

import "github.com/faustbrian/glippy/internal/sqlscan"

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
