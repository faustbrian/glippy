package analysis

import (
	"go/token"
	"go/types"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"golang.org/x/tools/go/packages"

	"github.com/faustbrian/glippy/internal/rules"
)

// TestPackageImportPathsListsOnlyTheRequestedPath covers the import lookup
// rules read: any package in the closure answers with its own direct
// imports in path order, a path outside it is not listed, each answer is
// the caller's to keep, and a package's list is built only when asked for.
func TestPackageImportPathsListsOnlyTheRequestedPath(t *testing.T) {
	t.Parallel()

	leaf := &packages.Package{ID: "example.com/leaf", PkgPath: "example.com/leaf"}
	middle := &packages.Package{
		ID: "example.com/middle",
		PkgPath: "example.com/middle",
		Imports: map[string]*packages.Package{
			"example.com/leaf": leaf,
			"fmt": {ID: "fmt", PkgPath: "fmt"},
		},
	}
	root := &packages.Package{
		ID: "example.com/root",
		PkgPath: "example.com/root",
		Imports: map[string]*packages.Package{"example.com/middle": middle},
	}
	lookup := packageImportPaths(packageGraph(root))
	imports, listed := lookup("example.com/middle")
	if !listed || !slices.Equal(imports, []string{"example.com/leaf", "fmt"}) {
		t.Fatalf("middle's imports = %v, %t", imports, listed)
	}
	imports[0] = "changed"
	if again, _ := lookup("example.com/middle"); again[0] != "example.com/leaf" {
		t.Fatalf("an answer shares storage with a later one: %v", again)
	}
	// The first lookup listed only middle, so leaf's list is read when leaf
	// is asked for; an eager build would still answer with none.
	leaf.Imports = map[string]*packages.Package{"errors": {ID: "errors", PkgPath: "errors"}}
	if imports, listed := lookup("example.com/leaf");
		!listed || !slices.Equal(imports, []string{"errors"}) {
		t.Fatalf("leaf's imports = %v, %t", imports, listed)
	}
	if imports, listed := lookup("example.com/elsewhere"); listed || imports != nil {
		t.Fatalf("a path outside the closure = %v, %t", imports, listed)
	}
}

// TestPackageImportIdentitiesTellVariantsApart identifies each package of
// a closure by the package the load lists, so a test variant and the
// package it recompiles, which share a path, differ, while two closures
// that reach the same package agree, and a path outside the closure is
// not listed (DEVELOP-7449).
func TestPackageImportIdentitiesTellVariantsApart(t *testing.T) {
	t.Parallel()

	leaf := &packages.Package{ID: "example.com/leaf", PkgPath: "example.com/leaf"}
	variant := &packages.Package{
		ID: "example.com/leaf [example.com/leaf.test]",
		PkgPath: "example.com/leaf",
	}
	root := func(id string, imported *packages.Package) *packages.Package {
		return &packages.Package{
			ID: id,
			PkgPath: id,
			Imports: map[string]*packages.Package{"example.com/leaf": imported},
		}
	}
	first := packageImportIdentities(packageGraph(root("example.com/a", leaf)))
	second := packageImportIdentities(packageGraph(root("example.com/b", leaf)))
	tested := packageImportIdentities(packageGraph(root("example.com/c", variant)))
	shared, listed := first("example.com/leaf")
	again, _ := second("example.com/leaf")
	other, _ := tested("example.com/leaf")
	if !listed || shared != again || shared == other {
		t.Fatalf("leaf = %v, %v, %v, listed %t", shared, again, other, listed)
	}
	if identity, listed := first("example.com/elsewhere"); listed || identity != nil {
		t.Fatalf("a path outside the closure = %v, %t", identity, listed)
	}
}

// TestImportSourceReaderPrefersOverlayThenCaptureThenDisk reads each file
// once per run, from the overlay before the captured source before the
// disk, and fails on a file it cannot read.
func TestImportSourceReaderPrefersOverlayThenCaptureThenDisk(t *testing.T) {
	t.Parallel()

	directory := t.TempDir()
	disk := filepath.Join(directory, "disk.go")
	if err := os.WriteFile(disk, []byte("package disk\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	overlaid := filepath.Join(directory, "overlaid.go")
	leaf := &packages.Package{
		ID: "example.com/leaf",
		PkgPath: "example.com/leaf",
		CompiledGoFiles: []string{overlaid, disk},
	}
	root := &packages.Package{
		ID: "example.com/root",
		PkgPath: "example.com/root",
		Imports: map[string]*packages.Package{"example.com/leaf": leaf},
	}
	reader := newImportSourceReader(
		PackageLoadResult{
			overlay: map[string][]byte{overlaid: []byte("package overlay\n")},
		},
	)
	lookup := packageImportSources(packageGraph(root), reader)
	for range 2 {
		sources, listed, err := lookup("example.com/leaf")
		if !listed ||
			err != nil ||
			len(sources) != 2 ||
			string(sources[0].Contents) != "package overlay\n" ||
			string(sources[1].Contents) != "package disk\n" {
			t.Fatalf("leaf's sources = %q, %t, %v", sources, listed, err)
		}
		// A caller's change must not reach the next caller, and the
		// second lookup must come from the run's memo, not the disk.
		sources[0].Contents[0] = 'X'
		if err := os.Remove(disk); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
	}
	if sources, listed, err := lookup("example.com/elsewhere");
		listed || sources != nil || err != nil {
		t.Fatalf("a path outside the closure = %v, %t, %v", sources, listed, err)
	}
	leaf.CompiledGoFiles = []string{filepath.Join(directory, "missing.go")}
	if _, listed, err := lookup("example.com/leaf"); !listed || err == nil {
		t.Fatalf("missing source = %t, %v", listed, err)
	}
}

// TestPackageImportResolverBindsSourcePathsAsTheLoadDoes resolves an
// import path written in the source of a package below the root, net/http,
// to the package the load binds it to, the standard library's vendor/
// copy of httpguts, and nothing for a package outside the closure, an
// import the package does not have, or one the go command could not
// resolve.
func TestPackageImportResolverBindsSourcePathsAsTheLoadDoes(t *testing.T) {
	t.Parallel()

	vendored := &packages.Package{
		ID: "vendor/golang.org/x/net/http/httpguts",
		PkgPath: "vendor/golang.org/x/net/http/httpguts",
		Name: "httpguts",
	}
	http := &packages.Package{
		ID: "net/http",
		PkgPath: "net/http",
		Imports: map[string]*packages.Package{
			"golang.org/x/net/http/httpguts": vendored,
			"example.com/broken": {
				ID: "example.com/broken",
				PkgPath: "example.com/broken",
				Name: "broken",
				Errors: []packages.Error{{Msg: "cannot find package"}},
			},
			"example.com/nameless": {
				ID: "example.com/nameless",
				PkgPath: "example.com/nameless",
			},
		},
	}
	root := &packages.Package{
		ID: "example.com/m/q",
		PkgPath: "example.com/m/q",
		Imports: map[string]*packages.Package{"net/http": http},
	}
	resolve := packageImportResolver(packageGraph(root))
	if imported, bound := resolve("net/http", "golang.org/x/net/http/httpguts");
		!bound ||
			imported !=
				(rules.ImportedPackage{Path: vendored.PkgPath, Name: "httpguts"}) {
		t.Fatalf("httpguts = %v, %t", imported, bound)
	}
	for _, pair := range
		[][2]string{
			{"elsewhere", "fmt"},
			{"net/http", "fmt"},
			{"net/http", "example.com/broken"},
			{"net/http", "example.com/nameless"},
		} {
		if imported, bound := resolve(pair[0], pair[1]); bound {
			t.Fatalf("%s imports %s as %v", pair[0], pair[1], imported)
		}
	}
}

// TestPackageDeclarationFileSetsFindsEachPackagesOwnFileSet covers the
// lookup the enum rules resolve declaration lines with: a package of the
// closure answers with its own file set, found by its type-checked
// package, and a package without a file set, or outside the closure, is
// not listed (DEVELOP-7418).
func TestPackageDeclarationFileSetsFindsEachPackagesOwnFileSet(t *testing.T) {
	t.Parallel()

	retained, reloaded := token.NewFileSet(), token.NewFileSet()
	leafTypes := types.NewPackage("example.com/leaf", "leaf")
	untypedTypes := types.NewPackage("example.com/untyped", "untyped")
	rootTypes := types.NewPackage("example.com/root", "root")
	root := &packages.Package{
		ID: "example.com/root",
		PkgPath: "example.com/root",
		Types: rootTypes,
		Fset: reloaded,
		Imports: map[string]*packages.Package{
			"example.com/leaf": {
				ID: "example.com/leaf",
				PkgPath: "example.com/leaf",
				Types: leafTypes,
				Fset: retained,
			},
			"example.com/untyped": {
				ID: "example.com/untyped",
				PkgPath: "example.com/untyped",
				Types: untypedTypes,
			},
		},
	}
	lookup := packageDeclarationFileSets(root)
	for _, test := range
		[]struct {
			declared *types.Package
			want *token.FileSet
		}{
			{declared: rootTypes, want: reloaded},
			{declared: leafTypes, want: retained},
			{declared: untypedTypes},
			{declared: types.NewPackage("example.com/other", "other")},
		} {
		if fileSet, listed := lookup(test.declared);
			fileSet != test.want || listed != (test.want != nil) {
			t.Errorf(
				"%s: file set = %p, %t, want %p",
				test.declared.Path(),
				fileSet,
				listed,
				test.want,
			)
		}
	}
}
