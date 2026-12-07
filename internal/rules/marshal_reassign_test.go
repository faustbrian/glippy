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

// standardLibraryTypesContext type-checks input as sample.go against the
// standard library and binds the context to a file named path, so a path
// other than sample.go makes every range fail to map.
func standardLibraryTypesContext(
	t *testing.T,
	path string,
	input string,
	options rules.OptionSet,
) (*rules.TypesContext, *ast.File, *types.Info) {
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
	file, err := source.Load(path, []byte(input))
	if err != nil {
		t.Fatal(err)
	}
	ctx := rules.NewTypesContext(
		file,
		syntax,
		fileSet,
		"sample",
		package_,
		info,
		false,
		options,
		nil,
	)
	return ctx, syntax, info
}

func firstCall(syntax *ast.File) *ast.CallExpr {
	var call *ast.CallExpr
	ast.Inspect(
		syntax,
		func(node ast.Node) bool {
			if found, ok := node.(*ast.CallExpr); ok && call == nil {
				call = found
			}
			return call == nil
		},
	)
	return call
}

func TestUntaggedMarshaledFieldReportsContextErrors(t *testing.T) {
	t.Parallel()

	rule := rules.NewUntaggedMarshaledFieldRule().(rules.TypesRule)
	if findings, err := rule.RunTypes(nil, &ast.CallExpr{}); err == nil || findings != nil {
		t.Fatalf("RunTypes(nil) = %#v, %v", findings, err)
	}
	input := "package sample\n\nimport \"encoding/json\"\n\ntype T struct{ Name string }\n\nfunc f() { json.Marshal(T{}) }\n"
	ctx, syntax, info := standardLibraryTypesContext(t, "other.go", input, rules.OptionSet{})
	call := firstCall(syntax)
	if findings, err := rule.RunTypes(ctx, call); err == nil || findings != nil {
		t.Fatalf("RunTypes(mismatched source) = %#v, %v", findings, err)
	}
	if ctx.ModulePath() != "" ||
		ctx.WithModulePath("example.com/m").ModulePath() != "example.com/m" {
		t.Fatalf("module path = %q", ctx.ModulePath())
	}
	var empty *rules.TypesContext
	if empty.WithModulePath("x") != nil || empty.ModulePath() != "" {
		t.Fatal("nil context module path")
	}
	delete(info.Types, call.Args[0])
	if findings, err := rule.RunTypes(ctx, call); err != nil || len(findings) != 0 {
		t.Fatalf("RunTypes(untyped argument) = %#v, %v", findings, err)
	}
}

func TestUntaggedMarshaledFieldChecksOnlyThePackageWithoutAModule(t *testing.T) {
	t.Parallel()

	rule := rules.NewUntaggedMarshaledFieldRule().(rules.TypesRule)
	input := "package sample\n\nimport (\n\t\"encoding/json\"\n\t\"net/url\"\n)\n\ntype T struct{ Name string }\n\nfunc f() {\n\tjson.Marshal(T{})\n\tjson.Marshal(url.Userinfo{})\n}\n"
	ctx, syntax, _ := standardLibraryTypesContext(t, "sample.go", input, rules.OptionSet{})
	calls := make([]*ast.CallExpr, 0)
	ast.Inspect(
		syntax,
		func(node ast.Node) bool {
			if call, ok := node.(*ast.CallExpr); ok {
				calls = append(calls, call)
			}
			return true
		},
	)
	if findings, err := rule.RunTypes(ctx, calls[0]); err != nil || len(findings) != 1 {
		t.Fatalf("RunTypes(local type) = %#v, %v", findings, err)
	}
	if findings, err := rule.RunTypes(ctx, calls[1]); err != nil || len(findings) != 0 {
		t.Fatalf("RunTypes(other package) = %#v, %v", findings, err)
	}
}

func TestForeignPackageVariableAssignmentReportsContextErrors(t *testing.T) {
	t.Parallel()

	rule := rules.NewForeignPackageVariableAssignmentRule().(rules.TypesRule)
	if findings, err := rule.RunTypes(nil, &ast.AssignStmt{}); err == nil || findings != nil {
		t.Fatalf("RunTypes(nil) = %#v, %v", findings, err)
	}
	input := "package sample\n\nimport \"io\"\n\nfunc f() { io.EOF = nil }\n"
	ctx, syntax, _ := standardLibraryTypesContext(t, "other.go", input, rules.OptionSet{})
	function := syntax.Decls[1].(*ast.FuncDecl)
	assignment := function.Body.List[0].(*ast.AssignStmt)
	if findings, err := rule.RunTypes(ctx, assignment); err == nil || findings != nil {
		t.Fatalf("RunTypes(mismatched source) = %#v, %v", findings, err)
	}
}
