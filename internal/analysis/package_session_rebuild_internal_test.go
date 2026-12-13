package analysis

import (
	"context"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/contracts"
	"github.com/faustbrian/glippy/internal/rules"
	"golang.org/x/tools/go/packages"
)

// TestPackageSessionDependencyEditRebuildsFactsAsAColdLoad edits a
// dependency without adding an import. The session rebuilds its effect
// facts, which must equal a cold load's:
//
//   - d.Die calls log.Fatal, a noreturn bound through the library models;
//   - w writes d.Default, and the root r writes d.Other, which d.GetOther
//     returns, both package variables of another package;
//   - r has an internal test, a test variant of its own, and with a
//     recompiled helper its external test imports b, which imports r;
//   - every fact, through the facts' digest, the layers' digest and the
//     layers whose nilability they solved.
func TestPackageSessionDependencyEditRebuildsFactsAsAColdLoad(t *testing.T) {
	t.Parallel()

	for _, recompiled := range []bool{false, true} {
		t.Run(
			fmt.Sprintf("recompiled helper %t", recompiled),
			func(t *testing.T) {
				t.Parallel()
				assertDependencyEditRebuild(t, recompiled)
			},
		)
	}
}

func assertDependencyEditRebuild(t *testing.T, recompiled bool) {
	t.Helper()
	root := t.TempDir()
	writeDependencyEditFixture(t, root, recompiled)
	dependency := filepath.Join(root, "d", "d.go")
	// d.Close's contract closes its file although its body does not, so w's
	// forwarding Done closes it only when d's facts, contract first, are
	// known before w is solved.
	contractSet, err := contracts.ParseFiles(
		[]contracts.File{
			{
				Path: "contracts.toml",
				Bytes: []byte(
					"version = 1\n[[functions]]\nsymbol = \"example.com/m/d.Close\"\ncloses = [0]\n",
				),
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	options := PackageLoadOptions{
		Contracts: contractSet,
		Dir: root,
		Patterns: []string{"file=" + filepath.Join(root, "r", "r.go")},
		Requirement: rules.RequireControlFlow,
		Tests: true,
		LoadEffectFacts: true,
		LoadNilabilityFacts: true,
		ModuleMode: ModuleReadonly,
	}
	// An editor sends the open document as an overlay, which makes the
	// load parse every dependency from source, so the session can keep
	// the mutable dependencies' sources.
	consumer := filepath.Join(root, "r", "r.go")
	text, err := os.ReadFile(consumer)
	if err != nil {
		t.Fatal(err)
	}
	options.Overlay = map[string][]byte{consumer: text}
	session := NewPackageSession()
	if _, err := session.load(context.Background(), "1.26", options); err != nil {
		t.Fatal(err)
	}
	writePackageSessionFixture(
		t,
		dependency,
		"package d\n\nimport (\n\t\"log\"\n\t\"os\"\n)\n\nvar Default = new(int)\n\nvar Other = new(int)\n\nfunc GetOther() *int { return Other }\n\nfunc Close(f *os.File) { _ = f }\n\n// Die stops.\nfunc Die() { log.Fatal(\"die\") }\n",
	)
	rebuilt, err := session.load(context.Background(), "1.26", options)
	if err != nil {
		t.Fatal(err)
	}
	// A session whose roots' test recompiles a local package loads in full
	// today, so the recompiled case only guards a future incremental path
	// (freshLayersMatchColdLoad); either way the facts must match a cold
	// load's.
	if statistics := session.Statistics(); !recompiled && statistics.IncrementalLoads != 1 {
		t.Fatalf("session statistics = %#v, want an incremental rebuild", statistics)
	}
	cold, err := LoadPackages(context.Background(), options)
	if err != nil {
		t.Fatal(err)
	}
	got, want := rebuilt.effectFacts, cold.effectFacts
	if !maps.Equal(got.noReturns, want.noReturns) {
		t.Errorf("noreturns = %v, a cold load's %v", got.noReturns, want.noReturns)
	}
	if !maps.Equal(got.foreignWrittenGlobals, want.foreignWrittenGlobals) ||
		len(want.foreignWrittenGlobals) == 0 {
		t.Errorf(
			"foreign writes = %v, a cold load's %v",
			got.foreignWrittenGlobals,
			want.foreignWrittenGlobals,
		)
	}
	if got.digest() != want.digest() {
		t.Errorf("effect facts digest differs from a cold load's")
	}
	if got.layers != want.layers {
		t.Errorf("layers digest differs from a cold load's")
	}
	if !maps.Equal(got.layerNilability, want.layerNilability) {
		t.Errorf(
			"layer nilability = %v, a cold load's %v",
			got.layerNilability,
			want.layerNilability,
		)
	}
	tested := func(facts *nativeEffectFacts) []string {
		var result []string
		for variant, under := range facts.testVariants {
			result = append(result, variant.Path() + " for " + under)
		}
		slices.Sort(result)
		return result
	}
	if !slices.Equal(tested(got), tested(want)) || len(tested(want)) == 0 {
		t.Errorf("test variants = %q, a cold load's %q", tested(got), tested(want))
	}
	if !slices.ContainsFunc(
		slices.Collect(maps.Keys(want.noReturns)),
		func(identity string) bool {
			return strings.Contains(identity, "m/d.Die(")
		},
	) {
		t.Errorf("a cold load's noreturns %v omit d.Die", want.noReturns)
	}
}

func writeDependencyEditFixture(t *testing.T, root string, recompiled bool) {
	for _, directory := range []string{"r", "d", "w", "b"} {
		if err := os.MkdirAll(filepath.Join(root, directory), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writePackageSessionFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/m\n\ngo 1.26.0\n",
	)
	dependency := filepath.Join(root, "d", "d.go")
	writePackageSessionFixture(
		t,
		dependency,
		"package d\n\nimport (\n\t\"log\"\n\t\"os\"\n)\n\nvar Default = new(int)\n\nvar Other = new(int)\n\nfunc GetOther() *int { return Other }\n\nfunc Close(f *os.File) { _ = f }\n\nfunc Die() { log.Fatal(\"die\") }\n",
	)
	writePackageSessionFixture(
		t,
		filepath.Join(root, "w", "w.go"),
		"package w\n\nimport (\n\t\"os\"\n\n\t\"example.com/m/d\"\n)\n\nfunc init() { d.Default = nil }\n\n" +
			"// Done forwards to d.Close, whose contract closes its file.\nfunc Done(f *os.File) { d.Close(f) }\n",
	)
	writePackageSessionFixture(
		t,
		filepath.Join(root, "r", "r.go"),
		"package r\n\nimport (\n\t\"example.com/m/d\"\n\t_ \"example.com/m/w\"\n)\n\n" +
			"func init() { d.Other = nil }\n\n" +
			"func Use() int {\n\tif d.Default == nil {\n\t\td.Die()\n\t}\n\treturn *d.Default + *d.GetOther()\n}\n",
	)
	writePackageSessionFixture(
		t,
		filepath.Join(root, "r", "r_internal_test.go"),
		"package r\n\nfunc helper() int { return Use() }\n",
	)
	if recompiled {
		// r's external test imports b, which imports r, so b is recompiled
		// for r's test.
		writePackageSessionFixture(
			t,
			filepath.Join(root, "b", "b.go"),
			"package b\n\nimport \"example.com/m/r\"\n\nfunc Value() int { return r.Use() }\n",
		)
		writePackageSessionFixture(
			t,
			filepath.Join(root, "r", "r_test.go"),
			"package r_test\n\nimport \"example.com/m/b\"\n\nvar _ = b.Value\n",
		)
	}
}

// TestFreshLayersMatchColdLoad covers the rebuild's guard: a fresh local
// package recompiled for a root's test is not a layer a cold load loads.
func TestFreshLayersMatchColdLoad(t *testing.T) {
	t.Parallel()

	root := &packages.Package{
		ID: "example.com/m/r [example.com/m/r.test]",
		ForTest: "example.com/m/r",
	}
	ordinary := &packages.Package{ID: "example.com/m/d", PkgPath: "example.com/m/d"}
	recompiled := &packages.Package{
		ID: "example.com/m/b [example.com/m/r.test]",
		PkgPath: "example.com/m/b",
		ForTest: "example.com/m/r",
	}
	roots := []*packages.Package{root}
	if !freshLayersMatchColdLoad(
		roots,
		map[string]*packages.Package{root.ID: root, ordinary.ID: ordinary},
	) {
		t.Error("ordinary fresh packages and a test root do not match a cold load")
	}
	if freshLayersMatchColdLoad(
		roots,
		map[string]*packages.Package{recompiled.ID: recompiled},
	) {
		t.Error("a recompiled fresh package matches a cold load")
	}
	// The root imports a versioned module nested under its own module's
	// path, which the session never refreshes.
	nested := &packages.Package{ID: "example.com/m/sub/x", PkgPath: "example.com/m/sub/x"}
	importer := &packages.Package{
		ID: "example.com/m/r",
		PkgPath: "example.com/m/r",
		Module: &packages.Module{Path: "example.com/m", Main: true},
		Imports: map[string]*packages.Package{nested.PkgPath: nested},
	}
	if freshLayersMatchColdLoad([]*packages.Package{importer}, map[string]*packages.Package{}) {
		t.Error("a layer the session never refreshed matches a cold load")
	}
	if !freshLayersMatchColdLoad(
		[]*packages.Package{importer},
		map[string]*packages.Package{nested.ID: nested},
	) {
		t.Error("a refreshed layer does not match a cold load")
	}
	// A fresh local package outside the roots' local closure is not a layer
	// a cold load solves.
	stray := &packages.Package{ID: "example.com/m/stray", PkgPath: "example.com/m/stray"}
	if freshLayersMatchColdLoad(
		[]*packages.Package{importer},
		map[string]*packages.Package{nested.ID: nested, stray.ID: stray},
	) {
		t.Error("a fresh package outside the closure matches a cold load")
	}
}

// TestSessionRebuildSkipsOnlyCoveredLayerResolution covers when the
// rebuild skips a layer's own contract and model resolution: only when
// the roots reach every package the layer does.
func TestSessionRebuildSkipsOnlyCoveredLayerResolution(t *testing.T) {
	t.Parallel()

	shared := &packages.Package{ID: "example.com/m/shared", PkgPath: "example.com/m/shared"}
	extra := &packages.Package{ID: "example.com/logger", PkgPath: "example.com/logger"}
	layer := &packages.Package{
		ID: "example.com/m/d",
		PkgPath: "example.com/m/d",
		Imports: map[string]*packages.Package{shared.PkgPath: shared},
	}
	root := &packages.Package{
		ID: "example.com/m/r",
		PkgPath: "example.com/m/r",
		Imports: map[string]*packages.Package{layer.PkgPath: layer},
	}
	reached := reachedPackagePaths([]*packages.Package{root})
	if !pathsCovered(reachedPackagePaths([]*packages.Package{layer}), reached) {
		t.Error("a layer the roots reach entirely is not covered")
	}
	wider := &packages.Package{
		ID: layer.ID,
		PkgPath: layer.PkgPath,
		Imports: map[string]*packages.Package{shared.PkgPath: shared, extra.PkgPath: extra},
	}
	if pathsCovered(reachedPackagePaths([]*packages.Package{wider}), reached) {
		t.Error("a layer importing a package the roots do not reach is covered")
	}
}

// TestPackageSessionRebuildSolvesNilabilityInOneProgram counts the SSA
// programs a dependency-edit rebuild builds for nilability: its fresh
// packages d and w sit at two heights, and one program solves both. It
// counts the rebuilt facts' own programs.
func TestPackageSessionRebuildSolvesNilabilityInOneProgram(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeDependencyEditFixture(t, root, false)
	dependency := filepath.Join(root, "d", "d.go")
	consumer := filepath.Join(root, "r", "r.go")
	text, err := os.ReadFile(consumer)
	if err != nil {
		t.Fatal(err)
	}
	options := PackageLoadOptions{
		Dir: root,
		Patterns: []string{"file=" + consumer},
		Requirement: rules.RequireControlFlow,
		Tests: true,
		LoadEffectFacts: true,
		LoadNilabilityFacts: true,
		ModuleMode: ModuleReadonly,
		Overlay: map[string][]byte{consumer: text},
	}
	session := NewPackageSession()
	if _, err := session.load(context.Background(), "1.26", options); err != nil {
		t.Fatal(err)
	}
	original, err := os.ReadFile(dependency)
	if err != nil {
		t.Fatal(err)
	}
	writePackageSessionFixture(t, dependency, string(original) + "\n// edited\n")
	rebuilt, err := session.load(context.Background(), "1.26", options)
	if err != nil {
		t.Fatal(err)
	}
	if statistics := session.Statistics(); statistics.IncrementalLoads != 1 {
		t.Fatalf("session statistics = %#v, want an incremental rebuild", statistics)
	}
	if builds := rebuilt.effectFacts.nilabilityPrograms; builds != 1 {
		t.Fatalf("the rebuild built %d nilability programs, want 1", builds)
	}
}

// TestPackageSessionDropsRemovedTestVariantWrites has dep's external test
// set dep.Default, which dep's in-package test variant declares, and an
// edit to the test remove the write but keep the import. The session must
// then load its facts again, since the variant's summaries read Default
// as Unknown only while the write exists, so its foreign writes equal a
// cold load's of the edited tree (DEVELOP-7439).
func TestPackageSessionDropsRemovedTestVariantWrites(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	external := filepath.Join(root, "dep", "dep_test.go")
	header := "package dep_test\n\nimport \"example.com/m/dep\"\n\n"
	original := header + "func use() {\n\tdep.Default = &dep.T{}\n\t_ = dep.Get().F\n}\n"
	for path, contents := range
		map[string]string{
			filepath.Join(root, "go.mod"): "module example.com/m\n\ngo 1.26.0\n",
			filepath.Join(
				root,
				"dep",
				"dep.go",
			): "package dep\n\ntype T struct{ F int }\n\n" +
				"var Default *T\n\nfunc Get() *T { return Default }\n",
			filepath.Join(root, "dep", "internal_test.go"): "package dep\n",
			external: original,
		} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		writePackageSessionFixture(t, path, contents)
	}
	options := PackageLoadOptions{
		Dir: root,
		Patterns: []string{"file=" + external},
		Requirement: rules.RequireControlFlow,
		Tests: true,
		LoadEffectFacts: true,
		LoadNilabilityFacts: true,
		ModuleMode: ModuleReadonly,
		// An editor sends the open document as an overlay.
		Overlay: map[string][]byte{external: []byte(original)},
	}
	session := NewPackageSession()
	loaded, err := session.load(context.Background(), "1.26", options)
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.effectFacts.foreignWrittenGlobals) == 0 {
		t.Fatal("the external test's write into dep.Default was not noted")
	}
	edited := header + "func use() {\n\t_ = dep.Get().F\n}\n"
	options.Overlay = map[string][]byte{external: []byte(edited)}
	reloaded, err := session.load(context.Background(), "1.26", options)
	if err != nil {
		t.Fatal(err)
	}
	if statistics := session.Statistics(); statistics.IncrementalLoads != 1 {
		t.Fatalf("session statistics = %#v, want an incremental reload", statistics)
	}
	cold, err := LoadPackages(context.Background(), options)
	if err != nil {
		t.Fatal(err)
	}
	got, want := reloaded.effectFacts, cold.effectFacts
	if !maps.Equal(got.foreignWrittenGlobals, want.foreignWrittenGlobals) {
		t.Errorf(
			"foreign writes = %q, a cold load's %q",
			slices.Sorted(maps.Keys(got.foreignWrittenGlobals)),
			slices.Sorted(maps.Keys(want.foreignWrittenGlobals)),
		)
	}
	if got.digest() != want.digest() {
		t.Errorf("effect facts digest differs from a cold load's")
	}
}
