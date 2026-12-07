package rules_test

import (
	"go/ast"
	"go/token"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/source"
)

func TestGocriticStyleBRulesReportRangeErrors(t *testing.T) {
	t.Parallel()

	ctx, syntax := execMismatchedTypesContext(
		t,
		"package sample\n\nimport (\n\t\"flag\"\n\t\"regexp\"\n\t\"strings\"\n)\n\nfunc run(IN, y int, s string) {\n\ttmp := IN\n\tIN = y\n\ty = tmp\n\t_, _ = regexp.Compile(\"x\")\n\t_ = *flag.Bool(\"b\", false, \"\")\n\t_ = strings.SplitN(s, \".\", -1)\n}\n",
	)
	function := syntax.Decls[1].(*ast.FuncDecl)
	statements := function.Body.List
	regexpCall := statements[3].(*ast.AssignStmt).Rhs[0]
	flagStar := statements[4].(*ast.AssignStmt).Rhs[0]
	splitCall := statements[5].(*ast.AssignStmt).Rhs[0]
	for _, test := range
		[]struct {
			rule rules.TypesRule
			node ast.Node
		}{
			{rules.NewTemporaryVariableSwapRule().(rules.TypesRule), function.Body},
			{rules.NewRegexpCompileConstantRule().(rules.TypesRule), regexpCall},
			{rules.NewFlagDereferencedAtDefinitionRule().(rules.TypesRule), flagStar},
			{rules.NewWrapperFunctionRule().(rules.TypesRule), splitCall},
			{rules.NewCapitalizedLocalNameRule().(rules.TypesRule), function},
		} {
		if findings, err := test.rule.RunTypes(ctx, test.node);
			err == nil || findings != nil {
			t.Fatalf(
				"%s RunTypes(mismatched source) = %#v, %v",
				test.rule.Metadata().ID,
				findings,
				err,
			)
		}
	}
}

func TestCommentMissingSpaceReportsRangeErrors(t *testing.T) {
	t.Parallel()

	file, err := source.Load("sample.go", []byte("package sample\n\n//first\n"))
	if err != nil {
		t.Fatal(err)
	}
	ctx := rules.NewContext(file, rules.OptionSet{})
	rule := rules.NewCommentMissingSpaceRule().(rules.SyntaxRule)
	// token.NoPos maps to no source offset.
	unmapped := &ast.CommentGroup{
		List: []*ast.Comment{{Slash: token.NoPos, Text: "//unmapped"}},
	}
	findings, err := rule.RunSyntax(ctx, &ast.File{Comments: []*ast.CommentGroup{unmapped}})
	if err == nil || findings != nil {
		t.Fatalf("RunSyntax(unmapped comment) = %#v, %v", findings, err)
	}
}
