package analysis

import (
	"context"
	"fmt"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"maps"
	"reflect"
	"slices"
	"testing"

	"golang.org/x/tools/go/packages"

	"github.com/faustbrian/glippy/internal/rules"
)

const variantSharedSource = `package fixture

import "io"

func Caller(c io.Closer) { Exit(); Shut(c) }

type nop struct{}
`

// variantHelperSource defines one function of each fact family; body is
// "os.Exit(1)" for a sibling that never returns.
const variantHelperSource = `package fixture

import (
	"io"
	"net/http"
	"os"
	"testing"
)

var _ = os.Exit

func Exit() { %s }
func Skip(t *testing.T) { t.SkipNow() }
func Fail(t *testing.T) { t.FailNow() }
func Shut(c io.Closer) { %s }
func (n *nop) Shut(c io.Closer) { _ = c.Close() }
func Get(c *http.Client) (*http.Response, error) { return c.Get("http://example.com") }
func Drain(r *http.Response) { _ = r.Body.Close() }
func local() { os.Exit(2) }
func Local() { local() }
`

// variantTargetPackage type-checks files as one package of one target.
func variantTargetPackage(t *testing.T, files map[string]string) *packages.Package {
	t.Helper()
	fileSet := token.NewFileSet()
	syntax := make([]*ast.File, 0, len(files))
	for _, name := range slices.Sorted(maps.Keys(files)) {
		file, err := parser.ParseFile(fileSet, name, files[name], parser.ParseComments)
		if err != nil {
			t.Fatal(err)
		}
		syntax = append(syntax, file)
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
	checked, err := config.Check("example.com/fixture", fileSet, syntax, info)
	if err != nil {
		t.Fatal(err)
	}
	return &packages.Package{
		ID: "example.com/fixture",
		PkgPath: "example.com/fixture",
		Fset: fileSet,
		Types: checked,
		TypesInfo: info,
		Syntax: syntax,
	}
}

// collectVariantFacts derives one target's variant facts from its packages.
func collectVariantFacts(t *testing.T, packages_ ...*packages.Package) *VariantFacts {
	t.Helper()
	facts := newNativeEffectFacts()
	facts.variants = newVariantFacts()
	if err := addEffectLayer(context.Background(), packages_, facts, false, nil); err != nil {
		t.Fatal(err)
	}
	return facts.variants
}

func variantTarget(t *testing.T, files map[string]string) *VariantFacts {
	t.Helper()
	files["shared.go"] = variantSharedSource
	return collectVariantFacts(t, variantTargetPackage(t, files))
}

func variantHelper(exit, shut string) string {
	return fmt.Sprintf(variantHelperSource, exit, shut)
}

// intersectVariantTargets intersects targets, failing the test on error.
func intersectVariantTargets(t *testing.T, targets ...*VariantFacts) *VariantFacts {
	t.Helper()
	merged, err := IntersectVariantFacts(targets...)
	if err != nil {
		t.Fatal(err)
	}
	return merged
}

// variantKinds lists the fact kinds a merged record keeps for key.
func variantKinds(facts *VariantFacts, key string) []variantAtomKind {
	function := facts.functions["example.com/fixture." + key]
	if function == nil {
		return nil
	}
	kinds := make([]variantAtomKind, 0)
	for _, atoms := range function.families {
		for atom := range atoms {
			kinds = append(kinds, atom.kind)
		}
	}
	slices.Sort(kinds)
	return kinds
}

func checkVariantKinds(t *testing.T, facts *VariantFacts, want map[string][]variantAtomKind) {
	t.Helper()
	for key, kinds := range want {
		if got := variantKinds(facts, key); !slices.Equal(got, kinds) {
			t.Errorf("%s facts = %v, want %v", key, got, kinds)
		}
	}
}

func TestIntersectVariantFactsKeepsAgreeingSiblings(t *testing.T) {
	t.Parallel()

	exits := variantHelper("os.Exit(1)", "_ = c.Close()")
	linux := variantTarget(t, map[string]string{"helper_linux.go": exits})
	merged := intersectVariantTargets(
		t,
		linux,
		variantTarget(t, map[string]string{"helper_darwin.go": exits}),
	)
	// Agreeing siblings keep every fact with its value.
	if alone := intersectVariantTargets(t, linux); !reflect.DeepEqual(merged, alone) {
		t.Errorf("merged facts differ from each target's own")
	}
	checkVariantKinds(
		t,
		merged,
		map[string][]variantAtomKind{
			"Exit": {variantNoReturn},
			"Skip": {variantNoReturn, variantTestingSkip, variantParameter},
			"Fail": {variantNoReturn, variantTestingFailure, variantParameter},
			"Shut": {variantParameter},
			"nop.Shut": {variantParameter, variantReceiver},
			"Get": {variantParameter, variantHTTPResponse},
			"Drain": {variantParameter, variantHTTPBody},
			// local is unexported and read only from its own variant, so
			// it is resolved with its callers.
			"local": {variantNoReturn},
			"Local": {variantNoReturn},
		},
	)
	// Shared functions are not variant facts.
	if _, found := merged.functions["example.com/fixture.Caller"]; found {
		t.Error("shared Caller recorded as a variant function")
	}
}

func TestIntersectVariantFactsDropsDifferingSiblings(t *testing.T) {
	t.Parallel()

	merged := intersectVariantTargets(
		t,
		variantTarget(
			t,
			map[string]string{
				"helper_linux.go": variantHelper("os.Exit(1)", "_ = c.Close()"),
			},
		),
		variantTarget(t, map[string]string{"helper_darwin.go": variantHelper("", "_ = c")}),
	)
	checkVariantKinds(
		t,
		merged,
		map[string][]variantAtomKind{
			"Exit": {},
			"Shut": {},
			"Skip": {variantNoReturn, variantTestingSkip, variantParameter},
			"Get": {variantParameter, variantHTTPResponse},
		},
	)
}

func TestIntersectVariantFactsWithholdsOtherBuildTerms(t *testing.T) {
	t.Parallel()

	exits := variantHelper("os.Exit(1)", "_ = c.Close()")
	for _, header := range
		[]string{
			"//go:build linux && integration\n\n",
			"//go:build go1.21\n\n",
			"// +build linux,gccgo\n\n",
		} {
		merged := intersectVariantTargets(
			t,
			variantTarget(t, map[string]string{"helper.go": header + exits}),
			variantTarget(t, map[string]string{"helper.go": header + exits}),
		)
		if len(merged.functions) != 0 {
			t.Errorf("%q kept %d variant functions", header, len(merged.functions))
		}
	}
	for _, header := range
		[]string{
			"//go:build (linux || darwin) && !cgo\n\n",
			"//go:build unix && amd64\n\n",
			"// +build linux darwin\n\n",
			cgoOutputHeader + "\n\n",
		} {
		merged := intersectVariantTargets(
			t,
			variantTarget(t, map[string]string{"helper.go": header + exits}),
		)
		checkVariantKinds(
			t,
			merged,
			map[string][]variantAtomKind{"Exit": {variantNoReturn}},
		)
	}
}

func TestVariantEligibleRejectsMalformedLines(t *testing.T) {
	t.Parallel()

	facts := newVariantFacts()
	facts.noteLayer([]*packages.Package{nil, {}})
	if len(facts.functions) != 0 {
		t.Error("packages without type information noted functions")
	}

	if variantEligible("//go:build linux &&") {
		t.Error("malformed build line is eligible")
	}
	if !variantEligible("windows") {
		t.Error("file-name suffix is not eligible")
	}
}

func TestIntersectVariantFactsSkipsTargetsWithoutTheFunction(t *testing.T) {
	t.Parallel()

	exits := variantHelper("os.Exit(1)", "_ = c.Close()")
	merged := intersectVariantTargets(
		t,
		variantTarget(
			t,
			map[string]string{
				"helper_linux.go": exits,
				"only_linux.go": "package fixture\nimport \"os\"\nfunc Only() { os.Exit(1) }\n",
				"sig_linux.go": "package fixture\nimport \"os\"\nfunc Sig(int) { os.Exit(1) }\n",
				"asm_linux.go": "package fixture\nimport \"os\"\nfunc Asm() { os.Exit(1) }\n",
			},
		),
		variantTarget(
			t,
			map[string]string{
				"helper_darwin.go": exits,
				"sig_darwin.go": "package fixture\nimport \"os\"\nfunc Sig(string) { os.Exit(1) }\n",
				"asm_darwin.go": "package fixture\nfunc Asm()\n",
			},
		),
	)
	checkVariantKinds(
		t,
		merged,
		map[string][]variantAtomKind{
			// Darwin cannot call Only, so linux alone decides.
			"Only": {variantNoReturn},
			// A body darwin implements elsewhere derives nothing.
			"Asm": {},
		},
	)
	// Siblings whose signatures differ keep nothing.
	if _, found := merged.functions["example.com/fixture.Sig"]; found {
		t.Error("Sig with differing signatures kept")
	}
}

func TestVariantFactsIntersectPackageVariantsOfOneTarget(t *testing.T) {
	t.Parallel()

	exits := variantHelper("os.Exit(1)", "_ = c.Close()")
	shared := map[string]string{"shared.go": variantSharedSource}
	production := map[string]string{"helper_linux.go": exits}
	test := map[string]string{"helper_linux.go": variantHelper("", "_ = c.Close()")}
	maps.Copy(production, shared)
	maps.Copy(test, shared)
	target := collectVariantFacts(
		t,
		variantTargetPackage(t, production),
		variantTargetPackage(t, test),
	)
	checkVariantKinds(
		t,
		intersectVariantTargets(t, target),
		map[string][]variantAtomKind{"Exit": {}, "Shut": {variantParameter}},
	)
}

func TestLoadCollectsVariantFactsOnlyWhenAsked(t *testing.T) {
	t.Parallel()

	if (PackageLoadResult{}).VariantFacts() != nil {
		t.Error("a load without effect facts has variant facts")
	}
	root := writeBuildVariantModule(
		t,
		map[string]string{
			"go.mod": "module example.com/fixture\n\ngo 1.22\n",
			"shared.go": "package fixture\nfunc Caller() { Exit() }\n",
			"helper_linux.go": "package fixture\nimport \"os\"\nfunc Exit() { os.Exit(1) }\n",
			"helper_darwin.go": "package fixture\nimport \"os\"\nfunc Exit() { os.Exit(1) }\n",
		},
	)
	digests := make([]string, 0, 2)
	for _, collect := range []bool{false, true} {
		loaded, err := LoadPackages(
			context.Background(),
			PackageLoadOptions{
				Dir: root,
				Patterns: []string{"./..."},
				Requirement: rules.RequireTypes,
				LoadEffectFacts: true,
				CollectVariantFacts: collect,
				GOOS: "linux",
				GOARCH: "amd64",
				rootEffectLayer: true,
			},
		)
		if err != nil {
			t.Fatal(err)
		}
		// Collecting reads the analyses only; the load's own facts stay.
		digests = append(digests, fmt.Sprint(loaded.effectFacts.digest()))
		facts := loaded.VariantFacts()
		if (facts != nil) != collect {
			t.Fatalf("collect %t: variant facts %v", collect, facts)
		}
		if collect {
			checkVariantKinds(
				t,
				facts,
				map[string][]variantAtomKind{"Exit": {variantNoReturn}},
			)
		}
	}
	if digests[0] != digests[1] {
		t.Error("collecting variant facts changed the load's effect facts")
	}
}

// variantValueSources declares siblings that derive the same kinds of
// fact with different values on each target.
var variantValueSources = [2]string{
	`package fixture

import (
	"io"
	"net/http"
	"testing"
)

func Stop(t *testing.T) { t.SkipNow() }
func Maybe(c io.Closer, b bool) { if b { _ = c.Close() } }
func Body(r *http.Response) { _ = r.Body.Close() }
`,
	`package fixture

import (
	"io"
	"net/http"
	"testing"
)

func Stop(t *testing.T) { t.FailNow() }
func Maybe(c io.Closer, b bool) { _ = c.Close() }
func Body(r *http.Response) { _ = r.StatusCode }
`,
}

func TestIntersectVariantFactsComparesFactValues(t *testing.T) {
	t.Parallel()

	linux := collectVariantFacts(
		t,
		variantTargetPackage(
			t,
			map[string]string{"value_linux.go": variantValueSources[0]},
		),
	)
	darwin := collectVariantFacts(
		t,
		variantTargetPackage(
			t,
			map[string]string{"value_darwin.go": variantValueSources[1]},
		),
	)
	for _, key := range []string{"Maybe", "Body"} {
		linuxKinds := variantKinds(intersectVariantTargets(t, linux), key)
		darwinKinds := variantKinds(intersectVariantTargets(t, darwin), key)
		if len(linuxKinds) < 2 || !slices.Equal(linuxKinds, darwinKinds) {
			t.Fatalf(
				"%s kinds %v and %v, want the same two or more",
				key,
				linuxKinds,
				darwinKinds,
			)
		}
	}
	merged := intersectVariantTargets(t, linux, darwin)
	checkVariantKinds(
		t,
		merged,
		map[string][]variantAtomKind{
			// Both stop, but one skips the test and the other fails it.
			"Stop": {variantNoReturn, variantParameter},
			// The parameter is closed on one path on linux, on every path
			// on darwin, and the body is ended only on linux.
			"Maybe": {variantParameter},
			"Body": {variantParameter},
		},
	)
}

func TestIntersectVariantFactsIgnoresTargetOrder(t *testing.T) {
	t.Parallel()

	exits := variantHelper("os.Exit(1)", "_ = c.Close()")
	targets := func() []*VariantFacts {
		return []*VariantFacts{
			variantTarget(t, map[string]string{"helper_linux.go": exits}),
			variantTarget(
				t,
				map[string]string{"helper_darwin.go": variantHelper("", "_ = c")},
			),
			variantTarget(t, map[string]string{"helper_windows.go": exits}),
		}
	}
	inputs := targets()
	forward := intersectVariantTargets(t, inputs...)
	backward := intersectVariantTargets(t, inputs[2], inputs[1], inputs[0])
	if !reflect.DeepEqual(forward, backward) {
		t.Error("intersection depends on target order")
	}
	if !reflect.DeepEqual(inputs, targets()) {
		t.Error("intersection changed its inputs")
	}
}

func TestIntersectVariantFactsRequiresEveryTargetToAnalyzeThePackage(t *testing.T) {
	t.Parallel()

	only := "package fixture\nimport \"os\"\nfunc Only() { os.Exit(1) }\n"
	linux := collectVariantFacts(
		t,
		variantTargetPackage(t, map[string]string{"only_linux.go": only}),
	)
	// A target whose load never reached the package records nothing for
	// it, which must not read as "does not define Only".
	merged := intersectVariantTargets(t, linux, newVariantFacts())
	if len(merged.functions) != 0 {
		t.Errorf(
			"kept %d functions of a package one target did not analyze",
			len(merged.functions),
		)
	}
	if _, err := IntersectVariantFacts(linux, nil); err == nil {
		t.Error("a missing target record was accepted")
	}
	if merged := intersectVariantTargets(t); len(merged.functions) != 0 {
		t.Error("no targets kept functions")
	}
}

func TestVariantFunctionKeyUnaliasesReceivers(t *testing.T) {
	t.Parallel()

	package_ := variantTargetPackage(
		t,
		map[string]string{
			"alias.go": "package fixture\ntype nop struct{}\ntype alias = nop\n" +
				"func (alias) M() {}\nfunc (*alias) P() {}\n",
		},
	)
	nop := package_.Types.Scope().Lookup("nop").Type()
	for _, name := range []string{"M", "P"} {
		method, _, _ := types.LookupFieldOrMethod(
			types.NewPointer(nop),
			true,
			package_.Types,
			name,
		)
		if key := variantFunctionKey(method.(*types.Func));
			key != "example.com/fixture.nop." + name {
			t.Errorf("%s key = %q", name, key)
		}
	}
}

func TestLoadRejectsVariantFactsWithoutRootEffects(t *testing.T) {
	t.Parallel()

	for _, options := range
		[]PackageLoadOptions{
			{
				Requirement: rules.RequireTypes,
				CollectVariantFacts: true,
				rootEffectLayer: true,
			},
			{
				Requirement: rules.RequireTypes,
				CollectVariantFacts: true,
				LoadEffectFacts: true,
			},
		} {
		if _, err := LoadPackages(context.Background(), options); err == nil {
			t.Errorf("%+v loaded", options)
		}
	}
}
