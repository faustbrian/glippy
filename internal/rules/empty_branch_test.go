package rules_test

import (
	"go/ast"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

func TestEmptyBranchRejectsOtherNodesAndRangeErrors(t *testing.T) {
	t.Parallel()

	rule := rules.NewEmptyBranchRule().(rules.SyntaxRule)
	ctx := namingContext(t, "sample.go", nil)
	if findings, err := rule.RunSyntax(ctx, &ast.ExprStmt{}); err == nil || findings != nil {
		t.Fatalf("RunSyntax(expression statement) = %#v, %v", findings, err)
	}
	if findings, err := rule.RunSyntax(nil, &ast.BlockStmt{}); err == nil || findings != nil {
		t.Fatalf("RunSyntax(nil context) = %#v, %v", findings, err)
	}
	block := &ast.BlockStmt{List: []ast.Stmt{&ast.BlockStmt{}}}
	if findings, err := rule.RunSyntax(ctx, block); err == nil || findings != nil {
		t.Fatalf("RunSyntax(unmapped block) = %#v, %v", findings, err)
	}
}
