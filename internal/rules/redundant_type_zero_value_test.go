package rules_test

import (
	"go/ast"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

func TestRedundantTypeDeclarationReportsZeroValueRangeErrors(t *testing.T) {
	t.Parallel()

	ctx, syntax := mismatchedTypesContext(t, "package sample\n\nvar count int = 0\n")
	specification := syntax.Decls[0].(*ast.GenDecl).Specs[0].(*ast.ValueSpec)
	rule := rules.NewRedundantTypeDeclarationRule().(rules.TypesRule)
	if findings, err := rule.RunTypes(ctx, specification); err == nil || findings != nil {
		t.Fatalf("RunTypes(mismatched file) = %#v, %v", findings, err)
	}
}
