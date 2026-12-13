package analysis

import (
	"context"
	"fmt"
	"go/ast"
	"go/parser"
	"go/types"
	"slices"

	"github.com/faustbrian/glippy/internal/rules"
	"golang.org/x/tools/go/packages"
)

// recompiledFactRun type-checks, from source, the dependencies a root's
// test recompiles, such as `helper [p.test]`, and runs the rule's facts
// over each against the test build, as go vet does. Each package's facts
// stay under its own ID, so only the test variant that imports it reads
// them; importers outside the test keep the ordinary package's facts.
type recompiledFactRun struct {
	// recompiled lists them, in dependency order, from the roots' reload,
	// which loads with tests in full whatever load planned the run.
	recompiled []packageFactRecompiled
	byID map[string]*packages.Package
	done map[string]bool
	// checked holds the types each recompiled package was checked to, which
	// a recompiled package that imports it, such as `helper [p.test]` for a
	// recompiled `p [p.test]`, must see instead of the load's.
	checked map[string]*types.Package
}

func newRecompiledFactRun(plan packageFactPlan, loaded PackageLoadResult) *recompiledFactRun {
	recompiled := recompiledPackages(loaded.Packages, plan.roots)
	byID := make(map[string]*packages.Package)
	if len(recompiled) > 0 {
		packages.Visit(
			loaded.Packages,
			nil,
			func(pkg *packages.Package) {
				byID[pkg.ID] = pkg
			},
		)
	}
	return &recompiledFactRun{
		recompiled: recompiled,
		byID: byID,
		done: make(map[string]bool),
		checked: make(map[string]*types.Package),
	}
}

// before runs, in dependency order, the recompiled packages that root
// imports, directly or not, that have not run yet.
func (r *packageAnalyzerRule) runRecompiledBefore(
	ctx context.Context,
	run *recompiledFactRun,
	root *packages.Package,
	loaded PackageLoadResult,
	rootOptions PackageLoadOptions,
	limits packageResourceLimits,
	cachePlan *packageCachePlan,
	severity rules.Severity,
	store *retainedPackageFactStore,
	base *packageCacheBaseMemo,
) error {
	// Only a test variant or external test reaches a recompiled package.
	if len(run.done) == len(run.recompiled) || root.ForTest == "" {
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
	for _, recompiled := range run.recompiled {
		if run.done[recompiled.id] || !reached[recompiled.id] {
			continue
		}
		run.done[recompiled.id] = true
		node := run.byID[recompiled.id]
		if node == nil {
			return fmt.Errorf(
				"package fact plan lists unloaded package %q",
				recompiled.id,
			)
		}
		checked, sources, err := checkRecompiledPackage(
			node,
			run.checked,
			loaded,
			rootOptions,
			limits,
		)
		if err != nil {
			return err
		}
		if checked == nil {
			continue
		}
		run.checked[checked.ID] = checked.Types
		withSources := loaded
		withSources.Sources = sources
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
// package's facts.
func checkRecompiledPackage(
	node *packages.Package,
	checkedTypes map[string]*types.Package,
	loaded PackageLoadResult,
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
	if err := validatePackageFactWaveSources(loaded.Sources, own, limits); err != nil {
		return nil, PackageSourceSet{}, err
	}
	sources, err := MergePackageSourceSets(loaded.Sources, own)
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
		Importer: recompiledImporter{node: node, checked: checkedTypes},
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
	return &result, sources, nil
}

// recompiledImporter resolves a recompiled package's imports to the types
// they have in the root load.
type recompiledImporter struct {
	node *packages.Package
	checked map[string]*types.Package
}

func (i recompiledImporter) Import(path string) (*types.Package, error) {
	imported := i.node.Imports[path]
	if imported != nil {
		if checked := i.checked[imported.ID]; checked != nil {
			return checked, nil
		}
		// A package the load did not type-check, such as a recompiled one
		// that was not checked here, has no complete types to import.
		if imported.Types != nil && imported.Types.Complete() {
			return imported.Types, nil
		}
	}
	return nil, fmt.Errorf("recompiled package %q import %q is unavailable", i.node.ID, path)
}

// missesRecompiledDependency reports whether a loaded graph reaches, from
// a test root, an ordinary package that imports the package under test,
// where a full load with tests would have recompiled that package for the
// test. A package session that resolves a new import without tests builds
// such a graph; it must load in full instead, or the test would read the
// ordinary package's facts.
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
