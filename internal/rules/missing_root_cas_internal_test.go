package rules

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"testing"

	"golang.org/x/tools/go/callgraph"
	"golang.org/x/tools/go/ssa"
)

func TestCalledFromProgramStopsAtWrapperCycles(t *testing.T) {
	t.Parallel()

	// A synthetic wrapper without a package whose only caller is itself
	// never reaches program code.
	wrapper := &callgraph.Node{Func: &ssa.Function{}}
	wrapper.In = []*callgraph.Edge{{Caller: wrapper, Callee: wrapper}}
	if calledFromProgram(wrapper) {
		t.Fatal("a wrapper cycle counts as program code")
	}
}

func TestBuildProgramSSASkipsPartialSyntax(t *testing.T) {
	t.Parallel()

	fileSet := token.NewFileSet()
	first, err := parser.ParseFile(fileSet, "a.go", "package lib\n\nvar A = B + 1\n", 0)
	if err != nil {
		t.Fatal(err)
	}
	second, err := parser.ParseFile(fileSet, "b.go", "package lib\n\nvar B = 1\n", 0)
	if err != nil {
		t.Fatal(err)
	}
	info := &types.Info{
		Types: map[ast.Expr]types.TypeAndValue{},
		Defs: map[*ast.Ident]types.Object{},
		Uses: map[*ast.Ident]types.Object{},
		Implicits: map[ast.Node]types.Object{},
		Selections: map[*ast.SelectorExpr]*types.Selection{},
		Scopes: map[ast.Node]*types.Scope{},
		Instances: map[*ast.Ident]types.Instance{},
	}
	package_, err := (&types.Config{}).Check(
		"example.com/lib",
		fileSet,
		[]*ast.File{first, second},
		info,
	)
	if err != nil {
		t.Fatal(err)
	}
	// The view has the syntax of a.go only, as when b.go is a generated
	// file the loader kept no syntax for; A's initializer names B.
	view := NewPackageDependency(
		fileSet,
		"example.com/lib",
		package_,
		info,
		nil,
		false,
		[]PackageFile{NewPackageFile(nil, first, fileSet, false)},
	)
	_, created := buildProgramSSA(
		fileSet,
		[]PackageDependency{view},
		map[*types.Package]PackageDependency{package_: view},
	)
	if created[package_] == nil || created[package_].Members["A"] == nil {
		t.Fatalf("created = %#v", created[package_])
	}
	if syntaxDeclaresInitializers([]*ast.File{first, second}, info) != true {
		t.Fatal("complete syntax was rejected")
	}
}
