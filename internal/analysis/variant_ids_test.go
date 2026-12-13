package analysis

import (
	"context"
	"testing"

	"golang.org/x/tools/go/packages"

	"github.com/faustbrian/glippy/internal/rules"
)

// variantTestPackage type-checks files as the test variant of the fixture
// package.
func variantTestPackage(t *testing.T, files map[string]string) *packages.Package {
	t.Helper()
	package_ := variantTargetPackage(t, files)
	package_.ID = "example.com/fixture [example.com/fixture.test]"
	package_.ForTest = "example.com/fixture"
	return package_
}

func TestIntersectVariantFactsTracksTestVariants(t *testing.T) {
	t.Parallel()

	shared := map[string]string{"shared.go": variantSharedFixture}
	// halt is defined only in the test variant of the package.
	linux := newVariantFacts()
	observeVariantPackage(
		linux,
		variantTestPackage(
			t,
			map[string]string{
				"halt_linux_test.go": "package fixture\nfunc halt() {}\n",
			},
		),
		variantObservations{"halt": {variantNoReturnFamily: {variantNoReturnAtom}}},
	)
	// A target that loaded the package without its tests might define
	// halt with other facts there.
	production := newVariantFacts()
	production.noteLayer([]*packages.Package{variantTargetPackage(t, shared)})
	checkVariantKinds(
		t,
		intersectVariantTargets(t, linux, production),
		map[string][]variantAtomKind{"halt": nil},
	)
	// One that loaded the tests without defining halt cannot call it.
	tests := newVariantFacts()
	tests.noteLayer([]*packages.Package{variantTestPackage(t, shared)})
	checkVariantKinds(
		t,
		intersectVariantTargets(t, linux, tests),
		map[string][]variantAtomKind{"halt": {variantNoReturn}},
	)
}

func TestIntersectVariantFactsKeepsProductionFunctionsWithoutTests(t *testing.T) {
	t.Parallel()

	files := map[string]string{
		"shared.go": variantSharedFixture,
		"exit_linux.go": variantFixtureSource,
	}
	exits := variantObservations{"Exit": {variantNoReturnFamily: {variantNoReturnAtom}}}
	// Linux loads the package and its test variant, darwin only the
	// package, as where the internal tests compile on one target alone.
	linux := newVariantFacts()
	observeVariantPackage(linux, variantTargetPackage(t, files), exits)
	observeVariantPackage(linux, variantTestPackage(t, files), exits)
	darwin := newVariantFacts()
	observeVariantPackage(
		darwin,
		variantTargetPackage(
			t,
			map[string]string{
				"shared.go": variantSharedFixture,
				"exit_darwin.go": variantFixtureSource,
			},
		),
		exits,
	)
	checkVariantKinds(
		t,
		intersectVariantTargets(t, linux, darwin),
		map[string][]variantAtomKind{"Exit": {variantNoReturn}},
	)
}

func TestLoadedVariantFactsTrackTestVariants(t *testing.T) {
	t.Parallel()

	stops := "package fixture\nimport \"os\"\nfunc Stop() { os.Exit(1) }\n"
	halts := "package fixture\nimport \"os\"\nfunc halt() { os.Exit(1) }\n"
	root := writeBuildVariantModule(
		t,
		map[string]string{
			"go.mod": "module example.com/fixture\n\ngo 1.22\n",
			"shared.go": "package fixture\nfunc Run() { Stop() }\n",
			"stop_linux.go": stops,
			"stop_darwin.go": stops,
			"halt_linux_test.go": halts,
			"halt_darwin_test.go": halts,
			"shared_test.go": "package fixture\nimport \"testing\"\nfunc TestRun(*testing.T) { halt() }\n",
		},
	)
	collect := func(goos string, tests bool) *VariantFacts {
		loaded, err := LoadPackages(
			context.Background(),
			PackageLoadOptions{
				Dir: root,
				Patterns: []string{"./..."},
				Requirement: rules.RequireTypes,
				Tests: tests,
				LoadEffectFacts: true,
				CollectVariantFacts: true,
				GOOS: goos,
				GOARCH: "amd64",
				rootEffectLayer: true,
			},
		)
		if err != nil {
			t.Fatal(err)
		}
		return loaded.VariantFacts()
	}
	linux := collect("linux", true)
	checkVariantKinds(
		t,
		intersectVariantTargets(t, linux, collect("darwin", false)),
		map[string][]variantAtomKind{"Stop": {variantNoReturn}, "halt": nil},
	)
	checkVariantKinds(
		t,
		intersectVariantTargets(t, linux, collect("darwin", true)),
		map[string][]variantAtomKind{"Stop": {variantNoReturn}, "halt": {variantNoReturn}},
	)
}
