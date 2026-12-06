package rules_test

import (
	"go/ast"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

func TestInfiniteRecursionSkipsFunctionsWithoutBody(t *testing.T) {
	t.Parallel()

	ctx, syntax := mismatchedTypesContext(t, "package sample\n\nfunc external()\n")
	rule := rules.NewInfiniteRecursionRule().(rules.TypesRule)
	findings, err := rule.RunTypes(ctx, syntax.Decls[0].(*ast.FuncDecl))
	if err != nil || findings != nil {
		t.Fatalf("RunTypes(bodyless function) = %#v, %v", findings, err)
	}
}
