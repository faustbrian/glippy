package analysis

import (
	"slices"
	"testing"

	"golang.org/x/tools/go/packages"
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
	lookup := packageImportPaths(root)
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

// TestPackageImportFilesListsCompiledFiles covers the compiled-file lookup
// rules read for imported packages: an answer is the caller's to keep, and
// a path outside the closure is not listed.
func TestPackageImportFilesListsCompiledFiles(t *testing.T) {
	t.Parallel()

	leaf := &packages.Package{
		ID: "example.com/leaf",
		PkgPath: "example.com/leaf",
		CompiledGoFiles: []string{"/src/leaf/a.go", "/src/leaf/b.go"},
	}
	root := &packages.Package{
		ID: "example.com/root",
		PkgPath: "example.com/root",
		Imports: map[string]*packages.Package{"example.com/leaf": leaf},
	}
	lookup := packageImportFiles(root)
	files, listed := lookup("example.com/leaf")
	if !listed || !slices.Equal(files, leaf.CompiledGoFiles) {
		t.Fatalf("leaf's files = %v, %t", files, listed)
	}
	files[0] = "changed"
	if leaf.CompiledGoFiles[0] != "/src/leaf/a.go" {
		t.Fatalf("an answer shares storage with the package: %v", leaf.CompiledGoFiles)
	}
	if files, listed := lookup("example.com/elsewhere"); listed || files != nil {
		t.Fatalf("a path outside the closure = %v, %t", files, listed)
	}
}
