package rules_test

import (
	"go/ast"
	"go/token"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/source"
)

func namingContext(t *testing.T, path string, options map[string]rules.OptionValue) *rules.Context {
	t.Helper()
	file, err := source.Load(path, []byte("package sample\n"))
	if err != nil {
		t.Fatal(err)
	}
	return rules.NewContext(file, rules.NewOptionSet(options))
}

func TestDotImportReportsOptionPathAndRangeErrors(t *testing.T) {
	t.Parallel()

	rule := rules.NewDotImportRule().(rules.SyntaxRule)
	dot := func(path string) *ast.File {
		return &ast.File{
			Imports: []*ast.ImportSpec{
				{
					Name: ast.NewIdent("."),
					Path: &ast.BasicLit{Kind: token.STRING, Value: path},
				},
			},
		}
	}
	if findings, err := rule.RunSyntax(namingContext(t, "sample.go", nil), dot(`"fmt"`));
		err == nil || findings != nil {
		t.Fatalf("RunSyntax(no allowed-imports) = %#v, %v", findings, err)
	}
	options := map[string]rules.OptionValue{"allowed-imports": rules.StringsOption(nil)}
	ctx := namingContext(t, "sample.go", options)
	if findings, err := rule.RunSyntax(ctx, dot("fmt")); err == nil || findings != nil {
		t.Fatalf("RunSyntax(unquoted path) = %#v, %v", findings, err)
	}
	if findings, err := rule.RunSyntax(ctx, dot(`"fmt"`)); err == nil || findings != nil {
		t.Fatalf("RunSyntax(unmapped positions) = %#v, %v", findings, err)
	}
}

func TestIdentifierNamingReportsOptionNodeAndRangeErrors(t *testing.T) {
	t.Parallel()

	rule := rules.NewIdentifierNamingRule().(rules.SyntaxRule)
	if findings, err := rule.RunSyntax(
		namingContext(t, "sample.go", nil),
		&ast.File{Name: ast.NewIdent("sample")},
	);
		err == nil || findings != nil {
		t.Fatalf("RunSyntax(no initialisms) = %#v, %v", findings, err)
	}
	ctx := namingContext(
		t,
		"sample.go",
		map[string]rules.OptionValue{"initialisms": rules.StringsOption([]string{"ID"})},
	)
	if findings, err := rule.RunSyntax(ctx, &ast.BadExpr{}); err == nil || findings != nil {
		t.Fatalf("RunSyntax(bad node) = %#v, %v", findings, err)
	}
	// Both names are wrong; the first unmapped range stops the second report.
	declaration := &ast.GenDecl{
		Tok: token.VAR,
		Specs: []ast.Spec{
			&ast.ValueSpec{
				Names: []*ast.Ident{ast.NewIdent("a_b"), ast.NewIdent("c_d")},
			},
		},
	}
	if findings, err := rule.RunSyntax(ctx, declaration); err == nil || findings != nil {
		t.Fatalf("RunSyntax(unmapped positions) = %#v, %v", findings, err)
	}
	importDeclaration := &ast.GenDecl{Tok: token.IMPORT}
	if findings, err := rule.RunSyntax(ctx, importDeclaration);
		err != nil || len(findings) != 0 {
		t.Fatalf("RunSyntax(import declaration) = %#v, %v", findings, err)
	}
}
