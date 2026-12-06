package rules

import (
	"strconv"
	"go/ast"
	"slices"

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
		Documentation: "SELECT DISTINCT ON (expressions) keeps the first row of each group, and PostgreSQL documents that the first row is unpredictable unless ORDER BY sorts each group so the desired row comes first. That takes an ORDER BY that starts with the DISTINCT ON expressions and continues with more terms. The rule reads compile-time constant SQL passed to pgx v5 and database/sql query methods, to wrappers with the same method shape, and in sqlc-generated query constants, and reports DISTINCT ON at a query level without ORDER BY, or whose ORDER BY has no term beyond the DISTINCT ON expressions. The ORDER BY of a parenthesized shell around the query counts, as in (SELECT DISTINCT ON (a) a, b FROM t) ORDER BY a, b, while the ORDER BY of a UNION, INTERSECT, or EXCEPT orders the combined rows and does not count for an unparenthesized branch. A SELECT list made only of the DISTINCT ON expressions is not reported, since any kept row gives the same output.",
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
			"A SELECT list whose items, without their AS aliases, are all literals or written as DISTINCT ON expressions is not reported, because every row of a group projects the same values; an integer DISTINCT ON expression stands for the SELECT item at that position. An item that only computes the same value, such as a + 0, is not recognised.",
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
			// The ORDER BY of a set operation orders the combined rows, not
			// the rows of an unparenthesized branch.
			order := sqlOrdering(query)
			if query.Clause(sqlscan.ClauseSetOperation) != nil {
				order = nil
			}
			for _, selectClause := range query.Clauses {
				if selectClause.Kind != sqlscan.ClauseSelect ||
					len(selectClause.DistinctOn) == 0 ||
					distinctOnProjectsKeys(script, selectClause) {
					continue
				}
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
			}
		},
	)
	return found
}

// distinctOnProjectsKeys reports whether every SELECT item, without its AS
// alias, is a literal or one of the DISTINCT ON expressions, so every row of
// a group projects the same values and the kept row makes no difference. An
// integer DISTINCT ON expression names the SELECT item at that position.
func distinctOnProjectsKeys(script *sqlscan.Script, selectClause *sqlscan.Clause) bool {
	items := make([]sqlscan.Range, len(selectClause.Items))
	for index, item := range selectClause.Items {
		items[index] = withoutSQLAlias(script, item)
	}
	keys := make([]sqlscan.Range, len(selectClause.DistinctOn))
	for index, key := range selectClause.DistinctOn {
		keys[index] = key
		if key.End - key.Start != 1 {
			continue
		}
		position, err := strconv.Atoi(script.Tokens[key.Start].Text)
		if err == nil && position >= 1 && position <= len(items) {
			keys[index] = items[position - 1]
		}
	}
	for _, item := range items {
		if sqlLiteral(script, item) {
			continue
		}
		if !slices.ContainsFunc(
			keys,
			func(key sqlscan.Range) bool {
				return sameSQLExpression(script, item, key)
			},
		) {
			return false
		}
	}
	return true
}

// withoutSQLAlias returns the item without a trailing AS alias.
func withoutSQLAlias(script *sqlscan.Script, item sqlscan.Range) sqlscan.Range {
	if item.End - item.Start >= 3 &&
		script.Tokens[item.End - 2].Is("AS") &&
		script.Tokens[item.End - 2].Depth == script.Tokens[item.Start].Depth {
		item.End -= 2
	}
	return item
}

// sqlLiteral reports whether the range is one number, string, TRUE, FALSE or
// NULL literal.
func sqlLiteral(script *sqlscan.Script, r sqlscan.Range) bool {
	if r.End - r.Start != 1 {
		return false
	}
	token := script.Tokens[r.Start]
	return token.Kind == sqlscan.TokenNumber ||
		token.Kind == sqlscan.TokenString ||
		token.Is("TRUE") ||
		token.Is("FALSE") ||
		token.Is("NULL")
}

// sameSQLExpression reports whether two ranges hold the same tokens, with
// words and quoted identifiers compared by the name they stand for and every
// other token by its exact text.
func sameSQLExpression(script *sqlscan.Script, left sqlscan.Range, right sqlscan.Range) bool {
	if left.End - left.Start != right.End - right.Start {
		return false
	}
	for offset := range left.End - left.Start {
		a := script.Tokens[left.Start + offset]
		b := script.Tokens[right.Start + offset]
		aName := a.Kind == sqlscan.TokenWord || a.Kind == sqlscan.TokenQuotedIdentifier
		bName := b.Kind == sqlscan.TokenWord || b.Kind == sqlscan.TokenQuotedIdentifier
		if aName || bName {
			if !aName || !bName || sqlscan.Normalize(a) != sqlscan.Normalize(b) {
				return false
			}
			continue
		}
		if a.Text != b.Text {
			return false
		}
	}
	return true
}
