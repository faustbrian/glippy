package analysis

import (
	"bufio"
	"context"
	"fmt"
	"go/ast"
	"go/parser"
	"go/types"
	"os"
	"slices"

	"github.com/faustbrian/glippy/internal/rules"
	"golang.org/x/tools/go/gcexportdata"
	"golang.org/x/tools/go/packages"
)

// recompiledChecks type-checks, from source, the dependencies a root's
// test recompiles, such as `helper [p.test]`, once for every fact rule of
// the run. Each rule then runs its facts over each against the test build,
// as go vet does. Each package's facts stay under its own ID, so only the
// test that imports it reads them; importers outside the test keep the
// ordinary package's facts.
type recompiledChecks struct {
	// list holds them, in dependency order, from the roots' reload, which
	// loads with tests in full whatever load planned the run.
	list []packageFactRecompiled
	// checked holds each checked package by ID, or nil for one that keeps
	// the ordinary package's facts.
	checked map[string]*packages.Package
	// sources adds every checked package's sources to the reload's.
	sources PackageSourceSet
}

func checkRecompiledPackages(
	plan packageFactPlan,
	loaded PackageLoadResult,
	rootOptions PackageLoadOptions,
) (*recompiledChecks, error) {
	checks := &recompiledChecks{
		list: recompiledPackages(loaded.Packages, plan.roots),
		checked: make(map[string]*packages.Package),
		sources: loaded.Sources,
	}
	if len(checks.list) == 0 {
		return checks, nil
	}
	limits, err := resolvePackageResourceLimits(rootOptions)
	if err != nil {
		return nil, err
	}
	byID := make(map[string]*packages.Package)
	packages.Visit(
		loaded.Packages,
		nil,
		func(pkg *packages.Package) {
			byID[pkg.ID] = pkg
		},
	)
	checkedTypes := make(map[string]*types.Package)
	for _, recompiled := range checks.list {
		node := byID[recompiled.id]
		if node == nil {
			return nil, fmt.Errorf(
				"package fact plan lists unloaded package %q",
				recompiled.id,
			)
		}
		checked, sources, err := checkRecompiledPackage(
			node,
			checkedTypes,
			checks.sources,
			rootOptions,
			limits,
		)
		if err != nil {
			return nil, err
		}
		checks.checked[recompiled.id] = checked
		if checked != nil {
			checkedTypes[checked.ID] = checked.Types
			checks.sources = sources
		}
	}
	return checks, nil
}

// runRecompiledBefore runs, in dependency order, the checked recompiled
// packages that root reaches and this rule has not run yet.
func (r *packageAnalyzerRule) runRecompiledBefore(
	ctx context.Context,
	checks *recompiledChecks,
	done map[string]bool,
	root *packages.Package,
	loaded PackageLoadResult,
	rootOptions PackageLoadOptions,
	cachePlan *packageCachePlan,
	severity rules.Severity,
	store *retainedPackageFactStore,
	base *packageCacheBaseMemo,
) error {
	// Only a test variant or external test reaches a recompiled package.
	if len(done) == len(checks.list) || root.ForTest == "" {
		return nil
	}
	reached := make(map[string]bool)
	packages.Visit(
		[]*packages.Package{root},
		nil,
		func(pkg *packages.Package) {
			reached[pkg.ID] = true
		},
	)
	withSources := loaded
	withSources.Sources = checks.sources
	for _, recompiled := range checks.list {
		if done[recompiled.id] || !reached[recompiled.id] {
			continue
		}
		done[recompiled.id] = true
		checked := checks.checked[recompiled.id]
		if checked == nil {
			continue
		}
		if _, err := r.runRetainedFactPackage(
			ctx,
			checked,
			withSources,
			rootOptions,
			cachePlan,
			map[string]string{},
			severity,
			store,
			true,
			base,
		);
			err != nil {
			return err
		}
	}
	return nil
}

// checkRecompiledPackage type-checks a recompiled package from its source
// against the types its loaded imports have in the root load, which for the
// package under test are those of its test variant. It returns nil when the
// package cannot be checked that way, such as a cgo package, whose compiled
// files differ from its sources; the package then keeps the ordinary
// package's facts. sources holds what the run already retains, which the
// package's own count against.
func checkRecompiledPackage(
	node *packages.Package,
	checkedTypes map[string]*types.Package,
	sources PackageSourceSet,
	rootOptions PackageLoadOptions,
	limits packageResourceLimits,
) (*packages.Package, PackageSourceSet, error) {
	if node.Fset == nil ||
		len(node.GoFiles) == 0 ||
		!slices.Equal(node.GoFiles, node.CompiledGoFiles) {
		return nil, PackageSourceSet{}, nil
	}
	collector := newPackageSourceCollector(limits, false)
	if err := capturePackageOriginalSources(
		[]*packages.Package{node},
		rootOptions.Overlay,
		collector,
	);
		err != nil {
		return nil, PackageSourceSet{}, err
	}
	own, err := collector.result(false)
	if err != nil {
		return nil, PackageSourceSet{}, err
	}
	if err := validatePackageFactWaveSources(sources, own, limits); err != nil {
		return nil, PackageSourceSet{}, err
	}
	merged, err := MergePackageSourceSets(sources, own)
	if err != nil {
		return nil, PackageSourceSet{}, err
	}
	syntax := make([]*ast.File, 0, len(node.GoFiles))
	for _, path := range node.GoFiles {
		file, found := own.Lookup(path)
		if !found {
			return nil, PackageSourceSet{}, fmt.Errorf(
				"recompiled package %q source %q was not captured",
				node.ID,
				path,
			)
		}
		parsed, err := parser.ParseFile(
			node.Fset,
			path,
			file.Bytes(),
			parser.ParseComments | parser.SkipObjectResolution,
		)
		if err != nil {
			return nil, PackageSourceSet{}, nil
		}
		syntax = append(syntax, parsed)
	}
	information := &types.Info{
		Types: make(map[ast.Expr]types.TypeAndValue),
		Instances: make(map[*ast.Ident]types.Instance),
		Defs: make(map[*ast.Ident]types.Object),
		Uses: make(map[*ast.Ident]types.Object),
		Implicits: make(map[ast.Node]types.Object),
		Scopes: make(map[ast.Node]*types.Scope),
		Selections: make(map[*ast.SelectorExpr]*types.Selection),
		FileVersions: make(map[*ast.File]string),
	}
	goVersion := ""
	if node.Module != nil && node.Module.GoVersion != "" {
		goVersion = "go" + node.Module.GoVersion
	}
	configuration := types.Config{
		Importer: &recompiledImporter{node: node, checked: checkedTypes},
		Sizes: node.TypesSizes,
		GoVersion: goVersion,
	}
	checked, typeErr := configuration.Check(node.PkgPath, node.Fset, syntax, information)
	if typeErr != nil || checked == nil {
		return nil, PackageSourceSet{}, nil
	}
	result := *node
	result.Types = checked
	result.Syntax = syntax
	result.TypesInfo = information
	result.Errors = nil
	result.TypeErrors = nil
	result.IllTyped = false
	return &result, merged, nil
}

// recompiledImporter resolves a recompiled package's imports to the types
// they have in the root load, or, for one checked here, to those. A load
// whose roots leave the package under test's variant out, as a file=
// pattern does, holds the recompiled package's own imports only as
// incomplete stubs; the importer completes them in place from their export
// data, as go/packages completes the ones it loads, so every import keeps
// one identity. An import it cannot complete makes the check fail, and the
// package keeps the ordinary package's facts.
type recompiledImporter struct {
	node *packages.Package
	checked map[string]*types.Package
	// reached is the view, built on the first incomplete import.
	reached map[string]*types.Package
}

func (i *recompiledImporter) Import(path string) (*types.Package, error) {
	imported := i.node.Imports[path]
	if imported != nil {
		if checked := i.checked[imported.ID]; checked != nil {
			return checked, nil
		}
		if imported.Types != nil && !imported.Types.Complete() {
			if i.reached == nil {
				i.reached = i.view()
			}
			if err := completeFromExportData(imported, i.reached); err != nil {
				return nil, err
			}
		}
		if imported.Types != nil && imported.Types.Complete() {
			return imported.Types, nil
		}
	}
	return nil, fmt.Errorf("recompiled package %q import %q is unavailable", i.node.ID, path)
}

// view returns, by path, the types of every package the recompiled package
// reaches, those checked here first, as its own type check sees them.
func (i *recompiledImporter) view() map[string]*types.Package {
	view := make(map[string]*types.Package)
	packages.Visit(
		[]*packages.Package{i.node},
		nil,
		func(dependency *packages.Package) {
			if dependency == i.node {
				return
			}
			if checked := i.checked[dependency.ID]; checked != nil {
				view[dependency.PkgPath] = checked
			} else if dependency.Types != nil {
				view[dependency.PkgPath] = dependency.Types
			}
		},
	)
	return view
}

// completeFromExportData reads a loaded package's export data into its
// incomplete types, which view must hold under its path, resolving its
// dependencies through view so they keep the types they already have. A
// package without export data stays incomplete.
func completeFromExportData(pkg *packages.Package, view map[string]*types.Package) error {
	if pkg.ExportFile == "" || pkg.Fset == nil {
		return nil
	}
	view[pkg.PkgPath] = pkg.Types
	file, err := os.Open(pkg.ExportFile)
	if err != nil {
		return fmt.Errorf("open export data of %q: %w", pkg.ID, err)
	}
	defer file.Close()
	reader, err := gcexportdata.NewReader(bufio.NewReader(file))
	if err != nil {
		return fmt.Errorf("read export data of %q: %w", pkg.ID, err)
	}
	read, err := gcexportdata.Read(reader, pkg.Fset, view, pkg.PkgPath)
	if err != nil {
		return fmt.Errorf("read export data of %q: %w", pkg.ID, err)
	}
	if read != pkg.Types {
		return fmt.Errorf("export data of %q did not complete its loaded types", pkg.ID)
	}
	return nil
}

// missesRecompiledDependency reports whether a loaded graph reaches, from
// a test root, an ordinary package that imports the package under test,
// where a full load with tests would have recompiled that package for the
// test. A package session that resolves a new import without tests builds
// such a graph; it loads in full instead, so the session's graph matches
// the test build that every consumer of it, not only the fact rules, sees.
func missesRecompiledDependency(loaded []*packages.Package) bool {
	// Only a package whose internal test files form a test variant has its
	// importers recompiled.
	variants := make(map[string]bool)
	packages.Visit(
		loaded,
		nil,
		func(pkg *packages.Package) {
			if pkg.ForTest != "" && pkg.PkgPath == pkg.ForTest {
				variants[pkg.PkgPath] = true
			}
		},
	)
	for _, root := range loaded {
		if root == nil || root.ForTest == "" || !variants[root.ForTest] {
			continue
		}
		missed := false
		visited := make(map[*packages.Package]bool)
		var visit func(*packages.Package)
		visit = func(pkg *packages.Package) {
			if missed || pkg == nil || visited[pkg] {
				return
			}
			visited[pkg] = true
			for _, imported := range pkg.Imports {
				if imported == nil {
					continue
				}
				if pkg != root &&
					pkg.ForTest == "" &&
					imported.PkgPath == root.ForTest {
					missed = true
					return
				}
				visit(imported)
			}
		}
		visit(root)
		if missed {
			return true
		}
	}
	return false
}
