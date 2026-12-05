package rules_test

import (
	"go/ast"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

func TestLoopTypeCaseRulesReportRangeErrors(t *testing.T) {
	t.Parallel()

	ctx, syntax := mismatchedTypesContext(
		t,
		"package sample\n\ntype R interface{ Read() }\n\ntype C interface {\n\tRead()\n\tClose()\n}\n\n" +
			"func run(ok bool, v any) {\n\tfor {\n\t\tif ok {\n\t\t}\n\t\tbreak\n\t}\n" +
			"\tswitch v.(type) {\n\tcase R:\n\tcase C:\n\t}\n}\n",
	)
	body := syntax.Decls[2].(*ast.FuncDecl).Body
	tests := []struct {
		rule rules.Rule
		node ast.Node
	}{
		{rules.NewSingleIterationLoopRule(), body.List[0]},
		{rules.NewUnreachableTypeCaseRule(), body.List[1]},
	}
	if findings, err := rules.NewSingleIterationLoopRule().(rules.TypesRule).RunTypes(
		ctx,
		body,
	);
		err == nil || findings != nil {
		t.Fatalf("single-iteration-loop RunTypes(block) = %#v, %v", findings, err)
	}
	for _, test := range tests {
		findings, err := test.rule.(rules.TypesRule).RunTypes(ctx, test.node)
		if err == nil || findings != nil {
			t.Fatalf(
				"%s RunTypes(mismatched source) = %#v, %v",
				test.rule.Metadata().ID,
				findings,
				err,
			)
		}
	}
}
