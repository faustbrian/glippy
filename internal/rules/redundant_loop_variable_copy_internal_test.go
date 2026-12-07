package rules

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/source"
)

func TestRedundantLoopVariableCopyReportsRangeErrors(t *testing.T) {
	t.Parallel()

	input := "package sample\n\nfunc run(items []int) {\n\tfor _, item := range items {\n\t\titem := item\n\t\t_ = item\n\t}\n}\n"
	fileSet := token.NewFileSet()
	syntax, err := parser.ParseFile(fileSet, "sample.go", input, parser.ParseComments)
	if err != nil {
		t.Fatal(err)
	}
	info := &types.Info{
		Types: make(map[ast.Expr]types.TypeAndValue),
		Defs: make(map[*ast.Ident]types.Object),
		Uses: make(map[*ast.Ident]types.Object),
		FileVersions: make(map[*ast.File]string),
	}
	package_, err := (&types.Config{
		GoVersion: "go1.25",
	}).Check("sample", fileSet, []*ast.File{syntax}, info)
	if err != nil {
		t.Fatal(err)
	}
	loop := syntax.Decls[0].(*ast.FuncDecl).Body.List[0].(*ast.RangeStmt)
	context := func(path, content string) *TypesContext {
		file, err := source.Load(path, []byte(content))
		if err != nil {
			t.Fatal(err)
		}
		return NewTypesContext(
			file,
			syntax,
			fileSet,
			"sample",
			package_,
			info,
			false,
			OptionSet{},
			nil,
		)
	}
	rule := NewRedundantLoopVariableCopyRule().(TypesRule)
	if findings, err := rule.RunTypes(context("other.go", input), loop);
		err == nil || findings != nil {
		t.Fatalf("RunTypes(other file) = %#v, %v", findings, err)
	}
	// A physical source whose statement end falls inside a two-byte rune
	// cannot place the copy's comments.
	end := strings.Index(input, "item := item") + len("item := item")
	prefix := "package sample\n\n//"
	if (end - len(prefix)) % 2 == 0 {
		prefix += " "
	}
	midRune := prefix + strings.Repeat("é", end)
	if _, err := redundantLoopCopyFinding(
		context("sample.go", midRune),
		loop.Body.List[0],
		[]string{"item"},
	);
		err == nil {
		t.Fatal("redundantLoopCopyFinding(mid-rune source) succeeded")
	}
}
