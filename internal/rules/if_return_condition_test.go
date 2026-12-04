package rules_test

import (
	"go/ast"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

func TestIfReturnConditionReportsRangeErrors(t *testing.T) {
	t.Parallel()

	ctx, syntax := mismatchedTypesContext(
		t,
		"package sample\n\nfunc run(x bool) bool {\n\tif x {\n\t\treturn true\n\t}\n\treturn false\n}\n",
	)
	body := syntax.Decls[0].(*ast.FuncDecl).Body
	rule := rules.NewIfReturnConditionRule().(rules.TypesRule)
	if findings, err := rule.RunTypes(ctx, body); err == nil || findings != nil {
		t.Fatalf("RunTypes(mismatched source) = %#v, %v", findings, err)
	}
	if findings, err := rule.RunTypes(ctx, body.List[0]); err == nil || findings != nil {
		t.Fatalf("RunTypes(if statement) = %#v, %v", findings, err)
	}
}
