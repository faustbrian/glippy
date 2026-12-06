package rules_test

import (
	"go/ast"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

func TestModuloByOneAndRedundantSliceLengthReportRangeErrors(t *testing.T) {
	t.Parallel()

	ctx, syntax := mismatchedTypesContext(
		t,
		"package sample\n\nfunc run(values []int, a int) int {\n\t_ = values[:len(values)]\n\ta %= 1\n\treturn a % 1\n}\n",
	)
	body := syntax.Decls[0].(*ast.FuncDecl).Body
	slice := body.List[0].(*ast.AssignStmt).Rhs[0]
	assign := body.List[1]
	remainder := body.List[2].(*ast.ReturnStmt).Results[0]
	modulo := rules.NewModuloByOneRule().(rules.TypesRule)
	length := rules.NewRedundantSliceLengthRule().(rules.TypesRule)
	for _, test := range
		[]struct {
			rule rules.TypesRule
			node ast.Node
		}{{modulo, assign}, {modulo, remainder}, {length, slice}} {
		if findings, err := test.rule.RunTypes(ctx, test.node);
			err == nil || findings != nil {
			t.Fatalf(
				"%s RunTypes(mismatched source) = %#v, %v",
				test.rule.Metadata().ID,
				findings,
				err,
			)
		}
	}
	if findings, err := modulo.RunTypes(ctx, slice); err == nil || findings != nil {
		t.Fatalf("modulo-by-one RunTypes(slice) = %#v, %v", findings, err)
	}
}
