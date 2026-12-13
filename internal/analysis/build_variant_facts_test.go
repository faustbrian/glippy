package analysis

import (
	"context"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"testing"

	"golang.org/x/tools/go/packages"

	"github.com/faustbrian/glippy/internal/rules"
)

// buildVariantHelper places helper functions in one file: the
// unconstrained file is the positive, the others are build variants whose
// facts shared callers and importers must not read.
type buildVariantHelper struct {
	name string
	file string
	header string
	cgo bool
	variant bool
}

var buildVariantHelpers = []buildVariantHelper{
	{name: "unconstrained", file: "helper.go"},
	{name: "GOOS suffix", file: "helper_windows.go", variant: true},
	{name: "GOOS GOARCH suffix", file: "helper_linux_arm64.go", variant: true},
	{name: "go build", file: "helper.go", header: "//go:build windows\n\n", variant: true},
	{name: "cgo output", file: "helper.go", header: cgoOutputHeader + "\n\n", variant: true},
	{name: "cgo import", file: "helper.go", cgo: true, variant: true},
}

type buildVariantCheck func(
	*testing.T,
	buildVariantHelper,
	func(string) *types.Func,
	*packages.Package,
)

// runBuildVariantHelpers runs check on a package of the shared file and
// each helper file, whose body follows imports.
func runBuildVariantHelpers(t *testing.T, shared, imports, body string, check buildVariantCheck) {
	t.Helper()
	for _, fixture := range buildVariantHelpers {
		t.Run(
			fixture.name,
			func(t *testing.T) {
				t.Parallel()
				helper := fixture.header + "package fixture\n"
				if fixture.cgo {
					helper += "import \"C\"\n"
				}
				package_ := buildVariantTestPackage(
					t,
					shared,
					fixture.file,
					helper + imports + body,
				)
				function := func(name string) *types.Func {
					return buildVariantFunction(package_, name)
				}
				check(t, fixture, function, package_)
			},
		)
	}
}

// checkBuildVariantProbes reports each probe whose got differs from want.
func checkBuildVariantProbes(t *testing.T, probes map[string][2]bool) {
	t.Helper()
	for name, probe := range probes {
		if probe[0] != probe[1] {
			t.Errorf("%s = %t, want %t", name, probe[0], probe[1])
		}
	}
}

func TestNoReturnFactsSkipBuildVariantSources(t *testing.T) {
	t.Parallel()

	runBuildVariantHelpers(
		t,
		"package fixture\nimport \"testing\"\nfunc Caller() { exit() }\n" +
			"func Skip(t *testing.T) { skip(t) }\nfunc Fail(t *testing.T) { fail(t) }\n",
		"import (\n\"os\"\n\"testing\"\n)\nfunc exit() { os.Exit(1) }\n",
		"func skip(t *testing.T) { t.SkipNow() }\nfunc fail(t *testing.T) { t.FailNow() }\n" +
			"func stop() { os.Exit(2) }\nfunc Local() { stop() }\n",
		checkNoReturnVariants,
	)
}

func checkNoReturnVariants(
	t *testing.T,
	fixture buildVariantHelper,
	function func(string) *types.Func,
	package_ *packages.Package,
) {
	analysis := newNoReturnAnalysis(context.Background(), []*packages.Package{package_}, nil)
	facts := newNativeEffectFacts()
	facts.addNoReturns(analysis)
	shared := !fixture.variant
	// A helper called only from its own file keeps its fact there, but
	// importers do not read it.
	checkBuildVariantProbes(
		t,
		map[string][2]bool{
			"Caller": {analysis.noReturn(function("Caller")), shared},
			"exit": {analysis.noReturn(function("exit")), shared},
			"exported Caller": {facts.noReturn(function("Caller")), shared},
			"exported Skip": {facts.testingSkip(function("Skip")), shared},
			"exported Fail": {facts.testingFailure(function("Fail")), shared},
			"Local": {analysis.noReturn(function("Local")), true},
			"stop": {analysis.noReturn(function("stop")), true},
			"exported Local": {facts.noReturn(function("Local")), shared},
		},
	)
}

func TestParameterEffectFactsSkipBuildVariantSources(t *testing.T) {
	t.Parallel()

	runBuildVariantHelpers(
		t,
		"package fixture\nimport \"io\"\nfunc Use(c io.Closer) { closeIt(c) }\n",
		"import \"io\"\nfunc closeIt(c io.Closer) { _ = c.Close() }\n",
		"type nop struct{ err error }\nfunc (n *nop) Close() error { return n.err }\n" +
			"func (n *nop) Shut(c io.Closer) { shut(c) }\n" +
			"func shut(c io.Closer) { _ = c.Close() }\n",
		checkParameterEffectVariants,
	)
}

func checkParameterEffectVariants(
	t *testing.T,
	fixture buildVariantHelper,
	function func(string) *types.Func,
	package_ *packages.Package,
) {
	packages_ := []*packages.Package{package_}
	noReturns := newNoReturnAnalysis(context.Background(), packages_, nil)
	effects := newNativeEffectFacts()
	analysis := newParameterEffectAnalysis(context.Background(), packages_, effects, noReturns)
	analysis.buildAll()
	facts := newNativeEffectFacts()
	facts.addParameterEffects(analysis)
	use := facts.ParameterEffect(function("Use"), 0)
	nop := types.NewPointer(package_.Types.Scope().Lookup("nop").Type())
	shutObject, _, _ := types.LookupFieldOrMethod(nop, true, package_.Types, "Shut")
	closer, _, _ := types.LookupFieldOrMethod(nop, true, package_.Types, "Close")
	shut := shutObject.(*types.Func)
	shared := !fixture.variant
	// No shared file calls Shut, so its own package reads it. A no-op
	// Close only hides reports, so a variant keeps it.
	checkBuildVariantProbes(
		t,
		map[string][2]bool{
			"Use closes": {use.GuaranteesAny(rules.ParameterEffectClose), shared},
			"exported Shut": {facts.ReceiverEffect(shut).Known, shared},
			"exported shut": {facts.ParameterEffect(function("shut"), 0).Known, shared},
			"Shut": {analysis.receiverSummary(shut).Known, true},
			"no-op Close": {facts.NoOpClose(closer.(*types.Func)), true},
		},
	)
}

func TestCleanupManagedFactsKeepBuildVariantSources(t *testing.T) {
	t.Parallel()

	// A cleanup-managed result only hides reports, so a variant keeps it.
	runBuildVariantHelpers(
		t,
		"package fixture\nimport \"testing\"\n" +
			"func Shared(t *testing.T) *Resource { return Open(t) }\n",
		"import \"testing\"\ntype Resource struct{}\n",
		"func (*Resource) Close() error { return nil }\n" +
			"func Open(t *testing.T) *Resource {\n\tvalue := &Resource{}\n" +
			"\tt.Cleanup(func() { _ = value.Close() })\n\treturn value\n}\n",
		checkCleanupManagedVariants,
	)
}

func checkCleanupManagedVariants(
	t *testing.T,
	_ buildVariantHelper,
	function func(string) *types.Func,
	package_ *packages.Package,
) {
	packages_ := []*packages.Package{package_}
	noReturns := newNoReturnAnalysis(context.Background(), packages_, nil)
	effects := newNativeEffectFacts()
	analysis := newManagedResultAnalysis(context.Background(), packages_, effects, noReturns)
	analysis.buildAll()
	facts := newNativeEffectFacts()
	facts.addCleanupManagedResults(analysis)
	checkBuildVariantProbes(
		t,
		map[string][2]bool{
			"Open": {facts.CleanupManagedResult(function("Open"), 0), true},
			"Shared": {facts.CleanupManagedResult(function("Shared"), 0), true},
		},
	)
}

func TestHTTPResponseFactsSkipBuildVariantSources(t *testing.T) {
	t.Parallel()

	runBuildVariantHelpers(
		t,
		"package fixture\nimport \"net/http\"\n" +
			"func Fetch() (*http.Response, error) { return get() }\n",
		"import \"net/http\"\n",
		"func get() (*http.Response, error) { return http.Get(\"x\") }\n" +
			"func drain(response *http.Response) { _ = response.Body.Close() }\n",
		checkHTTPResponseVariants,
	)
}

func checkHTTPResponseVariants(
	t *testing.T,
	fixture buildVariantHelper,
	function func(string) *types.Func,
	package_ *packages.Package,
) {
	packages_ := []*packages.Package{package_}
	noReturns := newNoReturnAnalysis(context.Background(), packages_, nil)
	effects := newNativeEffectFacts()
	results := newHTTPResponseResultAnalysis(
		context.Background(),
		packages_,
		effects,
		noReturns,
	)
	results.buildAll()
	bodies := newHTTPBodyAnalysis(context.Background(), packages_, effects, noReturns)
	facts := newNativeEffectFacts()
	facts.addHTTPResponseResults(results)
	owned := facts.OwnedHTTPResponseResult(function("Fetch"), 0)
	ended := bodies.summary(function("drain"), 0) == rules.HTTPBodyEnded
	checkBuildVariantProbes(
		t,
		map[string][2]bool{
			"Fetch owned": {owned, !fixture.variant},
			"drain ends": {ended, !fixture.variant},
		},
	)
}

func TestNilabilityFactsSkipBuildVariantSources(t *testing.T) {
	t.Parallel()

	runBuildVariantHelpers(
		t,
		"package fixture\nfunc Shared() *int { return Variant() }\n",
		"",
		"func Variant() *int { return nil }\nfunc Local() *int { return nil }\n",
		checkNilabilityVariants,
	)
}

func checkNilabilityVariants(
	t *testing.T,
	fixture buildVariantHelper,
	function func(string) *types.Func,
	package_ *packages.Package,
) {
	if fixture.cgo {
		// SSA builds cgo's output, which no longer imports C.
		return
	}
	facts := newNativeEffectFacts()
	err := addNilabilityFacts(context.Background(), []*packages.Package{package_}, facts, nil)
	if err != nil {
		t.Fatal(err)
	}
	clone := cloneNativeEffectFacts(facts)
	_, shared := facts.Nilability(function("Shared"))
	_, variant := facts.Nilability(function("Variant"))
	_, local := facts.Nilability(function("Local"))
	isVariant, withheld := clone.BuildVariant(function("Variant"))
	localVariant, localWithheld := clone.BuildVariant(function("Local"))
	nilVariant, _ := (*nativeEffectFacts)(nil).BuildVariant(nil)
	checkBuildVariantProbes(
		t,
		map[string][2]bool{
			"Shared fact": {shared, true},
			"Variant fact": {variant, !fixture.variant},
			"Local fact": {local, !fixture.variant},
			"Variant variant": {isVariant, fixture.variant},
			"Variant withheld": {withheld, fixture.variant},
			"Local variant": {localVariant, fixture.variant},
			"Local withheld": {localWithheld, false},
			"nil facts variant": {nilVariant, false},
		},
	)
}

func TestBuildVariantUsesKeepSameVariantCallers(t *testing.T) {
	t.Parallel()

	// A caller in a file without a position withholds a helper's facts;
	// a caller in another file of the same variant keeps them.
	helper := "//go:build windows\n\npackage fixture\nfunc helper() {}\n"
	unplaced := buildVariantTestPackage(
		t,
		"package fixture\nfunc local() { helper() }\n",
		"helper.go",
		helper,
	)
	unplaced.Syntax[0].Package = token.NoPos
	windows := buildVariantTestPackage(
		t,
		"//go:build windows\n\npackage fixture\nfunc caller() { helper() }\n",
		"helper.go",
		helper,
	)
	uses := buildVariantUses([]*packages.Package{nil, {}, unplaced})
	same := buildVariantUses([]*packages.Package{windows})
	local, helperUse := buildVariantFunction(
		unplaced,
		"local",
	), buildVariantFunction(unplaced, "helper")
	checkBuildVariantProbes(
		t,
		map[string][2]bool{
			"unplaced local": {uses[local] == variantWithheld, true},
			"unplaced helper": {uses[helperUse] == variantWithheld, true},
			"same variant": {
				same[buildVariantFunction(windows, "helper")] == variantLocal,
				true,
			},
			"nil package": {sourceIsBuildInvariant(nil, nil), false},
		},
	)
}

func buildVariantFunction(package_ *packages.Package, name string) *types.Func {
	return package_.Types.Scope().Lookup(name).(*types.Func)
}

// buildVariantTestPackage type-checks a shared file, then a helper file.
func buildVariantTestPackage(t *testing.T, shared, helperFile, helper string) *packages.Package {
	t.Helper()
	fileSet := token.NewFileSet()
	files := make([]*ast.File, 0, 2)
	for _, source := range [][2]string{{"shared.go", shared}, {helperFile, helper}} {
		file, err := parser.ParseFile(fileSet, source[0], source[1], parser.ParseComments)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, file)
	}
	info := &types.Info{
		Types: make(map[ast.Expr]types.TypeAndValue),
		Defs: make(map[*ast.Ident]types.Object),
		Uses: make(map[*ast.Ident]types.Object),
		Selections: make(map[*ast.SelectorExpr]*types.Selection),
		Implicits: make(map[ast.Node]types.Object),
		Instances: make(map[*ast.Ident]types.Instance),
		Scopes: make(map[ast.Node]*types.Scope),
		FileVersions: make(map[*ast.File]string),
	}
	config := &types.Config{Importer: importer.Default(), FakeImportC: true}
	checked, err := config.Check("example.com/fixture", fileSet, files, info)
	if err != nil {
		t.Fatal(err)
	}
	return &packages.Package{
		ID: "example.com/fixture",
		PkgPath: "example.com/fixture",
		Fset: fileSet,
		Types: checked,
		TypesInfo: info,
		Syntax: files,
	}
}
