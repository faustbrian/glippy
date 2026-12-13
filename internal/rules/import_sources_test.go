package rules_test

import (
	"errors"
	"go/token"
	"go/types"
	"reflect"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

// TestTypesContextImportSources answers ImportSources from the load's
// listing, reports false without one, and keeps the lookup and the import
// paths across the context's other copies.
func TestTypesContextImportSources(t *testing.T) {
	t.Parallel()

	var missing *rules.TypesContext
	if sources, listed, err := missing.ImportSources("dep");
		listed || sources != nil || err != nil || missing.WithImportSources(nil) != nil {
		t.Fatalf("nil context ImportSources = %v, %t, %v", sources, listed, err)
	}
	base := rules.NewTypesContext(
		nil,
		nil,
		nil,
		"sample",
		nil,
		nil,
		false,
		rules.OptionSet{},
		nil,
	)
	if sources, listed, err := base.ImportSources("dep");
		listed || sources != nil || err != nil {
		t.Fatalf("unlisted ImportSources = %v, %t, %v", sources, listed, err)
	}
	want := []rules.ImportSource{{Path: "/work/dep/dep.go", Contents: []byte("package dep\n")}}
	failure := errors.New("unreadable")
	lookup := func(path string) ([]rules.ImportSource, bool, error) {
		switch path {
		case "dep":
			return want, true, nil
		case "broken":
			return nil, true, failure
		}
		return nil, false, nil
	}
	imports := func(path string) ([]string, bool) {
		return []string{"fmt"}, path == "dep"
	}
	// Each copy after the one that sets a lookup must keep it: the import
	// paths through WithImportSources, the sources through the others.
	ctx := base.WithImportPaths(imports).WithImportSources(lookup).WithModulePath(
		"example.com/sample",
	)
	ctx = ctx.WithImportPaths(imports)
	if sources, listed, err := ctx.ImportSources("dep");
		!listed || err != nil || !reflect.DeepEqual(sources, want) {
		t.Fatalf("ImportSources(dep) = %v, %t, %v", sources, listed, err)
	}
	if _, listed, err := ctx.ImportSources("broken"); !listed || !errors.Is(err, failure) {
		t.Fatalf("ImportSources(broken) = %t, %v", listed, err)
	}
	if sources, listed, err := ctx.ImportSources("other");
		listed || sources != nil || err != nil {
		t.Fatalf("ImportSources(other) = %v, %t, %v", sources, listed, err)
	}
	if paths, listed := base.WithImportPaths(imports).WithImportSources(lookup).ImportPaths(
		"dep",
	);
		!listed || !reflect.DeepEqual(paths, []string{"fmt"}) {
		t.Fatalf("ImportPaths(dep) after WithImportSources = %v, %t", paths, listed)
	}
}

// TestTypesContextImportResolution answers ResolveImport and Sizes from
// what WithImportResolution gives, reports nothing without it, and keeps
// both across the context's other copies.
func TestTypesContextImportResolution(t *testing.T) {
	t.Parallel()

	var missing *rules.TypesContext
	if imported, bound := missing.ResolveImport("p", "dep");
		bound ||
			imported != (rules.ImportedPackage{}) ||
			missing.Sizes() != nil ||
			missing.WithImportResolution(nil, nil) != nil {
		t.Fatalf("nil context ResolveImport = %v, %t", imported, bound)
	}
	base := rules.NewTypesContext(
		nil,
		nil,
		nil,
		"sample",
		nil,
		nil,
		false,
		rules.OptionSet{},
		nil,
	)
	if _, bound := base.ResolveImport("p", "dep"); bound || base.Sizes() != nil {
		t.Fatal("a context without resolution resolves imports")
	}
	sizes := types.SizesFor("gc", "386")
	want := rules.ImportedPackage{Path: "vendor/example.com/dep", Name: "dep"}
	ctx := base.
		WithImportResolution(
			func(from, path string) (rules.ImportedPackage, bool) {
				return want, from == "p" && path == "example.com/dep"
			},
			sizes,
		).
		WithModulePath("example.com/sample").
		WithImportPaths(nil).
		WithImportSources(nil)
	if imported, bound := ctx.ResolveImport("p", "example.com/dep");
		!bound || imported != want || ctx.Sizes() != sizes {
		t.Fatalf("ResolveImport = %v, %t, sizes %v", imported, bound, ctx.Sizes())
	}
}

// TestTypesContextDeclarationFileSet answers DeclarationFileSet from the
// load's file set of a listed package, from the analyzed package's for
// any other package or without a lookup, and keeps the lookup across the
// context's other copies (DEVELOP-7418).
func TestTypesContextDeclarationFileSet(t *testing.T) {
	t.Parallel()

	var missing *rules.TypesContext
	if missing.DeclarationFileSet(nil) != nil || missing.WithDeclarationFileSets(nil) != nil {
		t.Fatal("a nil context has a declaration file set")
	}
	own, retained := token.NewFileSet(), token.NewFileSet()
	listed := types.NewPackage("example.com/listed", "listed")
	other := types.NewPackage("example.com/other", "other")
	base := rules.NewTypesContext(
		nil,
		nil,
		own,
		"sample",
		nil,
		nil,
		false,
		rules.OptionSet{},
		nil,
	)
	if base.DeclarationFileSet(listed) != own {
		t.Fatal("a context without a lookup does not use the package's file set")
	}
	ctx := base.
		WithDeclarationFileSets(
			func(pkg *types.Package) (*token.FileSet, bool) {
				return retained, pkg == listed
			},
		).
		WithModulePath("example.com/sample").
		WithImportPaths(nil).
		WithImportSources(nil).
		WithImportResolution(nil, nil)
	if ctx.DeclarationFileSet(listed) != retained {
		t.Fatal("a listed package does not use the load's file set")
	}
	if ctx.DeclarationFileSet(other) != own {
		t.Fatal("an unlisted package does not use the package's file set")
	}
}
