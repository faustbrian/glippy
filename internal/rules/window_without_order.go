package rules

import (
	"fmt"
	"go/ast"

	"github.com/faustbrian/glippy/internal/sqlscan"
)

type windowWithoutOrderRule struct{}

// NewWindowWithoutOrderRule constructs the rule for constant SQL
// order-dependent window functions over a window without ORDER BY.
func NewWindowWithoutOrderRule() Rule {
	return windowWithoutOrderRule{}
}

// positionalWindowFunctions assign values by row position within the window;
// rankingWindowFunctions compare a row with its peers.
var (
	positionalWindowFunctions = map[string]bool{
		"row_number": true,
		"ntile": true,
		"lag": true,
		"lead": true,
		"first_value": true,
		"last_value": true,
		"nth_value": true,
	}
	rankingWindowFunctions = map[string]bool{
		"rank": true,
		"dense_rank": true,
		"percent_rank": true,
		"cume_dist": true,
	}
)

func (windowWithoutOrderRule) Metadata() Metadata {
	return Metadata{
		ID: "window-without-order",
		Summary: "detects constant SQL order-dependent window functions over a window without ORDER BY",
		Documentation: "row_number, ntile, lag, lead, first_value, last_value, and nth_value depend on the order of rows in their window, and without ORDER BY in the window that order is unspecified, so `row_number() OVER (PARTITION BY a)` or `lag(x) OVER ()` numbers and picks rows arbitrarily from one run to the next. rank, dense_rank, percent_rank, and cume_dist without ORDER BY treat every row as a peer and return the same value for all rows. The rule reads compile-time constant SQL passed to pgx v5 and database/sql query methods, to wrappers with the same method shape, and in sqlc-generated query constants, and reports such a call whose OVER window, including a named window from the WINDOW clause and the windows it builds on, has no ORDER BY. row_number() and ntile() over a window with neither PARTITION BY nor ORDER BY are left to the opt-in unordered-row-numbering rule.",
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
			"A window name that the query level's WINDOW clause does not define is not resolved, and the call is not reported.",
			"An ORDER BY that does not break ties is accepted.",
			"row_number() and ntile() over a window with neither PARTITION BY nor ORDER BY are left to the opt-in unordered-row-numbering rule, because numbering a whole result in arrival order is often intended.",
			"last_value() and nth_value() over a window with ORDER BY and no frame clause use the default frame, which ends at the current row, so they return the current row's peer group rather than the partition's last or nth row; that is not checked.",
			"Scripts with unterminated constants or comments, unbalanced parentheses, or an unclosed CASE are skipped.",
		},
		Examples: []Example{
			{
				Title: "Order the window",
				Incorrect: "rows, err := pool.Query(ctx, \"SELECT id, row_number() OVER (PARTITION BY customer_id) FROM orders\")",
				Correct: "rows, err := pool.Query(ctx, \"SELECT id, row_number() OVER (PARTITION BY customer_id ORDER BY created_at, id) FROM orders\")",
			},
		},
	}
}

func (windowWithoutOrderRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	return runSQLContentRule(ctx, node, "window-without-order", unorderedWindows)
}

func unorderedWindows(script *sqlscan.Script, statement *sqlscan.Statement) []sqlQueryFinding {
	var found []sqlQueryFinding
	statement.Query.Walk(
		func(query *sqlscan.Query) {
			for _, call := range query.Calls {
				positional := positionalWindowFunctions[call.Name]
				if call.Over == nil ||
					!positional && !rankingWindowFunctions[call.Name] {
					continue
				}
				shape := resolveWindow(query, call.Over)
				if shape.ordered ||
					!shape.resolved ||
					bareRowNumbering(call.Name, shape) {
					continue
				}
				consequence := "so it assigns values in arbitrary row order"
				if !positional {
					consequence = "so every row is a peer and gets the same value"
				}
				found = append(
					found,
					sqlQueryFinding{
						message: fmt.Sprintf(
							"%s() has a window without ORDER BY, %s",
							call.Name,
							consequence,
						),
						help: "add ORDER BY to the window, ending in a unique column so ties are broken",
					},
				)
			}
		},
	)
	return found
}

// windowShape describes a window after following the named windows it
// builds on.
type windowShape struct {
	ordered bool
	partitioned bool
	// resolved reports that every referenced window name was found.
	resolved bool
}

// resolveWindow follows the window's references through the query level's
// WINDOW clause and reports whether the window or a window it builds on has
// ORDER BY or PARTITION BY.
func resolveWindow(query *sqlscan.Query, window *sqlscan.Window) windowShape {
	var shape windowShape
	for steps := 0; steps <= len(query.Windows); steps++ {
		shape.ordered = shape.ordered || window.OrderBy != nil
		shape.partitioned = shape.partitioned || window.PartitionBy != nil
		if window.Reference == "" {
			shape.resolved = true
			return shape
		}
		window = query.Window(window.Reference)
		if window == nil {
			return shape
		}
	}
	// A WINDOW clause whose definitions refer to each other in a cycle is
	// rejected by PostgreSQL.
	return shape
}

// windowOrdered reports whether the window or a window it builds on has
// ORDER BY, and whether every referenced window name was found.
func windowOrdered(query *sqlscan.Query, window *sqlscan.Window) (bool, bool) {
	shape := resolveWindow(query, window)
	return shape.ordered, shape.resolved
}

// bareRowNumbering reports row_number() or ntile() over a resolved window
// with neither PARTITION BY nor ORDER BY, which numbers the whole result in
// whatever order it arrives. unordered-row-numbering reports that form.
func bareRowNumbering(name string, shape windowShape) bool {
	return (name == "row_number" || name == "ntile") &&
		shape.resolved &&
		!shape.ordered &&
		!shape.partitioned
}
