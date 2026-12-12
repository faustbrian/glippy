package analysis

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/tools/go/packages"

	"github.com/faustbrian/glippy/internal/cache"
)

// TestAddPackageModuleComponentsReadsEachModuleOnce covers go/packages,
// which decodes a module once per package: two packages of one module
// carry equal modules behind different pointers, and the module's files
// are still read once.
func TestAddPackageModuleComponentsReadsEachModuleOnce(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	goMod := filepath.Join(root, "go.mod")
	if err := os.WriteFile(goMod, []byte("module example.com/app\n\ngo 1.26.0\n"), 0o600);
		err != nil {
		t.Fatal(err)
	}
	module := func() *packages.Module {
		return &packages.Module{
			Path: "example.com/app",
			Main: true,
			Dir: root,
			GoMod: goMod,
		}
	}
	added := map[string]int{}
	err := addPackageModuleComponents(
		func(component cache.Component) error {
			added[string(component.Kind) + ":" + component.Identity]++
			return nil
		},
		PackageLoadOptions{Dir: root, Env: []string{"GOWORK=off"}},
		[]*packages.Package{{Module: module()}, {Module: module()}},
	)
	if err != nil {
		t.Fatal(err)
	}
	for _, identity := range []string{"module:metadata:example.com/app@", "module:" + goMod} {
		if added[identity] != 1 {
			t.Fatalf(
				"component %q added %d times, want 1: %v",
				identity,
				added[identity],
				added,
			)
		}
	}
}
