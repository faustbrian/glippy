package analysis

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/faustbrian/glippy/internal/contracts"
	"golang.org/x/tools/go/packages"
)

// loadImportedTestVariants loads, from source and in one load, each
// in-package test variant that an external test root imports but the roots
// leave out, as a file= query for the external test does. Neither the
// effect layers, which load without tests, nor the rule tier, which solves
// only roots, would solve it, so the external test would read no facts of
// the functions its in-package test files declare, such as an
// export_test.go helper, and no nilability summary of any of its functions,
// which are keyed by the variant (DEVELOP-7601, DEVELOP-7642). It returns
// the load, for the caller's budgets, and the well-typed variants in it.
func loadImportedTestVariants(
	ctx context.Context,
	options PackageLoadOptions,
	roots []*packages.Package,
) (PackageLoadResult, []*packages.Package, error) {
	variants := importedTestVariants(roots)
	if len(variants) == 0 {
		return PackageLoadResult{}, nil, nil
	}
	patterns := make([]string, 0, len(variants))
	for _, variant := range variants {
		testFile, found := inPackageTestFile(variant)
		if !found {
			return PackageLoadResult{}, nil, fmt.Errorf(
				"test variant %q lists no in-package test file",
				variant.ID,
			)
		}
		patterns = append(patterns, "file=" + testFile)
	}
	variantOptions := clonePackageLoadOptions(options)
	variantOptions.Patterns = patterns
	variantOptions.Tests = true
	variantOptions.LoadDependencySyntax = false
	variantOptions.LoadEffectFacts = false
	variantOptions.LoadPurityFacts = false
	variantOptions.LoadNilabilityFacts = false
	loaded, err := LoadPackages(ctx, variantOptions)
	if err != nil {
		return PackageLoadResult{}, nil, fmt.Errorf("load imported test variants: %w", err)
	}
	byID := make(map[string]*packages.Package, len(loaded.Packages))
	for _, pkg := range loaded.Packages {
		if pkg != nil {
			byID[pkg.ID] = pkg
		}
	}
	solvable := make([]*packages.Package, 0, len(variants))
	for _, variant := range variants {
		pkg := byID[variant.ID]
		if pkg == nil {
			return PackageLoadResult{}, nil, fmt.Errorf(
				"loading imported test variants did not return %q",
				variant.ID,
			)
		}
		if pkg.Types != nil && pkg.TypesInfo != nil && !pkg.IllTyped {
			solvable = append(solvable, pkg)
		}
	}
	return loaded, solvable, nil
}

// solveImportedTestVariants solves the variants loadImportedTestVariants
// returned, once the layers' facts are known, as an effect layer: the
// effect layers of a package run hold those variants as roots, so a file=
// run on the external test reads the same no-return, return-state, purity
// and nilability facts. Functions declared in the package's non-test files
// share the ordinary package's identities, which the layers already
// solved from the same source; their nilability is keyed by the variant.
func solveImportedTestVariants(
	ctx context.Context,
	options PackageLoadOptions,
	variants []*packages.Package,
	facts *nativeEffectFacts,
) error {
	if len(variants) == 0 {
		return nil
	}
	var nilabilityPackages []*packages.Package
	if options.LoadNilabilityFacts {
		nilabilityPackages = variants
	}
	return addEffectLayer(
		ctx,
		variants,
		facts,
		options.LoadPurityFacts,
		nilabilityPackages,
		contracts.NewFieldOwners(),
	)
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
