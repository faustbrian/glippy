package rules_test

import (
	"go/ast"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

func TestUnexportedReturnReportsRangeErrors(t *testing.T) {
	t.Parallel()

	ctx, syntax := mismatchedTypesContext(
		t,
		"package sample\n\ntype client struct{}\n\nfunc New() client { return client{} }\n",
	)
	rule := rules.NewUnexportedReturnRule().(rules.TypesRule)
	if findings, err := rule.RunTypes(ctx, syntax.Decls[1].(*ast.FuncDecl));
		err == nil || findings != nil {
		t.Fatalf("RunTypes(mismatched file) = %#v, %v", findings, err)
	}
}
