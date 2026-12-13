package analysis

import (
	"context"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"testing"

	"golang.org/x/tools/go/packages"

	"github.com/faustbrian/glippy/internal/contracts"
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

// collectVariantFacts derives one target's variant facts from its packages.
func collectVariantFacts(t *testing.T, packages_ ...*packages.Package) *VariantFacts {
	t.Helper()
	facts := newNativeEffectFacts()
	facts.variants = newVariantFacts()
	if err := addEffectLayer(
		context.Background(),
		packages_,
		facts,
		false,
		nil,
		contracts.NewFieldOwners(),
	);
		err != nil {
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

func TestCollectedVariantFactsKeepAgreeingSiblings(t *testing.T) {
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

func TestCollectedVariantFactsDropDifferingSiblings(t *testing.T) {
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

func TestCollectedVariantFactsSkipTargetsWithoutTheFunction(t *testing.T) {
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

func TestCollectedVariantFactsIntersectPackageVariants(t *testing.T) {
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
			// Every fact family, so a leak of any of them changes the digest.
			"shared.go": variantSharedSource,
			"helper_linux.go": variantHelper("os.Exit(1)", "_ = c.Close()"),
			"helper_darwin.go": variantHelper("os.Exit(1)", "_ = c.Close()"),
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
				map[string][]variantAtomKind{
					"Exit": {variantNoReturn},
					"Shut": {variantParameter},
					"nop.Shut": {variantParameter, variantReceiver},
					"Get": {variantParameter, variantHTTPResponse},
					"Drain": {variantParameter, variantHTTPBody},
				},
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

func TestCollectedVariantFactsCompareValues(t *testing.T) {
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
