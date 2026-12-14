package analysis

import (
	"context"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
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
	// today, so the recompiled case guards the full load such sessions take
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

// TestPackageSessionRechecksFieldDeclarationsOnARootEdit edits a root so a
// type becomes a copy of another whose field a contract declares
// differently. A cold run rejects the contract; the session reusing its
// facts must too.
func TestPackageSessionRechecksFieldDeclarationsOnARootEdit(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "config"), 0o755); err != nil {
		t.Fatal(err)
	}
	writePackageSessionFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/project\n\ngo 1.26.0\n",
	)
	configPath := filepath.Join(root, "config", "config.go")
	configText := "package config\n\n// Config is a link.\ntype Config struct{ Next *Config }\n\n" +
		"// Alias is another link.\ntype Alias struct{ Next *Config }\n"
	writePackageSessionFixture(t, configPath, configText)
	set, err := contracts.ParseFiles(
		[]contracts.File{
			{
				Path: "contracts.toml",
				Bytes: []byte(
					"version = 1\n[[fields]]\nsymbol = \"example.com/project/config.Config.Next\"\nstate = \"nilable\"\n" +
						"[[fields]]\nsymbol = \"example.com/project/config.Alias.Next\"\nstate = \"non-nil\"\n",
				),
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	options := PackageLoadOptions{
		Dir: root,
		Patterns: []string{"file=" + configPath},
		Requirement: rules.RequireControlFlow,
		Tests: true,
		LoadEffectFacts: true,
		LoadNilabilityFacts: true,
		ModuleMode: ModuleReadonly,
		Contracts: set,
		Overlay: map[string][]byte{configPath: []byte(configText)},
	}
	session := NewPackageSession()
	if _, err := session.load(context.Background(), "1.26", options); err != nil {
		t.Fatal(err)
	}
	options.Overlay = map[string][]byte{
		configPath: []byte(
			"package config\n\n// Config is a link.\ntype Config struct{ Next *Config }\n\n" +
				"// Alias renames Config.\ntype Alias Config\n",
		),
	}
	_, sessionErr := session.load(context.Background(), "1.26", options)
	_, coldErr := LoadPackages(context.Background(), options)
	if coldErr == nil {
		t.Fatal("a cold load accepted conflicting field declarations")
	}
	if sessionErr == nil || sessionErr.Error() != coldErr.Error() {
		t.Fatalf("session load error %v, a cold load's %v", sessionErr, coldErr)
	}
}

// TestPackageSessionRechecksAMissingFieldOnARootEdit removes a field a
// contract declares; a cold run rejects the contract, and so must the
// session reusing its facts.
func TestPackageSessionRechecksAMissingFieldOnARootEdit(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "config"), 0o755); err != nil {
		t.Fatal(err)
	}
	writePackageSessionFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/project\n\ngo 1.26.0\n",
	)
	configPath := filepath.Join(root, "config", "config.go")
	configText := "package config\n\n// Config is a link.\ntype Config struct{ Next *Config }\n"
	writePackageSessionFixture(t, configPath, configText)
	set, err := contracts.ParseFiles(
		[]contracts.File{
			{
				Path: "contracts.toml",
				Bytes: []byte(
					"version = 1\n[[fields]]\nsymbol = \"example.com/project/config.Config.Next\"\nstate = \"nilable\"\n",
				),
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	options := PackageLoadOptions{
		Dir: root,
		Patterns: []string{"file=" + configPath},
		Requirement: rules.RequireControlFlow,
		Tests: true,
		LoadEffectFacts: true,
		LoadNilabilityFacts: true,
		ModuleMode: ModuleReadonly,
		Contracts: set,
		Overlay: map[string][]byte{configPath: []byte(configText)},
	}
	session := NewPackageSession()
	if _, err := session.load(context.Background(), "1.26", options); err != nil {
		t.Fatal(err)
	}
	options.Overlay = map[string][]byte{
		configPath: []byte(
			"package config\n\n// Config is a link.\ntype Config struct{ Prev *Config }\n",
		),
	}
	_, sessionErr := session.load(context.Background(), "1.26", options)
	_, coldErr := LoadPackages(context.Background(), options)
	if coldErr == nil {
		t.Fatal("a cold load accepted a declaration of a missing field")
	}
	if sessionErr == nil || sessionErr.Error() != coldErr.Error() {
		t.Fatalf("session load error %v, a cold load's %v", sessionErr, coldErr)
	}
}

// assertSessionRejectsLikeAColdLoad loads a session over p's config.go,
// then edits it to edited, and requires the session's error to equal a
// cold load's.
func assertSessionRejectsLikeAColdLoad(
	t *testing.T,
	root string,
	contract string,
	original string,
	edited string,
) PackageSessionStatistics {
	t.Helper()
	set, err := contracts.ParseFiles(
		[]contracts.File{{Path: "contracts.toml", Bytes: []byte(contract)}},
	)
	if err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(root, "p", "config.go")
	options := PackageLoadOptions{
		Dir: root,
		Patterns: []string{"file=" + configPath},
		Requirement: rules.RequireControlFlow,
		Tests: true,
		LoadEffectFacts: true,
		LoadNilabilityFacts: true,
		ModuleMode: ModuleReadonly,
		Contracts: set,
		Overlay: map[string][]byte{configPath: []byte(original)},
	}
	session := NewPackageSession()
	if _, err := session.load(context.Background(), "1.26", options); err != nil {
		t.Fatal(err)
	}
	options.Overlay = map[string][]byte{configPath: []byte(edited)}
	_, sessionErr := session.load(context.Background(), "1.26", options)
	_, coldErr := LoadPackages(context.Background(), options)
	if coldErr == nil {
		t.Fatal("a cold load accepted the edited contract target")
	}
	if sessionErr == nil || sessionErr.Error() != coldErr.Error() {
		t.Fatalf("session load error %v, a cold load's %v", sessionErr, coldErr)
	}
	return session.Statistics()
}

// writeRecheckProject writes package p with an internal test file and,
// with helper, an external test importing helper, which imports p without
// reading its fields, so the load recompiles helper for p's test and the
// session is not kept (DEVELOP-7454).
func writeRecheckProject(t *testing.T, root, config string, helper bool) {
	t.Helper()
	for _, directory := range []string{"p", "helper"} {
		if err := os.MkdirAll(filepath.Join(root, directory), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writePackageSessionFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/project\n\ngo 1.26.0\n",
	)
	writePackageSessionFixture(t, filepath.Join(root, "p", "config.go"), config)
	writePackageSessionFixture(
		t,
		filepath.Join(root, "p", "p_internal_test.go"),
		"package p\n\nvar _ Config\n",
	)
	if !helper {
		return
	}
	writePackageSessionFixture(
		t,
		filepath.Join(root, "p", "p_test.go"),
		"package p_test\n\nimport _ \"example.com/project/helper\"\n",
	)
	writePackageSessionFixture(
		t,
		filepath.Join(root, "helper", "helper.go"),
		"package helper\n\nimport \"example.com/project/p\"\n\nvar _ p.Config\n",
	)
}

// TestPackageSessionRechecksFieldsPastARetainedRootCopy removes a declared
// field from a root whose test recompiles a helper, which would still hold
// the old copy of the root. Such a session loads in full (DEVELOP-7454),
// and the error must match a cold load's.
func TestPackageSessionRechecksFieldsPastARetainedRootCopy(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	original := "package p\n\n// Config is a link.\ntype Config struct{ Next *Config }\n\nfunc F() {}\n"
	writeRecheckProject(t, root, original, true)
	statistics := assertSessionRejectsLikeAColdLoad(
		t,
		root,
		"version = 1\n[[fields]]\nsymbol = \"example.com/project/p.Config.Next\"\nstate = \"nilable\"\n",
		original,
		"package p\n\n// Config is a link.\ntype Config struct{ Prev *Config }\n\nfunc F() {}\n",
	)
	if statistics.IncrementalLoads != 0 {
		t.Fatalf(
			"session statistics = %#v: a root edit with a retained test-recompiled helper " +
				"reloaded incrementally; an incremental path must also leave the helper's " +
				"old root copy out of the contract re-check (DEVELOP-7454)",
			statistics,
		)
	}
}

// TestPackageSessionRechecksFunctionContractsOnARootEdit removes a function
// a contract declares, with no field declared; the session reusing its
// facts must reject the contract as a cold load does.
func TestPackageSessionRechecksFunctionContractsOnARootEdit(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	original := "package p\n\n// Config is a link.\ntype Config struct{ Next *Config }\n\nfunc F() {}\n"
	writeRecheckProject(t, root, original, false)
	statistics := assertSessionRejectsLikeAColdLoad(
		t,
		root,
		"version = 1\n[[functions]]\nsymbol = \"example.com/project/p.F\"\nnoreturn = true\n",
		original,
		"package p\n\n// Config is a link.\ntype Config struct{ Next *Config }\n",
	)
	// The edit took the reuse path's re-check, which loaded in full.
	if statistics.FullLoads != 2 || statistics.IncrementalLoads != 0 {
		t.Fatalf(
			"session statistics = %#v, want a full reload after the re-check",
			statistics,
		)
	}
}

// TestPackageSessionLoadsRetainedRootCopiesInFull edits a root whose
// external test imports a helper that imports the root, so the session
// would retain the helper with its own copy of the root: helper [p.test]
// when p's internal test recompiles it, or plain helper when p has no
// internal test. The session loads in full and gives a cold load's
// diagnostics and facts (DEVELOP-7454).
func TestPackageSessionLoadsRetainedRootCopiesInFull(t *testing.T) {
	t.Parallel()

	for _, layout := range
		[]struct {
			name string
			internalTest bool
			nested bool
		}{
			{"recompiled helper", true, false},
			{"helper", false, false},
			{"recompiled internal package of a helper", true, true},
			{"internal package of a helper", false, true},
		} {
		internalTest := layout.internalTest
		root := t.TempDir()
		original := "package p\n\n// Config is a link.\ntype Config struct{ Next *Config }\n"
		writeRecheckProject(t, root, original, true)
		if !internalTest {
			if err := os.Remove(filepath.Join(root, "p", "p_internal_test.go"));
				err != nil {
				t.Fatal(err)
			}
		}
		// The helper reaches the root only through its internal package,
		// which the session's available imports leave out.
		if layout.nested {
			nested := filepath.Join(root, "helper", "internal", "x")
			if err := os.MkdirAll(nested, 0o755); err != nil {
				t.Fatal(err)
			}
			writePackageSessionFixture(
				t,
				filepath.Join(nested, "x.go"),
				"package x\n\nimport \"example.com/project/p\"\n\nvar _ p.Config\n",
			)
			writePackageSessionFixture(
				t,
				filepath.Join(root, "helper", "helper.go"),
				"package helper\n\nimport _ \"example.com/project/helper/internal/x\"\n",
			)
		}
		configPath := filepath.Join(root, "p", "config.go")
		options := PackageLoadOptions{
			Dir: root,
			Patterns: []string{"./p"},
			Requirement: rules.RequireControlFlow,
			Tests: true,
			LoadEffectFacts: true,
			LoadNilabilityFacts: true,
			ModuleMode: ModuleReadonly,
			Overlay: map[string][]byte{configPath: []byte(original)},
		}
		session := NewPackageSession()
		first, err := session.load(context.Background(), "1.26", options)
		if err != nil {
			t.Fatal(err)
		}
		helperPath := "example.com/project/helper"
		if layout.nested {
			helperPath = "example.com/project/helper/internal/x"
		}
		recompiled := false
		packages.Visit(
			first.Packages,
			nil,
			func(pkg *packages.Package) {
				recompiled = recompiled ||
					pkg.PkgPath == helperPath && pkg.ForTest != ""
			},
		)
		if recompiled != internalTest {
			t.Fatalf("%s: helper recompiled = %t", layout.name, recompiled)
		}
		options.Overlay = map[string][]byte{
			configPath: []byte(original + "\nfunc G() {}\n"),
		}
		rebuilt, err := session.load(context.Background(), "1.26", options)
		if err != nil {
			t.Fatal(err)
		}
		cold, err := LoadPackages(context.Background(), options)
		if err != nil {
			t.Fatal(err)
		}
		if statistics := session.Statistics();
			statistics.FullLoads != 2 || statistics.IncrementalLoads != 0 {
			t.Fatalf(
				"%s: session statistics = %#v, want a full reload",
				layout.name,
				statistics,
			)
		}
		if !reflect.DeepEqual(rebuilt.Diagnostics, cold.Diagnostics) ||
			rebuilt.effectFacts.digest() != cold.effectFacts.digest() {
			t.Errorf(
				"%s: the session's diagnostics or facts differ from a cold load's",
				layout.name,
			)
		}
	}
}

// TestPackageSessionResolvesLayerFieldsAgainstEditedOwners edits a root
// so Alias becomes a copy of Config, which makes the contract's
// Alias.Next declaration cover Config.Next too. A helper the root's
// external test imports reads Config.Next, so its summary changes. The
// helper imports the root, so the session loads in full and gives the
// facts a cold load gives (DEVELOP-7452, DEVELOP-7454).
func TestPackageSessionResolvesLayerFieldsAgainstEditedOwners(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	for _, directory := range []string{"p", "helper"} {
		if err := os.MkdirAll(filepath.Join(root, directory), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writePackageSessionFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/project\n\ngo 1.26.0\n",
	)
	configPath := filepath.Join(root, "p", "config.go")
	original := "package p\n\n// Config is a link.\ntype Config struct{ Next *Config }\n\n" +
		"// Alias is another link.\ntype Alias struct{ Next *Config }\n"
	writePackageSessionFixture(t, configPath, original)
	writePackageSessionFixture(
		t,
		filepath.Join(root, "p", "p_test.go"),
		"package p_test\n\nimport _ \"example.com/project/helper\"\n",
	)
	writePackageSessionFixture(
		t,
		filepath.Join(root, "helper", "helper.go"),
		"package helper\n\nimport \"example.com/project/p\"\n\n" +
			"// Next returns the link after config.\n" +
			"func Next(config *p.Config) *p.Config { return config.Next }\n",
	)
	set, err := contracts.ParseFiles(
		[]contracts.File{
			{
				Path: "contracts.toml",
				Bytes: []byte(
					"version = 1\n[[fields]]\nsymbol = \"example.com/project/p.Alias.Next\"\nstate = \"non-nil\"\n",
				),
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	options := PackageLoadOptions{
		Dir: root,
		Patterns: []string{"./p"},
		Requirement: rules.RequireControlFlow,
		Tests: true,
		LoadEffectFacts: true,
		LoadNilabilityFacts: true,
		ModuleMode: ModuleReadonly,
		Contracts: set,
		Overlay: map[string][]byte{configPath: []byte(original)},
	}
	session := NewPackageSession()
	before, err := session.load(context.Background(), "1.26", options)
	if err != nil {
		t.Fatal(err)
	}
	// edit reloads config.go as source; it returns the session's facts,
	// a cold load's, and how many nilability programs the session built.
	edit := func(source string) (*nativeEffectFacts, *nativeEffectFacts, int) {
		t.Helper()
		options.Overlay = map[string][]byte{configPath: []byte(source)}
		rebuilt, err := session.load(context.Background(), "1.26", options)
		if err != nil {
			t.Fatal(err)
		}
		cold, err := LoadPackages(context.Background(), options)
		if err != nil {
			t.Fatal(err)
		}
		return rebuilt.effectFacts, cold.effectFacts, rebuilt.effectFacts.nilabilityPrograms
	}
	rebuilt, cold, programs := edit(
		"package p\n\n// Config is a link.\ntype Config struct{ Next *Config }\n\n" +
			"// Alias renames Config.\ntype Alias Config\n",
	)
	if before.effectFacts.digest() == cold.digest() {
		t.Fatal("the edit does not change the helper's facts, so the test proves nothing")
	}
	if programs == 0 ||
		rebuilt.digest() != cold.digest() ||
		session.Statistics().IncrementalLoads != 0 {
		t.Errorf(
			"session facts differ from a cold load's after an owner edit (statistics %#v)",
			session.Statistics(),
		)
	}
}
