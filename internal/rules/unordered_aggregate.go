package rules

import (
	"fmt"
	"go/ast"

	"github.com/faustbrian/glippy/internal/sqlscan"
)

type unorderedAggregateRule struct{}

// NewUnorderedAggregateRule constructs the rule for constant SQL
// order-sensitive aggregates without ORDER BY inside the call.
func NewUnorderedAggregateRule() Rule {
	return unorderedAggregateRule{}
}

// orderSensitiveAggregates are aggregates whose result keeps the order in
// which they receive their input rows.
var orderSensitiveAggregates = map[string]bool{
	"array_agg": true,
	"string_agg": true,
	"json_agg": true,
	"jsonb_agg": true,
	"json_object_agg": true,
	"xmlagg": true,
	"json_arrayagg": true,
	"json_objectagg": true,
}

func (unorderedAggregateRule) Metadata() Metadata {
	return Metadata{
		ID: "unordered-aggregate",
		Summary: "detects constant SQL order-sensitive aggregates without ORDER BY inside the call",
		Documentation: "array_agg, string_agg, json_agg, jsonb_agg, json_object_agg, xmlagg, and the SQL/JSON json_arrayagg and json_objectagg keep their input rows in the order they arrive, and without ORDER BY inside the call that order is unspecified and changes with plans, parallel workers, and data growth. The resulting arrays, strings, and JSON documents then differ between runs, which breaks comparisons, hashes, caches, and API output. The rule reads compile-time constant SQL passed to pgx v5 and database/sql query methods, to wrappers with the same method shape, and in sqlc-generated query constants, and reports such a call without ORDER BY in its argument list and without an OVER window, or with an OVER window that has no ORDER BY. A call whose query level reads only from one parenthesized subquery with ORDER BY is not reported, because PostgreSQL documents that sorted input from a subquery usually works. jsonb_object_agg is not checked: jsonb orders object keys itself. Many results are consumed as sets, such as arrays used with = ANY, so the rule is in the opt-in restriction preset.",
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
			"A result whose consumer ignores element order, such as an array used only with = ANY, is still reported; add ORDER BY or suppress the finding.",
			"An aggregate called with an OVER window is reported only when the window, including the named windows it builds on, has no ORDER BY; a window name the query level does not define is not resolved and the call is not reported.",
			"json_objectagg called with RETURNING jsonb is order-insensitive but is still reported.",
			"Scripts with unterminated constants or comments, unbalanced parentheses, or an unclosed CASE are skipped.",
		},
		Examples: []Example{
			{
				Title: "Order the aggregate's input",
				Incorrect: "row := pool.QueryRow(ctx, \"SELECT array_agg(tag) FROM post_tags WHERE post_id = $1\", id)",
				Correct: "row := pool.QueryRow(ctx, \"SELECT array_agg(tag ORDER BY tag) FROM post_tags WHERE post_id = $1\", id)",
			},
		},
	}
}

func (unorderedAggregateRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	return runSQLContentRule(ctx, node, "unordered-aggregate", unorderedAggregates)
}

func unorderedAggregates(script *sqlscan.Script, statement *sqlscan.Statement) []sqlQueryFinding {
	var found []sqlQueryFinding
	statement.Query.Walk(
		func(query *sqlscan.Query) {
			for _, call := range query.Calls {
				if !orderSensitiveAggregates[call.Name] || call.OrderBy != nil {
					continue
				}
				if call.Over != nil {
					// A window aggregate takes its rows in the window's order.
					if ordered, resolved := windowOrdered(query, call.Over);
						ordered || !resolved {
						continue
					}
					found = append(
						found,
						sqlQueryFinding{
							message: fmt.Sprintf(
								"%s over a window without ORDER BY builds its result in an arbitrary row order",
								call.Name,
							),
							help: "add ORDER BY to the window, ending in a unique column when values can tie",
						},
					)
					continue
				}
				if orderedSubquerySource(script, query) {
					continue
				}
				help := fmt.Sprintf(
					"add ORDER BY inside the call, such as %s(value ORDER BY value), ending in a unique column when values can tie",
					call.Name,
				)
				if call.Name == "json_objectagg" {
					help = "json_objectagg accepts no ORDER BY, so aggregate from a subquery sorted with ORDER BY, or use json_object_agg(key, value ORDER BY key)"
				}
				found = append(
					found,
					sqlQueryFinding{
						message: fmt.Sprintf(
							"%s without ORDER BY inside the call builds its result in an arbitrary row order",
							call.Name,
						),
						help: help,
					},
				)
			}
		},
	)
	return found
}

// orderedSubquerySource reports whether the query's FROM clause is one
// parenthesized subquery with ORDER BY, optionally aliased, as in
// SELECT array_agg(x) FROM (SELECT x FROM t ORDER BY x) AS sorted.
func orderedSubquerySource(script *sqlscan.Script, query *sqlscan.Query) bool {
	from := query.Clause(sqlscan.ClauseFrom)
	if from == nil {
		return false
	}
	for _, child := range query.Children {
		if child.Open != from.Body.Start {
			continue
		}
		rest := from.Body.End - (child.End + 1)
		alias := rest == 0 ||
			rest == 1 && script.Tokens[child.End + 1].Kind == sqlscan.TokenWord ||
			rest == 2 && script.Tokens[child.End + 1].Is("AS")
		return alias && sqlOrdering(child) != nil
	}
	return false
}
