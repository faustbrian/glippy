package rules_test

import (
	"go/ast"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

// TestNamingStyleRulesReportRangeErrors runs each rule on a context whose
// source file does not match its syntax, so every range lookup fails, and
// checks the error reaches the caller.
func TestNamingStyleRulesReportRangeErrors(t *testing.T) {
	t.Parallel()

	input := `package util

import "context"

type point struct{ x int }

var unprefixed = 1

func (point) GetX() int { return 0 }

func load(context context.Context, value int) int {
	if value > 0 {
		value := 2
		_ = value
	}
	if value > 1 {
		value := 3
		_ = value
	}
	_ = new(point)
	return value
}
`
	for _, test := range
		[]struct {
			rule rules.Rule
			node func(*ast.File) ast.Node
		}{
			{
				rules.NewShadowedVariableRule(),
				func(file *ast.File) ast.Node {
					return file
				},
			},
			{
				rules.NewUnprefixedUnexportedGlobalRule(),
				func(file *ast.File) ast.Node {
					return file
				},
			},
			{
				rules.NewGetPrefixedGetterRule(),
				func(file *ast.File) ast.Node {
					return file.Decls[3]
				},
			},
			{
				rules.NewContextParameterNameRule(),
				func(file *ast.File) ast.Node {
					return file.Decls[4]
				},
			},
			{
				rules.NewStructAllocationFormRule(),
				func(file *ast.File) ast.Node {
					body := file.Decls[4].(*ast.FuncDecl).Body.List
					return body[2].(*ast.AssignStmt).Rhs[0]
				},
			},
		} {
		ctx, syntax := execMismatchedTypesContext(t, input)
		findings, err := test.rule.(rules.TypesRule).RunTypes(ctx, test.node(syntax))
		if err == nil || findings != nil {
			t.Fatalf("%s RunTypes = %#v, %v", test.rule.Metadata().ID, findings, err)
		}
	}
}
