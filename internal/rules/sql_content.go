package rules

import (
	"go/ast"
	"strings"
	"unicode"

	"github.com/faustbrian/glippy/internal/sqlscan"
)

// sqlQueryFinding is one problem a SQL content rule found in one query
// source's text.
type sqlQueryFinding struct {
	message string
	help string
}

// runSQLContentRule scans every constant query source the node supplies and
// reports check's findings at the source, skipping incomplete scripts.
func runSQLContentRule(
	ctx *TypesContext,
	node ast.Node,
	key string,
	check func(*sqlscan.Script, *sqlscan.Statement) []sqlQueryFinding,
) ([]Finding, error) {
	var findings []Finding
	for _, source := range querySources(ctx, node) {
		script := sqlscan.Scan(source.Text)
		if script.Incomplete {
			continue
		}
		for _, statement := range script.Statements {
			for _, found := range check(script, statement) {
				range_, err := ctx.PositionRange(
					source.Node.Pos(),
					source.Node.End(),
				)
				if err != nil {
					return nil, err
				}
				help := found.help
				if source.SQLCQuery != "" {
					help += "; this SQL comes from " +
						source.Origin() +
						", so fix the query there and regenerate"
				}
				findings = append(
					findings,
					Finding{
						MessageKey: key,
						Message: found.message,
						Range: range_,
						Help: help,
					},
				)
			}
		}
	}
	return findings, nil
}

// sqlOptOut reports whether the statement carries a comment with the marker
// followed by a reason, such as -- glippy:allow-unscoped every row expires.
// The marker must end at the end of the comment, whitespace, or a colon, so
// glippy:allow-unscopedx is not the marker.
func sqlOptOut(statement *sqlscan.Statement, marker string) bool {
	for _, comment := range statement.Comments {
		text := strings.TrimSuffix(strings.TrimPrefix(comment.Text, "/*"), "*/")
		text = strings.TrimPrefix(text, "--")
		_, reason, found := strings.Cut(text, marker)
		if !found || reason != "" && reason[0] != ':' && !unicode.IsSpace(rune(reason[0])) {
			continue
		}
		if strings.TrimSpace(strings.TrimPrefix(reason, ":")) != "" {
			return true
		}
	}
	return false
}

// sqlTarget names the table a writing level targets for messages.
func sqlTarget(script *sqlscan.Script, query *sqlscan.Query) string {
	parts := script.TargetName(query)
	if parts == nil {
		return "the table"
	}
	return strings.Join(parts, ".")
}
