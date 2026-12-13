package analysis

import (
	"testing"

	"golang.org/x/tools/go/packages"
)

func TestIntersectVariantFactsKeysPackagesByID(t *testing.T) {
	t.Parallel()

	// halt is defined only in the test variant of the package.
	testVariant := func() *packages.Package {
		package_ := variantTargetPackage(
			t,
			map[string]string{
				"halt_linux_test.go": "package fixture\nfunc halt() {}\n",
			},
		)
		package_.ID = "example.com/fixture [example.com/fixture.test]"
		return package_
	}
	linux := newVariantFacts()
	observeVariantPackage(
		linux,
		testVariant(),
		variantObservations{"halt": {variantNoReturnFamily: {variantNoReturnAtom}}},
	)
	// A target that analyzed the package but not its test variant might
	// define halt with other facts there.
	production := newVariantFacts()
	production.noteLayer(
		[]*packages.Package{
			variantTargetPackage(
				t,
				map[string]string{"shared.go": variantSharedFixture},
			),
		},
	)
	checkVariantKinds(
		t,
		intersectVariantTargets(t, linux, production),
		map[string][]variantAtomKind{"halt": nil},
	)
	// One that analyzed the test variant without defining halt cannot
	// call it.
	tests := newVariantFacts()
	package_ := variantTargetPackage(t, map[string]string{"shared.go": variantSharedFixture})
	package_.ID = testVariant().ID
	tests.noteLayer([]*packages.Package{package_})
	checkVariantKinds(
		t,
		intersectVariantTargets(t, linux, tests),
		map[string][]variantAtomKind{"halt": {variantNoReturn}},
	)
}
