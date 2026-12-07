package rules_test

import (
	"go/ast"
	"go/token"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

func TestIncrementDecrementReportsRangeErrors(t *testing.T) {
	t.Parallel()

	rule := rules.NewIncrementDecrementRule().(rules.SyntaxRule)
	assignment := &ast.AssignStmt{
		Lhs: []ast.Expr{ast.NewIdent("count")},
		Tok: token.ADD_ASSIGN,
		Rhs: []ast.Expr{&ast.BasicLit{Kind: token.INT, Value: "1"}},
	}
	if findings, err := rule.RunSyntax(namingContext(t, "sample.go", nil), assignment);
		err == nil || findings != nil {
		t.Fatalf("RunSyntax(unmapped positions) = %#v, %v", findings, err)
	}
}
