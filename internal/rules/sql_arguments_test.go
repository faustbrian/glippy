package rules_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/source"
)

func TestSQLArgumentRulesReportRangeErrors(t *testing.T) {
	t.Parallel()

	fileSet := token.NewFileSet()
	pgxSyntax, err := parser.ParseFile(
		fileSet,
		"pgx.go",
		"package pgx\n\ntype NamedArgs map[string]any\n",
		0,
	)
	if err != nil {
		t.Fatal(err)
	}
	pgx, err := (&types.Config{}).Check(
		"github.com/jackc/pgx/v5",
		fileSet,
		[]*ast.File{pgxSyntax},
		nil,
	)
	if err != nil {
		t.Fatal(err)
	}
	input := "package sample\n\nimport \"github.com/jackc/pgx/v5\"\n\ntype db struct{}\n\nfunc (db) Exec(string, ...any) {}\n\nfunc run(d db) {\n\td.Exec(\"SELECT @a; SELECT @b\", pgx.NamedArgs{\"a\": 1})\n}\n"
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
	config := &types.Config{Importer: pgxImporter{pgx}}
	package_, err := config.Check("sample", fileSet, []*ast.File{syntax}, info)
	if err != nil {
		t.Fatal(err)
	}
	other, err := source.Load("other.go", []byte(input))
	if err != nil {
		t.Fatal(err)
	}
	ctx := rules.
		NewTypesContext(
			other,
			syntax,
			fileSet,
			"sample",
			package_,
			info,
			false,
			rules.OptionSet{},
			nil,
		).
		WithImportPaths(
			func(path string) ([]string, bool) {
				return []string{"github.com/jackc/pgx/v5"}, path == "sample"
			},
		)
	body := syntax.Decls[3].(*ast.FuncDecl).Body
	call := body.List[0].(*ast.ExprStmt).X
	for _, rule := range
		[]rules.Rule{
			rules.NewSQLPlaceholderMismatchRule(),
			rules.NewSQLMultiStatementArgumentsRule(),
		} {
		findings, err := rule.(rules.TypesRule).RunTypes(ctx, call)
		if err == nil ||
			!strings.Contains(err.Error(), "belong to another source file") ||
			findings != nil {
			t.Fatalf(
				"%s RunTypes(mismatched source) = %#v, %v",
				rule.Metadata().ID,
				findings,
				err,
			)
		}
	}
}

func TestSQLMultiStatementArgumentsRejectsAContextWithoutTheImportListing(t *testing.T) {
	t.Parallel()

	fileSet := token.NewFileSet()
	input := "package sample\n\ntype db struct{}\n\nfunc (db) Exec(string, ...any) {}\n\nfunc run(d db) {\n\td.Exec(\"DELETE FROM a; DELETE FROM b\", 1)\n}\n"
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
	file, err := source.Load("sample.go", []byte(input))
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
		nil,
	)
	call := syntax.Decls[2].(*ast.FuncDecl).Body.List[0].(*ast.ExprStmt).X
	rule := rules.NewSQLMultiStatementArgumentsRule().(rules.TypesRule)
	findings, err := rule.RunTypes(ctx, call)
	if err == nil ||
		!strings.Contains(err.Error(), "did not list the imports of sample") ||
		findings != nil {
		t.Fatalf("RunTypes(no listing) = %#v, %v", findings, err)
	}
	// The placeholder rule does not read wrappers, so it needs no listing.
	placeholder := rules.NewSQLPlaceholderMismatchRule().(rules.TypesRule)
	findings, err = placeholder.RunTypes(ctx, call)
	if err != nil || findings != nil {
		t.Fatalf("placeholder RunTypes(no listing) = %#v, %v", findings, err)
	}
}

// pgxImporter resolves only the stub pgx package.
type pgxImporter struct {
	pgx *types.Package
}

func (importer pgxImporter) Import(string) (*types.Package, error) {
	return importer.pgx, nil
}
