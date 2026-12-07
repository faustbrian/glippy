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

type stubImporter map[string]*types.Package

func (i stubImporter) Import(path string) (*types.Package, error) {
	return i[path], nil
}

// stubbedMismatchedTypesContext type-checks input as sample.go against stub
// packages, then binds the context to a source file with another path, so
// every source range fails to map.
func stubbedMismatchedTypesContext(
	t *testing.T,
	stubs map[string]string,
	input string,
) (*rules.TypesContext, *ast.File) {
	t.Helper()
	return stubbedMismatchedTypesContextWithOptions(t, stubs, input, rules.OptionSet{})
}

// stubbedMismatchedTypesContextWithOptions is stubbedMismatchedTypesContext
// with rule options.
func stubbedMismatchedTypesContextWithOptions(
	t *testing.T,
	stubs map[string]string,
	input string,
	options rules.OptionSet,
) (*rules.TypesContext, *ast.File) {
	t.Helper()
	fileSet := token.NewFileSet()
	imports := stubImporter{}
	for path, text := range stubs {
		syntax, err := parser.ParseFile(fileSet, path + ".go", text, 0)
		if err != nil {
			t.Fatal(err)
		}
		package_, err := (&types.Config{}).Check(path, fileSet, []*ast.File{syntax}, nil)
		if err != nil {
			t.Fatal(err)
		}
		imports[path] = package_
	}
	syntax, err := parser.ParseFile(fileSet, "sample.go", input, 0)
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
	ctx := rules.NewTypesContext(
		other,
		syntax,
		fileSet,
		"sample",
		package_,
		info,
		false,
		options,
		nil,
	)
	return ctx, syntax
}

func TestPGXListenOnPoolReportsContextAndRangeErrors(t *testing.T) {
	t.Parallel()

	rule := rules.NewPGXListenOnPoolRule().(rules.TypesRule)
	if findings, err := rule.RunTypes(nil, &ast.CallExpr{}); err == nil || findings != nil {
		t.Fatalf("RunTypes(nil context) = %#v, %v", findings, err)
	}
	ctx, syntax := stubbedMismatchedTypesContext(
		t,
		map[string]string{
			"github.com/jackc/pgx/v5/pgxpool": "package pgxpool\n\ntype Pool struct{}\n\nfunc (*Pool) Exec(any, string, ...any) (int64, error) { return 0, nil }\n",
		},
		"package sample\n\nimport \"github.com/jackc/pgx/v5/pgxpool\"\n\nfunc listen(ctx any, pool *pgxpool.Pool) {\n\t_, _ = pool.Exec(ctx, \"LISTEN jobs\")\n}\n",
	)
	call := syntax.Decls[1].(*ast.FuncDecl).Body.List[0].(*ast.AssignStmt).Rhs[0]
	if findings, err := rule.RunTypes(ctx, call); err == nil || findings != nil {
		t.Fatalf("RunTypes(mismatched source) = %#v, %v", findings, err)
	}
}

func TestPGTypeNullUncheckedReportsContextAndRangeErrors(t *testing.T) {
	t.Parallel()

	rule := rules.NewPGTypeNullUncheckedRule().(rules.ControlFlowRule)
	if findings, err := rule.RunControlFlow(nil); err == nil || findings != nil {
		t.Fatalf("RunControlFlow(nil context) = %#v, %v", findings, err)
	}
	ctx, syntax := stubbedMismatchedTypesContext(
		t,
		map[string]string{
			"github.com/jackc/pgx/v5/pgtype": "package pgtype\n\ntype Text struct {\n\tString string\n\tValid bool\n}\n",
		},
		"package sample\n\nimport \"github.com/jackc/pgx/v5/pgtype\"\n\nfunc name(value pgtype.Text) string {\n\treturn value.String\n}\n",
	)
	function := syntax.Decls[1].(*ast.FuncDecl)
	flow := rules.NewControlFlowContext(
		ctx,
		function,
		function.Body,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
	)
	if findings, err := rule.RunControlFlow(flow); err == nil || findings != nil {
		t.Fatalf("RunControlFlow(mismatched source) = %#v, %v", findings, err)
	}
}
