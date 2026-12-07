package rules_test

import (
	"go/ast"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

func TestUncheckedTypeAssertionReportsContextNodeAndRangeErrors(t *testing.T) {
	t.Parallel()

	rule := rules.NewUncheckedTypeAssertionRule().(rules.TypesRule)
	if findings, err := rule.RunTypes(nil, &ast.CallExpr{}); err == nil || findings != nil {
		t.Fatalf("RunTypes(call) = %#v, %v", findings, err)
	}
	if findings, err := rule.RunTypes(nil, &ast.File{}); err == nil || findings != nil {
		t.Fatalf("RunTypes(nil context) = %#v, %v", findings, err)
	}
	ctx, syntax := stubbedMismatchedTypesContext(
		t,
		nil,
		"package sample\n\nfunc run(doc map[string]any) (string, string) {\n" +
			"\treturn doc[\"a\"].(string), doc[\"b\"].(string)\n}\n",
	)
	if findings, err := rule.RunTypes(ctx, syntax); err == nil || findings != nil {
		t.Fatalf("RunTypes(mismatched source) = %#v, %v", findings, err)
	}
}
