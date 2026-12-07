package rules_test

import (
	"go/ast"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

func TestEncodingTagOptionReportsRangeErrors(t *testing.T) {
	t.Parallel()

	ctx, syntax := mismatchedTypesContext(
		t,
		"package sample\n\ntype T struct {\n\tA int `json:\",foreign\"`\n}\n",
	)
	structure := syntax.Decls[0].(*ast.GenDecl).Specs[0].(*ast.TypeSpec).Type
	rule := rules.NewEncodingTagOptionRule().(rules.TypesRule)
	if findings, err := rule.RunTypes(ctx, structure); err == nil || findings != nil {
		t.Fatalf("RunTypes(mismatched source) = %#v, %v", findings, err)
	}
	if findings, err := rule.RunTypes(ctx, &ast.StructType{});
		err != nil || len(findings) != 0 {
		t.Fatalf("RunTypes(untyped struct) = %#v, %v", findings, err)
	}
	if _, err := rule.RunTypes(ctx, syntax); err == nil {
		t.Fatal("RunTypes(file) accepted a node that is not a struct type")
	}
}
