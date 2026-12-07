package rules_test

import (
	"go/ast"
	"go/token"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

func TestPackageNameStutterReportsRangeErrors(t *testing.T) {
	t.Parallel()

	rule := rules.NewPackageNameStutterRule().(rules.SyntaxRule)
	declarations := []ast.Decl{
		&ast.FuncDecl{Name: ast.NewIdent("SampleNew")},
		&ast.GenDecl{
			Tok: token.TYPE,
			Specs: []ast.Spec{&ast.TypeSpec{Name: ast.NewIdent("SampleKind")}},
		},
	}
	for _, declaration := range declarations {
		file := &ast.File{Name: ast.NewIdent("sample"), Decls: []ast.Decl{declaration}}
		if findings, err := rule.RunSyntax(namingContext(t, "sample.go", nil), file);
			err == nil || findings != nil {
			t.Fatalf("RunSyntax(unmapped %T) = %#v, %v", declaration, findings, err)
		}
	}
}
