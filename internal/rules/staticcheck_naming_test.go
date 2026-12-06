package rules_test

import (
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/source"
)

// namingMismatchedContext type-checks input as sample.go against the
// standard library, then binds the context to a source file with another
// path, so every source range fails to map.
func namingMismatchedContext(t *testing.T, input string) (*rules.TypesContext, *ast.File) {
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
		Selections: make(map[*ast.SelectorExpr]*types.Selection),
	}
	config := &types.Config{Importer: importer.ForCompiler(fileSet, "source", nil)}
	package_, err := config.Check("sample", fileSet, []*ast.File{syntax}, info)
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

func TestStaticcheckNamingRulesReportRangeErrors(t *testing.T) {
	t.Parallel()

	ctx, syntax := namingMismatchedContext(
		t,
		"package sample\n\nimport \"errors\"\n\ntype T int\n\nvar wrong = errors.New(\"Bad thing.\")\n\nfunc (self T) A() {}\n\nfunc (_ T) B() {}\n",
	)
	call := syntax.Decls[2].(*ast.GenDecl).Specs[0].(*ast.ValueSpec).Values[0]
	errorString := rules.NewErrorStringFormatRule().(rules.TypesRule)
	if findings, err := errorString.RunTypes(ctx, call); err == nil || findings != nil {
		t.Fatalf("error-string-format(mismatched source) = %#v, %v", findings, err)
	}
	variable := rules.NewErrorVariablePrefixRule().(rules.TypesRule)
	if findings, err := variable.RunTypes(ctx, syntax); err == nil || findings != nil {
		t.Fatalf("error-variable-prefix(mismatched source) = %#v, %v", findings, err)
	}
	receiver := rules.NewGenericReceiverNameRule().(rules.TypesRule)
	for _, index := range []int{3, 4} {
		method := syntax.Decls[index].(*ast.FuncDecl)
		if findings, err := receiver.RunTypes(ctx, method); err == nil || findings != nil {
			t.Fatalf(
				"generic-receiver-name(%s) = %#v, %v",
				method.Name.Name,
				findings,
				err,
			)
		}
	}
}
