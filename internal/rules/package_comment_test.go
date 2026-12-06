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

func TestPackageCommentIgnoresTestFileComments(t *testing.T) {
	t.Parallel()

	fileSet := token.NewFileSet()
	input := "package sample\n"
	syntax, err := parser.ParseFile(fileSet, "sample.go", input, parser.ParseComments)
	if err != nil {
		t.Fatal(err)
	}
	test, err := parser.ParseFile(
		fileSet,
		"sample_test.go",
		"// Package sample is documented in a test.\npackage sample\n",
		parser.ParseComments,
	)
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
		types.NewPackage("sample", "sample"),
		&types.Info{},
		false,
		rules.OptionSet{},
		rules.NewPackageSyntax([]*ast.File{test, syntax}),
	)
	findings, err := rules.NewPackageCommentRule().(rules.TypesRule).RunTypes(ctx, syntax)
	if err != nil || len(findings) != 1 || findings[0].MessageKey != "package-comment-missing" {
		t.Fatalf("RunTypes(test-only comment) = %#v, %v", findings, err)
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
