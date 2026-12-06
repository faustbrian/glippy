package rules_test

import (
	"go/ast"
	"go/token"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/source"
)

func TestPackageCommentReportsRangeErrors(t *testing.T) {
	t.Parallel()

	rule := rules.NewPackageCommentRule().(rules.TypesRule)
	for _, input := range
		[]string{"// This package is great\npackage sample\n", "package sample\n"} {
		ctx, syntax := mismatchedTypesContext(t, input)
		if findings, err := rule.RunTypes(ctx, syntax); err == nil || findings != nil {
			t.Fatalf("RunTypes(%q) = %#v, %v", input, findings, err)
		}
	}
	ctx, syntax := mismatchedTypesContext(t, "// Package sample is fine.\npackage sample\n")
	if findings, err := rule.RunTypes(ctx, syntax); err != nil || findings != nil {
		t.Fatalf("RunTypes(documented) = %#v, %v", findings, err)
	}
}

func TestDuplicateImportReportsPathAndRangeErrors(t *testing.T) {
	t.Parallel()

	file, err := source.Load("sample.go", []byte("package sample\n"))
	if err != nil {
		t.Fatal(err)
	}
	ctx := rules.NewContext(file, rules.OptionSet{})
	rule := rules.NewDuplicateImportRule().(rules.SyntaxRule)
	spec := func(name, path string) *ast.ImportSpec {
		result := &ast.ImportSpec{Path: &ast.BasicLit{Kind: token.STRING, Value: path}}
		if name != "" {
			result.Name = ast.NewIdent(name)
		}
		return result
	}
	if findings, err := rule.RunSyntax(
		ctx,
		&ast.File{Imports: []*ast.ImportSpec{spec("", "fmt")}},
	);
		err == nil || findings != nil {
		t.Fatalf("RunSyntax(unquoted path) = %#v, %v", findings, err)
	}
	if findings, err := rule.RunSyntax(
		ctx,
		&ast.File{Imports: []*ast.ImportSpec{spec("", `"fmt"`), spec("format", `"fmt"`)}},
	);
		err == nil || findings != nil {
		t.Fatalf("RunSyntax(unmapped positions) = %#v, %v", findings, err)
	}
}
