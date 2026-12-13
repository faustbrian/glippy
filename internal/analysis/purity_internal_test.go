package analysis

import (
	"context"
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"maps"
	"math"
	"os"
	"slices"
	"sync/atomic"
	"path/filepath"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
	"golang.org/x/tools/go/packages"
)

func TestPurityFactsUseStableIdentityAndStandardLibraryTable(t *testing.T) {
	t.Parallel()

	first := effectTestFunction("example.com/project/pure", "Add")
	second := effectTestFunction("example.com/project/pure", "Add")
	other := effectTestFunction("example.com/project/pure", "Print")
	facts := newNativeEffectFacts()
	facts.pure[stableFunctionIdentity(first)] = struct{}{}
	if !facts.Pure(second) || !cloneNativeEffectFacts(facts).Pure(second) {
		t.Fatal("purity fact did not survive an independent identity or cloning")
	}
	if facts.Pure(other) || facts.Pure(nil) {
		t.Fatal("purity fact matched another or a missing function")
	}
	var missing *nativeEffectFacts
	if !missing.Pure(effectTestFunction("strings", "TrimSpace")) {
		t.Fatal("standard-library purity required computed facts")
	}
	if missing.Pure(first) {
		t.Fatal("missing facts reported a module function pure")
	}
	if facts.Pure(effectTestFunction("example.com/strings", "TrimSpace")) {
		t.Fatal("a module package matched the standard-library table")
	}
	if !facts.Pure(effectTestMethod("net/http", "Request", "WithContext")) {
		t.Fatal("a standard-library method missed the table")
	}
	if facts.Pure(effectTestMethod("time", "Time", "Add")) {
		t.Fatal("a pointer receiver matched a value-receiver table entry")
	}
	universeError := types.Universe.Lookup("error").Type().Underlying().(*types.Interface).Method(
		0,
	)
	if facts.Pure(universeError) {
		t.Fatal("a package-less method was reported pure")
	}
}

func TestPurityFactsChangeTheEffectDigest(t *testing.T) {
	t.Parallel()

	facts := newNativeEffectFacts()
	before := facts.digest()
	facts.pure[stableFunctionIdentity(effectTestFunction("example.com/project/pure", "Add"))] = struct{}{}
	if facts.digest() == before {
		t.Fatal("purity facts did not change the effect digest")
	}
}

func TestPurityAnalysisSkipsUnusablePackagesAndHonoursCancellation(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writePurityInternalFixture(t, root)
	loaded, err := LoadPackages(
		context.Background(),
		PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			Requirement: rules.RequireControlFlow,
			Tests: true,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	broken := &packages.Package{ID: "broken", IllTyped: true}
	inputs := append([]*packages.Package{nil, broken, loaded.Packages[0]}, loaded.Packages...)
	facts := newNativeEffectFacts()
	if err := addPurityFacts(context.Background(), inputs, facts, false); err != nil {
		t.Fatal(err)
	}
	if !facts.Pure(purityInternalFunction(loaded.Packages[0], "Add")) {
		t.Fatal("agreeing package variants lost a purity fact")
	}
	if facts.Pure(purityInternalFunction(loaded.Packages[0], "Print")) {
		t.Fatal("an impure function was reported pure")
	}

	stopping, stop := context.WithCancel(context.Background())
	interrupted := newPurityAnalysis(
		stopping,
		purityWaves(loaded.Packages)[0],
		newNativeEffectFacts(),
	)
	stop()
	interrupted.buildAll()
	if len(interrupted.results) != 0 {
		t.Fatalf("canceled build summarized %d functions", len(interrupted.results))
	}
	if err := addPurityFacts(stopping, loaded.Packages, newNativeEffectFacts(), true);
		err == nil {
		t.Fatal("canceled purity analysis did not report cancellation")
	}
}

func TestPurityFactsIntersectDisagreeingPackageVariants(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writePurityInternalFixture(t, root)
	options := PackageLoadOptions{
		Dir: root,
		Patterns: []string{"."},
		Requirement: rules.RequireControlFlow,
	}
	first, err := LoadPackages(context.Background(), options)
	if err != nil {
		t.Fatal(err)
	}
	second, err := LoadPackages(context.Background(), options)
	if err != nil {
		t.Fatal(err)
	}
	agreeing := newPurityAnalysis(context.Background(), first.Packages, newNativeEffectFacts())
	agreeing.buildAll()
	disagreeing := newPurityAnalysis(
		context.Background(),
		second.Packages,
		newNativeEffectFacts(),
	)
	disagreeing.buildAll()
	for function := range disagreeing.results {
		disagreeing.results[function] = false
	}
	merged := &purityAnalysis{
		functions: append(slices.Clone(agreeing.functions), disagreeing.functions...),
		results: maps.Clone(agreeing.results),
	}
	maps.Copy(merged.results, disagreeing.results)
	facts := newNativeEffectFacts()
	facts.addPurity(agreeing)
	if !facts.Pure(purityInternalFunction(first.Packages[0], "Add")) {
		t.Fatal("a single variant lost its purity fact")
	}
	facts.addPurity(merged)
	if facts.Pure(purityInternalFunction(first.Packages[0], "Add")) {
		t.Fatal("a disagreeing package variant kept a purity fact")
	}
}

func TestPurityWavesFollowImportsAndBounds(t *testing.T) {
	t.Parallel()

	fileSet := token.NewFileSet()
	newPackage := func(path string, size int) *packages.Package {
		pkg := &packages.Package{
			ID: path,
			Fset: fileSet,
			Types: types.NewPackage(path, filepath.Base(path)),
			TypesInfo: &types.Info{},
			Imports: map[string]*packages.Package{},
		}
		if size > 0 {
			file := fileSet.AddFile(path + ".go", -1, size)
			pkg.Syntax = []*ast.File{{Package: token.Pos(file.Base())}}
		}
		return pkg
	}
	dependency := newPackage("example.com/dependency", 0)
	external := newPackage("example.com/external", 0)
	importer := newPackage("example.com/importer", 0)
	importer.Imports["example.com/dependency"] = dependency
	importer.Imports["example.com/external"] = external
	importer.Imports["example.com/missing"] = nil
	importer.Imports["example.com/untyped"] = &packages.Package{ID: "example.com/untyped"}
	waves := purityWaves([]*packages.Package{importer, dependency})
	if len(waves) != 1 || len(waves[0]) != 2 || waves[0][0] != dependency {
		t.Fatalf("purity waves did not put the dependency first: %#v", waves)
	}
	if functions := newPurityAnalysis(
		context.Background(),
		waves[0],
		newNativeEffectFacts(),
	).functions;
		len(functions) != 0 {
		t.Fatalf("empty packages produced %d functions", len(functions))
	}

	many := make([]*packages.Package, 0, maximumSSAPackagesPerProgram + 1)
	for index := range maximumSSAPackagesPerProgram + 1 {
		many = append(many, newPackage(fmt.Sprintf("example.com/many/%d", index), 0))
	}
	if waves := purityWaves(many);
		len(waves) != 2 || len(waves[0]) != maximumSSAPackagesPerProgram {
		t.Fatalf("purity waves ignored the package bound: %d waves", len(waves))
	}
	large := []*packages.Package{
		newPackage("example.com/large/first", int(maximumSSAPackageWaveSourceBytes)),
		newPackage("example.com/large/second", 1),
	}
	if waves := purityWaves(large); len(waves) != 2 {
		t.Fatalf("purity waves ignored the source-byte bound: %d waves", len(waves))
	}
}

func TestEffectFactLoadingStopsAfterCanceledPurity(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writePurityInternalFixture(t, root)
	writePurityInternalFile(
		t,
		filepath.Join(root, "user", "user.go"),
		"package user\n\nimport project \"example.com/project\"\n\nfunc Use() int { return project.Add(1, 2) }\n",
	)
	options := PackageLoadOptions{
		Dir: root,
		Patterns: []string{"./user"},
		Requirement: rules.RequireControlFlow,
		LoadEffectFacts: true,
		LoadPurityFacts: true,
	}
	loaded, err := LoadPackages(context.Background(), options)
	if err != nil {
		t.Fatal(err)
	}
	counting := &purityCancelAfterChecks{cancelAt: math.MaxInt64}
	counting.Context, counting.cancel = context.WithCancel(context.Background())
	facts, err := loadNativeEffectFacts(counting, options, loaded.Packages, loaded.Sources)
	if err != nil {
		t.Fatal(err)
	}
	if !facts.Pure(purityInternalImported(loaded.Packages[0], "Add")) {
		t.Fatal("effect loading lost the dependency purity fact")
	}
	// The final check follows the purity analysis of the last layer.
	final := &purityCancelAfterChecks{cancelAt: counting.checks.Load()}
	final.Context, final.cancel = context.WithCancel(context.Background())
	if _, err := loadNativeEffectFacts(final, options, loaded.Packages, loaded.Sources);
		err == nil {
		t.Fatal("effect loading ignored cancellation after purity analysis")
	}
}

type purityCancelAfterChecks struct {
	context.Context
	cancel context.CancelFunc
	checks atomic.Int64
	cancelAt int64
}

func (ctx *purityCancelAfterChecks) Err() error {
	if ctx.checks.Add(1) >= ctx.cancelAt {
		ctx.cancel()
	}
	return ctx.Context.Err()
}

func writePurityInternalFixture(t *testing.T, root string) {
	t.Helper()
	writePurityInternalFile(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/project\n\ngo 1.26.0\n",
	)
	writePurityInternalFile(
		t,
		filepath.Join(root, "project.go"),
		"package project\n\nimport \"fmt\"\n\n" +
			"type Alias = fmt.Stringer\n\n" +
			"func Add(left, right int) int { return left + right }\n\n" +
			"func Print(value int) int { fmt.Println(value); return value }\n",
	)
	writePurityInternalFile(
		t,
		filepath.Join(root, "project_test.go"),
		"package project\n\nimport \"testing\"\n\nfunc TestAdd(t *testing.T) { _ = Add(1, 2) }\n",
	)
}

func purityInternalFunction(pkg *packages.Package, name string) *types.Func {
	return pkg.Types.Scope().Lookup(name).(*types.Func)
}

func purityInternalImported(pkg *packages.Package, name string) *types.Func {
	return purityInternalFunction(pkg.Imports["example.com/project"], name)
}

func writePurityInternalFile(t *testing.T, path, contents string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestPurityRebuildAndControlFlowStopOnCancellation(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writePurityInternalFixture(t, root)
	writePurityInternalFile(
		t,
		filepath.Join(root, "user", "user.go"),
		"package user\n\nimport project \"example.com/project\"\n\nfunc Use() int { return project.Add(1, 2) }\n",
	)
	options := PackageLoadOptions{
		Dir: root,
		Patterns: []string{"./..."},
		Requirement: rules.RequireControlFlow,
		LoadEffectFacts: true,
		LoadPurityFacts: true,
	}
	loaded, err := LoadPackages(context.Background(), options)
	if err != nil {
		t.Fatal(err)
	}
	var user *packages.Package
	freshByID := make(map[string]*packages.Package)
	for _, pkg := range loaded.Packages {
		freshByID[pkg.ID] = pkg
		if pkg.PkgPath == "example.com/project/user" {
			user = pkg
		}
	}
	roots := []*packages.Package{user}
	facts, err := rebuildPackageSessionEffectFacts(
		context.Background(),
		options,
		roots,
		loaded.Sources,
		freshByID,
	)
	if err != nil {
		t.Fatal(err)
	}
	if !facts.Pure(purityInternalImported(user, "Add")) {
		t.Fatal("rebuilt effect facts lost the dependency purity fact")
	}
	counting := &purityCancelAfterChecks{cancelAt: math.MaxInt64}
	counting.Context, counting.cancel = context.WithCancel(context.Background())
	if _, err := rebuildPackageSessionEffectFacts(
		counting,
		options,
		roots,
		loaded.Sources,
		freshByID,
	);
		err != nil {
		t.Fatal(err)
	}
	final := &purityCancelAfterChecks{cancelAt: counting.checks.Load()}
	final.Context, final.cancel = context.WithCancel(context.Background())
	if _, err := rebuildPackageSessionEffectFacts(
		final,
		options,
		roots,
		loaded.Sources,
		freshByID,
	);
		err == nil {
		t.Fatal("rebuilt effect facts ignored cancellation after purity analysis")
	}

	metadata := rules.Metadata{
		ID: "purity-cancellation",
		Summary: "reads purity",
		Documentation: "Reads purity facts.",
		DefaultSeverity: rules.SeverityWarn,
		Presets: []rules.Preset{rules.PresetCorrectness},
		MinimumGoVersion: "1.22",
		Requirement: rules.RequireControlFlow,
		Categories: []rules.Category{rules.CategoryCorrectness},
		Examples: []rules.Example{{Incorrect: "bad()", Correct: "good()"}},
		RequiresEffectFacts: true,
		RequiresPurityFacts: true,
	}
	registry, err := rules.NewRegistry(purityCancellationRule{metadata: metadata})
	if err != nil {
		t.Fatal(err)
	}
	selection, err := registry.Resolve(rules.PresetCorrectness, nil)
	if err != nil {
		t.Fatal(err)
	}
	counting = &purityCancelAfterChecks{cancelAt: math.MaxInt64}
	counting.Context, counting.cancel = context.WithCancel(context.Background())
	if _, err := RunControlFlow(counting, loaded, registry, selection); err != nil {
		t.Fatal(err)
	}
	for cancelAt := int64(1); cancelAt <= counting.checks.Load(); cancelAt++ {
		ctx := &purityCancelAfterChecks{cancelAt: cancelAt}
		ctx.Context, ctx.cancel = context.WithCancel(context.Background())
		if _, err := RunControlFlow(ctx, loaded, registry, selection); err == nil {
			t.Fatalf("control flow ignored cancellation at check %d", cancelAt)
		}
	}
}

func TestPuritySSATierStopsOnCancellation(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writePurityInternalFixture(t, root)
	loaded, err := LoadPackages(
		context.Background(),
		PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			Requirement: rules.RequireSSA,
			LoadEffectFacts: true,
			LoadPurityFacts: true,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	metadata := rules.Metadata{
		ID: "purity-ssa-cancellation",
		Summary: "reads purity",
		Documentation: "Reads purity facts.",
		DefaultSeverity: rules.SeverityWarn,
		Presets: []rules.Preset{rules.PresetCorrectness},
		MinimumGoVersion: "1.22",
		Requirement: rules.RequireSSA,
		Categories: []rules.Category{rules.CategoryCorrectness},
		Examples: []rules.Example{{Incorrect: "bad()", Correct: "good()"}},
		RequiresEffectFacts: true,
		RequiresPurityFacts: true,
	}
	registry, err := rules.NewRegistry(puritySSACancellationRule{metadata: metadata})
	if err != nil {
		t.Fatal(err)
	}
	selection, err := registry.Resolve(rules.PresetCorrectness, nil)
	if err != nil {
		t.Fatal(err)
	}
	counting := &purityCancelAfterChecks{cancelAt: math.MaxInt64}
	counting.Context, counting.cancel = context.WithCancel(context.Background())
	if _, err := RunSSA(counting, loaded, registry, selection); err != nil {
		t.Fatal(err)
	}
	for cancelAt := int64(1); cancelAt <= counting.checks.Load(); cancelAt++ {
		ctx := &purityCancelAfterChecks{cancelAt: cancelAt}
		ctx.Context, ctx.cancel = context.WithCancel(context.Background())
		if _, err := RunSSA(ctx, loaded, registry, selection); err == nil {
			t.Fatalf("SSA tier ignored cancellation at check %d", cancelAt)
		}
	}
}

type puritySSACancellationRule struct {
	metadata rules.Metadata
}

func (r puritySSACancellationRule) Metadata() rules.Metadata {
	return r.metadata
}

func (puritySSACancellationRule) RunSSA(*rules.SSAContext) ([]rules.Finding, error) {
	return nil, nil
}

type purityCancellationRule struct {
	metadata rules.Metadata
}

func (r purityCancellationRule) Metadata() rules.Metadata {
	return r.metadata
}

func (purityCancellationRule) RunControlFlow(*rules.ControlFlowContext) ([]rules.Finding, error) {
	return nil, nil
}
