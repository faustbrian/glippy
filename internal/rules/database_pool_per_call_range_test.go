package rules_test

import (
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"testing"

	"golang.org/x/tools/go/cfg"

	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/source"
)

func TestDatabasePoolPerCallReportsRangeErrors(t *testing.T) {
	t.Parallel()

	input := "package sample\n\nimport \"database/sql\"\n\nfunc count(dsn string) error {\n\tdb, err := sql.Open(\"pgx\", dsn)\n\tif err != nil {\n\t\treturn err\n\t}\n\tdefer db.Close()\n\treturn db.Ping()\n}\n"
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
	rule := rules.NewDatabasePoolPerCallRule().(rules.ControlFlowRule)
	if findings, err := rule.RunControlFlow(ctx); err == nil || findings != nil {
		t.Fatalf("RunControlFlow(mismatched source) = %#v, %v", findings, err)
	}
}
