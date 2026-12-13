package analysis

import (
	"errors"
	"github.com/faustbrian/glippy/internal/cache"
	"context"
	"fmt"
	"go/token"
	"math"
	"runtime"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/tools/go/packages"

	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/source"
	"github.com/faustbrian/glippy/internal/suppressions"
)

// PackageResult is one suppression-aware package analysis run over a shared
// typed load.
type PackageResult struct {
	Requirement rules.Requirement
	Selection []rules.Selection
	RootPackagePaths []string
	DependencyPackagePaths []string
	LoadDiagnostics []PackageDiagnostic
	SourceProblems []PackageSourceProblem
	Sources PackageSourceSet
	Files []Result
	// DirectoryReads holds, by rule ID, the directories that adapted package
	// analyzers listed and a digest of what each read there; see
	// [DirectoryReadsResult].
	DirectoryReads map[string]map[string]cache.Digest
}

// afterRunListingKey keys a hook that only tests set, which runs between a
// run's listing and its package load, where a root can appear that the
// listing did not see. It runs on every attempt of a run, a restart's
// included, and also when the run has no listing.
type afterRunListingKey struct{}

// RunPackages resolves a typed rule plan, loads its maximum prerequisite once,
// and combines syntax, types, CFG, and SSA diagnostics before suppressing.
func RunPackages(
	ctx context.Context,
	registry *rules.Registry,
	options RunOptions,
	loadOptions PackageLoadOptions,
) (PackageResult, error) {
	if ctx == nil {
		return PackageResult{}, fmt.Errorf("package analysis requires a context")
	}
	if registry == nil {
		return PackageResult{}, fmt.Errorf("package analysis requires a rule registry")
	}
	if err := ctx.Err(); err != nil {
		return PackageResult{}, err
	}
	ctx = withStatistics(ctx, options.Statistics)
	ctx = withPhaseProfiler(ctx, options.Profiler)
	resolution, err := options.RuleResolution()
	if err != nil {
		return PackageResult{}, fmt.Errorf("resolve package analysis rules: %w", err)
	}
	selection, err := registry.ResolveOptions(resolution)
	if err != nil {
		return PackageResult{}, fmt.Errorf("resolve package analysis rules: %w", err)
	}
	options.Statistics.recordPlan(registry, selection)
	result := PackageResult{
		Requirement: rules.MaximumRequirement(selection),
		Selection: slices.Clone(selection),
		LoadDiagnostics: []PackageDiagnostic{},
		SourceProblems: []PackageSourceProblem{},
		Files: []Result{},
	}
	for _, selected := range selection {
		switch selected.Requirement {
		case rules.RequireSyntax,
			rules.RequireTypes,
			rules.RequireControlFlow,
			rules.RequireSSA:
		default:
			return result, fmt.Errorf(
				"selected rule %q requires %s; %s rules are not implemented by package analysis",
				selected.ID,
				selected.Requirement,
				selected.Requirement,
			)
		}
	}
	switch result.Requirement {
	case rules.RequireLexical, rules.RequireSyntax:
		return result, fmt.Errorf(
			"package analysis requires at least one types-tier, CFG-tier, or SSA-tier rule",
		)
	case rules.RequireTypes, rules.RequireControlFlow, rules.RequireSSA:
	default:
		return result, fmt.Errorf(
			"package analysis has invalid requirement %d",
			result.Requirement,
		)
	}

	loadOptions, err = packageRunLoadOptions(registry, selection, options, loadOptions)
	if err != nil {
		return result, err
	}
	// A session keeps facts across edits without the target marker its
	// cache keys and facts would need.
	if loadOptions.ConfiguredTarget && options.PackageSession != nil {
		return result, fmt.Errorf("a configured target cannot run in a package session")
	}
	// Target facts and their record belong to the intersection that
	// configured targets no longer use.
	if loadOptions.ConfiguredTarget &&
		(options.TargetFacts != nil || loadOptions.CollectVariantFacts) {
		return result, fmt.Errorf(
			"a configured target reads its own facts, not target facts",
		)
	}
	if loadOptions, err = options.TargetFacts.use(options.VariantFacts, loadOptions);
		err != nil {
		return result, err
	}
	cachePlan, err := preparePackageCachePlan(options.Cache, selection, loadOptions)
	if err != nil {
		return result, err
	}
	syntaxSelection := selectRequirement(selection, rules.RequireSyntax)
	typesSelection := selectRequirement(selection, rules.RequireTypes)
	nativeTypesSelection, packageAnalyzerSelection, err := partitionPackageAnalyzers(
		registry,
		typesSelection,
	)
	if err != nil {
		return result, err
	}
	nativeTypesSelection, moduleFileSelection := partitionModuleFileRules(
		registry,
		nativeTypesSelection,
	)
	// Rule metadata, such as which files a rule reports on, is part of the
	// run's identity beside the selection's IDs, severities and options.
	ruleMetadata := make([]rules.Metadata, 0, len(selection))
	needsBuild := false
	for _, selected := range selection {
		metadata, _ := registry.Metadata(selected.ID)
		ruleMetadata = append(ruleMetadata, metadata)
		needsBuild = needsBuild || metadata.RequiresPackageBuild
	}
	var runCache *packageRunCache
	ruleIdentity, err := digestPackageCacheJSON(ruleMetadata)
	if err != nil {
		return result, fmt.Errorf("digest rule metadata: %w", err)
	}
	// Facts other targets agreed on change what the rules report.
	if options.VariantFacts != nil {
		variants := options.VariantFacts.digest()
		ruleIdentity = cache.DigestOf(append(ruleIdentity[:], variants[:]...))
	}
	// Syntax results depend only on each file, so session runs keep them too.
	syntaxCache := newSyntaxResultCache(cachePlan, loadOptions, ruleIdentity)
	// A package session keeps loaded packages between runs, so its runs
	// always load.
	if options.PackageSession == nil {
		// The key listing is kept for the fact metadata only when an
		// in-process fact analyzer will read it.
		if cachePlan != nil {
			cachePlan.keepListing = selectsInProcessFactAnalyzer(
				registry,
				selection,
				packageFactAnalyzerRunnerFromContext(ctx) == nil,
			)
		}
		runCache, err = preparePackageRunCache(
			ctx,
			cachePlan,
			loadOptions,
			ruleIdentity,
			needsBuild,
		)
		if err != nil {
			return result, err
		}
	}
	// Facts loaded before a source changed no longer describe it, so the
	// run derives its own, withholding build-variant facts, and keeps no
	// result: its keys were built with the stale facts' digest. The
	// listing's stamps catch a change after this check.
	if options.TargetFacts != nil && !options.TargetFacts.sourcesUnchanged() {
		options.TargetFacts, options.VariantFacts = nil, nil
		loadOptions.effectFacts = nil
		runCache = nil
	}
	if runCache != nil {
		core, restored, err := runCache.restore(
			ctx,
			registry,
			selection,
			loadOptions.Overlay,
			&result,
		)
		if err != nil {
			return result, err
		}
		if restored {
			return result, finishPackageResult(
				ctx,
				&result,
				registry,
				options,
				core,
				syntaxSelection,
				moduleFileSelection,
				loadOptions.Overlay,
				syntaxCache,
			)
		}
	}
	// After a change, a run reuses the rule results of the roots the change
	// did not reach. When what the others report cannot depend on which
	// roots load, it loads only the others, and the unchanged roots they
	// import load as dependencies; otherwise it still loads every root.
	requested := loadOptions
	var reuse *packageRootReuse
	partial := false
	if runCache != nil && !options.analyzeEveryRoot {
		reuse, err = runCache.reuseRoots(ctx, registry, selection, loadOptions.Overlay)
		if err != nil {
			return result, err
		}
		if patterns, ok := runCache.partialPatterns(
			reuse,
			loadOptions,
			registry,
			selection,
		);
			ok {
			loadOptions = clonePackageLoadOptions(loadOptions)
			loadOptions.Patterns = patterns
			loadOptions.effectPrefixes = slices.Clone(runCache.effectPrefixes)
			partial = true
		}
	}
	if hook, ok := ctx.Value(afterRunListingKey{}).(func()); ok {
		hook()
	}
	statistics := statisticsFromContext(ctx)
	loadStarted := beginStatisticsMeasurement(statistics)
	loaded, err := options.PackageSession.load(ctx, options.SourceGoVersion, loadOptions)
	if err != nil {
		return result, err
	}
	statistics.recordPackageLoad(loadStarted, loaded)
	statistics.recordAnalysisLoad()
	// Which local packages the effect layers load follows from the roots'
	// local imports, so it keys the roots' results too. It comes from the
	// listing, so it does not depend on which roots were loaded. A load
	// whose layers differ from the listing's would key results by facts
	// they were not computed with, so it neither reuses nor stores them.
	effectLayers := cache.DigestOf(nil)
	if runCache != nil {
		effectLayers = runCache.effectLayers
	}
	layersAsListed := layersMatchListing(partial, loaded.effectFacts, effectLayers)
	// With load problems, analyzers that vet the whole run report as a
	// whole, such as the external vet run, which then reports nothing, so
	// such a run analyzes every root. A cgo boundary does not stop them:
	// the go command builds cgo packages itself, so go vet still vets every
	// package, though the vet request is still told the load had problems.
	// A partial load also checks its limits and reports its problems over
	// less than the whole run, so it runs again in full.
	if !onlyCgoBoundaries(loaded.Diagnostics) || len(loaded.Sources.Problems()) > 0 {
		if partial {
			options.analyzeEveryRoot = true
			return RunPackages(ctx, registry, options, requested)
		}
		reuse = nil
	}
	if !layersAsListed {
		reuse = nil
	}
	if reuse != nil {
		loaded.analyze = reuse.analyze
	}
	result.LoadDiagnostics = slices.Clone(loaded.Diagnostics)
	result.SourceProblems = loaded.Sources.Problems()
	result.Sources = loaded.Sources
	packages_, err := canonicalPackages(loaded.Packages)
	if err != nil {
		return result, err
	}
	if loaded.analyze != nil && !reuse.covers(packages_) {
		options.analyzeEveryRoot = true
		return RunPackages(ctx, registry, options, requested)
	}
	// The go vet process an external fact analyzer runs needs only the
	// load options, so it starts once the packages are loaded and runs
	// while they are analyzed. It never runs during the load: with a cold
	// build cache, its builds beside go list's export compiles nearly
	// doubled the process tree's peak memory. It starts after the check
	// that may start the run over; a later restart releases it first, so
	// the new run's request never takes a process started before that run
	// began. The process travels in this run's context, so no other run's
	// request can claim it.
	// A run that reuses every root, as an unchanged run whose whole-run
	// entry is too large to store does, runs no rule on any package; the
	// stored results are merged in.
	reusesEveryRoot := reuse != nil && reuse.analyze != nil && len(reuse.analyze) == 0
	releasePrefetch := func() {}
	prefetched := false
	if runner, ok := packageFactAnalyzerRunnerFromContext(ctx).(*unitcheckerFactAnalyzerRunner);
		ok &&
			runCache != nil &&
			!reusesEveryRoot &&
			selectsExternalFactAnalyzer(registry, packageAnalyzerSelection) {
		ctx, releasePrefetch, prefetched = runner.prefetchPackageFactAnalyzer(
			ctx,
			loadOptions,
		)
	}
	defer releasePrefetch()
	result.RootPackagePaths, result.DependencyPackagePaths, err = packageGraphPaths(packages_)
	if err != nil {
		return result, err
	}
	files, err := canonicalPackageSourceFiles(packages_, loaded.Sources)
	if err != nil {
		return result, err
	}
	importNamesByPackage := make(map[string]map[string]string, len(packages_))
	dotImportsByPackage := make(map[string]map[string][]string)
	for _, pkg := range packages_ {
		if exports := dotImportExports(pkg); exports != nil {
			dotImportsByPackage[pkg.ID] = exports
		}
		names := make(map[string]string, len(pkg.Imports))
		for path, imported := range pkg.Imports {
			if imported != nil && imported.Name != "" {
				names[path] = imported.Name
			}
		}
		importNamesByPackage[pkg.ID] = names
	}
	packageIDsByPath := make(map[string]string, len(files))
	for _, work := range files {
		if work.package_ == nil || strings.TrimSpace(work.package_.ID) == "" {
			return result, fmt.Errorf(
				"package analysis source %q has no package identity",
				work.source.Path(),
			)
		}
		packageIDsByPath[work.source.Path()] = work.package_.ID
	}
	// The fact analyzers release the package load before the go.mod files
	// are checked, so the main modules are recorded now.
	owners := make([]*packages.Package, len(files))
	for index, work := range files {
		owners[index] = work.package_
	}
	moduleFilePaths := mainModuleFiles(owners)
	ordinaryPackageAnalyzers, factPackageAnalyzers, err := partitionFactPackageAnalyzers(
		registry,
		packageAnalyzerSelection,
	)
	if err != nil {
		return result, err
	}
	controlFlowSelection := selectRequirement(selection, rules.RequireControlFlow)
	ssaSelection := selectRequirement(selection, rules.RequireSSA)
	var nativeDiagnostics []rules.Diagnostic
	var abstentions []packageAbstention
	if !reusesEveryRoot {
		nativeDiagnostics, abstentions, err = runNativePackageAnalysis(
			ctx,
			loaded,
			loadOptions,
			cachePlan,
			registry,
			nativeTypesSelection,
			controlFlowSelection,
			ssaSelection,
		)
		if err != nil {
			return result, err
		}
	}
	nativeByPath := make(map[string][]rules.Diagnostic)
	for _, diagnostic := range nativeDiagnostics {
		nativeByPath[diagnostic.Path] = append(nativeByPath[diagnostic.Path], diagnostic)
	}
	readsRecorder := &directoryReadsRecorder{}
	ctx = withDirectoryReads(ctx, readsRecorder)
	var packageAnalyzerDiagnostics []rules.Diagnostic
	if !reusesEveryRoot {
		packageAnalyzerDiagnostics, err = runPackageAnalyzers(
			ctx,
			loaded,
			loadOptions,
			cachePlan,
			registry,
			ordinaryPackageAnalyzers,
			options.Policy,
		)
		if err != nil {
			return result, err
		}
	}
	if len(factPackageAnalyzers) > 0 && !reusesEveryRoot {
		packageErrors := len(result.LoadDiagnostics) > 0 || len(result.SourceProblems) > 0
		factPlan, err := preparePackageFactPlan(loaded)
		if err != nil {
			return result, err
		}
		sourceFiles := make([]*source.File, len(files))
		for index := range files {
			sourceFiles[index] = files[index].source
			files[index] = ownedPackageSource{}
		}
		files = nil
		packages_ = nil
		loaded = PackageLoadResult{}
		releaseTypedGraph(prefetched)
		factDiagnostics, err := runPackageFactAnalyzers(
			ctx,
			factPlan,
			result.Sources,
			loadOptions,
			cachePlan,
			registry,
			factPackageAnalyzers,
			options.Policy,
			packageErrors,
		)
		if err != nil {
			return result, err
		}
		packageAnalyzerDiagnostics = append(packageAnalyzerDiagnostics, factDiagnostics...)
		for _, file := range sourceFiles {
			files = append(files, ownedPackageSource{source: file})
		}
	}
	result.DirectoryReads = readsRecorder.snapshot()
	directoryReadsByPackage := readsRecorder.packageSnapshot()
	if err := captureProfilePhase(ctx, ProfilePhasePackageAnalyzers); err != nil {
		return result, err
	}
	for _, diagnostic := range packageAnalyzerDiagnostics {
		nativeByPath[diagnostic.Path] = append(nativeByPath[diagnostic.Path], diagnostic)
	}
	core := packageRunCore{
		effectLayers: effectLayers,
		byPath: nativeByPath,
		abstentions: abstentions,
		packageIDsByPath: packageIDsByPath,
		importNames: importNamesByPackage,
		dotImports: dotImportsByPackage,
		moduleFilePaths: moduleFilePaths,
		directoryReads: directoryReadsByPackage,
	}
	for _, work := range files {
		core.files = append(core.files, work.source)
	}
	var storedGroups []packageRootGroup
	if reuse != nil {
		storedGroups = reuse.misses
	}
	if runCache != nil && reuse == nil && len(options.rejectedRoots) > 0 {
		storedGroups, err = runCache.rejectedGroups(options.rejectedRoots)
		if err != nil {
			return result, err
		}
	}
	if reuse != nil && reuse.analyze != nil {
		if err := reuse.merge(
			runCache,
			registry,
			selection,
			loadOptions.Overlay,
			partial,
			&result,
			&core,
		);
			err != nil {
			releasePrefetch()
			options.analyzeEveryRoot = true
			var decodeErr *rootDecodeError
			if errors.As(err, &decodeErr) {
				options.rejectedRoots = decodeErr.rejected
			}
			return RunPackages(ctx, registry, options, requested)
		}
		// A partial load saw only some roots; the run's package paths
		// come from the listing.
		if partial {
			result.RootPackagePaths = slices.Clone(runCache.roots.rootPaths)
			result.DependencyPackagePaths = slices.Clone(runCache.roots.dependencyPaths)
		}
	}
	if reuse != nil {
		reuse.recordLookups(statistics)
	}
	// The entry records the analysis before the result is finished, and is
	// stored only once finishing succeeds.
	analyzed := result
	if err := finishPackageResult(
		ctx,
		&result,
		registry,
		options,
		core,
		syntaxSelection,
		moduleFileSelection,
		loadOptions.Overlay,
		syntaxCache,
	);
		err != nil {
		return result, err
	}
	if runCache != nil {
		if err := runCache.store(ctx, analyzed, core); err != nil {
			return result, err
		}
		if layersAsListed {
			if err := runCache.storeRoots(ctx, analyzed, core, storedGroups);
				err != nil {
				return result, err
			}
		}
	}
	return result, nil
}

// finishPackageResult applies syntax rules, file policy and suppressions to
// each file of a run's analysis core and adds the module file results.
func finishPackageResult(
	ctx context.Context,
	result *PackageResult,
	registry *rules.Registry,
	options RunOptions,
	core packageRunCore,
	syntaxSelection []rules.Selection,
	moduleFileSelection []rules.Selection,
	overlay map[string][]byte,
	syntaxCache *syntaxResultCache,
) error {
	abstainedByPackage := make(map[string]map[string]bool)
	for _, abstention := range core.abstentions {
		if abstainedByPackage[abstention.PackageID] == nil {
			abstainedByPackage[abstention.PackageID] = make(map[string]bool)
		}
		abstainedByPackage[abstention.PackageID][abstention.RuleID] = true
	}
	nativeByPath := make(map[string][]rules.Diagnostic, len(core.byPath))
	for path, diagnostics := range core.byPath {
		nativeByPath[path] = diagnostics
	}
	packageIDsByPath := core.packageIDsByPath
	importNamesByPackage := core.importNames
	dotImportsByPackage := core.dotImports

	syntaxByPath, err := syntaxCache.run(ctx, core.files, registry, syntaxSelection)
	if err != nil {
		return err
	}
	for _, file := range core.files {
		if err := ctx.Err(); err != nil {
			return err
		}
		diagnostics := append(syntaxByPath[file.Path()], nativeByPath[file.Path()]...)
		delete(nativeByPath, file.Path())
		fileResolution, err := options.RuleResolutionForPath(file.Path())
		if err != nil {
			return fmt.Errorf("resolve package file policy: %w", err)
		}
		fileSelection, err := registry.ResolveOptions(fileResolution)
		if err != nil {
			return fmt.Errorf("resolve package file policy: %w", err)
		}
		diagnostics = selectFileDiagnostics(diagnostics, fileSelection)
		diagnostics = OrderDiagnostics(diagnostics)

		index, problems := suppressions.Parse(
			file,
			suppressions.ParseOptions{
				KnownRules: registry.IDs(),
				RequireReason: options.RequireSuppressionReason,
				ExpiryCutoff: options.SuppressionExpiryCutoff,
				ReportUnusedStaticcheck: options.ReportUnusedStaticcheckSuppressions,
				SelectedRules: selectedRuleIDs(fileSelection),
			},
		)
		diagnostics = preferSpecificDiagnostics(diagnostics)
		application := index.Apply(diagnostics)
		// Every file of the package records the abstention, even where a path
		// policy turns the rule off, because the merge judges package findings
		// over all of the package's files.
		fileAbstentions := []RuleAbstention{}
		for ruleID := range abstainedByPackage[packageIDsByPath[file.Path()]] {
			fileAbstentions = append(fileAbstentions, RuleAbstention{RuleID: ruleID})
		}
		slices.SortFunc(
			fileAbstentions,
			func(left, right RuleAbstention) int {
				return strings.Compare(left.RuleID, right.RuleID)
			},
		)
		result.Files = append(
			result.Files,
			Result{
				Path: file.Path(),
				Digest: file.Digest(),
				PackageID: packageIDsByPath[file.Path()],
				Requirement: rules.MaximumRequirement(fileSelection),
				Selection: slices.Clone(fileSelection),
				Diagnostics: application.Diagnostics,
				Suppressed: application.Suppressed,
				UnusedSuppressions: application.Unused,
				SuppressionProblems: problems,
				ImportNames: importNamesByPackage[packageIDsByPath[file.Path()]],
				DotImportExports: dotImportsByPackage[packageIDsByPath[file.Path()]],
				Abstentions: fileAbstentions,
				AdvisoryWarnings: options.AdvisoryWarnings,
			},
		)
	}
	if len(nativeByPath) != 0 {
		return fmt.Errorf("package diagnostics reference an unselected package source")
	}
	if err := appendModuleFileResults(
		ctx,
		result,
		registry,
		options,
		moduleFileSelection,
		core.moduleFilePaths,
		overlay,
	);
		err != nil {
		return err
	}
	if err := captureProfilePhase(ctx, ProfilePhaseResult); err != nil {
		return err
	}
	return nil
}

func preferSpecificDiagnostics(diagnostics []rules.Diagnostic) []rules.Diagnostic {
	type diagnosticLocation struct {
		path string
		digest source.Digest
		start int
		end int
	}
	supersededLocations := make(map[string]map[diagnosticLocation]struct{})
	for _, diagnostic := range diagnostics {
		genericRules := []string(nil)
		switch diagnostic.RuleID {
		case "must-use-result":
			genericRules = []string{
				"deferred-function-not-called",
				"discarded-error",
				"discarded-pure-result",
			}
		case "discarded-error":
			genericRules = []string{"discarded-pure-result"}
		case "overwritten-error":
			genericRules = []string{"ineffective-assignment"}
		case "writer-not-finalized":
			genericRules = []string{"resource-not-closed"}
		}
		if len(genericRules) == 0 {
			continue
		}
		location := diagnosticLocation{
			path: diagnostic.Path,
			digest: diagnostic.Digest,
			start: diagnostic.Range.Start,
			end: diagnostic.Range.End,
		}
		for _, genericRule := range genericRules {
			locations := supersededLocations[genericRule]
			if locations == nil {
				locations = make(map[diagnosticLocation]struct{})
				supersededLocations[genericRule] = locations
			}
			locations[location] = struct{}{}
		}
	}
	if len(supersededLocations) == 0 {
		return diagnostics
	}
	result := make([]rules.Diagnostic, 0, len(diagnostics))
	for _, diagnostic := range diagnostics {
		if locations := supersededLocations[diagnostic.RuleID]; locations != nil {
			_, superseded := locations[diagnosticLocation{
				path: diagnostic.Path,
				digest: diagnostic.Digest,
				start: diagnostic.Range.Start,
				end: diagnostic.Range.End,
			}]
			if superseded {
				continue
			}
		}
		result = append(result, diagnostic)
	}
	return result
}

func packageGraphPaths(roots []*packages.Package) ([]string, []string, error) {
	rootPaths := make(map[string]struct{}, len(roots))
	for _, pkg := range roots {
		if pkg == nil ||
			strings.TrimSpace(pkg.ID) == "" ||
			strings.TrimSpace(pkg.PkgPath) == "" {
			return nil, nil, fmt.Errorf(
				"package analysis graph contains an unidentified root package",
			)
		}
		rootPaths[pkg.PkgPath] = struct{}{}
	}
	visited := make(map[string]*packages.Package)
	stack := slices.Clone(roots)
	for len(stack) > 0 {
		pkg := stack[len(stack) - 1]
		stack = stack[:len(stack) - 1]
		if pkg == nil ||
			strings.TrimSpace(pkg.ID) == "" ||
			strings.TrimSpace(pkg.PkgPath) == "" {
			return nil, nil, fmt.Errorf(
				"package analysis graph contains an unidentified package",
			)
		}
		if previous, found := visited[pkg.ID]; found {
			if previous != pkg {
				return nil, nil, fmt.Errorf(
					"package analysis graph has conflicting package ID %q",
					pkg.ID,
				)
			}
			continue
		}
		visited[pkg.ID] = pkg
		imports := make([]string, 0, len(pkg.Imports))
		for path := range pkg.Imports {
			imports = append(imports, path)
		}
		slices.Sort(imports)
		for index := len(imports) - 1; index >= 0; index-- {
			stack = append(stack, pkg.Imports[imports[index]])
		}
	}
	rootsResult := make([]string, 0, len(rootPaths))
	for path := range rootPaths {
		rootsResult = append(rootsResult, path)
	}
	slices.Sort(rootsResult)
	dependencies := make(map[string]struct{})
	for _, pkg := range visited {
		if _, root := rootPaths[pkg.PkgPath]; !root {
			dependencies[pkg.PkgPath] = struct{}{}
		}
	}
	dependencyResult := make([]string, 0, len(dependencies))
	for path := range dependencies {
		dependencyResult = append(dependencyResult, path)
	}
	slices.Sort(dependencyResult)
	return rootsResult, dependencyResult, nil
}

func selectFileDiagnostics(
	diagnostics []rules.Diagnostic,
	selection []rules.Selection,
) []rules.Diagnostic {
	severities := make(map[string]rules.Severity, len(selection))
	for _, selected := range selection {
		severities[selected.ID] = selected.Severity
	}
	result := make([]rules.Diagnostic, 0, len(diagnostics))
	for _, diagnostic := range diagnostics {
		severity, selected := severities[diagnostic.RuleID]
		if !selected {
			continue
		}
		diagnostic.Severity = severity
		result = append(result, diagnostic)
	}
	return result
}

func nativePackageRulesNeedDependencies(
	registry *rules.Registry,
	selection []rules.Selection,
) (bool, error) {
	for _, selected := range selection {
		metadata, found := registry.Metadata(selected.ID)
		if !found {
			return false, fmt.Errorf("selected unknown rule %q", selected.ID)
		}
		if metadata.RequiresDependencySyntax {
			return true, nil
		}
	}
	return false, nil
}

// nativePackageRulesNeedEffects reports whether a selected rule reads
// effect facts; nativePackageRulesNeedDependencies has rejected unknown
// rules.
func nativePackageRulesNeedEffects(registry *rules.Registry, selection []rules.Selection) bool {
	return slices.ContainsFunc(
		selection,
		func(selected rules.Selection) bool {
			metadata, _ := registry.Metadata(selected.ID)
			return metadata.RequiresEffectFacts
		},
	)
}

func selectRequirement(
	selection []rules.Selection,
	requirement rules.Requirement,
) []rules.Selection {
	result := make([]rules.Selection, 0, len(selection))
	for _, selected := range selection {
		if selected.Requirement == requirement {
			result = append(result, selected)
		}
	}
	return result
}

// dotImportExports maps each path the package's files dot-import to the
// exported names of the imported package's scope.
func dotImportExports(pkg *packages.Package) map[string][]string {
	var result map[string][]string
	for _, syntax := range pkg.Syntax {
		for _, specification := range syntax.Imports {
			if specification.Name == nil || specification.Name.Name != "." {
				continue
			}
			path, _ := strconv.Unquote(specification.Path.Value)
			// A typed load records every import with its types, even an
			// empty package for one that failed to load. A path it did not
			// record is left out, so fixes keep its dot import for typed
			// validation.
			imported := pkg.Imports[path]
			if imported == nil || imported.Types == nil {
				continue
			}
			if result == nil {
				result = make(map[string][]string)
			}
			result[path] = slices.DeleteFunc(
				imported.Types.Scope().Names(),
				func(name string) bool {
					return !token.IsExported(name)
				},
			)
		}
	}
	return result
}

// selectsInProcessFactAnalyzer reports whether a selected rule runs a fact
// analyzer in this process, whose dependency metadata can reuse the
// whole-run cache's key listing.
// Without an external runner, every fact analyzer runs in this process.
func selectsInProcessFactAnalyzer(
	registry *rules.Registry,
	selection []rules.Selection,
	noRunner bool,
) bool {
	return slices.ContainsFunc(
		selection,
		func(selected rules.Selection) bool {
			rule, _ := registry.Lookup(selected.ID)
			adapted, ok := rule.(*packageAnalyzerRule)
			return ok &&
				adapted.usesFacts() &&
				(adapted.externalFactExecution == nil || noRunner)
		},
	)
}

// selectsExternalFactAnalyzer reports whether a selected rule runs its
// analyzer in an external process.
func selectsExternalFactAnalyzer(registry *rules.Registry, selection []rules.Selection) bool {
	return slices.ContainsFunc(
		selection,
		func(selected rules.Selection) bool {
			rule, _ := registry.Lookup(selected.ID)
			adapted, ok := rule.(*packageAnalyzerRule)
			return ok && adapted.externalFactExecution != nil
		},
	)
}

// releaseTypedGraph collects the dropped typed package graph before the fact
// phase. Returning every freed page to the system, and faulting it back in
// for the allocations that follow, cost a tenth to a sixth of an edit run.
// When go vet already runs beside the analysis, as the printf facts do in a
// cached whole CLI run, the pages stay with the process; the release
// workload's process-tree peak stayed within its budget, since it comes
// from compiling export data during the load. They are still returned when
// go vet starts only after this point, and under a soft memory limit, as in
// a memory-limited container or with GOMEMLIMIT set, since the limit counts
// them.
func releaseTypedGraph(goVetRunning bool) {
	if returnsFreedPages(debug.SetMemoryLimit(-1), goVetRunning) {
		freeOSMemory()
		return
	}
	collectGarbage()
}

// freeOSMemory and collectGarbage are the two releases, replaceable in tests.
var (
	freeOSMemory = debug.FreeOSMemory
	collectGarbage = runtime.GC
)

// returnsFreedPages reports whether a run returns the freed typed graph to
// the system, given its soft memory limit and whether go vet already runs.
func returnsFreedPages(limit int64, goVetRunning bool) bool {
	return limit < math.MaxInt64 || !goVetRunning
}

// onlyCgoBoundaries reports whether every load diagnostic is a cgo
// boundary.
func onlyCgoBoundaries(diagnostics []PackageDiagnostic) bool {
	for _, diagnostic := range diagnostics {
		if !diagnostic.IsCgoBoundary() {
			return false
		}
	}
	return true
}

// layersMatchListing reports whether a load's effect layers are the ones
// the listing predicts, which key the roots' stored results. Only a full
// load is checked: a partial load's layers include the unchanged roots by
// design, and its results are keyed by the listing's prediction of a full
// load's layers.
func layersMatchListing(partial bool, facts *nativeEffectFacts, listed cache.Digest) bool {
	return partial || facts == nil || facts.layers == listed
}

// packageRunLoadOptions sets what a run's load must derive from its rule
// selection.
func packageRunLoadOptions(
	registry *rules.Registry,
	selection []rules.Selection,
	options RunOptions,
	loadOptions PackageLoadOptions,
) (PackageLoadOptions, error) {
	loadOptions.Requirement = rules.MaximumRequirement(selection)
	needsNativeDependencies, err := nativePackageRulesNeedDependencies(registry, selection)
	if err != nil {
		return PackageLoadOptions{}, err
	}
	loadOptions.LoadDependencySyntax = needsNativeDependencies
	loadOptions.compactDependencySource = false
	loadOptions.rootEffectLayer = options.PackageSession == nil
	loadOptions.LoadEffectFacts = nativePackageRulesNeedEffects(registry, selection)
	loadOptions.LoadPurityFacts = slices.ContainsFunc(
		selection,
		func(selected rules.Selection) bool {
			metadata, _ := registry.Metadata(selected.ID)
			return metadata.RequiresPurityFacts
		},
	)
	loadOptions.LoadNilabilityFacts = slices.ContainsFunc(
		selection,
		func(selected rules.Selection) bool {
			metadata, _ := registry.Metadata(selected.ID)
			return metadata.RequiresNilabilityFacts
		},
	)
	if err := validatePackageOverlay(loadOptions.Overlay); err != nil {
		return PackageLoadOptions{}, err
	}
	loadOptions = clonePackageLoadOptions(loadOptions)
	return loadOptions, nil
}
