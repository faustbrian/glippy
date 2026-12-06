package rules_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"testing"

	"golang.org/x/tools/go/cfg"

	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/source"
)

type pgxStubImporter map[string]*types.Package

func (i pgxStubImporter) Import(path string) (*types.Package, error) {
	return i[path], nil
}

// pgxMismatchedControlFlowContext type-checks input as sample.go against
// stub packages and builds a control-flow context for its last function,
// bound to a source file with another path so every range fails to map.
func pgxMismatchedControlFlowContext(
	t *testing.T,
	stubs map[string]string,
	input string,
) *rules.ControlFlowContext {
	t.Helper()
	fileSet := token.NewFileSet()
	imports := pgxStubImporter{}
	for path, text := range stubs {
		syntax, err := parser.ParseFile(fileSet, path + ".go", text, 0)
		if err != nil {
			t.Fatal(err)
		}
		package_, err := (&types.Config{
			Importer: imports,
		}).Check(path, fileSet, []*ast.File{syntax}, nil)
		if err != nil {
			t.Fatal(err)
		}
		imports[path] = package_
	}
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
	package_, err := (&types.Config{
		Importer: imports,
	}).Check("sample", fileSet, []*ast.File{syntax}, info)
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
	function := syntax.Decls[len(syntax.Decls) - 1].(*ast.FuncDecl)
	graph := cfg.New(
		function.Body,
		func(*ast.CallExpr) bool {
			return true
		},
	)
	return rules.NewControlFlowContext(
		typesContext,
		function,
		function.Body,
		graph,
		nil,
		nil,
		nil,
		nil,
		nil,
	)
}

func TestPGXConnNotReleasedReportsRangeErrors(t *testing.T) {
	t.Parallel()

	ctx := pgxMismatchedControlFlowContext(
		t,
		map[string]string{
			"github.com/jackc/pgx/v5/pgxpool": "package pgxpool\n\ntype Pool struct{}\n\ntype Conn struct{}\n\nfunc (*Pool) Acquire(ctx any) (*Conn, error) { return nil, nil }\n\nfunc (*Conn) Release() {}\n",
		},
		"package sample\n\nimport \"github.com/jackc/pgx/v5/pgxpool\"\n\nfunc use(pool *pgxpool.Pool) error {\n\tconn, err := pool.Acquire(nil)\n\tif err != nil {\n\t\treturn err\n\t}\n\t_ = conn\n\treturn nil\n}\n",
	)
	rule := rules.NewPGXConnNotReleasedRule().(rules.ControlFlowRule)
	if findings, err := rule.RunControlFlow(ctx); err == nil || findings != nil {
		t.Fatalf("RunControlFlow(mismatched source) = %#v, %v", findings, err)
	}
}
