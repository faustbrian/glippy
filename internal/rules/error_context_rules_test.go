package rules_test

import (
	"go/ast"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

const contextStub = "package context\n\ntype Context interface{ Value(any) any }\n\n" +
	"func WithoutCancel(parent Context) Context { return parent }\n"

func TestSwallowedErrorReportsContextNodeAndRangeErrors(t *testing.T) {
	t.Parallel()

	rule := rules.NewSwallowedErrorRule().(rules.TypesRule)
	if findings, err := rule.RunTypes(nil, &ast.FuncDecl{}); err == nil || findings != nil {
		t.Fatalf("RunTypes(nil context) = %#v, %v", findings, err)
	}
	ctx, syntax := stubbedMismatchedTypesContext(
		t,
		nil,
		"package sample\n\nfunc load() error { return nil }\n\n" +
			"func run() error {\n\tif err := load(); err != nil {\n\t\treturn nil\n\t}\n" +
			"\tif err := load(); err != nil {\n\t\treturn nil\n\t}\n\treturn nil\n}\n",
	)
	if findings, err := rule.RunTypes(ctx, &ast.CallExpr{}); err == nil || findings != nil {
		t.Fatalf("RunTypes(call) = %#v, %v", findings, err)
	}
	if findings, err := rule.RunTypes(ctx, syntax.Decls[1]); err == nil || findings != nil {
		t.Fatalf("RunTypes(mismatched source) = %#v, %v", findings, err)
	}
}

func TestContextGrowsInLoopReportsContextNodeAndRangeErrors(t *testing.T) {
	t.Parallel()

	rule := rules.NewContextGrowsInLoopRule().(rules.TypesRule)
	if findings, err := rule.RunTypes(nil, &ast.ForStmt{}); err == nil || findings != nil {
		t.Fatalf("RunTypes(nil context) = %#v, %v", findings, err)
	}
	ctx, syntax := stubbedMismatchedTypesContext(
		t,
		map[string]string{"context": contextStub},
		"package sample\n\nimport \"context\"\n\nfunc run(ctx context.Context) {\n" +
			"\tfor {\n\t\tctx = context.WithoutCancel(ctx)\n\t\tctx = context.WithoutCancel(ctx)\n\t}\n}\n",
	)
	if findings, err := rule.RunTypes(ctx, &ast.CallExpr{}); err == nil || findings != nil {
		t.Fatalf("RunTypes(call) = %#v, %v", findings, err)
	}
	loop := syntax.Decls[1].(*ast.FuncDecl).Body.List[0]
	if findings, err := rule.RunTypes(ctx, loop); err == nil || findings != nil {
		t.Fatalf("RunTypes(mismatched source) = %#v, %v", findings, err)
	}
}
