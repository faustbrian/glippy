package analysis

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/tools/go/packages"

	"github.com/faustbrian/glippy/internal/rules"
)

// TestListedEffectLayersMatchALoadsLayers covers the listing-derived layer
// identity the root keys use: it names the same local non-root packages,
// through a directory replacement and a chain of local imports, that a
// full load's effect layers load.
func TestListedEffectLayersMatchALoadsLayers(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	write := func(path, contents string) {
		t.Helper()
		full := filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(
		"app/go.mod",
		"module example.com/app\n\ngo 1.26.0\n\nrequire example.com/lib v0.0.0\n\nreplace example.com/lib => ../lib\n",
	)
	write(
		"app/main.go",
		"package main\n\nimport \"example.com/lib/a\"\n\nfunc main() { a.A() }\n",
	)
	write(
		"app/main_test.go",
		"package main\n\nimport \"testing\"\n\nfunc TestMain(t *testing.T) {}\n",
	)
	write("lib/go.mod", "module example.com/lib\n\ngo 1.26.0\n")
	write("lib/a/a.go", "package a\n\nimport \"example.com/lib/b\"\n\nfunc A() { b.B() }\n")
	write("lib/b/b.go", "package b\n\nfunc B() { panic(1) }\n")
	write("lib/c/c.go", "package c\n\nfunc C() {}\n")
	directory := filepath.Join(root, "app")
	environment := append(os.Environ(), "GOFLAGS=-mod=readonly", "GOENV=off", "CGO_ENABLED=0")
	// Each combination of tests and dependency syntax must list the layers
	// its full load loads.
	for _, variant := range
		[]struct {
			tests, syntax bool
		}{
			{tests: false, syntax: false},
			{tests: true, syntax: false},
			{tests: false, syntax: true},
			{tests: true, syntax: true},
		} {
		listed, err := packages.Load(
			&packages.Config{
				Mode: packageFactGraphLoadMode | packages.NeedForTest,
				Dir: directory,
				Env: environment,
				Tests: variant.tests,
			},
			"./...",
		)
		if err != nil {
			t.Fatal(err)
		}
		listedRoots, err := canonicalPackages(listed)
		if err != nil {
			t.Fatal(err)
		}
		loaded, err := LoadPackages(
			context.Background(),
			PackageLoadOptions{
				Dir: directory,
				Patterns: []string{"./..."},
				Tests: variant.tests,
				LoadDependencySyntax: variant.syntax,
				ModuleMode: ModuleReadonly,
				Env: environment,
				Requirement: rules.RequireTypes,
				LoadEffectFacts: true,
				rootEffectLayer: true,
			},
		)
		if err != nil {
			t.Fatal(err)
		}
		if loaded.effectFacts == nil {
			t.Fatalf("%+v: the load derived no effect facts", variant)
		}
		listedLayers, err := listedEffectLayers(listedRoots, true)
		if err != nil {
			t.Fatal(err)
		}
		none, err := listedEffectLayers(listedRoots[:0], true)
		if err != nil {
			t.Fatal(err)
		}
		if listedLayers != loaded.effectFacts.layers {
			t.Fatalf(
				"%+v: listed effect layers %x, a full load's %x",
				variant,
				listedLayers,
				loaded.effectFacts.layers,
			)
		}
		if listedLayers == none {
			t.Fatalf("%+v: the fixture has no effect layers to compare", variant)
		}
	}
}
