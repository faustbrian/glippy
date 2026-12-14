package analysis

import (
	"context"
	"fmt"
	"go/ast"
	"go/types"
	"slices"
	"sort"

	"github.com/faustbrian/glippy/internal/contracts"
	"github.com/faustbrian/glippy/internal/rules"
	"golang.org/x/tools/go/packages"
	"golang.org/x/tools/go/ssa"
	"golang.org/x/tools/go/ssa/ssautil"
)

const (
	maximumSSAPackagesPerProgram = 64
	maximumSSAPackageWaveSourceBytes int64 = 8 << 20
)

type activeSSARule struct {
	rule rules.SSARule
	metadata rules.Metadata
	severity rules.Severity
	options rules.OptionSet
}

// RunSSA executes selected SSA-tier rules once per source function through one
// bounded package-wave program shared by all eligible rules.
func RunSSA(
	ctx context.Context,
	loaded PackageLoadResult,
	registry *rules.Registry,
	selection []rules.Selection,
) ([]rules.Diagnostic, error) {
	if ctx == nil {
		return nil, fmt.Errorf("SSA analysis requires a context")
	}
	if registry == nil {
		return nil, fmt.Errorf("SSA analysis requires a rule registry")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	activeRules, err := prepareSSARules(registry, selection)
	if err != nil {
		return nil, err
	}
	if len(activeRules) == 0 {
		return []rules.Diagnostic{}, nil
	}
	if loaded.Requirement < rules.RequireSSA {
		return nil, fmt.Errorf("SSA analysis requires an SSA-tier package load")
	}
	statistics := statisticsFromContext(ctx)
	tierStarted := beginStatisticsMeasurement(statistics)
	defer statistics.recordTier(rules.RequireSSA, tierStarted)
	packages_, err := canonicalPackages(loaded.Packages)
	if err != nil {
		return nil, err
	}
	files, err := canonicalTypedFiles(packages_, loaded.Sources)
	if err != nil {
		return nil, err
	}
	ssaInputs := eligibleSSAPackages(packages_, files, activeRules)
	if len(ssaInputs) == 0 {
		return []rules.Diagnostic{}, nil
	}
	if err := validateSharedFileSet(ssaInputs); err != nil {
		return nil, err
	}
	noReturns := newNoReturnAnalysis(ctx, ssaInputs, loaded.effectFacts)
	effects := cloneNativeEffectFacts(loaded.effectFacts)
	// A root that sets another package's variable, as main does, keeps
	// that variable's recorded state from its readers (DEVELOP-7150).
	// Test variants are registered first, so a test's write keys the test
	// variant's identity, not the one production code reads.
	if effects != nil {
		effects.noteTestVariants(ssaInputs)
		effects.noteForeignGlobalWrites(ssaInputs)
		effects.noteBuildVariants(ssaInputs)
	}
	if loaded.effectFacts != nil && !loaded.rootEffects {
		effects.addRecoverHandlers(ssaInputs)
		returnStates := newReturnStateAnalysis(ctx, ssaInputs, effects, noReturns)
		returnStates.buildAll()
		effects.addReturnStates(returnStates)
		effects.addResultStates(returnStates)
		if slices.ContainsFunc(
			activeRules,
			func(active activeSSARule) bool {
				return active.metadata.RequiresPurityFacts
			},
		) {
			if err := addPurityFacts(ctx, ssaInputs, effects, true); err != nil {
				return nil, err
			}
		}
	}
	noReturns.buildAll()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	diagnostics := make([]rules.Diagnostic, 0)
	mode := ssaMode(activeRules)
	noReturn := noReturns.predicate()
	// The no-return facts above cover every eligible root; rules run only
	// on the roots whose results are not reused. A reused root that an
	// analyzed one imports, and whose nilability the effect layers did not
	// solve, is still solved here, without rules, so its importers read
	// its facts.
	// The linted packages summarize each other too, so a call between them
	// reads the callee's summary. Each package's facts come from the same
	// analysis its rules use, solved once, so packages run in import order
	// and each exports its facts before its importers are solved.
	exportNilability := loaded.effectFacts != nil &&
		slices.ContainsFunc(
			activeRules,
			func(active activeSSARule) bool {
				return active.metadata.RequiresNilabilityFacts
			},
		)
	files = loaded.analyzedFiles(files)
	if loaded.analyze != nil {
		imported := importedPaths(packages_, loaded.analyze)
		ssaInputs = slices.DeleteFunc(
			ssaInputs,
			func(pkg *packages.Package) bool {
				// A test variant's facts are kept under its own identity,
				// which no other analyzed package reads.
				exports := exportNilability &&
					pkg.ForTest == "" &&
					imported[pkg.PkgPath] &&
					!loaded.effectFacts.layerNilability[pkg.ID]
				return !loaded.analyze[pkg.ID] && !exports
			},
		)
	}
	filesByPackage := make(map[*packages.Package][]typedPackageFile, len(ssaInputs))
	for _, file := range files {
		filesByPackage[file.package_] = append(filesByPackage[file.package_], file)
	}
	sourceBytesByPackage, err := ssaPackageSourceBytes(ssaInputs, loaded.Sources)
	if err != nil {
		return nil, err
	}
	if exportNilability {
		ssaInputs = importOrder(ssaInputs)
	}
	// Every package of the run reads declared fields through one index,
	// which the run drops when it returns (DEVELOP-7389).
	fieldOwners := contracts.NewFieldOwners()
	for _, wave := range ssaPackageWaves(ssaInputs, sourceBytesByPackage) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		produced, err := runSSAPackageWave(
			ctx,
			wave,
			filesByPackage,
			activeRules,
			mode,
			noReturn,
			effects,
			fieldOwners,
			exportNilability,
		)
		if err != nil {
			return nil, err
		}
		diagnostics = append(diagnostics, produced...)
	}
	return OrderDiagnostics(diagnostics), nil
}

func ssaPackageSourceBytes(
	packages_ []*packages.Package,
	sources PackageSourceSet,
) (map[*packages.Package]int64, error) {
	result := make(map[*packages.Package]int64, len(packages_))
	for _, pkg := range packages_ {
		seen := make(map[string]struct{}, len(pkg.CompiledGoFiles))
		for _, path := range pkg.CompiledGoFiles {
			if _, found := seen[path]; found {
				continue
			}
			seen[path] = struct{}{}
			file, found := sources.Lookup(path)
			if !found || file == nil {
				return nil, fmt.Errorf(
					"SSA package %q compiled source %q is unavailable",
					pkg.ID,
					path,
				)
			}
			result[pkg] += file.ByteSize()
		}
	}
	return result, nil
}

func ssaPackageWaves(
	packages_ []*packages.Package,
	sourceBytes map[*packages.Package]int64,
) [][]*packages.Package {
	waves := make([][]*packages.Package, 0)
	wave := make([]*packages.Package, 0, min(len(packages_), maximumSSAPackagesPerProgram))
	var waveBytes int64
	flush := func() {
		if len(wave) == 0 {
			return
		}
		waves = append(waves, slices.Clone(wave))
		wave = wave[:0]
		waveBytes = 0
	}
	for _, pkg := range packages_ {
		packageBytes := sourceBytes[pkg]
		if len(wave) > 0 &&
			(len(wave) >= maximumSSAPackagesPerProgram ||
				waveBytes > maximumSSAPackageWaveSourceBytes - packageBytes) {
			flush()
		}
		wave = append(wave, pkg)
		waveBytes += packageBytes
	}
	flush()
	return waves
}

func runSSAPackageWave(
	ctx context.Context,
	packages_ []*packages.Package,
	filesByPackage map[*packages.Package][]typedPackageFile,
	activeRules []activeSSARule,
	mode ssa.BuilderMode,
	noReturn func(*types.Func) bool,
	effects *nativeEffectFacts,
	fieldOwners *contracts.FieldOwners,
	exportNilability bool,
) ([]rules.Diagnostic, error) {
	// Readers and exports key a test variant's facts by its variant.
	if effects != nil {
		effects.noteTestVariants(packages_)
	}
	program, ssaPackages := ssautil.Packages(packages_, mode)
	if len(ssaPackages) != len(packages_) {
		return nil, fmt.Errorf(
			"SSA package wave returned %d packages, want %d",
			len(ssaPackages),
			len(packages_),
		)
	}
	program.SetNoReturn(noReturn)
	program.Build()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	diagnostics := make([]rules.Diagnostic, 0)
	for index, pkg := range packages_ {
		ssaPackage := ssaPackages[index]
		if ssaPackage == nil {
			return nil, fmt.Errorf("well-typed package %q has no SSA package", pkg.ID)
		}
		produced, err := runSSAProgramPackage(
			ctx,
			pkg,
			ssaPackage,
			program,
			filesByPackage[pkg],
			activeRules,
			noReturn,
			effects,
			fieldOwners,
			// The effect layers already exported what they solved.
			exportNilability && !effects.layerNilability[pkg.ID],
		)
		if err != nil {
			return nil, err
		}
		diagnostics = append(diagnostics, produced...)
	}
	return diagnostics, nil
}

func runSSAProgramPackage(
	ctx context.Context,
	pkg *packages.Package,
	ssaPackage *ssa.Package,
	program *ssa.Program,
	files []typedPackageFile,
	activeRules []activeSSARule,
	noReturn func(*types.Func) bool,
	effects *nativeEffectFacts,
	fieldOwners *contracts.FieldOwners,
	exportNilability bool,
) ([]rules.Diagnostic, error) {
	functionMap := sourceSSAFunctions(program, ssaPackage, pkg)
	// Every rule and function of the package shares one nilability analysis.
	nilabilityPackages := rules.NewNilabilityPackages(effects, fieldOwners)
	if exportNilability {
		if err := effects.addPackageNilability(nilabilityPackages.Package(ssaPackage));
			err != nil {
			return nil, err
		}
	}
	statistics := statisticsFromContext(ctx)
	diagnostics := make([]rules.Diagnostic, 0)
	packageSyntax := rules.NewPackageSyntax(pkg.Syntax)
	importPaths := packageImportPaths(packageGraph(pkg))
	for _, work := range files {
		file := work.file
		if pkg.IllTyped ||
			(file.source.Metadata().Generated &&
				!anySSARuleRunsGenerated(activeRules)) {
			continue
		}
		typesContexts := make(map[string]*rules.TypesContext, len(activeRules))
		for _, active := range activeRules {
			typesContexts[active.metadata.ID] = rules.
				NewTypesContext(
					file.source,
					file.syntax,
					pkg.Fset,
					pkg.ID,
					pkg.Types,
					pkg.TypesInfo,
					pkg.IllTyped,
					active.options,
					packageSyntax,
				).
				WithImportPaths(importPaths)
		}
		runRule := func(
			active activeSSARule,
			function *ssa.Function,
			syntax ast.Node,
		) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			ruleContext := rules.NewSSAContext(
				typesContexts[active.metadata.ID],
				program,
				ssaPackage,
				function,
				syntax,
				effects,
			)
			ruleContext.UseNilability(nilabilityPackages)
			ruleContext.UseNoReturn(noReturn)
			ruleStarted := beginRuleMeasurement(statistics)
			findings, err := active.rule.RunSSA(ruleContext)
			statistics.recordRule(
				active.metadata.ID,
				active.metadata.Requirement,
				ruleStarted,
			)
			if contextErr := ctx.Err(); contextErr != nil {
				return contextErr
			}
			if err != nil {
				return fmt.Errorf("%s: %w", active.metadata.ID, err)
			}
			for _, finding := range findings {
				diagnostic, err := diagnosticForFinding(
					file.source,
					active.metadata,
					active.severity,
					finding,
				)
				if err != nil {
					return fmt.Errorf("%s: %w", active.metadata.ID, err)
				}
				diagnostics = append(diagnostics, diagnostic)
			}
			return nil
		}
		initializer := ssaPackage.Func("init")
		for _, active := range activeRules {
			if _, eligible := active.rule.(rules.SSAInitializerRule); !eligible {
				continue
			}
			if initializer == nil {
				return nil, fmt.Errorf("package %q has no SSA initializer", pkg.ID)
			}
			if file.source.Metadata().Generated && !active.metadata.RunOnGenerated {
				continue
			}
			if err := runRule(active, initializer, file.syntax); err != nil {
				return nil, err
			}
		}
		for _, syntax := range ssaSourceFunctions(file.syntax, functionMap) {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			function := functionMap[syntax]
			if function == nil {
				return nil, fmt.Errorf(
					"package %q source function has no SSA function",
					pkg.ID,
				)
			}
			for _, active := range activeRules {
				if file.source.Metadata().Generated &&
					!active.metadata.RunOnGenerated {
					continue
				}
				if err := runRule(active, function, syntax); err != nil {
					return nil, err
				}
			}
		}
	}
	return diagnostics, nil
}

func ssaMode(activeRules []activeSSARule) ssa.BuilderMode {
	for _, active := range activeRules {
		_, ok := active.rule.(rules.SSADebugRule)
		if ok {
			return ssa.GlobalDebug
		}
	}
	return ssa.BuilderMode(0)
}

func prepareSSARules(
	registry *rules.Registry,
	selection []rules.Selection,
) ([]activeSSARule, error) {
	ordered := slices.Clone(selection)
	sort.Slice(
		ordered,
		func(left, right int) bool {
			return ordered[left].ID < ordered[right].ID
		},
	)
	activeRules := make([]activeSSARule, 0, len(ordered))
	previousID := ""
	for _, selected := range ordered {
		if selected.ID == previousID {
			return nil, fmt.Errorf("selected rule %q more than once", selected.ID)
		}
		previousID = selected.ID
		if selected.Severity != rules.SeverityWarn &&
			selected.Severity != rules.SeverityError {
			return nil, fmt.Errorf(
				"selected rule %q has invalid severity %q",
				selected.ID,
				selected.Severity,
			)
		}
		nativeRule, found := registry.Lookup(selected.ID)
		if !found {
			return nil, fmt.Errorf("selected unknown rule %q", selected.ID)
		}
		metadata, _ := registry.Metadata(selected.ID)
		if selected.Requirement != metadata.Requirement {
			return nil, fmt.Errorf(
				"selected rule %q requirement does not match registry",
				selected.ID,
			)
		}
		if metadata.Requirement != rules.RequireSSA {
			return nil, fmt.Errorf(
				"selected rule %q requires %s; SSA runner requires SSA rules",
				selected.ID,
				metadata.Requirement,
			)
		}
		ssaRule, found := nativeRule.(rules.SSARule)
		if !found {
			return nil, fmt.Errorf(
				"selected rule %q does not implement SSA execution",
				selected.ID,
			)
		}
		if implementsNonSSAExecution(nativeRule) {
			return nil, fmt.Errorf(
				"selected rule %q implements ambiguous SSA execution",
				selected.ID,
			)
		}
		activeRules = append(
			activeRules,
			activeSSARule{
				rule: ssaRule,
				metadata: metadata,
				severity: selected.Severity,
				options: selected.Options,
			},
		)
	}
	return activeRules, nil
}

func implementsNonSSAExecution(rule rules.Rule) bool {
	_, syntax := rule.(rules.SyntaxRule)
	_, syntaxFile := rule.(rules.SyntaxFileRule)
	_, typed := rule.(rules.TypesRule)
	_, controlFlow := rule.(rules.ControlFlowRule)
	return syntax || syntaxFile || typed || controlFlow
}

func anySSARuleRunsGenerated(activeRules []activeSSARule) bool {
	for _, active := range activeRules {
		if active.metadata.RunOnGenerated {
			return true
		}
	}
	return false
}

func eligibleSSAPackages(
	packages_ []*packages.Package,
	files []typedPackageFile,
	activeRules []activeSSARule,
) []*packages.Package {
	eligible := make(map[*packages.Package]bool, len(packages_))
	runsGenerated := anySSARuleRunsGenerated(activeRules)
	for _, work := range files {
		if !work.package_.IllTyped &&
			(!work.file.source.Metadata().Generated || runsGenerated) {
			eligible[work.package_] = true
		}
	}
	result := make([]*packages.Package, 0, len(eligible))
	for _, pkg := range packages_ {
		if eligible[pkg] {
			result = append(result, pkg)
		}
	}
	return result
}

func validateSharedFileSet(packages_ []*packages.Package) error {
	if len(packages_) == 0 {
		return nil
	}
	fileSet := packages_[0].Fset
	for _, pkg := range packages_[1:] {
		if pkg.Fset != fileSet {
			return fmt.Errorf("typed packages do not share one file set")
		}
	}
	return nil
}

// ssaSourceFunctions returns, in source order, the file's function
// declarations and literals with bodies, and the range-over-func loops whose
// bodies SSA builds as synthetic yield functions.
func ssaSourceFunctions(file *ast.File, functions map[ast.Node]*ssa.Function) []ast.Node {
	result := make([]ast.Node, 0)
	ast.Inspect(
		file,
		func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.FuncDecl:
				if node.Body != nil {
					result = append(result, node)
				}
			case *ast.FuncLit:
				result = append(result, node)
			case *ast.RangeStmt:
				if _, yield := functions[node]; yield {
					result = append(result, node)
				}
			}
			return true
		},
	)
	return result
}

func sourceSSAFunctions(
	program *ssa.Program,
	ssaPackage *ssa.Package,
	pkg *packages.Package,
) map[ast.Node]*ssa.Function {
	functions := make(map[ast.Node]*ssa.Function)
	var add func(*ssa.Function)
	add = func(function *ssa.Function) {
		if function == nil {
			return
		}
		if syntax := function.Syntax(); syntax != nil {
			functions[syntax] = function
		}
		for _, anonymous := range function.AnonFuncs {
			add(anonymous)
		}
	}
	add(ssaPackage.Func("init"))
	for _, file := range pkg.Syntax {
		for _, declaration := range file.Decls {
			function, ok := declaration.(*ast.FuncDecl)
			if !ok || function.Body == nil {
				continue
			}
			object, ok := pkg.TypesInfo.Defs[function.Name].(*types.Func)
			if ok {
				add(program.FuncValue(object))
			}
		}
	}
	return functions
}

// importOrder orders packages so that each follows the packages it reaches
// through imports, including through packages outside the list, keeping the
// given order otherwise.
func importOrder(packages_ []*packages.Package) []*packages.Package {
	selected := make(map[*packages.Package]bool, len(packages_))
	ordinary := make(map[string]*packages.Package)
	for _, pkg := range packages_ {
		selected[pkg] = true
		if pkg.ForTest == "" {
			ordinary[pkg.PkgPath] = pkg
		}
	}
	ordered := make([]*packages.Package, 0, len(packages_))
	visited := make(map[*packages.Package]bool)
	var visit func(*packages.Package)
	visit = func(pkg *packages.Package) {
		if pkg == nil || visited[pkg] {
			return
		}
		visited[pkg] = true
		for _, path := range sortedImportPaths(pkg) {
			imported := pkg.Imports[path]
			// A package recompiled for a test reads the ordinary package's
			// facts, so the ordinary package, when selected, goes first.
			if imported != nil && recompiledForTest(imported) {
				visit(ordinary[imported.PkgPath])
			}
			visit(imported)
		}
		if selected[pkg] {
			ordered = append(ordered, pkg)
		}
	}
	for _, pkg := range packages_ {
		visit(pkg)
	}
	return ordered
}

// importedPaths returns the paths of every package the selected packages
// import, transitively.
func importedPaths(packages_ []*packages.Package, selected map[string]bool) map[string]bool {
	paths := make(map[string]bool)
	visited := make(map[*packages.Package]bool)
	var visit func(*packages.Package)
	visit = func(pkg *packages.Package) {
		for _, imported := range pkg.Imports {
			if imported != nil && !visited[imported] {
				visited[imported] = true
				paths[imported.PkgPath] = true
				visit(imported)
			}
		}
	}
	for _, pkg := range packages_ {
		if selected[pkg.ID] {
			visit(pkg)
		}
	}
	return paths
}
