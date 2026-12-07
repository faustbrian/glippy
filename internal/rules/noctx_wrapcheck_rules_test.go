package rules_test

import (
	"go/ast"
	"testing"

	"golang.org/x/tools/go/cfg"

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

// unwrappedFlowContext builds the control-flow context of the first
// function declaration in syntax.
func unwrappedFlowContext(ctx *rules.TypesContext, syntax *ast.File) *rules.ControlFlowContext {
	for _, declaration := range syntax.Decls {
		function, ok := declaration.(*ast.FuncDecl)
		if !ok {
			continue
		}
		return rules.NewControlFlowContext(
			ctx,
			function,
			function.Body,
			cfg.New(
				function.Body,
				func(*ast.CallExpr) bool {
					return true
				},
			),
			nil,
			nil,
			nil,
			nil,
			nil,
		)
	}
	return nil
}

func TestUnwrappedExternalErrorReportsContextOptionAndRangeErrors(t *testing.T) {
	t.Parallel()

	rule := rules.NewUnwrappedExternalErrorRule().(rules.ControlFlowRule)
	if findings, err := rule.RunControlFlow(nil); err == nil || findings != nil {
		t.Fatalf("RunControlFlow(nil context) = %#v, %v", findings, err)
	}
	input := "package sample\n\nimport \"os\"\n\nfunc run(path string) error {\n\tif path == \"\" {\n\t\treturn os.Remove(path)\n\t}\n\treturn os.Remove(path)\n}\n"
	stubs := map[string]string{"os": "package os\n\nfunc Remove(string) error { return nil }\n"}
	for name, options := range
		map[string]rules.OptionSet{
			"mismatched source": includeTestsOptions(false),
			"no include-tests": rules.NewOptionSet(nil),
			"no ignore-calls": rules.NewOptionSet(
				map[string]rules.OptionValue{
					"include-tests": rules.BooleanOption(false),
				},
			),
			"bad pattern": rules.NewOptionSet(
				map[string]rules.OptionValue{
					"include-tests": rules.BooleanOption(false),
					"ignore-calls": rules.StringsOption([]string{"["}),
				},
			),
		} {
		ctx, syntax := stubbedMismatchedTypesContextWithOptions(t, stubs, input, options)
		findings, err := rule.RunControlFlow(unwrappedFlowContext(ctx, syntax))
		if err == nil || findings != nil {
			t.Fatalf("%s: RunControlFlow() = %#v, %v", name, findings, err)
		}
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

func TestCallWithoutContextRequiresTheIncludeTestsOption(t *testing.T) {
	t.Parallel()

	ctx, _ := stubbedMismatchedTypesContext(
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
}
