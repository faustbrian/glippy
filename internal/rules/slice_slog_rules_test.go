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

// sliceSlogMismatchedContext type-checks input as sample.go with the
// standard library and binds the context to a source file with another
// path, so every source range fails to map.
func sliceSlogMismatchedContext(t *testing.T, input string) (*rules.TypesContext, *ast.File) {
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
		Instances: make(map[*ast.Ident]types.Instance),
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
		rules.NewPackageSyntax([]*ast.File{syntax}),
	)
	return ctx, syntax
}

// lastCall returns the last call expression in the file.
func lastCall(syntax *ast.File) *ast.CallExpr {
	var last *ast.CallExpr
	ast.Inspect(
		syntax,
		func(node ast.Node) bool {
			if call, ok := node.(*ast.CallExpr); ok {
				last = call
			}
			return true
		},
	)
	return last
}

func TestSliceSlogRulesReportRangeAndNodeErrors(t *testing.T) {
	t.Parallel()

	ctx, syntax := sliceSlogMismatchedContext(
		t,
		"package sample\n\nimport \"log/slog\"\n\nfunc forward(args ...any) []any { return append([]any{}, args...) }\n\nfunc grow() []int {\n\tx := make([]int, 2)\n\treturn append(x, 1)\n}\n\nfunc stub()\n\nfunc calls(xs []any) {\n\t_ = grow()\n\tslog.Info(\"m\", \"k\", 1, slog.Int(\"a\", 2))\n\t_ = forward(xs)\n}\n",
	)
	makeRule := rules.NewAppendToNonzeroLengthMakeRule().(rules.TypesRule)
	slogRule := rules.NewSlogMixedArgumentsRule().(rules.TypesRule)
	variadicRule := rules.NewVariadicAnySliceNotSpreadRule().(rules.TypesRule)
	grow := syntax.Decls[2].(*ast.FuncDecl)
	stub := syntax.Decls[3].(*ast.FuncDecl)
	calls := syntax.Decls[4].(*ast.FuncDecl)
	if findings, err := makeRule.RunTypes(ctx, grow); err == nil || findings != nil {
		t.Fatalf(
			"append-to-nonzero-length-make RunTypes(mismatched) = %#v, %v",
			findings,
			err,
		)
	}
	if findings, err := makeRule.RunTypes(ctx, stub); err != nil || findings != nil {
		t.Fatalf("append-to-nonzero-length-make RunTypes(no body) = %#v, %v", findings, err)
	}
	if findings, err := makeRule.RunTypes(ctx, &ast.CallExpr{}); err == nil || findings != nil {
		t.Fatalf("append-to-nonzero-length-make RunTypes(call) = %#v, %v", findings, err)
	}
	statements := calls.Body.List
	slogCall := statements[1].(*ast.ExprStmt).X.(*ast.CallExpr)
	if findings, err := slogRule.RunTypes(ctx, slogCall); err == nil || findings != nil {
		t.Fatalf("slog-mixed-arguments RunTypes(mismatched) = %#v, %v", findings, err)
	}
	if findings, err := slogRule.RunTypes(ctx, grow); err == nil || findings != nil {
		t.Fatalf("slog-mixed-arguments RunTypes(declaration) = %#v, %v", findings, err)
	}
	if findings, err := variadicRule.RunTypes(ctx, lastCall(syntax));
		err == nil || findings != nil {
		t.Fatalf(
			"variadic-any-slice-not-spread RunTypes(mismatched) = %#v, %v",
			findings,
			err,
		)
	}
	if findings, err := variadicRule.RunTypes(ctx, grow); err == nil || findings != nil {
		t.Fatalf(
			"variadic-any-slice-not-spread RunTypes(declaration) = %#v, %v",
			findings,
			err,
		)
	}
}
