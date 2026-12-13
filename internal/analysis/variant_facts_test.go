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
	merged := IntersectVariantFacts(
		variantTarget(t, map[string]string{"helper_linux.go": exits}),
		variantTarget(t, map[string]string{"helper_darwin.go": exits}),
	)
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

	merged := IntersectVariantFacts(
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
		merged := IntersectVariantFacts(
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
		merged := IntersectVariantFacts(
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
	merged := IntersectVariantFacts(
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
		IntersectVariantFacts(target),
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
}
