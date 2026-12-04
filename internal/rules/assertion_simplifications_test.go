package rules_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/source"
)

func TestAssertionSimplificationsReturnRangeErrors(t *testing.T) {
	t.Parallel()

	input := `package sample

func run(i any) {
	if _, ok := i.(string); ok && i != nil {
	}
	if i != nil {
		if _, ok := i.(string); ok {
		}
	}
	switch i.(type) {
	case int:
		_ = i.(int)
	}
	_ = i.(any)
}
`
	fileSet := token.NewFileSet()
	syntax, err := parser.ParseFile(fileSet, "parsed.go", input, parser.ParseComments)
	if err != nil {
		t.Fatal(err)
	}
	info := &types.Info{
		Types: map[ast.Expr]types.TypeAndValue{},
		Defs: map[*ast.Ident]types.Object{},
		Uses: map[*ast.Ident]types.Object{},
	}
	package_, err := (&types.Config{}).Check("sample", fileSet, []*ast.File{syntax}, info)
	if err != nil {
		t.Fatal(err)
	}
	// The source file has another path, so every range lookup fails.
	file, err := source.Load("other.go", []byte(input))
	if err != nil {
		t.Fatal(err)
	}
	ctx := rules.NewTypesContext(
		file,
		syntax,
		fileSet,
		"sample",
		package_,
		info,
		false,
		rules.OptionSet{},
		rules.NewPackageSyntax([]*ast.File{syntax}),
	)
	nilCheck := rules.NewRedundantAssertionNilCheckRule().(rules.TypesRule)
	reassertion := rules.NewTypeSwitchReassertionRule().(rules.TypesRule)
	sameType := rules.NewRedundantTypeAssertionRule().(rules.TypesRule)
	failures := 0
	ast.Inspect(
		syntax,
		func(node ast.Node) bool {
			var rule rules.TypesRule
			switch current := node.(type) {
			case *ast.IfStmt:
				rule = nilCheck
			case *ast.TypeSwitchStmt:
				rule = reassertion
			case *ast.TypeAssertExpr:
				if current.Type == nil {
					return true
				}
				if _, isInterface := info.TypeOf(current.Type).Underlying().(*types.Interface);
					!isInterface {
					return true
				}
				rule = sameType
			default:
				return true
			}
			findings, err := rule.RunTypes(ctx, node)
			if findings != nil {
				t.Fatalf("%T RunTypes = %#v, %v", rule, findings, err)
			}
			if err != nil {
				failures++
			}
			return true
		},
	)
	if failures != 4 {
		t.Fatalf("range failures = %d, want 4", failures)
	}
}

func TestTypeSwitchReassertionRejectsNonVariableOperand(t *testing.T) {
	t.Parallel()

	operand := ast.NewIdent("value")
	statement := &ast.TypeSwitchStmt{
		Assign: &ast.ExprStmt{X: &ast.TypeAssertExpr{X: operand}},
		Body: &ast.BlockStmt{},
	}
	info := &types.Info{
		Uses: map[*ast.Ident]types.Object{
			operand: types.NewTypeName(
				token.NoPos,
				nil,
				"value",
				types.Universe.Lookup("any").Type(),
			),
		},
	}
	ctx := rules.NewTypesContext(nil, nil, nil, "", nil, info, false, rules.OptionSet{}, nil)
	rule := rules.NewTypeSwitchReassertionRule().(rules.TypesRule)
	findings, err := rule.RunTypes(ctx, statement)
	if err == nil || findings != nil {
		t.Fatalf("RunTypes = %#v, %v", findings, err)
	}
}
