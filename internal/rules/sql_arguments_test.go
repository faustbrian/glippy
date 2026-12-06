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

func TestSQLArgumentRulesReportRangeErrors(t *testing.T) {
	t.Parallel()

	input := "package sample\n\ntype db struct{}\n\nfunc (db) Exec(string, ...any) {}\n\nfunc run(d db) {\n\td.Exec(\"SELECT $1; SELECT $2\", 1)\n}\n"
	fileSet := token.NewFileSet()
	syntax, err := parser.ParseFile(fileSet, "sample.go", input, parser.ParseComments)
	if err != nil {
		t.Fatal(err)
	}
	info := &types.Info{
		Types: make(map[ast.Expr]types.TypeAndValue),
		Defs: make(map[*ast.Ident]types.Object),
		Uses: make(map[*ast.Ident]types.Object),
		Selections: make(map[*ast.SelectorExpr]*types.Selection),
	}
	package_, err := (&types.Config{}).Check("sample", fileSet, []*ast.File{syntax}, info)
	if err != nil {
		t.Fatal(err)
	}
	other, err := source.Load("other.go", []byte(input))
	if err != nil {
		t.Fatal(err)
	}
	ctx := rules.NewTypesContext(
		other,
		syntax,
		fileSet,
		"sample",
		package_,
		info,
		false,
		rules.OptionSet{},
		nil,
	)
	body := syntax.Decls[2].(*ast.FuncDecl).Body
	call := body.List[0].(*ast.ExprStmt).X
	for _, rule := range
		[]rules.Rule{
			rules.NewSQLPlaceholderMismatchRule(),
			rules.NewSQLMultiStatementArgumentsRule(),
		} {
		findings, err := rule.(rules.TypesRule).RunTypes(ctx, call)
		if err == nil || findings != nil {
			t.Fatalf(
				"%s RunTypes(mismatched source) = %#v, %v",
				rule.Metadata().ID,
				findings,
				err,
			)
		}
	}
}
