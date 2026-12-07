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

// mismatchedTypesContextWithOptions type-checks input as sample.go and binds
// the context, with options, to a source file of another path, so every
// source range fails to map.
func mismatchedTypesContextWithOptions(
	t *testing.T,
	input string,
	options rules.OptionSet,
) (*rules.TypesContext, *ast.File) {
	t.Helper()
	fileSet := token.NewFileSet()
	syntax, err := parser.ParseFile(fileSet, "sample.go", input, 0)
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
	return rules.NewTypesContext(
		other,
		syntax,
		fileSet,
		"sample",
		package_,
		info,
		false,
		options,
		nil,
	), syntax
}

func TestUncheckedTypeAssertionReportsContextNodeAndRangeErrors(t *testing.T) {
	t.Parallel()

	rule := rules.NewUncheckedTypeAssertionRule().(rules.TypesRule)
	if findings, err := rule.RunTypes(nil, &ast.CallExpr{}); err == nil || findings != nil {
		t.Fatalf("RunTypes(call) = %#v, %v", findings, err)
	}
	if findings, err := rule.RunTypes(nil, &ast.File{}); err == nil || findings != nil {
		t.Fatalf("RunTypes(nil context) = %#v, %v", findings, err)
	}
	input := "package sample\n\nfunc run(doc map[string]any) (string, string) {\n" +
		"\treturn doc[\"a\"].(string), doc[\"b\"].(string)\n}\n"
	for name, options := range
		map[string]rules.OptionSet{
			"no strict option": {},
			"mismatched source": rules.NewOptionSet(
				map[string]rules.OptionValue{"strict": rules.BooleanOption(false)},
			),
		} {
		ctx, syntax := mismatchedTypesContextWithOptions(t, input, options)
		if findings, err := rule.RunTypes(ctx, syntax); err == nil || findings != nil {
			t.Fatalf("%s: RunTypes() = %#v, %v", name, findings, err)
		}
	}
}
