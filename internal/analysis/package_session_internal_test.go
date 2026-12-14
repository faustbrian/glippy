package analysis

import (
	"bytes"
	"context"
	"errors"
	"go/token"
	"go/types"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/faustbrian/glippy/internal/contracts"
	"github.com/faustbrian/glippy/internal/nilability"
	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/source"
	"golang.org/x/tools/go/packages"
)

func TestPackageSessionInvalidationDoesNotWaitForFullLoad(t *testing.T) {
	t.Parallel()

	started := make(chan struct{})
	release := make(chan struct{})
	loadError := errors.New("stopped test package load")
	session := NewPackageSession()
	session.loadPackages = func(
		context.Context,
		PackageLoadOptions,
	) (PackageLoadResult, error) {
		close(started)
		<-release
		return PackageLoadResult{}, loadError
	}
	loadDone := make(chan error, 1)
	go func() {
		_, err := session.load(context.Background(), "1.26", PackageLoadOptions{})
		loadDone <- err
	}()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		close(release)
		t.Fatal("timed out waiting for full package load")
	}
	invalidationDone := make(chan struct{})
	go func() {
		session.InvalidateAll()
		close(invalidationDone)
	}()
	returnedPromptly := false
	select {
	case <-invalidationDone:
		returnedPromptly = true
	case <-time.After(200 * time.Millisecond):
	}
	close(release)
	if err := <-loadDone; !errors.Is(err, loadError) {
		t.Fatalf("full package load error = %v, want %v", err, loadError)
	}
	if !returnedPromptly {
		<-invalidationDone
		t.Fatal("package session invalidation waited for a full package load")
	}
}

func TestPackageSessionBoundsRetainedGraphsByRecencyAndBytes(t *testing.T) {
	t.Parallel()

	session := NewPackageSession()
	for index := 0; index < maximumPackageSessionEntries + 2; index++ {
		var key packageSessionKey
		key[0] = byte(index)
		session.entries[key] = packageSessionEntry{
			accountedBytes: 1,
			used: uint64(index + 1),
		}
	}
	session.bound()
	if len(session.entries) != maximumPackageSessionEntries {
		t.Fatalf(
			"bounded package session entries = %d, want %d",
			len(session.entries),
			maximumPackageSessionEntries,
		)
	}
	for index := 0; index < 2; index++ {
		var key packageSessionKey
		key[0] = byte(index)
		if _, found := session.entries[key]; found {
			t.Fatalf("least-recently-used package session entry %d was retained", index)
		}
	}

	var olderKey, newerKey packageSessionKey
	olderKey[0] = 1
	newerKey[0] = 2
	session.entries = map[packageSessionKey]packageSessionEntry{
		olderKey: {accountedBytes: maximumPackageSessionBytes * 3 / 4, used: 1},
		newerKey: {accountedBytes: maximumPackageSessionBytes * 3 / 4, used: 2},
	}
	session.bound()
	if len(session.entries) != 1 {
		t.Fatalf("byte-bounded package session entries = %d, want 1", len(session.entries))
	}
	if _, found := session.entries[newerKey]; !found {
		t.Fatal("newer package session entry was evicted before the older entry")
	}
}

func TestPackageSessionRejectsGeneratedCompiledTestRoots(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	path := filepath.Join(root, "source.go")
	file, err := source.Load(path, []byte("package sample\n"))
	if err != nil {
		t.Fatal(err)
	}
	base := &packages.Package{
		ID: "example.com/sample",
		Name: "sample",
		PkgPath: "example.com/sample",
		Dir: root,
		GoFiles: []string{path},
		CompiledGoFiles: []string{path},
		Fset: token.NewFileSet(),
		Types: types.NewPackage("example.com/sample", "sample"),
		TypesInfo: &types.Info{},
		TypesSizes: types.SizesFor("gc", "amd64"),
		Imports: map[string]*packages.Package{},
	}
	loaded := PackageLoadResult{
		Packages: []*packages.Package{base},
		Sources: PackageSourceSet{
			paths: []string{path},
			files: map[string]*source.File{path: file},
		},
	}
	testVariant := *base
	testVariant.ForTest = "example.com/sample"
	cgoRoot := testVariant
	cgoRoot.CompiledGoFiles = append(
		cgoRoot.CompiledGoFiles,
		filepath.Join(root, "_cgo_gotypes.go"),
	)
	loaded.Packages = []*packages.Package{&cgoRoot}
	if _, retained := newPackageSessionEntry(loaded, PackageLoadOptions{Dir: root}); retained {
		t.Fatal("cgo-generated compiled root was retained for incremental type checking")
	}
}

func TestPackageSessionRootFamilyRejectsMalformedAndAmbiguousVariants(t *testing.T) {
	t.Parallel()

	base := &packages.Package{
		ID: "example.com/sample",
		PkgPath: "example.com/sample",
		Name: "sample",
	}
	internal := &packages.Package{
		ID: "example.com/sample [example.com/sample.test]",
		PkgPath: "example.com/sample",
		Name: "sample",
		ForTest: "example.com/sample",
	}
	external := &packages.Package{
		ID: "example.com/sample_test [example.com/sample.test]",
		PkgPath: "example.com/sample_test",
		Name: "sample_test",
		ForTest: "example.com/sample",
	}
	tests := []struct {
		name string
		roots []*packages.Package
		wantIDs []string
	}{
		{name: "empty"},
		{
			name: "internal only",
			roots: []*packages.Package{internal},
			wantIDs: []string{internal.ID},
		},
		{
			name: "external only",
			roots: []*packages.Package{external},
			wantIDs: []string{external.ID},
		},
		{
			name: "complete family is ordered",
			roots: []*packages.Package{external, internal, base},
			wantIDs: []string{base.ID, internal.ID, external.ID},
		},
		{
			name: "too many roots",
			roots: []*packages.Package{base, internal, external, base},
		},
		{name: "duplicate rank", roots: []*packages.Package{base, base}},
		{
			name: "duplicate identity across ranks",
			roots: []*packages.Package{
				base,
				{
					ID: base.ID,
					PkgPath: internal.PkgPath,
					Name: internal.Name,
					ForTest: internal.ForTest,
				},
			},
		},
		{
			name: "mismatched test owner",
			roots: []*packages.Package{
				base,
				{
					ID: "example.com/sample [example.com/other.test]",
					PkgPath: "example.com/sample",
					Name: "sample",
					ForTest: "example.com/other",
				},
			},
		},
		{
			name: "mismatched external name",
			roots: []*packages.Package{
				base,
				{
					ID: "example.com/sample_test [example.com/sample.test]",
					PkgPath: "example.com/sample_test",
					Name: "other_test",
					ForTest: "example.com/sample",
				},
			},
		},
	}
	for _, test := range tests {
		t.Run(
			test.name,
			func(t *testing.T) {
				t.Parallel()
				family, ok := packageSessionRootFamily(test.roots)
				if len(test.wantIDs) == 0 {
					if ok {
						t.Fatalf(
							"root family = %#v, want rejection",
							family,
						)
					}
					return
				}
				if !ok || len(family) != len(test.wantIDs) {
					t.Fatalf(
						"root family = %#v, want IDs %#v",
						family,
						test.wantIDs,
					)
				}
				for index, id := range test.wantIDs {
					if family[index].ID != id {
						t.Fatalf(
							"root family[%d].ID = %q, want %q",
							index,
							family[index].ID,
							id,
						)
					}
				}
			},
		)
	}
}

func TestPackageSessionVariantImportsRequireSelectedFreshRoot(t *testing.T) {
	t.Parallel()

	base := &packages.Package{
		ID: "example.com/sample",
		PkgPath: "example.com/sample",
		Name: "sample",
	}
	internal := &packages.Package{
		ID: "example.com/sample [example.com/sample.test]",
		PkgPath: "example.com/sample",
		Name: "sample",
		ForTest: "example.com/sample",
	}
	external := &packages.Package{
		ID: "example.com/sample_test [example.com/sample.test]",
		PkgPath: "example.com/sample_test",
		Name: "sample_test",
		ForTest: "example.com/sample",
		Imports: map[string]*packages.Package{"example.com/sample": internal},
	}
	if !validPackageSessionVariantImports([]*packages.Package{base, internal, external}) {
		t.Fatal("complete test family rejected its selected internal import")
	}
	if validPackageSessionVariantImports([]*packages.Package{base, external}) {
		t.Fatal("partial test family accepted an unselected internal import")
	}
	if !validPackageSessionVariantImports([]*packages.Package{external}) {
		t.Fatal("isolated external test root rejected its closed dependency")
	}
}

func TestPackageSessionRebindsExternalTestImportToFreshInternalVariant(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	modulePath := filepath.Join(root, "go.mod")
	productionPath := filepath.Join(root, "sample.go")
	internalTestPath := filepath.Join(root, "sample_test.go")
	externalTestPath := filepath.Join(root, "external_test.go")
	writePackageSessionFixture(t, modulePath, "module example.com/sample\n\ngo 1.26.0\n")
	originalProduction := "package sample\n\nfunc Value() int { return 1 }\n"
	changedProduction := "package sample\n\nfunc Value() string { return \"value\" }\n"
	writePackageSessionFixture(t, productionPath, originalProduction)
	writePackageSessionFixture(
		t,
		internalTestPath,
		"package sample\n\nfunc TestInternal() { _ = Value() }\n",
	)
	originalExternal := `package sample_test

import sample "example.com/sample"

var _ int = sample.Value()
`
	changedExternal := `package sample_test

import sample "example.com/sample"

var _ string = sample.Value()
`
	writePackageSessionFixture(t, externalTestPath, originalExternal)
	session := NewPackageSession()
	options := PackageLoadOptions{
		Dir: root,
		Patterns: []string{"."},
		Requirement: rules.RequireTypes,
		Tests: true,
		ModuleMode: ModuleReadonly,
	}
	if _, err := session.load(context.Background(), "1.26", options); err != nil {
		t.Fatal(err)
	}
	options.Overlay = map[string][]byte{
		productionPath: []byte(changedProduction),
		externalTestPath: []byte(changedExternal),
	}
	loaded, err := session.load(context.Background(), "1.26", options)
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.Diagnostics) != 0 {
		t.Fatalf("incremental external-test diagnostics = %#v", loaded.Diagnostics)
	}
	statistics := session.Statistics()
	if statistics.FullLoads != 1 || statistics.IncrementalLoads != 1 {
		t.Fatalf(
			"typed package session statistics = %#v, want fresh test-family recheck",
			statistics,
		)
	}
}

func TestPackageSessionRetypechecksExternalTestDependencyOverlay(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	modulePath := filepath.Join(root, "go.mod")
	productionPath := filepath.Join(root, "sample.go")
	externalTestPath := filepath.Join(root, "external_test.go")
	writePackageSessionFixture(t, modulePath, "module example.com/sample\n\ngo 1.26.0\n")
	originalProduction := "package sample\n\nfunc Value() int { return 1 }\n"
	changedProduction := "package sample\n\nfunc Value() string { return \"value\" }\n"
	writePackageSessionFixture(t, productionPath, originalProduction)
	originalExternal := `package sample_test

import sample "example.com/sample"

var _ int = sample.Value()
`
	changedExternal := `package sample_test

import sample "example.com/sample"

// Retained external test variant.
var _ int = sample.Value()
`
	dependencyChangedExternal := `package sample_test

import sample "example.com/sample"

// Retained external test variant.
var _ string = sample.Value()
`
	writePackageSessionFixture(t, externalTestPath, originalExternal)
	session := NewPackageSession()
	options := PackageLoadOptions{
		Dir: root,
		Patterns: []string{"file=" + externalTestPath},
		Requirement: rules.RequireTypes,
		Tests: true,
		ModuleMode: ModuleReadonly,
		Overlay: map[string][]byte{externalTestPath: []byte(originalExternal)},
	}
	if _, err := session.load(context.Background(), "1.26", options); err != nil {
		t.Fatal(err)
	}
	options.Overlay = map[string][]byte{externalTestPath: []byte(changedExternal)}
	if _, err := session.load(context.Background(), "1.26", options); err != nil {
		t.Fatal(err)
	}
	options.Overlay = map[string][]byte{
		productionPath: []byte(changedProduction),
		externalTestPath: []byte(dependencyChangedExternal),
	}
	loaded, err := session.load(context.Background(), "1.26", options)
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.Diagnostics) != 0 {
		t.Fatalf("full external-test diagnostics = %#v", loaded.Diagnostics)
	}
	statistics := session.Statistics()
	if statistics.FullLoads != 1 || statistics.IncrementalLoads != 2 {
		t.Fatalf(
			"typed package session statistics = %#v, want dependency-overlay recheck",
			statistics,
		)
	}
}

func TestPackageSessionFallsBackWhenIncrementalImportLoadFails(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	modulePath := filepath.Join(root, "go.mod")
	path := filepath.Join(root, "sample.go")
	writePackageSessionFixture(t, modulePath, "module example.com/sample\n\ngo 1.26.0\n")
	original := "package sample\n\nfunc Value() int { return 1 }\n"
	changed := "package sample\n\nimport \"strings\"\n\nfunc Value() string { return strings.TrimSpace(\" value \") }\n"
	writePackageSessionFixture(t, path, original)
	session := NewPackageSession()
	loadError := errors.New("incremental import metadata unavailable")
	session.loadImports = func(
		_ context.Context,
		options PackageLoadOptions,
		paths []string,
	) (PackageLoadResult, error) {
		if options.Requirement != rules.RequireTypes ||
			options.Tests ||
			options.LoadDependencySyntax ||
			options.LoadEffectFacts {
			t.Fatalf("incremental import options = %#v", options)
		}
		if !slices.Equal(options.Patterns, []string{"pattern=strings"}) {
			t.Fatalf("incremental import patterns = %#v", options.Patterns)
		}
		if len(paths) != 1 || paths[0] != "strings" {
			t.Fatalf("incremental import paths = %#v", paths)
		}
		return PackageLoadResult{}, loadError
	}
	options := PackageLoadOptions{
		Dir: root,
		Patterns: []string{"."},
		Requirement: rules.RequireTypes,
		ModuleMode: ModuleReadonly,
	}
	if _, err := session.load(context.Background(), "1.26", options); err != nil {
		t.Fatal(err)
	}
	options.Overlay = map[string][]byte{path: []byte(changed)}
	loaded, err := session.load(context.Background(), "1.26", options)
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.Diagnostics) != 0 {
		t.Fatalf("fallback package diagnostics = %#v", loaded.Diagnostics)
	}
	statistics := session.Statistics()
	if statistics.FullLoads != 2 ||
		statistics.IncrementalLoads != 0 ||
		statistics.ImportLoads != 1 {
		t.Fatalf(
			"typed package session statistics = %#v, want import-load fallback",
			statistics,
		)
	}
}

func TestRebuildPackageSessionEffectFactsIncludesWriterBorrowsAndBodies(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writePackageSessionFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/sample\n\ngo 1.26.0\n",
	)
	if err := os.MkdirAll(filepath.Join(root, "sink"), 0o700); err != nil {
		t.Fatal(err)
	}
	writePackageSessionFixture(
		t,
		filepath.Join(root, "sink", "sink.go"),
		"package sink\n\nimport \"io\"\n\n" +
			"func Display(output io.Writer) { _, _ = output.Write(nil) }\n" +
			"func Close(body io.ReadCloser) { _ = body.Close() }\n",
	)
	writePackageSessionFixture(
		t,
		filepath.Join(root, "sample.go"),
		"package sample\n\nimport (\n\t\"bytes\"\n\t\"example.com/sample/sink\"\n)\n\n" +
			"func Display() { sink.Display(bytes.NewBuffer(nil)) }\n",
	)
	options := PackageLoadOptions{
		Dir: root,
		Patterns: []string{"."},
		Requirement: rules.RequireControlFlow,
		LoadDependencySyntax: true,
		ModuleMode: ModuleReadonly,
	}
	loaded, err := LoadPackages(context.Background(), options)
	if err != nil {
		t.Fatal(err)
	}
	graph, err := reachablePackageGraph(loaded.Packages)
	if err != nil {
		t.Fatal(err)
	}
	freshByID := make(map[string]*packages.Package, len(graph))
	var display, closer *types.Func
	for _, pkg := range graph {
		freshByID[pkg.ID] = pkg
		if pkg.PkgPath == "example.com/sample/sink" && pkg.Types != nil {
			display, _ = pkg.Types.Scope().Lookup("Display").(*types.Func)
			closer, _ = pkg.Types.Scope().Lookup("Close").(*types.Func)
		}
	}
	if display == nil {
		t.Fatal("loaded graph omitted sink.Display")
	}
	facts, err := rebuildPackageSessionEffectFacts(
		context.Background(),
		options,
		loaded.Packages,
		loaded.Sources,
		freshByID,
	)
	if err != nil {
		t.Fatal(err)
	}
	if !facts.WriterBorrow(display, 0) {
		t.Fatal("incremental effect rebuild omitted sink.Display writer borrow")
	}
	if facts.HTTPBodyEffect(closer, 0) != rules.HTTPBodyEnded {
		t.Fatal("incremental effect rebuild omitted sink.Close body effect")
	}
}

func TestPackageSessionEscapesExactImportLoadPatterns(t *testing.T) {
	t.Parallel()

	selected := packageSessionImportLoadOptions(
		PackageLoadOptions{Patterns: []string{"./..."}},
		[]string{"file=example.com/project/value", "all", "example.com/project/...", "all"},
	)
	want := []string{
		"pattern=all",
		"pattern=example.com/project/...",
		"pattern=file=example.com/project/value",
	}
	if !slices.Equal(selected.Patterns, want) {
		t.Fatalf("incremental import patterns = %#v, want %#v", selected.Patterns, want)
	}
}

func TestPackageSessionCancelsIncrementalImportLoad(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	modulePath := filepath.Join(root, "go.mod")
	path := filepath.Join(root, "sample.go")
	writePackageSessionFixture(t, modulePath, "module example.com/sample\n\ngo 1.26.0\n")
	original := "package sample\n\nfunc Value() int { return 1 }\n"
	changed := "package sample\n\nimport \"strings\"\n\nfunc Value() string { return strings.TrimSpace(\" value \") }\n"
	writePackageSessionFixture(t, path, original)
	session := NewPackageSession()
	options := PackageLoadOptions{
		Dir: root,
		Patterns: []string{"."},
		Requirement: rules.RequireTypes,
		ModuleMode: ModuleReadonly,
	}
	if _, err := session.load(context.Background(), "1.26", options); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	session.loadImports = func(
		ctx context.Context,
		_ PackageLoadOptions,
		_ []string,
	) (PackageLoadResult, error) {
		cancel()
		return PackageLoadResult{}, ctx.Err()
	}
	options.Overlay = map[string][]byte{path: []byte(changed)}
	if _, err := session.load(ctx, "1.26", options); !errors.Is(err, context.Canceled) {
		t.Fatalf("incremental import cancellation error = %v", err)
	}
	statistics := session.Statistics()
	if statistics.FullLoads != 1 ||
		statistics.IncrementalLoads != 0 ||
		statistics.ImportLoads != 1 {
		t.Fatalf(
			"typed package session statistics = %#v, want canceled import load",
			statistics,
		)
	}
}

func TestPackageSessionImportAdmissionPreservesGoVisibility(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		root string
		importPath string
		allowed bool
	}{
		{
			name: "ordinary dependency",
			root: "example.com/project/app",
			importPath: "example.com/dependency",
			allowed: true,
		},
		{
			name: "owned internal dependency",
			root: "example.com/project/app",
			importPath: "example.com/project/internal/hidden",
			allowed: true,
		},
		{
			name: "foreign internal dependency",
			root: "example.com/project/app",
			importPath: "example.com/dependency/internal/hidden",
		},
		{
			name: "toolchain internal dependency",
			root: "example.com/project/app",
			importPath: "internal/abi",
		},
		{
			name: "vendor path",
			root: "example.com/project/app",
			importPath: "example.com/project/vendor/example.com/dependency",
		},
		{
			name: "self import",
			root: "example.com/project/app",
			importPath: "example.com/project/app",
		},
	}
	for _, test := range tests {
		t.Run(
			test.name,
			func(t *testing.T) {
				t.Parallel()
				if got := packageSessionImportAllowed(test.root, test.importPath);
					got != test.allowed {
					t.Fatalf(
						"import admission = %t, want %t",
						got,
						test.allowed,
					)
				}
			},
		)
	}
}

func writePackageSessionFixture(t *testing.T, path, contents string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
}

// TestPackageSessionDeclaresSelectedNilability checks that an incremental
// rebuild with dependency syntax declares a selected package's nilability
// from what its imports declare (DEVELOP-7388): selected packages are
// type-checked from source there, so the roots' resolution already reaches
// their imports, and a wrapper around errors.Unwrap may return nil unless
// a contract declaring errors.Unwrap non-nil wins. It guards that
// assumption; a rebuild whose selected packages came from export data
// would need the layers' merge too.
func TestPackageSessionDeclaresSelectedNilability(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writePackageSessionFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/m\n\ngo 1.26.0\n",
	)
	for _, directory := range []string{"wrap", "leaf"} {
		if err := os.MkdirAll(filepath.Join(root, directory), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	writePackageSessionFixture(
		t,
		filepath.Join(root, "wrap", "wrap.go"),
		"package wrap\n\nimport \"errors\"\n\n//go:noinline\nfunc Cause(err error) error { return errors.Unwrap(err) }\n",
	)
	writePackageSessionFixture(
		t,
		filepath.Join(root, "leaf", "leaf.go"),
		"package leaf\n\nimport \"example.com/m/wrap\"\n\nfunc Use(err error) error { return wrap.Cause(err) }\n",
	)
	contractSet, err := contracts.ParseFiles(
		[]contracts.File{
			{
				Path: "contracts.toml",
				Bytes: []byte(
					"version = 1\n[[functions]]\nsymbol = \"errors.Unwrap\"\nnil-results = [{ result = 0, state = \"non-nil\" }]\n",
				),
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range
		[]struct {
			contracts contracts.Set
			want nilability.ResultState
		}{
			{contracts.Set{}, nilability.ResultMayNil},
			{contractSet, nilability.ResultNonNil},
		} {
		options := PackageLoadOptions{
			Dir: root,
			Patterns: []string{"./leaf"},
			Requirement: rules.RequireSSA,
			LoadDependencySyntax: true,
			LoadEffectFacts: true,
			LoadNilabilityFacts: true,
			ModuleMode: ModuleReadonly,
			Contracts: test.contracts,
		}
		loaded, err := LoadPackages(context.Background(), options)
		if err != nil {
			t.Fatal(err)
		}
		graph, err := reachablePackageGraph(loaded.Packages)
		if err != nil {
			t.Fatal(err)
		}
		freshByID := make(map[string]*packages.Package, len(graph))
		var cause *types.Func
		for _, pkg := range graph {
			freshByID[pkg.ID] = pkg
			if pkg.PkgPath == "example.com/m/wrap" && pkg.Types != nil {
				cause, _ = pkg.Types.Scope().Lookup("Cause").(*types.Func)
			}
		}
		if cause == nil {
			t.Fatal("loaded graph omitted wrap.Cause")
		}
		facts, err := rebuildPackageSessionEffectFacts(
			context.Background(),
			options,
			loaded.Packages,
			loaded.Sources,
			freshByID,
		)
		if err != nil {
			t.Fatal(err)
		}
		summary, found := facts.Nilability(cause)
		if !found || len(summary.Results) == 0 || summary.Results[0].State != test.want {
			t.Errorf(
				"%d contract bytes: wrap.Cause summary %+v (found %t), want result %v",
				len(test.contracts.CanonicalBytes()),
				summary.Results,
				found,
				test.want,
			)
		}
	}
}

// TestPackageSessionReloadCarriesTheOverlayToImportSources reloads a root
// incrementally with an overlay on its file: the reloaded result keeps the
// overlay, so rules read the overlay's text for that package.
func TestPackageSessionReloadCarriesTheOverlayToImportSources(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	usePath := filepath.Join(root, "use.go")
	writePackageSessionFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/sample\n\ngo 1.26.0\n",
	)
	writePackageSessionFixture(t, usePath, "package use\n\n// On disk.\nconst Value = 1\n")
	session := NewPackageSession()
	options := PackageLoadOptions{
		Dir: root,
		Patterns: []string{"."},
		Requirement: rules.RequireTypes,
		ModuleMode: ModuleReadonly,
	}
	if _, err := session.load(context.Background(), "1.26", options); err != nil {
		t.Fatal(err)
	}
	overlaid := "package use\n\n// Overlaid.\nconst Value = 1\n"
	options.Overlay = map[string][]byte{usePath: []byte(overlaid)}
	loaded, err := session.load(context.Background(), "1.26", options)
	if err != nil {
		t.Fatal(err)
	}
	if statistics := session.Statistics(); statistics.IncrementalLoads != 1 {
		t.Fatalf("session statistics = %#v, want an incremental reload", statistics)
	}
	reader := newImportSourceReader(loaded)
	sources, listed, err := packageImportSources(
		packageGraph(loaded.Packages[0]),
		reader,
	)("example.com/sample")
	if string(reader.overlay[usePath]) != overlaid ||
		err != nil ||
		!listed ||
		len(sources) != 1 ||
		string(sources[0].Contents) != overlaid {
		t.Fatalf(
			"reloaded overlay = %q, sources = %q, %t, %v",
			reader.overlay,
			sources,
			listed,
			err,
		)
	}
}

// TestPackageSessionRefreshesContractsForAddedImports checks that an
// incremental reload that loads a newly imported package applies the
// project contracts and library models naming it, as a cold load does
// (DEVELOP-7380): a contract marks strings.TrimSpace as never returning,
// and after an edit adds the strings import the session's effect facts
// know it. Such a reload loads the effect facts again as a cold run does,
// so nothing the session knew about other packages is lost.
func TestPackageSessionRefreshesContractsForAddedImports(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	path := filepath.Join(root, "sample.go")
	writePackageSessionFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/sample\n\ngo 1.26.0\n",
	)
	writePackageSessionFixture(t, path, "package sample\n\nfunc Value() int { return 1 }\n")
	changed := "package sample\n\nimport \"strings\"\n\nfunc Value() string { return strings.TrimSpace(\" value \") }\n"
	contractSet, err := contracts.ParseFiles(
		[]contracts.File{
			{
				Path: "contracts.toml",
				Bytes: []byte(
					"version = 1\n[[functions]]\nsymbol = \"strings.TrimSpace\"\nnoreturn = true\n",
				),
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	session := NewPackageSession()
	options := PackageLoadOptions{
		Dir: root,
		Patterns: []string{"."},
		Requirement: rules.RequireTypes,
		LoadEffectFacts: true,
		ModuleMode: ModuleReadonly,
		Contracts: contractSet,
	}
	if _, err := session.load(context.Background(), "1.26", options); err != nil {
		t.Fatal(err)
	}
	options.Overlay = map[string][]byte{path: []byte(changed)}
	loaded, err := session.load(context.Background(), "1.26", options)
	if err != nil {
		t.Fatal(err)
	}
	if statistics := session.Statistics(); statistics.IncrementalLoads != 1 {
		t.Fatalf("session statistics = %#v, want an incremental reload", statistics)
	}
	var trimSpace *types.Func
	for _, pkg := range loaded.Packages {
		if imported := pkg.Imports["strings"]; imported != nil && imported.Types != nil {
			trimSpace, _ = imported.Types.Scope().Lookup("TrimSpace").(*types.Func)
		}
	}
	if trimSpace == nil {
		t.Fatal("the reload did not load strings")
	}
	if !loaded.effectFacts.noReturn(trimSpace) {
		t.Error("the reload kept effect facts without the added import's contract")
	}
}

// TestPackageSessionFileSetBytesCountsRetainedFileSets counts each file of
// the retained dependencies' file sets once and each distinct line table
// once, however many files share it, and leaves out root files and
// packages without a file set (DEVELOP-7418).
func TestPackageSessionFileSetBytesCountsRetainedFileSets(t *testing.T) {
	t.Parallel()

	shared := []int{0, 1, 2, 3}
	loaded, other := token.NewFileSet(), token.NewFileSet()
	addFile := func(fileSet *token.FileSet, name string, lines []int) {
		t.Helper()
		if !fileSet.AddFile(name, -1, 8).SetLines(lines) {
			t.Fatalf("SetLines(%s) failed", name)
		}
	}
	addFile(loaded, "/work/dep/a.go", shared[:2])
	addFile(loaded, "/work/dep/b.go", shared)
	addFile(loaded, "/work/dep/d.go", shared[:3])
	addFile(loaded, "/work/dep/empty.go", []int{})
	addFile(loaded, "/work/root/root.go", []int{0, 1, 2, 3, 4})
	addFile(other, "/work/other/c.go", []int{0, 4})
	dependency := func(path string, fileSet *token.FileSet) *packages.Package {
		return &packages.Package{ID: path, PkgPath: path, Fset: fileSet}
	}
	variants := []packageSessionVariant{
		{
			root: packages.Package{
				ID: "root",
				Imports: map[string]*packages.Package{
					"dep": dependency("dep", loaded),
					"other": dependency("other", other),
					"unchecked": dependency("unchecked", nil),
				},
			},
		},
		{
			root: packages.Package{
				ID: "root [root.test]",
				Imports: map[string]*packages.Package{
					"dep": dependency("dep2", loaded),
				},
			},
		},
	}
	got := packageSessionFileSetBytes(variants, map[string]struct{}{"/work/root/root.go": {}})
	// a.go, b.go, d.go, empty.go and c.go, the shared table at its longest
	// of 4 lines and c.go's table of 2.
	want := 5 * packageSessionFileWeight + 6 * strconv.IntSize / 8
	if got != want {
		t.Fatalf("file set bytes = %d, want %d", got, want)
	}
}

// TestPackageSessionAccountRejectsWeightPastTheBound adds weight within
// the bound and refuses weight past it.
func TestPackageSessionAccountRejectsWeightPastTheBound(t *testing.T) {
	t.Parallel()

	if accounted, ok := packageSessionAccount(1, maximumPackageSessionBytes - 1);
		!ok || accounted != maximumPackageSessionBytes {
		t.Fatalf("account within the bound = %d, %t", accounted, ok)
	}
	if accounted, ok := packageSessionAccount(1, maximumPackageSessionBytes);
		ok || accounted != 1 {
		t.Fatalf("account past the bound = %d, %t", accounted, ok)
	}
}

// TestPackageSessionEntryAccountsRetainedFileSets requires a new and a
// refreshed entry to account for the retained dependencies' file sets,
// here strconv's, on top of the root sources and the packages
// (DEVELOP-7418).
func TestPackageSessionEntryAccountsRetainedFileSets(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	for name, content := range
		map[string]string{
			"go.mod": "module example.com/accounting\n\ngo 1.26.0\n",
			"use/use.go": "package use\n\nimport \"strconv\"\n\nconst Used = strconv.IntSize\n",
		} {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	use := filepath.Join(root, "use", "use.go")
	options := PackageLoadOptions{
		Dir: root,
		Patterns: []string{"file=" + use},
		Requirement: rules.RequireTypes,
		ModuleMode: ModuleReadonly,
	}
	session := NewPackageSession()
	loaded, err := session.load(context.Background(), "1.26", options)
	if err != nil {
		t.Fatal(err)
	}
	key, err := packageSessionIdentity("1.26", options)
	if err != nil {
		t.Fatal(err)
	}
	entry, retained := session.entries[key]
	if !retained {
		t.Fatal("package session entry was not retained")
	}
	fileSetBytes := packageSessionFileSetBytes(entry.variants, entry.rootFiles)
	if fileSetBytes == 0 {
		t.Fatal("the retained dependency has no file set to account for")
	}
	file, found := loaded.Sources.Lookup(use)
	if !found {
		t.Fatal("use.go is not among the loaded sources")
	}
	packageCount := 0
	cloned := make(map[*packages.Package]*packages.Package)
	for _, variant := range entry.variants {
		_, _, _, _, _, _, count, ok := compactPackageSessionRoot(
			&variant.root,
			root,
			cloned,
		)
		if !ok {
			t.Fatal("retained root does not compact")
		}
		packageCount += count
	}
	want := file.ByteSize() * packageSessionSourceFactor +
		int64(packageCount) * packageSessionPackageWeight +
		fileSetBytes
	if entry.accountedBytes != want {
		t.Fatalf("accounted bytes = %d, want %d", entry.accountedBytes, want)
	}
	refreshed, retained := entry.refreshed(loaded, root)
	if !retained || refreshed.accountedBytes != want {
		t.Fatalf(
			"refreshed accounted bytes = %d, %t, want %d",
			refreshed.accountedBytes,
			retained,
			want,
		)
	}
}

// TestPackageSessionEntryRefusesFileSetsPastTheBound fills the bound with
// a root's source and its one dependency: without a file set the entry
// is retained, and the dependency's file set takes a new and a refreshed
// entry past the bound (DEVELOP-7418).
func TestPackageSessionEntryRefusesFileSetsPastTheBound(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	path := filepath.Join(root, "source.go")
	// The root and its dependency weigh two packages.
	size := (maximumPackageSessionBytes - 2 * packageSessionPackageWeight) /
		packageSessionSourceFactor
	content := []byte("package sample\n\n//")
	content = append(content, bytes.Repeat([]byte("x"), int(size) - len(content) - 1)...)
	content = append(content, '\n')
	writePackageSessionFixture(t, path, string(content))
	file, err := source.Load(path, content)
	if err != nil {
		t.Fatal(err)
	}
	fileSet := token.NewFileSet()
	fileSet.AddFile("/elsewhere/dep/dep.go", -1, 1)
	load := func(dependencyFileSet *token.FileSet) PackageLoadResult {
		return PackageLoadResult{
			Packages: []*packages.Package{
				{
					ID: "example.com/sample",
					Name: "sample",
					PkgPath: "example.com/sample",
					Dir: root,
					GoFiles: []string{path},
					CompiledGoFiles: []string{path},
					Fset: token.NewFileSet(),
					Types: types.NewPackage("example.com/sample", "sample"),
					TypesInfo: &types.Info{},
					TypesSizes: types.SizesFor("gc", "amd64"),
					Imports: map[string]*packages.Package{
						"example.com/dep": {
							ID: "example.com/dep",
							Name: "dep",
							PkgPath: "example.com/dep",
							Dir: "/elsewhere/dep",
							Types: types.NewPackage(
								"example.com/dep",
								"dep",
							),
							Fset: dependencyFileSet,
						},
					},
				},
			},
			Sources: PackageSourceSet{
				paths: []string{path},
				files: map[string]*source.File{path: file},
			},
		}
	}
	options := PackageLoadOptions{Dir: root}
	entry, retained := newPackageSessionEntry(load(nil), options)
	if !retained || entry.accountedBytes != maximumPackageSessionBytes {
		t.Fatalf(
			"entry without a file set = %d, %t, want the bound retained",
			entry.accountedBytes,
			retained,
		)
	}
	if _, retained := newPackageSessionEntry(load(fileSet), options); retained {
		t.Fatal("a new entry past the bound was retained")
	}
	if _, retained := entry.refreshed(load(fileSet), root); retained {
		t.Fatal("a refreshed entry past the bound was retained")
	}
}
