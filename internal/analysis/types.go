package analysis

import (
	"context"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"maps"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/faustbrian/glippy/internal/contracts"
	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/source"
	"golang.org/x/tools/go/packages"
)

type activeTypesRule struct {
	rule rules.TypesRule
	metadata rules.Metadata
	severity rules.Severity
	options rules.OptionSet
}

type activePackageRule struct {
	rule rules.PackageRule
	metadata rules.Metadata
	severity rules.Severity
	options rules.OptionSet
}

type typedSyntaxFile struct {
	path string
	source *source.File
	syntax *ast.File
}

type typedPackageFile struct {
	package_ *packages.Package
	file typedSyntaxFile
}

type ownedPackageSource struct {
	package_ *packages.Package
	source *source.File
}

// RunTypes executes selected types-tier rules through one shared package AST
// traversal over the exact source versions captured by LoadPackages.
func RunTypes(
	ctx context.Context,
	loaded PackageLoadResult,
	registry *rules.Registry,
	selection []rules.Selection,
) ([]rules.Diagnostic, error) {
	diagnostics, _, err := runTypes(ctx, loaded, registry, selection)
	return diagnostics, err
}

// runTypes runs the types tier and also returns the packages each package
// rule abstained from.
func runTypes(
	ctx context.Context,
	loaded PackageLoadResult,
	registry *rules.Registry,
	selection []rules.Selection,
) ([]rules.Diagnostic, []packageAbstention, error) {
	if ctx == nil {
		return nil, nil, fmt.Errorf("types analysis requires a context")
	}
	if registry == nil {
		return nil, nil, fmt.Errorf("types analysis requires a rule registry")
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	if loaded.Requirement < rules.RequireTypes {
		return nil, nil, fmt.Errorf("types analysis requires a typed package load")
	}
	dispatch, packageRules, err := prepareTypesRules(registry, selection)
	if err != nil {
		return nil, nil, err
	}
	if len(dispatch) == 0 && len(packageRules) == 0 {
		return []rules.Diagnostic{}, []packageAbstention{}, nil
	}
	statistics := statisticsFromContext(ctx)
	tierStarted := beginStatisticsMeasurement(statistics)
	defer statistics.recordTier(rules.RequireTypes, tierStarted)
	packages_, err := canonicalPackages(loaded.Packages)
	if err != nil {
		return nil, nil, err
	}
	files, err := canonicalTypedFiles(packages_, loaded.Sources)
	if err != nil {
		return nil, nil, err
	}
	files = loaded.analyzedFiles(files)
	diagnostics, abstentions, err := runNativePackageRules(
		ctx,
		packages_,
		files,
		loaded.Sources,
		packageRules,
		loaded.Tests,
		loaded.wireTypes,
		loaded.constrainedTypes,
		loaded.builds,
	)
	if err != nil {
		return nil, nil, err
	}
	packageSyntax := make(map[string]*rules.PackageSyntax, len(packages_))
	importPathsByPackage := make(map[string]func(string) ([]string, bool))
	importSourcesByPackage := make(map[string]func(string) ([]rules.ImportSource, bool, error))
	importResolvers := make(map[string]func(string, string) (rules.ImportedPackage, bool))
	importIdentities := make(map[string]func(string) (any, bool))
	declarationFileSets := make(map[string]func(*types.Package) (*token.FileSet, bool))
	importSourceReader := newImportSourceReader(loaded)
	// The analyzed packages share what rules derive from the load, such as
	// the reduced check of an imported package's sources, for this run only.
	loadScope := rules.NewLoadScope()
	for _, work := range files {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		pkg, file := work.package_, work.file
		syntax := packageSyntax[pkg.ID]
		if syntax == nil {
			syntax = rules.NewPackageSyntax(pkg.Syntax)
			packageSyntax[pkg.ID] = syntax
		}
		if !anyTypesRuleEligible(dispatch, file.source.Metadata().Generated, pkg.IllTyped) {
			continue
		}
		ruleContexts := make(map[string]*rules.TypesContext)
		importPaths := importPathsByPackage[pkg.ID]
		importSources := importSourcesByPackage[pkg.ID]
		if importPaths == nil {
			graph := packageGraph(pkg)
			importPaths = packageImportPaths(graph)
			importPathsByPackage[pkg.ID] = importPaths
			importSources = packageImportSources(graph, importSourceReader)
			importSourcesByPackage[pkg.ID] = importSources
			importResolvers[pkg.ID] = packageImportResolver(graph)
			importIdentities[pkg.ID] = packageImportIdentities(graph)
			declarationFileSets[pkg.ID] = packageDeclarationFileSets(pkg)
		}
		var runErr error
		ast.Inspect(
			file.syntax,
			func(node ast.Node) bool {
				if runErr != nil {
					return false
				}
				if node == nil {
					return true
				}
				if err := ctx.Err(); err != nil {
					runErr = err
					return false
				}
				kind, found := rules.KindOf(node)
				if !found {
					return true
				}
				for _, active := range dispatch[kind] {
					if file.source.Metadata().Generated &&
						!active.metadata.RunOnGenerated {
						continue
					}
					if pkg.IllTyped && !active.metadata.RunDespiteTypeErrors {
						continue
					}
					ruleContext := ruleContexts[active.metadata.ID]
					if ruleContext == nil {
						ruleContext = rules.NewTypesContext(
							file.source,
							file.syntax,
							pkg.Fset,
							pkg.ID,
							pkg.Types,
							pkg.TypesInfo,
							pkg.IllTyped,
							active.options,
							syntax,
						)
						if pkg.Module != nil {
							ruleContext = ruleContext.WithModulePath(
								pkg.Module.Path,
							)
						}
						ruleContext = ruleContext.WithImportPaths(
							importPaths,
						)
						if active.metadata.ReadsImportSource {
							ruleContext = ruleContext.
								WithImportSources(importSources).
								WithImportResolution(
									importResolvers[pkg.ID],
									pkg.TypesSizes,
								).
								WithDeclarationFileSets(
									declarationFileSets[pkg.ID],
								).
								WithLoadScope(
									loadScope,
									importIdentities[pkg.ID],
								)
						}
						ruleContexts[active.metadata.ID] = ruleContext
					}
					ruleStarted := beginRuleMeasurement(statistics)
					findings, err := active.rule.RunTypes(ruleContext, node)
					statistics.recordRule(
						active.metadata.ID,
						active.metadata.Requirement,
						ruleStarted,
					)
					if contextErr := ctx.Err(); contextErr != nil {
						runErr = contextErr
						return false
					}
					if err != nil {
						runErr = fmt.Errorf(
							"%s: %w",
							active.metadata.ID,
							err,
						)
						return false
					}
					for _, finding := range findings {
						diagnostic, err := diagnosticForFinding(
							file.source,
							active.metadata,
							active.severity,
							finding,
						)
						if err != nil {
							runErr = fmt.Errorf(
								"%s: %w",
								active.metadata.ID,
								err,
							)
							return false
						}
						diagnostics = append(diagnostics, diagnostic)
					}
				}
				return true
			},
		)
		if runErr != nil {
			return nil, nil, runErr
		}
	}
	return OrderDiagnostics(diagnostics), abstentions, nil
}

func anyTypesRuleEligible(
	dispatch map[rules.NodeKind][]activeTypesRule,
	generated bool,
	illTyped bool,
) bool {
	for _, active := range dispatch {
		for _, rule := range active {
			if generated && !rule.metadata.RunOnGenerated {
				continue
			}
			if illTyped && !rule.metadata.RunDespiteTypeErrors {
				continue
			}
			return true
		}
	}
	return false
}

func prepareTypesRules(
	registry *rules.Registry,
	selection []rules.Selection,
) (map[rules.NodeKind][]activeTypesRule, []activePackageRule, error) {
	ordered := slices.Clone(selection)
	sort.Slice(
		ordered,
		func(left, right int) bool {
			return ordered[left].ID < ordered[right].ID
		},
	)
	dispatch := make(map[rules.NodeKind][]activeTypesRule)
	packageRules := make([]activePackageRule, 0)
	previousID := ""
	for _, selected := range ordered {
		if selected.ID == previousID {
			return nil, nil, fmt.Errorf("selected rule %q more than once", selected.ID)
		}
		previousID = selected.ID
		if selected.Severity != rules.SeverityWarn &&
			selected.Severity != rules.SeverityError {
			return nil, nil, fmt.Errorf(
				"selected rule %q has invalid severity %q",
				selected.ID,
				selected.Severity,
			)
		}
		nativeRule, found := registry.Lookup(selected.ID)
		if !found {
			return nil, nil, fmt.Errorf("selected unknown rule %q", selected.ID)
		}
		metadata, _ := registry.Metadata(selected.ID)
		if selected.Requirement != metadata.Requirement {
			return nil, nil, fmt.Errorf(
				"selected rule %q requirement does not match registry",
				selected.ID,
			)
		}
		if metadata.Requirement != rules.RequireTypes {
			return nil, nil, fmt.Errorf(
				"selected rule %q requires %s; types runner requires types rules",
				selected.ID,
				metadata.Requirement,
			)
		}
		typedRule, typed := nativeRule.(rules.TypesRule)
		packageRule, packageWide := nativeRule.(rules.PackageRule)
		if typed && packageWide {
			return nil, nil, fmt.Errorf(
				"selected rule %q implements ambiguous types execution",
				selected.ID,
			)
		}
		if implementsNonTypesExecution(nativeRule) {
			return nil, nil, fmt.Errorf(
				"selected rule %q implements ambiguous types execution",
				selected.ID,
			)
		}
		if packageWide {
			packageRules = append(
				packageRules,
				activePackageRule{
					rule: packageRule,
					metadata: metadata,
					severity: selected.Severity,
					options: selected.Options,
				},
			)
			continue
		}
		if !typed {
			return nil, nil, fmt.Errorf(
				"selected rule %q does not implement types execution",
				selected.ID,
			)
		}
		active := activeTypesRule{
			rule: typedRule,
			metadata: metadata,
			severity: selected.Severity,
			options: selected.Options,
		}
		for _, interest := range metadata.NodeInterests {
			dispatch[interest] = append(dispatch[interest], active)
		}
	}
	return dispatch, packageRules, nil
}

// constrainedTypeNames returns the package-level type names declared in
// files that the build selection excludes, so a rule can tell a type that
// is gone from one that only another target compiles. An unreadable or
// unparsable file declares nothing.
func constrainedTypeNames(packageName string, paths []string) map[string]bool {
	names := make(map[string]bool)
	for _, path := range paths {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(
			token.NewFileSet(),
			path,
			nil,
			parser.SkipObjectResolution,
		)
		// A generator excluded with //go:build ignore is usually another
		// package, such as main, and declares nothing of this one.
		if err != nil || file.Name.Name != packageName {
			continue
		}
		for _, declaration := range file.Decls {
			general, ok := declaration.(*ast.GenDecl)
			if !ok || general.Tok != token.TYPE {
				continue
			}
			for _, spec := range general.Specs {
				names[spec.(*ast.TypeSpec).Name.Name] = true
			}
		}
	}
	return names
}

// constrainedTypesByPackage returns, when there are wire types, the type
// names each package declares in the files its build excludes, by package
// ID.
func constrainedTypesByPackage(
	packages_ []*packages.Package,
	wireTypes []contracts.WireType,
) map[string]map[string]bool {
	names := make(map[string]map[string]bool)
	if len(wireTypes) == 0 {
		return names
	}
	for _, pkg := range packages_ {
		names[pkg.ID] = constrainedTypeNames(pkg.Name, pkg.IgnoredFiles)
	}
	return names
}

func implementsNonTypesExecution(rule rules.Rule) bool {
	_, syntax := rule.(rules.SyntaxRule)
	_, syntaxFile := rule.(rules.SyntaxFileRule)
	_, controlFlow := rule.(rules.ControlFlowRule)
	_, ssa := rule.(rules.SSARule)
	return syntax || syntaxFile || controlFlow || ssa
}

func runNativePackageRules(
	ctx context.Context,
	packages_ []*packages.Package,
	ownedFiles []typedPackageFile,
	sources PackageSourceSet,
	activeRules []activePackageRule,
	testsLoaded bool,
	wireTypes []contracts.WireType,
	constrainedTypes map[string]map[string]bool,
	builds *packageBuildMemo,
) ([]rules.Diagnostic, []packageAbstention, error) {
	if builds == nil {
		builds = newPackageBuildMemo()
	}
	testFiles := loadedTestFilesByDirectory(packages_)
	owners := make(map[string]string, len(ownedFiles))
	for _, owned := range ownedFiles {
		owners[owned.file.path] = owned.package_.ID
	}
	diagnostics := make([]rules.Diagnostic, 0)
	abstentions := make([]packageAbstention, 0)
	dependencyViews := make(map[*packages.Package][]rules.PackageDependency)
	var programViews []rules.PackageDependency
	testVariants := make(map[string]*packages.Package)
	for _, pkg := range packages_ {
		if pkg.ForTest != "" && pkg.PkgPath == pkg.ForTest {
			testVariants[pkg.PkgPath] = pkg
		}
	}
	testVariantViews := make(map[*packages.Package]rules.PackageDependency)
	for _, active := range activeRules {
		var programValues *rules.ProgramValues
		if active.metadata.RequiresDependencySyntax {
			programValues = rules.NewProgramValues()
			if programViews == nil {
				views, err := packageProgramViews(packages_, sources)
				if err != nil {
					return nil, nil, err
				}
				programViews = views
			}
		}
		for _, pkg := range packages_ {
			if err := ctx.Err(); err != nil {
				return nil, nil, err
			}
			if pkg.TypesSizes == nil {
				return nil, nil, fmt.Errorf(
					"typed package %q is missing type sizes",
					pkg.ID,
				)
			}
			if pkg.IllTyped && !active.metadata.RunDespiteTypeErrors {
				continue
			}
			files, err := packageSyntaxFiles(pkg, sources)
			if err != nil {
				return nil, nil, err
			}
			packageFiles := make([]rules.PackageFile, 0, len(files))
			targetCount := 0
			directories := make(map[string]struct{})
			for _, file := range files {
				directories[filepath.Dir(file.path)] = struct{}{}
				target := owners[file.path] == pkg.ID &&
					(!file.source.Metadata().Generated ||
						active.metadata.RunOnGenerated)
				packageFile := rules.NewPackageFile(
					file.source,
					file.syntax,
					pkg.Fset,
					target,
				)
				packageFiles = append(packageFiles, packageFile)
				if target {
					targetCount++
				}
			}
			if targetCount == 0 {
				continue
			}
			var dependencies []rules.PackageDependency
			if active.metadata.RequiresDependencySyntax {
				var found bool
				dependencies, found = dependencyViews[pkg]
				if !found {
					dependencies, err = packageDependencies(pkg, sources)
					if err != nil {
						return nil, nil, err
					}
					dependencyViews[pkg] = dependencies
				}
			}
			ruleContext := rules.NewPackageContext(
				pkg.Fset,
				pkg.ID,
				pkg.Types,
				pkg.TypesInfo,
				pkg.TypesSizes,
				pkg.IllTyped,
				packageFiles,
				dependencies,
				active.options,
				rules.PackageTests{
					Loaded: testsLoaded,
					Files: testFilesIn(testFiles, directories),
				},
			)
			if programValues != nil {
				ruleContext = ruleContext.WithProgram(programViews, programValues)
			}
			ruleContext = ruleContext.WithWireTypes(wireTypes).WithCancellation(ctx)
			if len(wireTypes) > 0 {
				ruleContext = ruleContext.WithConstrainedTypeNames(
					constrainedTypes[pkg.ID],
				)
			}
			if active.metadata.RequiresPackageBuild {
				build, err := builds.get(pkg)
				if err != nil {
					// The package's files cannot be read the way the go
					// command reads them, so the rule cannot judge it.
					abstentions = append(
						abstentions,
						packageAbstention{
							PackageID: pkg.ID,
							RuleID: active.metadata.ID,
						},
					)
					continue
				}
				ruleContext = ruleContext.WithBuild(build)
			}
			if variant := testVariants[pkg.PkgPath];
				pkg.ForTest == "" && variant != nil {
				view, found := testVariantViews[variant]
				if !found {
					view, err = packageDependencyView(variant, sources)
					if err != nil {
						return nil, nil, err
					}
					testVariantViews[variant] = view
				}
				ruleContext = ruleContext.WithTestVariant(view)
			}
			ruleStarted := beginRuleMeasurement(statisticsFromContext(ctx))
			findings, err := active.rule.RunPackage(ruleContext)
			statisticsFromContext(
				ctx,
			).recordRule(active.metadata.ID, active.metadata.Requirement, ruleStarted)
			if contextErr := ctx.Err(); contextErr != nil {
				return nil, nil, contextErr
			}
			if err != nil {
				return nil, nil, fmt.Errorf("%s: %w", active.metadata.ID, err)
			}
			if ruleContext.Abstained() {
				if len(findings) != 0 {
					return nil, nil, fmt.Errorf(
						"%s: a rule that abstains from a package must report no findings there",
						active.metadata.ID,
					)
				}
				abstentions = append(
					abstentions,
					packageAbstention{
						PackageID: pkg.ID,
						RuleID: active.metadata.ID,
					},
				)
				continue
			}
			for _, finding := range findings {
				file := finding.File.Source()
				if file == nil || !finding.File.Target() {
					return nil, nil, fmt.Errorf(
						"%s: package finding requires an owned target file",
						active.metadata.ID,
					)
				}
				if !ruleContext.OwnsTarget(finding.File) {
					return nil, nil, fmt.Errorf(
						"%s: package finding must use a target from the same package callback",
						active.metadata.ID,
					)
				}
				diagnostic, err := diagnosticForFinding(
					file,
					active.metadata,
					active.severity,
					finding.Finding,
				)
				if err != nil {
					return nil, nil, fmt.Errorf(
						"%s: %w",
						active.metadata.ID,
						err,
					)
				}
				diagnostics = append(diagnostics, diagnostic)
			}
		}
	}
	return diagnostics, abstentions, nil
}

// packageProgramViews returns one view of every loaded package and every
// dependency, each with its module path, sorted by package ID.
func packageProgramViews(
	packages_ []*packages.Package,
	sources PackageSourceSet,
) ([]rules.PackageDependency, error) {
	byID := make(map[string]*packages.Package)
	var visit func(*packages.Package) error
	visit = func(pkg *packages.Package) error {
		if pkg == nil {
			return fmt.Errorf("typed package graph contains a nil package")
		}
		if _, seen := byID[pkg.ID]; seen {
			return nil
		}
		byID[pkg.ID] = pkg
		for _, imported := range pkg.Imports {
			if err := visit(imported); err != nil {
				return err
			}
		}
		return nil
	}
	for _, pkg := range packages_ {
		if err := visit(pkg); err != nil {
			return nil, err
		}
	}
	ids := make([]string, 0, len(byID))
	for id := range byID {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	result := make([]rules.PackageDependency, len(ids))
	for index, id := range ids {
		pkg := byID[id]
		if pkg.Fset == nil ||
			pkg.Types == nil ||
			pkg.TypesInfo == nil ||
			pkg.TypesSizes == nil {
			return nil, fmt.Errorf(
				"typed package %q is missing required type information",
				pkg.ID,
			)
		}
		files, err := packageSyntaxFiles(pkg, sources)
		if err != nil {
			return nil, err
		}
		packageFiles := make([]rules.PackageFile, len(files))
		for fileIndex, file := range files {
			packageFiles[fileIndex] = rules.NewPackageFile(
				file.source,
				file.syntax,
				pkg.Fset,
				false,
			)
		}
		modulePath := ""
		if pkg.Module != nil {
			modulePath = pkg.Module.Path
		}
		result[index] = rules.
			NewPackageDependency(
				pkg.Fset,
				pkg.ID,
				pkg.Types,
				pkg.TypesInfo,
				pkg.TypesSizes,
				pkg.IllTyped,
				packageFiles,
			).
			WithModulePath(modulePath)
	}
	return result, nil
}

// loadedTestFilesByDirectory indexes every _test.go file of every loaded
// package variant, including files excluded by build constraints, by
// directory.
func loadedTestFilesByDirectory(packages_ []*packages.Package) map[string][]string {
	byDirectory := make(map[string][]string)
	for _, pkg := range packages_ {
		for _, path := range slices.Concat(pkg.GoFiles, pkg.IgnoredFiles) {
			if strings.HasSuffix(path, "_test.go") {
				directory := filepath.Dir(path)
				byDirectory[directory] = append(byDirectory[directory], path)
			}
		}
	}
	return byDirectory
}

// testFilesIn returns the sorted, distinct test files of the directories.
func testFilesIn(byDirectory map[string][]string, directories map[string]struct{}) []string {
	files := make([]string, 0)
	for directory := range directories {
		files = append(files, byDirectory[directory]...)
	}
	slices.Sort(files)
	return slices.Compact(files)
}

func packageDependencies(
	root *packages.Package,
	sources PackageSourceSet,
) ([]rules.PackageDependency, error) {
	state := make(map[*packages.Package]uint8)
	result := make([]rules.PackageDependency, 0)
	var visit func(*packages.Package) error
	visit = func(pkg *packages.Package) error {
		if pkg == nil {
			return fmt.Errorf("typed package %q has a nil dependency", root.ID)
		}
		switch state[pkg] {
		case 1:
			return fmt.Errorf(
				"native dependency graph contains an import cycle at %q",
				pkg.ID,
			)
		case 2:
			return nil
		}
		state[pkg] = 1
		imports := make([]string, 0, len(pkg.Imports))
		for path := range pkg.Imports {
			imports = append(imports, path)
		}
		sort.Strings(imports)
		for _, path := range imports {
			if err := visit(pkg.Imports[path]); err != nil {
				return err
			}
		}
		state[pkg] = 2
		if pkg == root {
			return nil
		}
		view, err := packageDependencyView(pkg, sources)
		if err != nil {
			return err
		}
		result = append(result, view)
		return nil
	}
	if err := visit(root); err != nil {
		return nil, err
	}
	return result, nil
}

// packageDependencyView builds one read-only, non-target view of a typed
// package for rules that inspect a package other than the one they report on.
func packageDependencyView(
	pkg *packages.Package,
	sources PackageSourceSet,
) (rules.PackageDependency, error) {
	if pkg.Fset == nil || pkg.Types == nil || pkg.TypesInfo == nil || pkg.TypesSizes == nil {
		return rules.PackageDependency{}, fmt.Errorf(
			"typed dependency %q is missing required type information",
			pkg.ID,
		)
	}
	files, err := packageSyntaxFiles(pkg, sources)
	if err != nil {
		return rules.PackageDependency{}, err
	}
	packageFiles := make([]rules.PackageFile, len(files))
	for index, file := range files {
		packageFiles[index] = rules.NewPackageFile(
			file.source,
			file.syntax,
			pkg.Fset,
			false,
		)
	}
	return rules.NewPackageDependency(
		pkg.Fset,
		pkg.ID,
		pkg.Types,
		pkg.TypesInfo,
		pkg.TypesSizes,
		pkg.IllTyped,
		packageFiles,
	), nil
}

func packageSyntaxFiles(
	pkg *packages.Package,
	sources PackageSourceSet,
) ([]typedSyntaxFile, error) {
	files := make([]typedSyntaxFile, 0, len(pkg.Syntax))
	seen := make(map[string]struct{}, len(pkg.Syntax))
	editable := make(map[string]struct{}, len(pkg.GoFiles))
	for _, path := range pkg.GoFiles {
		path = filepath.Clean(path)
		if !filepath.IsAbs(path) || path == "" {
			return nil, fmt.Errorf(
				"typed package %q has invalid original source path %q",
				pkg.ID,
				path,
			)
		}
		editable[path] = struct{}{}
	}
	for index, syntax := range pkg.Syntax {
		if syntax == nil {
			return nil, fmt.Errorf(
				"typed package %q syntax file %d is nil",
				pkg.ID,
				index,
			)
		}
		position := pkg.Fset.PositionFor(syntax.Pos(), false)
		path := filepath.Clean(position.Filename)
		if !filepath.IsAbs(path) || path != position.Filename {
			return nil, fmt.Errorf(
				"typed package %q has non-normalized source path %q",
				pkg.ID,
				position.Filename,
			)
		}
		if _, duplicate := seen[path]; duplicate {
			return nil, fmt.Errorf(
				"typed package %q repeats source path %q",
				pkg.ID,
				path,
			)
		}
		seen[path] = struct{}{}
		if _, found := editable[path]; !found {
			continue
		}
		physical, found := sources.Lookup(path)
		if !found {
			return nil, fmt.Errorf(
				"typed package %q source %q was not captured",
				pkg.ID,
				path,
			)
		}
		if !physical.CanAnalyze() {
			continue
		}
		files = append(files, typedSyntaxFile{path: path, source: physical, syntax: syntax})
	}
	sort.Slice(
		files,
		func(left, right int) bool {
			return files[left].path < files[right].path
		},
	)
	return files, nil
}

func canonicalPackageSourceFiles(
	packages_ []*packages.Package,
	sources PackageSourceSet,
) ([]ownedPackageSource, error) {
	byPath := make(map[string]ownedPackageSource)
	for _, pkg := range packages_ {
		for _, path := range pkg.GoFiles {
			path = filepath.Clean(path)
			if !filepath.IsAbs(path) || path == "" {
				return nil, fmt.Errorf(
					"typed package %q has invalid original source path %q",
					pkg.ID,
					path,
				)
			}
			physical, found := sources.Lookup(path)
			if !found {
				return nil, fmt.Errorf(
					"typed package %q original source %q was not captured",
					pkg.ID,
					path,
				)
			}
			if !physical.CanFormat() {
				continue
			}
			candidate := ownedPackageSource{package_: pkg, source: physical}
			current, found := byPath[path]
			if !found || preferTypedPackage(candidate.package_, current.package_) {
				byPath[path] = candidate
			}
		}
	}
	paths := make([]string, 0, len(byPath))
	for path := range byPath {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	result := make([]ownedPackageSource, len(paths))
	for index, path := range paths {
		result[index] = byPath[path]
	}
	return result, nil
}

func canonicalTypedFiles(
	packages_ []*packages.Package,
	sources PackageSourceSet,
) ([]typedPackageFile, error) {
	byPath := make(map[string]typedPackageFile)
	for _, pkg := range packages_ {
		if pkg.Fset == nil || pkg.Types == nil || pkg.TypesInfo == nil {
			return nil, fmt.Errorf(
				"typed package %q is missing required type information",
				pkg.ID,
			)
		}
		files, err := packageSyntaxFiles(pkg, sources)
		if err != nil {
			return nil, err
		}
		for _, file := range files {
			candidate := typedPackageFile{package_: pkg, file: file}
			current, found := byPath[file.path]
			if !found || preferTypedPackage(candidate.package_, current.package_) {
				byPath[file.path] = candidate
			}
		}
	}
	paths := make([]string, 0, len(byPath))
	for path := range byPath {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	result := make([]typedPackageFile, len(paths))
	for index, path := range paths {
		result[index] = byPath[path]
	}
	return result, nil
}

func preferTypedPackage(candidate, current *packages.Package) bool {
	candidateIsTest, currentIsTest := candidate.ForTest != "", current.ForTest != ""
	if candidateIsTest != currentIsTest {
		return !candidateIsTest
	}
	return candidate.ID < current.ID
}

// packageGraph returns a lookup of every package in pkg's import closure
// by path. Each path names one package there, since a test variant's
// closure holds only its own recompiled variants. The first lookup maps
// each path in the closure to its package.
func packageGraph(pkg *packages.Package) func(path string) (*packages.Package, bool) {
	var once sync.Once
	var byPath map[string]*packages.Package
	return func(path string) (*packages.Package, bool) {
		once.Do(
			func() {
				byPath = make(map[string]*packages.Package)
				packages.Visit(
					[]*packages.Package{pkg},
					nil,
					func(visited *packages.Package) {
						byPath[visited.PkgPath] = visited
					},
				)
			},
		)
		found, listed := byPath[path]
		return found, listed
	}
}

// packageDeclarationFileSets returns a lookup of the file set that holds
// the positions of each package in a closure, found by its type-checked
// package. An editor session re-checks a package with a new file set and
// keeps its dependencies, with their positions in an earlier load's file
// set, so a dependency's positions resolve against its own; the lookup
// is built only when asked for.
func packageDeclarationFileSets(pkg *packages.Package) func(*types.Package) (*token.FileSet, bool) {
	var once sync.Once
	var byTypes map[*types.Package]*token.FileSet
	return func(declared *types.Package) (*token.FileSet, bool) {
		once.Do(
			func() {
				byTypes = make(map[*types.Package]*token.FileSet)
				packages.Visit(
					[]*packages.Package{pkg},
					nil,
					func(visited *packages.Package) {
						if visited.Fset != nil {
							byTypes[visited.Types] = visited.Fset
						}
					},
				)
			},
		)
		fileSet, listed := byTypes[declared]
		return fileSet, listed
	}
}

// packageImportPaths returns a lookup of the direct imports, as the go
// command lists them, of every package in a closure; a path's import list
// is built only when asked for.
func packageImportPaths(
	graph func(string) (*packages.Package, bool),
) func(path string) ([]string, bool) {
	return func(path string) ([]string, bool) {
		found, listed := graph(path)
		if !listed {
			return nil, false
		}
		return slices.Sorted(maps.Keys(found.Imports)), true
	}
}

// packageImportResolver returns a lookup of the package that an import
// path written in a closure package's source binds to, as the go command
// lists it, so a standard-library import of a vendored package resolves
// to its vendor/ package path. An import the go command could not resolve,
// which it lists with errors or without a name, resolves to nothing.
func packageImportResolver(
	graph func(string) (*packages.Package, bool),
) func(from, path string) (rules.ImportedPackage, bool) {
	return func(from, path string) (rules.ImportedPackage, bool) {
		found, listed := graph(from)
		if !listed {
			return rules.ImportedPackage{}, false
		}
		imported, bound := found.Imports[path]
		if !bound || len(imported.Errors) > 0 || imported.Name == "" {
			return rules.ImportedPackage{}, false
		}
		return rules.ImportedPackage{Path: imported.PkgPath, Name: imported.Name}, true
	}
}

// packageImportIdentities returns a lookup of the package the load lists
// under a path in a closure, as an identity: the listed package itself,
// so two closures that reach the same package agree, and a test variant
// differs from the package it recompiles.
func packageImportIdentities(
	graph func(string) (*packages.Package, bool),
) func(path string) (any, bool) {
	return func(path string) (any, bool) {
		found, listed := graph(path)
		if !listed {
			return nil, false
		}
		return found, true
	}
}

// packageImportSources returns a lookup of the compiled Go files, as the go
// command lists them, of every package in a closure, with their text.
func packageImportSources(
	graph func(string) (*packages.Package, bool),
	reader *importSourceReader,
) func(path string) ([]rules.ImportSource, bool, error) {
	return func(path string) ([]rules.ImportSource, bool, error) {
		found, listed := graph(path)
		if !listed {
			return nil, false, nil
		}
		result := make([]rules.ImportSource, len(found.CompiledGoFiles))
		for index, file := range found.CompiledGoFiles {
			contents, err := reader.contents(file)
			if err != nil {
				return nil, true, err
			}
			// Each rule gets its own copy, so none can change another's.
			result[index] = rules.ImportSource{
				Path: file,
				Contents: slices.Clone(contents),
			}
		}
		return result, true, nil
	}
}

// importSourceReader reads each compiled file once per run, preferring an
// overlay's text, then the source the load captured, then the file on
// disk, so a rule sees the text the run's cache key covers.
type importSourceReader struct {
	overlay map[string][]byte
	sources PackageSourceSet
	lock sync.Mutex
	read map[string][]byte
}

func newImportSourceReader(loaded PackageLoadResult) *importSourceReader {
	return &importSourceReader{
		overlay: loaded.overlay,
		sources: loaded.Sources,
		read: make(map[string][]byte),
	}
}

func (r *importSourceReader) contents(path string) ([]byte, error) {
	r.lock.Lock()
	defer r.lock.Unlock()
	if contents, found := r.read[path]; found {
		return contents, nil
	}
	contents, found := r.overlay[path]
	if !found {
		if file, captured := r.sources.Lookup(path); captured {
			contents, found = file.Bytes(), true
		}
	}
	if !found {
		var err error
		contents, err = source.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("read imported package source %q: %w", path, err)
		}
	}
	r.read[path] = contents
	return contents, nil
}
