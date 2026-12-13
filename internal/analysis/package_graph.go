package analysis

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"

	"golang.org/x/tools/go/packages"
)

const packageGraphMetadataLoadMode = packages.NeedName |
	packages.NeedFiles |
	packages.NeedCompiledGoFiles |
	packages.NeedImports |
	packages.NeedDeps |
	packages.NeedForTest |
	packages.NeedModule

// PackageGraphResult is one metadata-only package identity snapshot.
type PackageGraphResult struct {
	RootPackagePaths []string
	DependencyPackagePaths []string
	Diagnostics []PackageDiagnostic
}

// DiscoverPackageGraph resolves package identities without retaining syntax,
// types, control flow, SSA, export data, or effect facts.
func DiscoverPackageGraph(
	ctx context.Context,
	options PackageLoadOptions,
) (PackageGraphResult, error) {
	if ctx == nil {
		return PackageGraphResult{}, fmt.Errorf(
			"package graph discovery requires a context",
		)
	}
	if err := ctx.Err(); err != nil {
		return PackageGraphResult{}, err
	}
	patterns, limits, buildFlags, err := preparePackageLoadRequest(options)
	if err != nil {
		return PackageGraphResult{}, err
	}
	loaded, err := packages.Load(
		&packages.Config{
			Context: ctx,
			Mode: packageGraphMetadataLoadMode,
			Dir: options.Dir,
			Env: packageLoadEnvironment(options),
			BuildFlags: buildFlags,
			Tests: options.Tests,
			Overlay: cloneOverlay(options.Overlay),
		},
		patterns...,
	)
	if contextErr := ctx.Err(); contextErr != nil {
		return PackageGraphResult{}, contextErr
	}
	if err != nil {
		return PackageGraphResult{}, fmt.Errorf("discover Go package graph: %w", err)
	}
	if err := validatePackageGraphLimit(loaded, limits.maxPackages); err != nil {
		return PackageGraphResult{}, err
	}
	ordered, err := canonicalPackages(loaded)
	if err != nil {
		return PackageGraphResult{}, err
	}
	rootPaths, dependencyPaths, err := packageGraphPaths(ordered)
	if err != nil {
		return PackageGraphResult{}, err
	}
	return PackageGraphResult{
		RootPackagePaths: rootPaths,
		DependencyPackagePaths: dependencyPaths,
		Diagnostics: packageDiagnostics(ordered),
	}, nil
}

// packageGraphRoots returns load patterns that select the packages again
// without tests: the directory of each package's Go files, or, for a
// package the go command built from named files, such as a program tagged
// ignore, a file= pattern for one of its files, because its directory
// selects nothing.
func packageGraphRoots(packages_ []*packages.Package) []string {
	roots := make([]string, 0, len(packages_))
	for _, pkg := range packages_ {
		if len(pkg.GoFiles) == 0 {
			continue
		}
		if pkg.PkgPath == "command-line-arguments" {
			roots = append(roots, "file=" + pkg.GoFiles[0])
			continue
		}
		roots = append(roots, filepath.Dir(pkg.GoFiles[0]))
	}
	slices.Sort(roots)
	return slices.Compact(roots)
}

// packageImportGraphLoadMode asks go list for names, imports, and the file
// lists that file= patterns match against. Compiled file lists are left out,
// because they make go list run cgo preprocessing.
const packageImportGraphLoadMode = packages.NeedName |
	packages.NeedFiles |
	packages.NeedImports |
	packages.NeedDeps

// loadPackageImportGraph loads the complete import graph of the packages
// options selects, without syntax or types, for policy analyzers that need
// imports export data omits. Test variants are not loaded, because policy
// rules analyze production code; each path maps to its imported paths.
func loadPackageImportGraph(
	ctx context.Context,
	options PackageLoadOptions,
) (map[string][]string, error) {
	patterns, limits, buildFlags, err := preparePackageLoadRequest(options)
	if err != nil {
		return nil, err
	}
	loaded, err := packages.Load(
		&packages.Config{
			Context: ctx,
			Mode: packageImportGraphLoadMode,
			Dir: options.Dir,
			Env: packageLoadEnvironment(options),
			BuildFlags: buildFlags,
			Overlay: cloneOverlay(options.Overlay),
		},
		patterns...,
	)
	if contextErr := ctx.Err(); contextErr != nil {
		return nil, contextErr
	}
	if err != nil {
		return nil, fmt.Errorf("load Go package import graph: %w", err)
	}
	if err := validatePackageGraphLimit(loaded, limits.maxPackages); err != nil {
		return nil, err
	}
	imports := make(map[string][]string)
	packages.Visit(
		loaded,
		func(pkg *packages.Package) bool {
			paths := make([]string, 0, len(pkg.Imports))
			for _, imported := range pkg.Imports {
				paths = append(paths, imported.PkgPath)
			}
			imports[pkg.PkgPath] = paths
			return true
		},
		nil,
	)
	return imports, nil
}

// mainModuleLoadMode asks go list only for the files and module of each
// package, which decide the go.mod files that a package run checks.
const mainModuleLoadMode = packages.NeedName | packages.NeedFiles | packages.NeedModule

// DiscoverMainModuleFiles returns the go.mod files that a package run with
// options checks, those of the main modules owning a root package's Go file,
// without loading dependencies, syntax or types. A go list error, such as a
// pattern outside every main module, fails the discovery as it fails the run.
func DiscoverMainModuleFiles(ctx context.Context, options PackageLoadOptions) ([]string, error) {
	patterns, _, buildFlags, err := preparePackageLoadRequest(options)
	if err != nil {
		return nil, err
	}
	loaded, err := packages.Load(
		&packages.Config{
			Context: ctx,
			Mode: mainModuleLoadMode,
			Dir: options.Dir,
			Env: packageLoadEnvironment(options),
			BuildFlags: buildFlags,
			Tests: options.Tests,
			Overlay: cloneOverlay(options.Overlay),
		},
		patterns...,
	)
	if err != nil {
		return nil, fmt.Errorf("list main modules: %w", err)
	}
	owners := make([]*packages.Package, 0, len(loaded))
	for _, pkg := range loaded {
		for _, listing := range pkg.Errors {
			if listing.Kind == packages.ListError {
				return nil, fmt.Errorf("list main modules: %s", listing.Msg)
			}
		}
		if len(pkg.GoFiles) > 0 {
			owners = append(owners, pkg)
		}
	}
	return mainModuleFiles(owners), nil
}
