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

// gocriticMismatchedContext type-checks input as sample.go with the standard
// library available, then binds the context to a source file with another
// path, so every source range fails to map.
func gocriticMismatchedContext(t *testing.T, input string) (*rules.TypesContext, *ast.File) {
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
	return rules.NewTypesContext(
		other,
		syntax,
		fileSet,
		"sample",
		package_,
		info,
		false,
		rules.OptionSet{},
		nil,
	), syntax
}

func firstNode[T ast.Node](syntax *ast.File) T {
	var found T
	var zero T
	ast.Inspect(
		syntax,
		func(node ast.Node) bool {
			if typed, ok := node.(T); ok && any(found) == any(zero) {
				found = typed
			}
			return true
		},
	)
	return found
}

func TestGocriticDefectRulesReportContextErrors(t *testing.T) {
	t.Parallel()

	input := `package sample

import "flag"

func run(xs []int, a []byte, k, l string) {
	_ = xs[len(xs)]
	copy(a, a)
	_ = map[string]int{k: 1, l: 2, k: 3}
	_ = flag.Bool("-x", false, "")
}

func stray() { _ = map[string]int{"a ": 1, "b": 2} }
`
	ctx, syntax := gocriticMismatchedContext(t, input)
	index := firstNode[*ast.IndexExpr](syntax)
	calls := make([]*ast.CallExpr, 0)
	literals := make([]*ast.CompositeLit, 0)
	ast.Inspect(
		syntax,
		func(node ast.Node) bool {
			switch typed := node.(type) {
			case *ast.CallExpr:
				calls = append(calls, typed)
			case *ast.CompositeLit:
				literals = append(literals, typed)
			}
			return true
		},
	)
	cases := []struct {
		rule rules.TypesRule
		node ast.Node
	}{
		{rules.NewIndexAtLengthRule().(rules.TypesRule), index},
		{rules.NewDuplicateCallArgumentRule().(rules.TypesRule), calls[1]},
		{rules.NewSuspiciousMapLiteralKeyRule().(rules.TypesRule), literals[0]},
		{rules.NewSuspiciousMapLiteralKeyRule().(rules.TypesRule), literals[1]},
		{rules.NewInvalidFlagNameRule().(rules.TypesRule), calls[2]},
	}
	for index, current := range cases {
		if findings, err := current.rule.RunTypes(ctx, current.node);
			err == nil || findings != nil {
			t.Fatalf("case %d RunTypes(mismatched) = %#v, %v", index, findings, err)
		}
		if findings, err := current.rule.RunTypes(nil, current.node);
			err == nil || findings != nil {
			t.Fatalf("case %d RunTypes(nil) = %#v, %v", index, findings, err)
		}
	}
}
