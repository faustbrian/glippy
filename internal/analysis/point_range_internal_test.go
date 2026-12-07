package analysis

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/source"
)

const pointRangeInput = `package sample

//go:noinline
func run(value int, items []int) {
	value = value
	println(value)
	items[0].String()
	if value > 0 {
		run(value, nil)
	}
}
`

func TestPointNodeEndWidensToTheOutermostExpressionOrStatement(t *testing.T) {
	t.Parallel()

	fileSet := token.NewFileSet()
	syntax, err := parser.ParseFile(fileSet, "sample.go", pointRangeInput, parser.ParseComments)
	if err != nil {
		t.Fatal(err)
	}
	tokenFile := fileSet.File(syntax.Pos())
	tests := []struct {
		name string
		start string
		want string
	}{
		{name: "statement", start: "value = value", want: "value = value"},
		{name: "argument", start: "value)", want: "value"},
		{name: "expression statement", start: "items[0]", want: "items[0].String()"},
		{name: "condition", start: "value > 0", want: "value > 0"},
		{name: "compound statement", start: "if value", want: ""},
		{name: "block", start: "{\n\t\trun", want: ""},
		{name: "declaration", start: "func run", want: "func run(value int, items []int)"},
		{name: "package clause", start: "package", want: ""},
		{name: "end of file", start: "", want: ""},
		{name: "comment", start: "//go:noinline", want: "//go:noinline"},
		{name: "call parenthesis", start: "(value)", want: "(value)"},
		{name: "operator", start: "> 0", want: "> 0"},
		{name: "assignment operator", start: "= value", want: ""},
	}
	for _, test := range tests {
		offset := strings.Index(pointRangeInput, test.start)
		if test.start == "" {
			offset = len(pointRangeInput)
		}
		if offset < 0 {
			t.Fatalf("%s: fixture has no %q", test.name, test.start)
		}
		position := tokenFile.Pos(offset)
		end := pointNodeEnd(syntax, position)
		got := pointRangeInput[offset:tokenFile.Offset(end)]
		if got != test.want {
			t.Fatalf("%s: pointNodeEnd() covers %q, want %q", test.name, got, test.want)
		}
	}
}

func TestPointNodeEndKeepsPositionsOutsideTheFile(t *testing.T) {
	t.Parallel()

	fileSet := token.NewFileSet()
	first, err := parser.ParseFile(fileSet, "first.go", "package first\n", 0)
	if err != nil {
		t.Fatal(err)
	}
	second, err := parser.ParseFile(fileSet, "second.go", "package second\nvar x = 1\n", 0)
	if err != nil {
		t.Fatal(err)
	}
	position := second.Decls[0].(*ast.GenDecl).Specs[0].(*ast.ValueSpec).Values[0].Pos()
	if end := pointNodeEnd(first, position); end != position {
		t.Fatalf("pointNodeEnd() outside the file = %d, want %d", end, position)
	}
	if end := pointNodeEndInFiles([]*ast.File{first, second}, position); end != position + 1 {
		t.Fatalf("pointNodeEndInFiles() = %d, want %d", end, position + 1)
	}
	if end := pointNodeEndInFiles([]*ast.File{first}, position); end != position {
		t.Fatalf("pointNodeEndInFiles() without the file = %d, want %d", end, position)
	}
	if end := pointNodeEndInFiles(nil, token.NoPos); end != token.NoPos {
		t.Fatalf("pointNodeEndInFiles(NoPos) = %d", end)
	}
}

func TestPointSourceRangeWidensOnlyZeroWidthRanges(t *testing.T) {
	t.Parallel()

	file, err := source.Load("/project/sample.go", []byte(pointRangeInput))
	if err != nil {
		t.Fatal(err)
	}
	start := strings.Index(pointRangeInput, "value = value")
	widened := pointSourceRange(file, source.Range{Start: start, End: start})
	if widened != (source.Range{Start: start, End: start + len("value = value")}) {
		t.Fatalf("pointSourceRange(point) = %#v", widened)
	}
	explicit := source.Range{Start: start, End: start + len("value")}
	if got := pointSourceRange(file, explicit); got != explicit {
		t.Fatalf("pointSourceRange(span) = %#v, want %#v", got, explicit)
	}
}
