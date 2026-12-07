package rules

import (
	"go/ast"
	"go/parser"
	"go/token"
	"testing"
)

func TestEnclosingFunctionOutsideFunctions(t *testing.T) {
	t.Parallel()

	file, err := parser.ParseFile(
		token.NewFileSet(),
		"sample.go",
		"package sample\n\nvar value = 1\n",
		0,
	)
	if err != nil {
		t.Fatal(err)
	}
	if function := enclosingFunction(file, file.Decls[0].(*ast.GenDecl)); function != nil {
		t.Fatalf("enclosingFunction outside functions = %#v", function)
	}
}
