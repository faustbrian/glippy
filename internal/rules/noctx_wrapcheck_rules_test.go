package rules_test

import (
	"go/ast"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

func TestCallWithoutContextReportsContextNodeAndRangeErrors(t *testing.T) {
	t.Parallel()

	rule := rules.NewCallWithoutContextRule().(rules.TypesRule)
	if findings, err := rule.RunTypes(nil, &ast.FuncDecl{}); err == nil || findings != nil {
		t.Fatalf("RunTypes(function) = %#v, %v", findings, err)
	}
	if findings, err := rule.RunTypes(nil, &ast.CallExpr{}); err == nil || findings != nil {
		t.Fatalf("RunTypes(nil context) = %#v, %v", findings, err)
	}
	ctx, syntax := stubbedMismatchedTypesContextWithOptions(
		t,
		map[string]string{
			"os/exec": "package exec\n\ntype Cmd struct{}\n\nfunc Command(string, ...string) *Cmd { return nil }\n",
		},
		"package sample\n\nimport \"os/exec\"\n\nfunc run() {\n\t_ = exec.Command(\"true\")\n}\n",
		includeTestsOptions(false),
	)
	call := syntax.Decls[1].(*ast.FuncDecl).Body.List[0].(*ast.AssignStmt).Rhs[0]
	if findings, err := rule.RunTypes(ctx, call); err == nil || findings != nil {
		t.Fatalf("RunTypes(mismatched source) = %#v, %v", findings, err)
	}
}

func TestUnwrappedExternalErrorReportsContextNodeAndRangeErrors(t *testing.T) {
	t.Parallel()

	rule := rules.NewUnwrappedExternalErrorRule().(rules.TypesRule)
	if findings, err := rule.RunTypes(nil, &ast.FuncDecl{}); err == nil || findings != nil {
		t.Fatalf("RunTypes(nil context) = %#v, %v", findings, err)
	}
	ctx, syntax := stubbedMismatchedTypesContextWithOptions(
		t,
		map[string]string{"os": "package os\n\nfunc Remove(string) error { return nil }\n"},
		"package sample\n\nimport \"os\"\n\nfunc run(path string) error {\n\tif path == \"\" {\n\t\treturn os.Remove(path)\n\t}\n\treturn os.Remove(path)\n}\n",
		includeTestsOptions(false),
	)
	if findings, err := rule.RunTypes(ctx, &ast.CallExpr{}); err == nil || findings != nil {
		t.Fatalf("RunTypes(call) = %#v, %v", findings, err)
	}
	if findings, err := rule.RunTypes(ctx, syntax.Decls[1]); err == nil || findings != nil {
		t.Fatalf("RunTypes(mismatched source) = %#v, %v", findings, err)
	}
}

func includeTestsOptions(include bool) rules.OptionSet {
	return rules.NewOptionSet(
		map[string]rules.OptionValue{
			"include-tests": rules.BooleanOption(include),
			"ignore-calls": rules.StringsOption(nil),
		},
	)
}

func TestUnwrappedExternalErrorRequiresTheIgnoreCallsOption(t *testing.T) {
	t.Parallel()

	ctx, syntax := stubbedMismatchedTypesContextWithOptions(
		t,
		nil,
		"package sample\n\nfunc run() error { return nil }\n",
		rules.NewOptionSet(
			map[string]rules.OptionValue{"include-tests": rules.BooleanOption(false)},
		),
	)
	if findings, err := rules.NewUnwrappedExternalErrorRule().(rules.TypesRule).RunTypes(
		ctx,
		syntax.Decls[0],
	);
		err == nil || findings != nil {
		t.Fatalf("unwrapped-external-error without ignore-calls = %#v, %v", findings, err)
	}
}

func TestNoctxAndWrapcheckRulesRequireTheIncludeTestsOption(t *testing.T) {
	t.Parallel()

	ctx, syntax := stubbedMismatchedTypesContext(
		t,
		nil,
		"package sample\n\nfunc run() error { return nil }\n",
	)
	if findings, err := rules.NewCallWithoutContextRule().(rules.TypesRule).RunTypes(
		ctx,
		&ast.CallExpr{},
	);
		err == nil || findings != nil {
		t.Fatalf("call-without-context without option = %#v, %v", findings, err)
	}
	if findings, err := rules.NewUnwrappedExternalErrorRule().(rules.TypesRule).RunTypes(
		ctx,
		syntax.Decls[0],
	);
		err == nil || findings != nil {
		t.Fatalf("unwrapped-external-error without option = %#v, %v", findings, err)
	}
}
