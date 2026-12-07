package rulecatalog

import (
	"errors"
	"go/ast"
	"go/build/constraint"
	"go/parser"
	"go/token"
	"strconv"
	"testing"

	goanalysis "golang.org/x/tools/go/analysis"
)

func TestDirectiveAnalyzerReturnsReadFileErrors(t *testing.T) {
	t.Parallel()

	pass, _ := directiveTestPass(t, "package sample\n\nvar (\n\t// go:embed x\n)\n")
	failure := errors.New("unreadable")
	pass.ReadFile = func(string) ([]byte, error) {
		return nil, failure
	}
	if _, err := directiveAnalyzer().Run(pass); !errors.Is(err, failure) {
		t.Fatalf("Run error = %v, want %v", err, failure)
	}
}

func TestDirectiveAnalyzerSkipsCommentsBeyondReadContent(t *testing.T) {
	t.Parallel()

	input := "package sample\n\nvar (\n\t// go:embed x\n)\n"
	pass, reported := directiveTestPass(t, input)
	pass.ReadFile = func(string) ([]byte, error) {
		return []byte(input[:10]), nil
	}
	if _, err := directiveAnalyzer().Run(pass); err != nil || len(*reported) != 0 {
		t.Fatalf("Run = %v, reported %#v", err, *reported)
	}
}

func directiveTestPass(t *testing.T, input string) (*goanalysis.Pass, *[]goanalysis.Diagnostic) {
	t.Helper()
	fileSet := token.NewFileSet()
	file, err := parser.ParseFile(fileSet, "sample.go", input, parser.ParseComments)
	if err != nil {
		t.Fatal(err)
	}
	reported := make([]goanalysis.Diagnostic, 0)
	return &goanalysis.Pass{
		Fset: fileSet,
		Files: []*ast.File{file},
		Report: func(diagnostic goanalysis.Diagnostic) {
			reported = append(reported, diagnostic)
		},
		ResultOf: map[*goanalysis.Analyzer]any{},
		ReadFile: func(string) ([]byte, error) {
			return []byte(input), nil
		},
	}, &reported
}

func TestOnlyWithTinyGoLeavesLargeExpressionsUndecided(t *testing.T) {
	t.Parallel()

	text := "//go:build tinygo"
	for index := range 17 {
		text += " && t" + strconv.Itoa(index)
	}
	expression, err := constraint.Parse(text)
	if err != nil {
		t.Fatal(err)
	}
	if onlyWithTinyGo(expression) {
		t.Fatalf("onlyWithTinyGo(%q) = true", text)
	}
}
