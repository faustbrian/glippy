package rules_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

const gocriticStyleInput = `package sample

type object struct{ count int }

func run(x int, k *object, a *[2]int) {
	x = x + 2
	switch true {
	}
	_ = *new(int)
	_ = (*k).count
	_ = (*a)[0]
}
`

func TestGocriticStyleTypedRulesReportRangeErrors(t *testing.T) {
	t.Parallel()

	ctx, syntax := mismatchedTypesContext(t, gocriticStyleInput)
	body := syntax.Decls[1].(*ast.FuncDecl).Body.List
	assignment := body[0]
	switchStatement := body[1]
	dereferencedNew := body[2].(*ast.AssignStmt).Rhs[0]
	selector := body[3].(*ast.AssignStmt).Rhs[0]
	index := body[4].(*ast.AssignStmt).Rhs[0]
	cases := []struct {
		rule rules.TypesRule
		node ast.Node
	}{
		{rules.NewVerboseAssignmentRule().(rules.TypesRule), assignment},
		{rules.NewSwitchTrueRule().(rules.TypesRule), switchStatement},
		{rules.NewDereferencedNewRule().(rules.TypesRule), dereferencedNew},
		{rules.NewRedundantDereferenceRule().(rules.TypesRule), selector},
		{rules.NewRedundantDereferenceRule().(rules.TypesRule), index},
		{rules.NewRedundantDereferenceRule().(rules.TypesRule), &ast.BadExpr{}},
	}
	for _, current := range cases {
		if findings, err := current.rule.RunTypes(ctx, current.node);
			err == nil || findings != nil {
			t.Fatalf(
				"%s RunTypes(%T) = %#v, %v",
				current.rule.Metadata().ID,
				current.node,
				findings,
				err,
			)
		}
	}
}

func TestGocriticStyleSyntaxRulesReportRangeErrors(t *testing.T) {
	t.Parallel()

	input := `package sample

func run(a, b, c bool, x int) {
	if a {
	} else if b {
	} else {
		if c {
		}
	}
	switch x {
	case 1:
	}
}
`
	syntax, err := parser.ParseFile(
		token.NewFileSet(),
		"sample.go",
		input,
		parser.ParseComments,
	)
	if err != nil {
		t.Fatal(err)
	}
	ctx := rules.NewContext(nil, rules.OptionSet{})
	body := syntax.Decls[0].(*ast.FuncDecl).Body.List
	chain := body[0].(*ast.IfStmt)
	nested := chain.Else.(*ast.IfStmt)
	cases := []struct {
		rule rules.SyntaxRule
		node ast.Node
	}{
		{rules.NewIfElseChainRule().(rules.SyntaxRule), chain},
		{rules.NewNestedElseIfRule().(rules.SyntaxRule), nested},
		{rules.NewSingleCaseSwitchRule().(rules.SyntaxRule), body[1]},
	}
	for _, current := range cases {
		if findings, err := current.rule.RunSyntax(ctx, current.node);
			err == nil || findings != nil {
			t.Fatalf(
				"%s RunSyntax(%T) = %#v, %v",
				current.rule.Metadata().ID,
				current.node,
				findings,
				err,
			)
		}
	}
}
