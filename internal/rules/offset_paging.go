package rules

import (
	"go/ast"
	"strings"

	"github.com/faustbrian/glippy/internal/sqlscan"
)

type offsetPagingRule struct{}

// NewOffsetPagingRule constructs the advisory rule for constant SQL that
// pages with OFFSET.
func NewOffsetPagingRule() Rule {
	return offsetPagingRule{}
}

func (offsetPagingRule) Metadata() Metadata {
	return Metadata{
		ID: "offset-paging",
		Summary: "advises keyset paging for constant SQL that pages with OFFSET",
		Documentation: "OFFSET n makes PostgreSQL produce and discard n rows before the page, so deep pages cost as much as reading everything before them, and rows inserted or deleted between requests shift the window so clients see duplicates or miss rows. Keyset paging, `WHERE (created_at, id) > ($1, $2) ORDER BY created_at, id LIMIT $3`, reads only the page and is stable under writes. OFFSET is still right for small fixed tables and admin screens, so this advisory rule is in the opt-in restriction preset. It reads compile-time constant SQL passed to pgx v5 and database/sql query methods, to wrappers with the same method shape, and in sqlc-generated query constants, and reports a statement-level OFFSET other than OFFSET 0.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: querySourceNodes,
		RunOnGenerated: true,
		Categories: []Category{CategoryPerformance},
		KnownLimitations: []string{
			"Only compile-time constant SQL is read; queries built at run time are not.",
			"OFFSET inside a subquery or common table expression is not reported.",
			"The rule does not know whether the table is small or the paging is for an internal tool; enable it where keyset paging is the policy.",
			"It reports the cost of skipping rows, not their order; unordered-paging reports an OFFSET without ORDER BY, so a query can get both findings.",
			"Scripts with unterminated constants or comments, unbalanced parentheses, or an unclosed CASE are skipped.",
		},
		Examples: []Example{
			{
				Title: "Page by key",
				Incorrect: "rows, err := pool.Query(ctx, \"SELECT id, title FROM posts ORDER BY id LIMIT 50 OFFSET $1\", offset)",
				Correct: "rows, err := pool.Query(ctx, \"SELECT id, title FROM posts WHERE id > $1 ORDER BY id LIMIT 50\", lastID)",
			},
		},
	}
}

func (offsetPagingRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	return runSQLContentRule(ctx, node, "offset-paging", offsetPages)
}

func offsetPages(script *sqlscan.Script, statement *sqlscan.Statement) []sqlQueryFinding {
	// A shell's trailing clauses apply to its operand, so check every level
	// from the innermost operand up to the statement.
	level := statement.Query
	if operand := statement.Query.Operand(); operand != nil {
		level = operand
	}
	for ; level != nil; level = level.Parent {
		offset := level.Clause(sqlscan.ClauseOffset)
		if offset == nil {
			continue
		}
		body := strings.Join(strings.Fields(strings.ToUpper(script.Text(offset.Body))), " ")
		if body == "0" || body == "0 ROW" || body == "0 ROWS" {
			continue
		}
		return []sqlQueryFinding{
			{
				message: "OFFSET " +
					script.Text(offset.Body) +
					" pages by skipping rows, which reads every skipped row and shifts when rows change",
				help: "page by key instead: filter on the last row's ORDER BY values, such as WHERE (created_at, id) > ($1, $2), and keep the LIMIT",
			},
		}
	}
	return nil
}
