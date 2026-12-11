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
	write(
		"lib/b/b.go",
		"package b\n\nimport \"strings\"\n\nfunc B() { panic(strings.ToUpper(\"b\")) }\n",
	)
	write("lib/c/c.go", "package c\n\nfunc C() {}\n")
	directory := filepath.Join(root, "app")
	environment := append(os.Environ(), "GOFLAGS=-mod=readonly", "GOENV=off", "CGO_ENABLED=0")
	listed, err := packages.Load(
		&packages.Config{
			Mode: packageFactGraphLoadMode | packages.NeedForTest,
			Dir: directory,
			Env: environment,
			Tests: true,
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
			Tests: true,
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
		t.Fatal("the load derived no effect facts")
	}
	if got, want := listedEffectLayers(
		listedRoots,
		effectModulePrefixes(listedRoots),
		true,
	), loaded.effectFacts.layers;
		got != want {
		t.Fatalf("listed effect layers %x, a full load's %x", got, want)
	}
	if listedEffectLayers(listedRoots, effectModulePrefixes(listedRoots), true) ==
		listedEffectLayers(listedRoots[:0], nil, true) {
		t.Fatal("the fixture has no effect layers to compare")
	}
	// A load given the whole run's module prefixes follows them, as a load
	// of only some roots must, and still matches the listing.
	prefixes := append(effectModulePrefixes(listedRoots), "strings")
	widened, err := LoadPackages(
		context.Background(),
		PackageLoadOptions{
			Dir: directory,
			Patterns: []string{"./..."},
			Tests: true,
			ModuleMode: ModuleReadonly,
			Env: environment,
			Requirement: rules.RequireTypes,
			LoadEffectFacts: true,
			rootEffectLayer: true,
			effectPrefixes: prefixes,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := listedEffectLayers(listedRoots, prefixes, true), widened.effectFacts.layers;
		got != want || got == loaded.effectFacts.layers {
		t.Fatalf(
			"widened listed layers %x, load's %x, unwidened %x",
			got,
			want,
			loaded.effectFacts.layers,
		)
	}
}
