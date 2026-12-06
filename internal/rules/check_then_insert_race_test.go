package rules_test

import (
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/source"
)

func TestCheckThenInsertRaceReportsContextErrors(t *testing.T) {
	t.Parallel()

	rule := rules.NewCheckThenInsertRaceRule().(rules.ControlFlowRule)
	if findings, err := rule.RunControlFlow(nil); err == nil || findings != nil {
		t.Fatalf("RunControlFlow(nil) = %#v, %v", findings, err)
	}

	input := "package sample\n\nimport (\n\t\"context\"\n\t\"database/sql\"\n)\n\nfunc book(ctx context.Context, db *sql.DB, key string) error {\n\tvar id int\n\terr := db.QueryRowContext(ctx, \"SELECT id FROM bookings WHERE key = $1\", key).Scan(&id)\n\tif err == sql.ErrNoRows {\n\t\t_, err = db.ExecContext(ctx, \"INSERT INTO bookings (key) VALUES ($1)\", key)\n\t}\n\treturn err\n}\n"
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
	config := &types.Config{Importer: importer.ForCompiler(fileSet, "source", nil)}
	package_, err := config.Check("sample", fileSet, []*ast.File{syntax}, info)
	if err != nil {
		t.Fatal(err)
	}
	other, err := source.Load("other.go", []byte(input))
	if err != nil {
		t.Fatal(err)
	}
	typesContext := rules.NewTypesContext(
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
	function := syntax.Decls[1].(*ast.FuncDecl)
	ctx := rules.NewControlFlowContext(
		typesContext,
		function,
		function.Body,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
	)
	if findings, err := rule.RunControlFlow(ctx); err == nil || findings != nil {
		t.Fatalf("RunControlFlow(mismatched source) = %#v, %v", findings, err)
	}
}
