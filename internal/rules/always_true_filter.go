package rules

import (
	"fmt"
	"go/ast"
	"strconv"
	"strings"

	"github.com/faustbrian/glippy/internal/sqlscan"
)

type alwaysTrueFilterRule struct{}

// NewAlwaysTrueFilterRule constructs the rule for constant SQL WHERE clauses
// that are always true.
func NewAlwaysTrueFilterRule() Rule {
	return alwaysTrueFilterRule{}
}

func (alwaysTrueFilterRule) Metadata() Metadata {
	return Metadata{
		ID: "always-true-filter",
		Summary: "detects constant SQL WHERE clauses that are always true",
		Documentation: "A WHERE clause whose condition is always true, such as `WHERE true` or `WHERE tenant_id = $1 OR 1 = 1`, keeps every row while looking scoped. On a DELETE or UPDATE it changes the whole table; on a SELECT an always-true OR branch defeats the other conditions, such as a tenant filter. The rule reads compile-time constant SQL passed to pgx v5 and database/sql query methods, to wrappers with the same method shape, and in sqlc-generated query constants. A condition is always true when it is TRUE, NOT FALSE, or a comparison of two equal literals such as 1 = 1 or 'a' = 'a', or when such a condition is ORed at the top level or ANDed only with others like it. A SELECT is reported only when the always-true condition is ORed with other conditions, because `WHERE true` alone on a SELECT changes nothing.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: querySourceNodes,
		RunOnGenerated: true,
		Categories: []Category{CategorySuspicious},
		KnownLimitations: []string{
			"Only compile-time constant SQL is read; queries built at run time, where a dynamic WHERE 1 = 1 prefix usually lives, are not.",
			"SQL reaches the rule only through pgx v5 and database/sql query methods, methods with their names and parameter shapes, and sqlc-generated query constants.",
			"`WHERE 1 = 1 AND condition` is not reported, because the other condition still filters.",
			"A column compared with itself, such as x = x, is not reported: it is false for NULL values, so it filters.",
			"Only literal numbers, strings, and TRUE or FALSE are evaluated; parameters, casts, functions, and string ordering are not, and two strings that differ only in letter case are not, since case-insensitive collations compare them equal.",
			"Scripts with unterminated constants or comments, unbalanced parentheses, or an unclosed CASE are skipped.",
		},
		Examples: []Example{
			{
				Title: "Remove the always-true branch",
				Incorrect: "rows, err := pool.Query(ctx, \"SELECT id FROM orders WHERE tenant_id = $1 OR 1 = 1\", tenant)",
				Correct: "rows, err := pool.Query(ctx, \"SELECT id FROM orders WHERE tenant_id = $1\", tenant)",
			},
		},
	}
}

func (alwaysTrueFilterRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	return runSQLContentRule(ctx, node, "always-true-filter", alwaysTrueStatements)
}

func alwaysTrueStatements(script *sqlscan.Script, statement *sqlscan.Statement) []sqlQueryFinding {
	var found []sqlQueryFinding
	statement.Query.Walk(
		func(query *sqlscan.Query) {
			where := query.Clause(sqlscan.ClauseWhere)
			if where == nil || where.CurrentOf {
				return
			}
			body := unwrapCondition(script, where.Body)
			disjuncts := splitCondition(script, body, "OR")
			tautology := sqlscan.Range{}
			for _, disjunct := range disjuncts {
				if alwaysTrueCondition(script, disjunct) {
					tautology = disjunct
					break
				}
			}
			if tautology.Empty() {
				return
			}
			var consequence string
			switch query.Kind {
			case sqlscan.QueryDelete:
				consequence = "so it deletes every row of " +
					sqlTarget(script, query)
			case sqlscan.QueryUpdate:
				consequence = "so it updates every row of " +
					sqlTarget(script, query)
			default:
				// Only SELECT, UPDATE, and DELETE levels have a WHERE clause.
				if len(disjuncts) == 1 {
					return
				}
				consequence = "so the other conditions filter nothing"
			}
			found = append(
				found,
				sqlQueryFinding{
					message: fmt.Sprintf(
						"the WHERE clause of this %s is always true because of %s, %s",
						query.Kind,
						script.Text(tautology),
						consequence,
					),
					help: "remove the always-true condition or restore the intended one",
				},
			)
		},
	)
	return found
}

// unwrapCondition removes parentheses that enclose the whole condition.
func unwrapCondition(script *sqlscan.Script, r sqlscan.Range) sqlscan.Range {
	for r.End - r.Start >= 2 &&
		script.Tokens[r.Start].Kind == sqlscan.TokenLeftParen &&
		script.Tokens[r.End - 1].Kind == sqlscan.TokenRightParen {
		depth := script.Tokens[r.Start].Depth
		for index := r.Start + 1; index < r.End - 1; index++ {
			if script.Tokens[index].Depth <= depth {
				return r
			}
		}
		r = sqlscan.Range{Start: r.Start + 1, End: r.End - 1}
	}
	return r
}

// splitCondition splits a condition on the top-level keyword, AND or OR,
// keeping the AND of BETWEEN ... AND ... and the conditions of a CASE
// expression inside their operand.
func splitCondition(script *sqlscan.Script, r sqlscan.Range, keyword string) []sqlscan.Range {
	if r.Empty() {
		return nil
	}
	depth := script.Tokens[r.Start].Depth
	var parts []sqlscan.Range
	start := r.Start
	between := false
	cases := 0
	for index := r.Start; index < r.End; index++ {
		token := script.Tokens[index]
		if token.Depth != depth {
			continue
		}
		switch {
		case token.Is("CASE"):
			cases++
		case token.Is("END") && cases > 0:
			cases--
		case cases > 0:
		// AND and OR inside CASE belong to its conditions.
		case token.Is("BETWEEN"):
			between = true
		case token.Is("AND") && between:
			between = false
		case token.Is(keyword):
			parts = append(parts, sqlscan.Range{Start: start, End: index})
			start = index + 1
		}
	}
	return append(parts, sqlscan.Range{Start: start, End: r.End})
}

// alwaysTrueCondition reports whether the condition is TRUE, NOT FALSE, or a
// comparison of two equal literals, or an OR with such a disjunct, or an AND
// of only such conjuncts.
func alwaysTrueCondition(script *sqlscan.Script, r sqlscan.Range) bool {
	r = unwrapCondition(script, r)
	if r.Empty() {
		return false
	}
	if disjuncts := splitCondition(script, r, "OR"); len(disjuncts) > 1 {
		for _, disjunct := range disjuncts {
			if alwaysTrueCondition(script, disjunct) {
				return true
			}
		}
		return false
	}
	if conjuncts := splitCondition(script, r, "AND"); len(conjuncts) > 1 {
		for _, conjunct := range conjuncts {
			if !alwaysTrueCondition(script, conjunct) {
				return false
			}
		}
		return true
	}
	tokens := script.Tokens[r.Start:r.End]
	switch len(tokens) {
	case 1:
		return tokens[0].Is("TRUE")
	case 2:
		return tokens[0].Is("NOT") && tokens[1].Is("FALSE")
	case 3:
		return literalComparisonTrue(tokens[0], tokens[1], tokens[2])
	}
	return false
}

// literalComparisonTrue evaluates a comparison of two numbers, two plain
// strings, or two booleans when the result does not depend on collation.
func literalComparisonTrue(left, operator, right sqlscan.Token) bool {
	if operator.Kind != sqlscan.TokenOperator {
		return false
	}
	switch {
	case left.Kind == sqlscan.TokenNumber && right.Kind == sqlscan.TokenNumber:
		leftValue, leftErr := strconv.ParseFloat(left.Text, 64)
		rightValue, rightErr := strconv.ParseFloat(right.Text, 64)
		if leftErr != nil || rightErr != nil {
			return false
		}
		switch operator.Text {
		case "=":
			return leftValue == rightValue
		case "<>", "!=":
			return leftValue != rightValue
		case "<":
			return leftValue < rightValue
		case "<=":
			return leftValue <= rightValue
		case ">":
			return leftValue > rightValue
		case ">=":
			return leftValue >= rightValue
		}
	case plainString(left) && plainString(right):
		// Texts that differ only in letter case compare equal under the
		// case-insensitive collations of MySQL and SQL Server but not under
		// PostgreSQL's default, so neither result is certain.
		if left.Text != right.Text && strings.EqualFold(left.Text, right.Text) {
			return false
		}
		return equalityHolds(operator.Text, left.Text == right.Text)
	case booleanLiteral(left) && booleanLiteral(right):
		return equalityHolds(operator.Text, strings.EqualFold(left.Text, right.Text))
	}
	return false
}

// equalityHolds evaluates = and its negations for two literals that are
// equal or not; other operators are not evaluated.
func equalityHolds(operator string, equal bool) bool {
	switch operator {
	case "=":
		return equal
	case "<>", "!=":
		return !equal
	}
	return false
}

func plainString(token sqlscan.Token) bool {
	return token.Kind == sqlscan.TokenString && token.Text[0] == '\''
}

func booleanLiteral(token sqlscan.Token) bool {
	return token.Is("TRUE") || token.Is("FALSE")
}
