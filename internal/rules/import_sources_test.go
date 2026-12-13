package rules_test

import (
	"errors"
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
