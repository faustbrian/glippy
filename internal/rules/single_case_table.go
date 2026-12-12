package rules

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/types"
)

const singleCaseTableID = "single-case-table"

type singleCaseTableRule struct{}

// NewSingleCaseTableRule constructs the rule for case tables with a single
// case.
func NewSingleCaseTableRule() Rule {
	return singleCaseTableRule{}
}

func (singleCaseTableRule) Metadata() Metadata {
	return Metadata{
		ID: singleCaseTableID,
		Summary: "detects case tables with a single case",
		Documentation: "A table-driven test lists its cases and loops over them. A table with one case adds the table and the loop without covering a second case; often the other cases were never written. A one-case table is correct and may grow, so the rule is in the restriction preset. It reports, in a _test.go file, a slice, array or map literal of struct cases, or pointers to them, whose loop runs over exactly one case, written in the literal, that a range loop with a value variable iterates directly or through a local variable used only by range loops and len or cap.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFuncDecl},
		Categories: []Category{CategoryMaintainability},
		KnownLimitations: []string{
			"Only tables of struct cases count; a loop over a one-element slice of strings or numbers is not reported.",
			"A table bound to a variable is checked only when that variable is used by nothing but range loops and len or cap, so a table that is appended to or passed to a helper is not reported, and neither is a table returned by a function. An array literal counts by its type's length, and a keyed slice literal only when its one element is at index zero, since the loop also runs over the zero-value cases before it.",
			"No fix is offered, because whether to add cases or drop the table is a test decision.",
		},
		Examples: []Example{
			{
				Title: "Cover more than one case",
				Incorrect: "for _, tt := range []struct{ in, want string }{{\"a\", \"A\"}} {\n\tcheck(t, tt.in, tt.want)\n}",
				Correct: "for _, tt := range []struct{ in, want string }{{\"a\", \"A\"}, {\"\", \"\"}} {\n\tcheck(t, tt.in, tt.want)\n}",
			},
		},
	}
}

func (singleCaseTableRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	declaration, _ := node.(*ast.FuncDecl)
	if declaration == nil || ctx == nil || ctx.Info() == nil || ctx.File() == nil {
		return nil, fmt.Errorf(
			"%s requires a function declaration and type information",
			singleCaseTableID,
		)
	}
	if declaration.Body == nil || !isTestFilePath(ctx.File().Path()) {
		return nil, nil
	}
	walker := subtestNameWalker{
		info: ctx.Info(),
		body: declaration.Body,
		parents: make(map[ast.Node]ast.Node),
		uses: make(map[types.Object][]*ast.Ident),
	}
	walker.index()
	reported := make(map[*ast.CompositeLit]bool)
	findings := make([]Finding, 0)
	var findingErr error
	ast.Inspect(
		declaration.Body,
		func(node ast.Node) bool {
			statement, _ := node.(*ast.RangeStmt)
			if findingErr != nil || statement == nil || statement.Value == nil {
				return findingErr == nil
			}
			table := singleCaseLiteral(walker, statement)
			if table == nil || reported[table] {
				return true
			}
			reported[table] = true
			range_, err := ctx.Range(table.Type)
			if err != nil {
				findingErr = err
				return false
			}
			findings = append(
				findings,
				Finding{
					MessageKey: singleCaseTableID,
					Message: "this case table has a single case, so the loop over it checks no more than one case would without it",
					Range: range_,
					Help: "add the cases the table was meant to cover, or write the one case without a table",
				},
			)
			return true
		},
	)
	return findings, findingErr
}

// singleCaseLiteral returns the struct-case table a range iterates, as
// duplicate-subtest-name finds it, when the loop runs over exactly one
// case: an array type of length one, or a slice or map literal with one
// element, which in a slice must sit at index zero.
func singleCaseLiteral(walker subtestNameWalker, statement *ast.RangeStmt) *ast.CompositeLit {
	literal := walker.tableLiteral(statement, true)
	if literal == nil || len(literal.Elts) != 1 {
		return nil
	}
	switch table := types.Unalias(walker.info.TypeOf(literal)).Underlying().(type) {
	case *types.Array:
		if table.Len() != 1 {
			return nil
		}
	case *types.Slice:
		if pair, keyed := literal.Elts[0].(*ast.KeyValueExpr); keyed {
			index := walker.info.Types[pair.Key].Value
			if index == nil || constant.Sign(index) != 0 {
				return nil
			}
		}
	}
	return literal
}
