package sqlscan_test

import (
	"fmt"
	"strings"

	"github.com/faustbrian/glippy/internal/sqlscan"
)

var roleNames = map[sqlscan.QueryRole]string{
	sqlscan.RoleStatement: "statement",
	sqlscan.RoleCommonTable: "cte",
	sqlscan.RoleSubquery: "subquery",
	sqlscan.RoleInsertSource: "source",
}

// describe renders the scanned structure compactly for table tests.
func describe(source string) string {
	script := sqlscan.Scan(source)
	var output strings.Builder
	if script.Incomplete {
		output.WriteString("incomplete\n")
	}
	for _, statement := range script.Statements {
		fmt.Fprintf(&output, "%s", statement.Keyword)
		for _, comment := range statement.Comments {
			fmt.Fprintf(&output, " %s", comment.Text)
		}
		output.WriteString("\n")
		describeQuery(&output, script, statement.Query, 1)
	}
	return output.String()
}

func describeQuery(
	output *strings.Builder,
	script *sqlscan.Script,
	query *sqlscan.Query,
	indent int,
) {
	prefix := strings.Repeat("  ", indent)
	fmt.Fprintf(output, "%s%s %s", prefix, roleNames[query.Role], query.Kind)
	if query.Name != "" {
		fmt.Fprintf(output, " %s", query.Name)
	}
	if query.Open >= 0 {
		fmt.Fprintf(
			output,
			" after %q",
			script.Text(sqlscan.Range{Start: query.Open - 1, End: query.Open}),
		)
	}
	output.WriteString("\n")
	if !query.Target.Empty() {
		fmt.Fprintf(output, "%s  target %s", prefix, script.Text(query.Target))
		if query.Columns != nil {
			fmt.Fprintf(output, " columns%s", texts(script, query.Columns))
		}
		output.WriteString("\n")
	}
	for _, clause := range query.Clauses {
		fmt.Fprintf(output, "%s  %s{%s}", prefix, clause.Kind, script.Text(clause.Body))
		if clause.Items != nil {
			fmt.Fprintf(output, " items%s", texts(script, clause.Items))
		}
		if clause.Distinct {
			output.WriteString(" distinct")
		}
		if clause.DistinctOn != nil {
			fmt.Fprintf(output, " on%s", texts(script, clause.DistinctOn))
		}
		if clause.Conflict != nil {
			fmt.Fprintf(
				output,
				" conflict%s constraint=%s action=%s",
				texts(script, clause.Conflict.Columns),
				clause.Conflict.Constraint,
				clause.Conflict.Action,
			)
		}
		if clause.CurrentOf {
			output.WriteString(" current-of")
		}
		if clause.Lock != nil {
			fmt.Fprintf(
				output,
				" lock=%s nowait=%t skip=%t",
				clause.Lock.Strength,
				clause.Lock.NoWait,
				clause.Lock.SkipLocked,
			)
		}
		output.WriteString("\n")
	}
	for _, call := range query.Calls {
		fmt.Fprintf(
			output,
			"%s  call %s%s",
			prefix,
			call.Name,
			texts(script, call.Arguments),
		)
		if call.Distinct {
			output.WriteString(" distinct")
		}
		if call.Star {
			output.WriteString(" star")
		}
		if call.OrderBy != nil {
			fmt.Fprintf(output, " order%s", texts(script, call.OrderBy))
		}
		if call.WithinGroup != nil {
			fmt.Fprintf(output, " within%s", texts(script, call.WithinGroup))
		}
		if call.Filter != nil {
			fmt.Fprintf(output, " filter{%s}", script.Text(*call.Filter))
		}
		if call.Over != nil {
			fmt.Fprintf(output, " over%s", describeWindow(script, call.Over))
		}
		output.WriteString("\n")
	}
	for _, window := range query.Windows {
		fmt.Fprintf(
			output,
			"%s  window %s%s\n",
			prefix,
			window.Name,
			describeWindow(script, window),
		)
	}
	for _, child := range query.Children {
		describeQuery(output, script, child, indent + 1)
	}
}

func describeWindow(script *sqlscan.Script, window *sqlscan.Window) string {
	text := "{" + window.Reference
	if window.PartitionBy != nil {
		text += " partition" + texts(script, window.PartitionBy)
	}
	if window.OrderBy != nil {
		text += " order" + texts(script, window.OrderBy)
	}
	return text + "}"
}

func texts(script *sqlscan.Script, ranges []sqlscan.Range) string {
	parts := make([]string, 0, len(ranges))
	for _, r := range ranges {
		parts = append(parts, script.Text(r))
	}
	return "[" + strings.Join(parts, "|") + "]"
}
