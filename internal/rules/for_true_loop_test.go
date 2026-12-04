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

func TestForTrueLoopReportsRangeErrors(t *testing.T) {
	t.Parallel()

	ctx, syntax := mismatchedTypesContext(
		t,
		"package sample\n\nfunc run() {\n\tfor true {\n\t}\n}\n",
	)
	body := syntax.Decls[0].(*ast.FuncDecl).Body
	rule := rules.NewForTrueLoopRule().(rules.TypesRule)
	if findings, err := rule.RunTypes(ctx, body.List[0]); err == nil || findings != nil {
		t.Fatalf("RunTypes(mismatched source) = %#v, %v", findings, err)
	}
	if findings, err := rule.RunTypes(ctx, body); err == nil || findings != nil {
		t.Fatalf("RunTypes(block) = %#v, %v", findings, err)
	}
}

// mismatchedTypesContext type-checks input as sample.go but binds the context
// to a source file with another path, so every source range fails to map.
func mismatchedTypesContext(t *testing.T, input string) (*rules.TypesContext, *ast.File) {
	t.Helper()
	fileSet := token.NewFileSet()
	syntax, err := parser.ParseFile(fileSet, "sample.go", input, parser.ParseComments)
	if err != nil {
		t.Fatal(err)
	}
	info := &types.Info{
		Types: make(map[ast.Expr]types.TypeAndValue),
		Defs: make(map[*ast.Ident]types.Object),
		Uses: make(map[*ast.Ident]types.Object),
	}
	package_, err := (&types.Config{}).Check("sample", fileSet, []*ast.File{syntax}, info)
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
		rules.OptionSet{},
		nil,
	)
	return ctx, syntax
}
