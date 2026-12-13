package rules_test

import (
	"reflect"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

// TestTypesContextImportFiles answers ImportFiles from the load's listing,
// reports false without one, and keeps the lookup and the import paths
// across the context's other copies.
func TestTypesContextImportFiles(t *testing.T) {
	t.Parallel()

	var missing *rules.TypesContext
	if files, listed := missing.ImportFiles("dep");
		listed || files != nil || missing.WithImportFiles(nil) != nil {
		t.Fatalf("nil context ImportFiles = %v, %t", files, listed)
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
	if files, listed := base.ImportFiles("dep"); listed || files != nil {
		t.Fatalf("unlisted ImportFiles = %v, %t", files, listed)
	}
	lookup := func(path string) ([]string, bool) {
		if path != "dep" {
			return nil, false
		}
		return []string{"/work/dep/dep.go", "/cache/dep/cgo.go"}, true
	}
	imports := func(path string) ([]string, bool) {
		return []string{"fmt"}, path == "dep"
	}
	ctx := base.
		WithImportPaths(imports).
		WithImportFiles(lookup).
		WithModulePath("example.com/sample").
		WithImportPaths(imports)
	files, listed := ctx.ImportFiles("dep")
	if !listed || !reflect.DeepEqual(files, []string{"/work/dep/dep.go", "/cache/dep/cgo.go"}) {
		t.Fatalf("ImportFiles(dep) = %v, %t", files, listed)
	}
	if files, listed := ctx.ImportFiles("other"); listed || files != nil {
		t.Fatalf("ImportFiles(other) = %v, %t", files, listed)
	}
	if paths, listed := ctx.ImportPaths("dep");
		!listed || !reflect.DeepEqual(paths, []string{"fmt"}) {
		t.Fatalf("ImportPaths(dep) = %v, %t", paths, listed)
	}
}
