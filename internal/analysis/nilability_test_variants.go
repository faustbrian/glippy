package analysis

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/faustbrian/glippy/internal/contracts"
	"golang.org/x/tools/go/packages"
)

// solveImportedTestVariants solves the nilability of each package under
// test whose in-package test variant an external test root imports but the
// roots leave out, as a file= query for the external test does. Nilability
// keys a test variant's facts by the variant, and neither the effect
// layers, which load without tests, nor the rule tier, which solves only
// roots, would solve it, so the external test would read none of its
// summaries (DEVELOP-7601). The variant is loaded from source on its own
// and only its nilability is solved; its other effect facts share the
// ordinary package's identity, which the layers already solved.
func solveImportedTestVariants(
	ctx context.Context,
	options PackageLoadOptions,
	roots []*packages.Package,
	facts *nativeEffectFacts,
) error {
	variants := importedTestVariants(roots)
	if len(variants) == 0 {
		return nil
	}
	fieldOwners := contracts.NewFieldOwners()
	for _, variant := range variants {
		if err := ctx.Err(); err != nil {
			return err
		}
		testFile, found := inPackageTestFile(variant)
		if !found {
			return fmt.Errorf(
				"test variant %q lists no in-package test file",
				variant.ID,
			)
		}
		variantOptions := clonePackageLoadOptions(options)
		variantOptions.Patterns = []string{"file=" + testFile}
		variantOptions.Tests = true
		variantOptions.LoadDependencySyntax = false
		variantOptions.LoadEffectFacts = false
		variantOptions.LoadPurityFacts = false
		variantOptions.LoadNilabilityFacts = false
		loaded, err := LoadPackages(ctx, variantOptions)
		if err != nil {
			return fmt.Errorf("load test variant %q: %w", variant.ID, err)
		}
		index := slices.IndexFunc(
			loaded.Packages,
			func(pkg *packages.Package) bool {
				return pkg.ID == variant.ID
			},
		)
		if index < 0 {
			return fmt.Errorf(
				"loading %q did not return test variant %q",
				testFile,
				variant.ID,
			)
		}
		solved := loaded.Packages[index]
		if solved.Types == nil || solved.TypesInfo == nil || solved.IllTyped {
			continue
		}
		if err := addNilabilityFacts(
			ctx,
			[]*packages.Package{solved},
			facts,
			fieldOwners,
			recordedNoReturn(facts),
		);
			err != nil {
			return err
		}
	}
	return nil
}

// importedTestVariants returns, sorted by ID, the in-package test variants
// that external test roots import and that are not roots themselves.
func importedTestVariants(roots []*packages.Package) []*packages.Package {
	isRoot := make(map[string]bool, len(roots))
	for _, root := range roots {
		if root != nil {
			isRoot[root.ID] = true
		}
	}
	byID := make(map[string]*packages.Package)
	for _, root := range roots {
		if root == nil || root.ForTest == "" || root.PkgPath != root.ForTest + "_test" {
			continue
		}
		variant := root.Imports[root.ForTest]
		if variant == nil ||
			variant.ForTest != root.ForTest ||
			variant.PkgPath != root.ForTest ||
			isRoot[variant.ID] {
			continue
		}
		byID[variant.ID] = variant
	}
	result := make([]*packages.Package, 0, len(byID))
	for _, variant := range byID {
		result = append(result, variant)
	}
	slices.SortFunc(
		result,
		func(left, right *packages.Package) int {
			return strings.Compare(left.ID, right.ID)
		},
	)
	return result
}

// inPackageTestFile returns the first test file a test variant compiles,
// which only that variant does, so a file= query for it loads the variant.
func inPackageTestFile(variant *packages.Package) (string, bool) {
	for _, path := range variant.GoFiles {
		if strings.HasSuffix(path, "_test.go") {
			return path, true
		}
	}
	return "", false
}
