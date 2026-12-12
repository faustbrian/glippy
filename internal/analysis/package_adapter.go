package analysis

import (
	"errors"
	"context"
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"

	goanalysis "golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/buildssa"
	"golang.org/x/tools/go/packages"

	"github.com/faustbrian/glippy/internal/policy"
	"github.com/faustbrian/glippy/internal/policy/importgraph"
	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/source"
)

type activePackageAnalyzer struct {
	rule *packageAnalyzerRule
	metadata rules.Metadata
	severity rules.Severity
}

func packageAnalyzersNeedFacts(
	registry *rules.Registry,
	selection []rules.Selection,
) (bool, error) {
	for _, selected := range selection {
		if selected.Requirement != rules.RequireTypes {
			continue
		}
		rule, found := registry.Lookup(selected.ID)
		if !found {
			return false, fmt.Errorf("selected unknown types rule %q", selected.ID)
		}
		if adapted, found := rule.(*packageAnalyzerRule); found && adapted.usesFacts() {
			return true, nil
		}
	}
	return false, nil
}

func partitionPackageAnalyzers(
	registry *rules.Registry,
	selection []rules.Selection,
) ([]rules.Selection, []rules.Selection, error) {
	native := make([]rules.Selection, 0, len(selection))
	adapted := make([]rules.Selection, 0, len(selection))
	for _, selected := range selection {
		rule, found := registry.Lookup(selected.ID)
		if !found {
			return nil, nil, fmt.Errorf("selected unknown types rule %q", selected.ID)
		}
		if _, found := rule.(*packageAnalyzerRule); found {
			adapted = append(adapted, selected)
		} else {
			native = append(native, selected)
		}
	}
	return native, adapted, nil
}

func partitionFactPackageAnalyzers(
	registry *rules.Registry,
	selection []rules.Selection,
) ([]rules.Selection, []rules.Selection, error) {
	ordinary := make([]rules.Selection, 0, len(selection))
	factBearing := make([]rules.Selection, 0, len(selection))
	for _, selected := range selection {
		rule, found := registry.Lookup(selected.ID)
		if !found {
			return nil, nil, fmt.Errorf(
				"selected unknown package analyzer %q",
				selected.ID,
			)
		}
		adapted, found := rule.(*packageAnalyzerRule)
		if !found {
			return nil, nil, fmt.Errorf(
				"selected rule %q is not a package analyzer",
				selected.ID,
			)
		}
		if adapted.usesFacts() {
			factBearing = append(factBearing, selected)
			continue
		}
		ordinary = append(ordinary, selected)
	}
	return ordinary, factBearing, nil
}

func runPackageAnalyzers(
	ctx context.Context,
	loaded PackageLoadResult,
	loadOptions PackageLoadOptions,
	cachePlan *packageCachePlan,
	registry *rules.Registry,
	selection []rules.Selection,
	configured policy.Policy,
) ([]rules.Diagnostic, error) {
	if len(selection) == 0 {
		return []rules.Diagnostic{}, nil
	}
	if ctx == nil {
		return nil, fmt.Errorf("package analyzer execution requires a context")
	}
	if registry == nil {
		return nil, fmt.Errorf("package analyzer execution requires a rule registry")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	statistics := statisticsFromContext(ctx)
	tierStarted := beginStatisticsMeasurement(statistics)
	defer statistics.recordTier(rules.RequireTypes, tierStarted)
	if loaded.Requirement < rules.RequireTypes {
		return nil, fmt.Errorf("package analyzer execution requires a typed package load")
	}
	active, err := preparePackageAnalyzers(registry, selection, configured)
	if err != nil {
		return nil, err
	}
	packages_, err := canonicalPackages(loaded.Packages)
	if err != nil {
		return nil, err
	}
	ownedFiles, err := canonicalTypedFiles(packages_, loaded.Sources)
	if err != nil {
		return nil, err
	}
	owners := make(map[string]string, len(ownedFiles))
	for _, owned := range ownedFiles {
		owners[owned.file.path] = owned.package_.ID
	}
	// A file that cgo processed has no syntax of its own, only compiled
	// output, but policy analyzers that see compiled syntax report findings
	// in it, so it is owned like any other source of its package.
	sourceFiles, err := canonicalPackageSourceFiles(packages_, loaded.Sources)
	if err != nil {
		return nil, err
	}
	for _, owned := range sourceFiles {
		if _, typed := owners[owned.source.Path()]; !typed {
			owners[owned.source.Path()] = owned.package_.ID
		}
	}
	ordinaryPackages := make(map[string]struct{}, len(packages_))
	for _, pkg := range packages_ {
		if pkg.ForTest == "" {
			ordinaryPackages[pkg.ID] = struct{}{}
		}
	}

	// Loaded at most once, and only when an analyzer asks for it, rooted at
	// the analyzed packages: a file= pattern for a test file matches no
	// package in a load without tests.
	graph := importgraph.Load(
		func() (map[string][]string, error) {
			graphOptions := loadOptions
			graphOptions.Patterns = packageGraphRoots(packages_)
			return loadPackageImportGraph(ctx, graphOptions)
		},
	)
	diagnostics := make([]rules.Diagnostic, 0)
	for _, analyzer := range active {
		if analyzer.rule.usesFacts() {
			return nil, fmt.Errorf(
				"package analyzer %q requires dependency facts and a released root graph",
				analyzer.metadata.ID,
			)
		}
		for _, pkg := range packages_ {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if loaded.analyze != nil && !loaded.analyze[pkg.ID] {
				continue
			}
			files, err := packageSyntaxFiles(pkg, loaded.Sources)
			if err != nil {
				return nil, err
			}
			if pkg.IllTyped && !analyzer.metadata.RunDespiteTypeErrors {
				continue
			}
			excludeTests := excludesTestVariants(analyzer.metadata)
			if excludeTests && !analyzesProductionSources(pkg, ordinaryPackages) {
				continue
			}
			if !packageAnalyzerOwnsEligibleFile(
				pkg.ID,
				files,
				owners,
				analyzer.metadata,
			) {
				continue
			}
			ruleStarted := beginStatisticsMeasurement(statistics)
			produced, err := analyzer.rule.runPackage(
				ctx,
				pkg,
				files,
				loaded.Sources,
				owners,
				analyzer.severity,
				nil,
				graph,
				false,
			)
			statistics.recordRule(
				analyzer.metadata.ID,
				analyzer.metadata.Requirement,
				ruleStarted,
			)
			if contextErr := ctx.Err(); contextErr != nil {
				return nil, contextErr
			}
			if err != nil {
				return nil, fmt.Errorf("%s: %w", analyzer.metadata.ID, err)
			}
			if excludeTests {
				produced = withoutTestFileDiagnostics(produced)
			}
			diagnostics = append(diagnostics, produced...)
		}
	}
	return OrderDiagnostics(diagnostics), nil
}

func runPackageFactAnalyzers(
	ctx context.Context,
	plan packageFactPlan,
	retainedSources PackageSourceSet,
	loadOptions PackageLoadOptions,
	cachePlan *packageCachePlan,
	registry *rules.Registry,
	selection []rules.Selection,
	configured policy.Policy,
	packageErrors bool,
) ([]rules.Diagnostic, error) {
	if len(selection) == 0 {
		return []rules.Diagnostic{}, nil
	}
	if ctx == nil {
		return nil, fmt.Errorf("package fact analyzer execution requires a context")
	}
	if registry == nil {
		return nil, fmt.Errorf("package fact analyzer execution requires a rule registry")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	active, err := preparePackageAnalyzers(registry, selection, configured)
	if err != nil {
		return nil, err
	}
	statistics := statisticsFromContext(ctx)
	tierStarted := beginStatisticsMeasurement(statistics)
	defer statistics.recordTier(rules.RequireTypes, tierStarted)
	diagnostics := make([]rules.Diagnostic, 0)
	runner := packageFactAnalyzerRunnerFromContext(ctx)
	inProcess := make([]activePackageAnalyzer, 0, len(active))
	for _, analyzer := range active {
		if !analyzer.rule.usesFacts() {
			return nil, fmt.Errorf(
				"package analyzer %q does not declare dependency facts",
				analyzer.metadata.ID,
			)
		}
		if analyzer.rule.externalFactExecution == nil || runner == nil {
			inProcess = append(inProcess, analyzer)
			continue
		}
		ruleStarted := beginStatisticsMeasurement(statistics)
		produced, err := analyzer.rule.runExternalFactAnalyzer(
			ctx,
			runner,
			retainedSources,
			loadOptions,
			analyzer.metadata,
			analyzer.severity,
			packageErrors,
		)
		statistics.recordRule(
			analyzer.metadata.ID,
			analyzer.metadata.Requirement,
			ruleStarted,
		)
		if errors.Is(err, ErrPackageFactAnalyzerIncomplete) {
			inProcess = append(inProcess, analyzer)
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", analyzer.metadata.ID, err)
		}
		diagnostics = append(diagnostics, produced...)
	}
	if len(inProcess) > 0 {
		// The in-process fact analyzers share one pass over the dependency
		// waves and one reload of the roots.
		produced, err := runPackageFactGraphs(
			ctx,
			plan,
			retainedSources,
			loadOptions,
			cachePlan,
			inProcess,
		)
		if err != nil {
			return nil, err
		}
		for _, analyzerDiagnostics := range produced {
			diagnostics = append(diagnostics, analyzerDiagnostics...)
		}
	}
	return OrderDiagnostics(diagnostics), nil
}

func preparePackageAnalyzers(
	registry *rules.Registry,
	selection []rules.Selection,
	configured policy.Policy,
) ([]activePackageAnalyzer, error) {
	ordered := slices.Clone(selection)
	sort.Slice(
		ordered,
		func(left, right int) bool {
			return ordered[left].ID < ordered[right].ID
		},
	)
	result := make([]activePackageAnalyzer, 0, len(ordered))
	previousID := ""
	for _, selected := range ordered {
		if selected.ID == previousID {
			return nil, fmt.Errorf(
				"selected package analyzer %q more than once",
				selected.ID,
			)
		}
		previousID = selected.ID
		if selected.Severity != rules.SeverityWarn &&
			selected.Severity != rules.SeverityError {
			return nil, fmt.Errorf(
				"selected package analyzer %q has invalid severity %q",
				selected.ID,
				selected.Severity,
			)
		}
		nativeRule, found := registry.Lookup(selected.ID)
		if !found {
			return nil, fmt.Errorf("selected unknown package analyzer %q", selected.ID)
		}
		metadata, _ := registry.Metadata(selected.ID)
		if selected.Requirement != metadata.Requirement {
			return nil, fmt.Errorf(
				"selected package analyzer %q requirement does not match registry",
				selected.ID,
			)
		}
		if metadata.Requirement != rules.RequireTypes {
			return nil, fmt.Errorf(
				"selected package analyzer %q requires %s; adapter requires types",
				selected.ID,
				metadata.Requirement,
			)
		}
		adapted, found := nativeRule.(*packageAnalyzerRule)
		if !found {
			return nil, fmt.Errorf(
				"selected rule %q is not a package analyzer",
				selected.ID,
			)
		}
		if len(metadata.NodeInterests) != 1 || metadata.NodeInterests[0] != rules.NodeFile {
			return nil, fmt.Errorf(
				"selected package analyzer %q must declare only file interest",
				selected.ID,
			)
		}
		adapted, err := adapted.forRun(selected.Options, configured)
		if err != nil {
			return nil, fmt.Errorf("selected package analyzer %q: %w", selected.ID, err)
		}
		result = append(
			result,
			activePackageAnalyzer{
				rule: adapted,
				metadata: metadata,
				severity: selected.Severity,
			},
		)
	}
	return result, nil
}

// ValidateOptions rejects a resolved option set that the rule's run
// binding cannot build, so configuration checks catch it before analysis.
func (r *packageAnalyzerRule) ValidateOptions(options rules.OptionSet) error {
	if r.runBinding == nil {
		return nil
	}
	_, err := r.runBinding.Build(options)
	return err
}

func (r *packageAnalyzerRule) forRun(
	options rules.OptionSet,
	configured policy.Policy,
) (*packageAnalyzerRule, error) {
	if r.runBinding != nil {
		run, err := r.runBinding.Build(options)
		if err != nil {
			return nil, fmt.Errorf("adapt go/analysis %q: %w", r.analyzer.Name, err)
		}
		runtime := *r
		runtime.analyzer.Run = run
		runtime.steps = slices.Clone(r.steps)
		runtime.steps[len(runtime.steps) - 1].analyzer.Run = run
		return &runtime, nil
	}
	if r.factory == nil {
		return r, nil
	}
	var instance *goanalysis.Analyzer
	var err error
	if r.policyFactory != nil {
		instance, err = r.policyInstance(configured)
		if err != nil {
			return nil, err
		}
	} else {
		instance, err = callAnalyzerFactory(r.factory)
		if err != nil {
			return nil, err
		}
		if err := validateAnalyzerFactoryInstance(
			instance,
			r.analyzer.Name,
			r.contract,
			r.admission,
		);
			err != nil {
			return nil, err
		}
	}
	if err := bindAnalyzerFlags(
		instance,
		r.metadata,
		r.bindings,
		analyzerOptionSetLookup{options: options},
	);
		err != nil {
		return nil, err
	}
	plan := analyzerExecutionPlan(instance)
	steps := make([]packageAnalyzerStep, len(plan))
	for index, step := range plan {
		steps[index] = packageAnalyzerStep{original: step, analyzer: *step}
	}
	snapshot := *instance
	snapshot.Requires = nil
	snapshot.FactTypes = nil
	runtime := *r
	runtime.analyzer = snapshot
	runtime.steps = steps
	runtime.factory = nil
	runtime.policyFactory = nil
	return &runtime, nil
}

func packageAnalyzerOwnsEligibleFile(
	packageID string,
	files []typedSyntaxFile,
	owners map[string]string,
	metadata rules.Metadata,
) bool {
	for _, file := range files {
		if owners[file.path] != packageID {
			continue
		}
		if file.source.Metadata().Generated && !metadata.RunOnGenerated {
			continue
		}
		return true
	}
	return false
}

func (r *packageAnalyzerRule) runPackage(
	ctx context.Context,
	pkg *packages.Package,
	files []typedSyntaxFile,
	sources PackageSourceSet,
	owners map[string]string,
	severity rules.Severity,
	facts *analyzerFactSet,
	graph *importgraph.Graph,
	factsOnly bool,
) ([]rules.Diagnostic, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if pkg == nil ||
		pkg.Fset == nil ||
		pkg.Types == nil ||
		pkg.TypesInfo == nil ||
		pkg.TypesSizes == nil {
		return nil, fmt.Errorf("adapted package is missing required type information")
	}
	module, err := packageAnalyzerModule(pkg.Module, 0)
	if err != nil {
		return nil, err
	}
	syntax := make([]*ast.File, len(files))
	byPath := make(map[string]*source.File, len(files))
	for index, file := range files {
		syntax[index] = file.syntax
		byPath[file.path] = file.source
	}
	// Policy analyzers build their own SSA from pass.Files, which must then
	// hold every compiled file, including cgo-processed ones, as the
	// go/analysis checker provides. Their diagnostics in a compiled file
	// that is not an owned editable file are mapped back below to the
	// original file that cgo processed.
	compiledOnly := make(map[string]struct{})
	originals := make(map[string]*source.File)
	compiledFiles := make(map[string][]byte)
	readCompiled := func(path string) ([]byte, error) {
		if text, found := compiledFiles[path]; found {
			return text, nil
		}
		text, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		compiledFiles[path] = text
		return text, nil
	}
	if r.compiledSyntax {
		syntax = slices.Clone(pkg.Syntax)
		for _, file := range pkg.Syntax {
			path := pkg.Fset.PositionFor(file.Pos(), false).Filename
			if _, editable := byPath[path]; !editable {
				compiledOnly[path] = struct{}{}
			}
		}
		for _, path := range pkg.GoFiles {
			if _, editable := byPath[path]; editable {
				continue
			}
			// Ownership already required every original source to be
			// captured.
			originals[path], _ = sources.Lookup(path)
		}
	}
	if len(r.steps) == 0 {
		return nil, fmt.Errorf("adapted package has no analyzer execution plan")
	}
	results := make(map[*goanalysis.Analyzer]any, len(r.steps))
	upstream := make([]goanalysis.Diagnostic, 0)
	var producesFacts []bool
	if factsOnly {
		producesFacts = r.factProducingSteps()
	}
	for stepIndex, planned := range r.steps {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if factsOnly && !producesFacts[stepIndex] {
			// The step cannot export facts and nothing that does needs its
			// result, so a package analyzed only for its facts skips it, as
			// the go/analysis checker does for dependencies. Its fact view
			// still starts empty, as a run that exported nothing leaves it.
			if facts != nil {
				if err := facts.beginObjectFacts(planned.original, pkg);
					err != nil {
					return nil, err
				}
			}
			continue
		}
		analyzer := planned.analyzer
		// Admission keeps the graph from fact-bearing analyzers, the only
		// callers that pass none.
		if analyzer.ResultType == importgraph.ResultType {
			results[planned.original] = graph
			continue
		}
		resultOf := make(map[*goanalysis.Analyzer]any, len(planned.original.Requires))
		for _, required := range planned.original.Requires {
			result, found := results[required]
			if !found {
				return nil, fmt.Errorf(
					"analyzer %q prerequisite %q did not run",
					analyzer.Name,
					required.Name,
				)
			}
			resultOf[required] = result
		}
		reported := make([]goanalysis.Diagnostic, 0)
		importObjectFact := func(types.Object, goanalysis.Fact) bool {
			return false
		}
		exportObjectFact := func(types.Object, goanalysis.Fact) {
			panic("adapted analyzer attempted to export an undeclared object fact")
		}
		allObjectFacts := func() []goanalysis.ObjectFact {
			return nil
		}
		importPackageFact := func(*types.Package, goanalysis.Fact) bool {
			return false
		}
		exportPackageFact := func(goanalysis.Fact) {
			panic("adapted analyzer attempted to export an undeclared package fact")
		}
		allPackageFacts := func() []goanalysis.PackageFact {
			return nil
		}
		if facts != nil {
			if err := facts.beginObjectFacts(planned.original, pkg); err != nil {
				return nil, err
			}
			importObjectFact = func(object types.Object, fact goanalysis.Fact) bool {
				return facts.importObjectFact(
					planned.original,
					pkg.Types,
					object,
					fact,
				)
			}
			exportObjectFact = func(object types.Object, fact goanalysis.Fact) {
				facts.exportObjectFact(planned.original, pkg.Types, object, fact)
			}
			allObjectFacts = func() []goanalysis.ObjectFact {
				return facts.allObjectFacts(planned.original, pkg.Types)
			}
			importPackageFact = func(
				package_ *types.Package,
				fact goanalysis.Fact,
			) bool {
				return facts.importPackageFact(planned.original, package_, fact)
			}
			exportPackageFact = func(fact goanalysis.Fact) {
				facts.exportPackageFact(planned.original, pkg.Types, fact)
			}
			allPackageFacts = func() []goanalysis.PackageFact {
				return facts.allPackageFacts(planned.original, pkg.Types)
			}
		}
		stepSyntax := syntax
		if r.compiledSSA && isBuildSSA(planned.original) {
			stepSyntax = pkg.Syntax
		}
		pass := &goanalysis.Pass{
			Analyzer: &analyzer,
			Fset: pkg.Fset,
			Files: stepSyntax,
			Pkg: pkg.Types,
			TypesInfo: pkg.TypesInfo,
			TypesSizes: pkg.TypesSizes,
			Module: module,
			Report: func(diagnostic goanalysis.Diagnostic) {
				reported = append(reported, cloneAnalyzerDiagnostic(diagnostic))
			},
			ResultOf: resultOf,
			ReadFile: func(filename string) ([]byte, error) {
				path := filepath.Clean(filename)
				if !filepath.IsAbs(path) || path != filename {
					return nil, fmt.Errorf(
						"read file %q: path is not normalized absolute",
						filename,
					)
				}
				file, found := byPath[path]
				if !found {
					return nil, fmt.Errorf(
						"read file %q: outside the adapted package source",
						filename,
					)
				}
				return file.Bytes(), nil
			},
			ImportObjectFact: importObjectFact,
			ImportPackageFact: importPackageFact,
			ExportObjectFact: exportObjectFact,
			ExportPackageFact: exportPackageFact,
			AllPackageFacts: allPackageFacts,
			AllObjectFacts: allObjectFacts,
		}
		if analyzer.RunDespiteErrors {
			pass.TypeErrors = slices.Clone(pkg.TypeErrors)
		}
		result, err := runAnalyzer(&analyzer, pass)
		if contextErr := ctx.Err(); contextErr != nil {
			return nil, contextErr
		}
		if err != nil {
			return nil, fmt.Errorf("analyzer %q: %w", analyzer.Name, err)
		}
		if got, want := reflect.TypeOf(result), analyzer.ResultType; got != want {
			return nil, fmt.Errorf(
				"analyzer %q returned result type %v; declared %v",
				analyzer.Name,
				got,
				want,
			)
		}
		if stepIndex != len(r.steps) - 1 && len(reported) != 0 {
			return nil, fmt.Errorf(
				"prerequisite analyzer %q reported diagnostics",
				analyzer.Name,
			)
		}
		if stepIndex == len(r.steps) - 1 {
			upstream = reported
			recordDirectoryReads(ctx, r.metadata.ID, pkg.ID, result)
		}
		results[planned.original] = result
	}

	diagnostics := make([]rules.Diagnostic, 0, len(upstream))
	for _, diagnostic := range upstream {
		widened := false
		if !diagnostic.End.IsValid() {
			diagnostic.End = pointNodeEndInFiles(syntax, diagnostic.Pos)
			widened = diagnostic.End != diagnostic.Pos
		}
		position := pkg.Fset.PositionFor(diagnostic.Pos, false)
		if _, editable := byPath[position.Filename];
			r.compiledSSA && !r.compiledSyntax && !editable {
			// Only buildssa saw the compiled files; a report about one of
			// them has no editable source and was never made before.
			continue
		}
		var file *source.File
		var finding rules.Finding
		if _, compiled := compiledOnly[position.Filename]; compiled {
			var original bool
			file, finding, original, err = r.compiledFinding(
				pkg.Fset,
				originals,
				readCompiled,
				diagnostic,
			)
			if err == nil && !original {
				continue
			}
		} else {
			file, finding, err = r.packageFinding(pkg.Fset, byPath, diagnostic)
		}
		if err != nil {
			return nil, err
		}
		if widened {
			finding.Range.End = widenedPhysicalEnd(file, finding.Range.End)
		}
		finding.WidenedFromPoint = widened
		if owners[file.Path()] != pkg.ID {
			continue
		}
		if file.Metadata().Generated && !r.metadata.RunOnGenerated {
			continue
		}
		mapped, err := diagnosticForFinding(file, r.metadata, severity, finding)
		if err != nil {
			return nil, err
		}
		diagnostics = append(diagnostics, mapped)
	}
	return diagnostics, nil
}

func (r *packageAnalyzerRule) packageFinding(
	fileSet *token.FileSet,
	files map[string]*source.File,
	diagnostic goanalysis.Diagnostic,
) (*source.File, rules.Finding, error) {
	file, primary, err := packageAnalyzerRange(fileSet, files, diagnostic.Pos, diagnostic.End)
	if err != nil {
		return nil, rules.Finding{}, fmt.Errorf("diagnostic range: %w", err)
	}
	messageKey := diagnostic.Category
	if messageKey == "" {
		messageKey = r.analyzer.Name
	}
	related := make([]rules.Related, len(diagnostic.Related))
	for index, item := range diagnostic.Related {
		relatedFile, sourceRange, err := packageAnalyzerRange(
			fileSet,
			files,
			item.Pos,
			item.End,
		)
		if err != nil {
			return nil, rules.Finding{}, fmt.Errorf("related range %d: %w", index, err)
		}
		if relatedFile != file {
			return nil, rules.Finding{}, fmt.Errorf(
				"related range %d belongs to another source file",
				index,
			)
		}
		related[index] = rules.Related{Range: sourceRange, Message: item.Message}
	}
	fixes := make([]rules.Fix, len(diagnostic.SuggestedFixes))
	for fixIndex, suggested := range diagnostic.SuggestedFixes {
		mapped, found := r.fixes[suggested.Message]
		if !found {
			return nil, rules.Finding{}, fmt.Errorf(
				"undeclared suggested fix %q",
				suggested.Message,
			)
		}
		edits := make([]rules.Edit, len(suggested.TextEdits))
		for editIndex, edit := range suggested.TextEdits {
			editFile, sourceRange, err := packageAnalyzerRange(
				fileSet,
				files,
				edit.Pos,
				edit.End,
			)
			if err != nil {
				return nil, rules.Finding{}, fmt.Errorf(
					"suggested fix %q edit %d: %w",
					suggested.Message,
					editIndex,
					err,
				)
			}
			if editFile != file {
				return nil, rules.Finding{}, fmt.Errorf(
					"suggested fix %q edit %d belongs to another source file",
					suggested.Message,
					editIndex,
				)
			}
			edits[editIndex] = rules.Edit{
				Range: sourceRange,
				NewText: string(edit.NewText),
			}
		}
		fixes[fixIndex] = rules.Fix{
			Name: mapped.name,
			Safety: mapped.safety,
			Edits: edits,
			RequiredImports: slices.Clone(mapped.requiredImports),
		}
	}
	help, err := analyzerDiagnosticURL(&r.analyzer, diagnostic)
	if err != nil {
		return nil, rules.Finding{}, err
	}
	return file, rules.Finding{
		MessageKey: messageKey,
		Message: diagnostic.Message,
		Range: primary,
		Related: related,
		Help: help,
		Fixes: fixes,
	}, nil
}

// compiledText reads the bytes of a compiled file that cgo wrote.
type compiledText func(path string) ([]byte, error)

// compiledFinding maps a diagnostic in a cgo-processed compiled file back
// to the original Go file through the line directives cgo writes, and
// reports it there. It reports false for a diagnostic whose start does not
// map to a token in an original file with the same text, which includes
// cgo's own generated code. A range that does not map exactly becomes a
// point at its start. Related ranges must map exactly, or the diagnostic
// fails. Fixes are never offered: no analyzer that sees compiled syntax
// suggests one today, and an edit to cgo output cannot be proven to be the
// same edit to the original file.
func (r *packageAnalyzerRule) compiledFinding(
	fileSet *token.FileSet,
	originals map[string]*source.File,
	compiled compiledText,
	diagnostic goanalysis.Diagnostic,
) (*source.File, rules.Finding, bool, error) {
	file, primary, exact, err := compiledRange(
		fileSet,
		originals,
		compiled,
		diagnostic.Pos,
		diagnostic.End,
	)
	if err == nil && !exact {
		file, primary, exact, err = compiledRange(
			fileSet,
			originals,
			compiled,
			diagnostic.Pos,
			diagnostic.Pos,
		)
	}
	if err != nil || !exact {
		return nil, rules.Finding{}, false, err
	}
	messageKey := diagnostic.Category
	if messageKey == "" {
		messageKey = r.analyzer.Name
	}
	help, err := analyzerDiagnosticURL(&r.analyzer, diagnostic)
	if err != nil {
		return nil, rules.Finding{}, false, err
	}
	finding := rules.Finding{
		MessageKey: messageKey,
		Message: diagnostic.Message,
		Range: primary,
		Related: make([]rules.Related, len(diagnostic.Related)),
		Help: help,
		Fixes: []rules.Fix{},
	}
	for index, item := range diagnostic.Related {
		relatedFile, sourceRange, exact, err := compiledRange(
			fileSet,
			originals,
			compiled,
			item.Pos,
			item.End,
		)
		if err != nil {
			return nil, rules.Finding{}, false, err
		}
		if !exact || relatedFile != file {
			return nil, rules.Finding{}, false, fmt.Errorf(
				"related range %d in cgo output does not map to its original file",
				index,
			)
		}
		finding.Related[index] = rules.Related{Range: sourceRange, Message: item.Message}
	}
	return file, finding, true, nil
}

// compiledRange maps a range in cgo output to the original file its line
// directives name. It is exact only when both ends land in the same
// original file, the range covers whole tokens there, and its text is the
// compiled text byte for byte: cgo's /*line :L:C*/ comments can place
// generated text on unrelated original columns. A point is exact when the
// original token it starts has the compiled text at that position.
func compiledRange(
	fileSet *token.FileSet,
	originals map[string]*source.File,
	compiled compiledText,
	start token.Pos,
	end token.Pos,
) (*source.File, source.Range, bool, error) {
	if !end.IsValid() {
		end = start
	}
	file, startOffset, found := compiledOffset(fileSet, originals, start)
	if !found {
		return nil, source.Range{}, false, nil
	}
	endFile, endOffset, found := compiledOffset(fileSet, originals, end)
	if !found || endFile != file || endOffset < startOffset {
		return nil, source.Range{}, false, nil
	}
	range_ := source.Range{Start: startOffset, End: endOffset}
	compare, starts := file.TokenRangeAtOffset(startOffset)
	if !starts {
		return nil, source.Range{}, false, nil
	}
	if endOffset != startOffset {
		tokens, _ := file.TokensInRange(range_)
		if tokens[len(tokens) - 1].Range.End != endOffset {
			return nil, source.Range{}, false, nil
		}
		compare = range_
	}
	original, _ := file.Slice(compare)
	physical := fileSet.PositionFor(start, false)
	text, err := compiled(physical.Filename)
	if err != nil {
		return nil, source.Range{}, false, fmt.Errorf("read cgo output: %w", err)
	}
	compiledEnd := physical.Offset + compare.End - compare.Start
	if compiledEnd > len(text) || string(text[physical.Offset:compiledEnd]) != original {
		return nil, source.Range{}, false, nil
	}
	return file, range_, true, nil
}

// compiledOffset maps a position in cgo output to an offset in the original
// file its line directive names. A columnless //line f:N directive gives no
// column, so a position under one does not map and its finding is dropped.
func compiledOffset(
	fileSet *token.FileSet,
	originals map[string]*source.File,
	position token.Pos,
) (*source.File, int, bool) {
	adjusted := fileSet.PositionFor(position, true)
	file, found := originals[adjusted.Filename]
	if !found {
		return nil, 0, false
	}
	offset, found := file.OffsetAt(adjusted.Line, adjusted.Column)
	return file, offset, found
}

func packageAnalyzerRange(
	fileSet *token.FileSet,
	files map[string]*source.File,
	start token.Pos,
	end token.Pos,
) (*source.File, source.Range, error) {
	if fileSet == nil || !start.IsValid() {
		return nil, source.Range{}, fmt.Errorf("position is invalid")
	}
	if !end.IsValid() {
		end = start
	}
	physicalStart := fileSet.PositionFor(start, false)
	physicalEnd := fileSet.PositionFor(end, false)
	path := filepath.Clean(physicalStart.Filename)
	if !filepath.IsAbs(path) || path != physicalStart.Filename || physicalEnd.Filename != path {
		return nil, source.Range{}, fmt.Errorf(
			"positions do not belong to one adapted package source",
		)
	}
	file, found := files[path]
	if !found {
		return nil, source.Range{}, fmt.Errorf(
			"position is outside the adapted package source",
		)
	}
	range_ := source.Range{Start: physicalStart.Offset, End: physicalEnd.Offset}
	if _, valid := file.Slice(range_); !valid {
		return nil, source.Range{}, fmt.Errorf("positions map to an invalid physical range")
	}
	return file, range_, nil
}

func packageAnalyzerModule(module *packages.Module, depth int) (*goanalysis.Module, error) {
	if module == nil {
		return nil, nil
	}
	if depth >= 16 {
		return nil, fmt.Errorf(
			"adapted package module replacement chain exceeds 16 entries",
		)
	}
	replacement, err := packageAnalyzerModule(module.Replace, depth + 1)
	if err != nil {
		return nil, err
	}
	result := &goanalysis.Module{
		Path: module.Path,
		Version: module.Version,
		Replace: replacement,
		Main: module.Main,
		Indirect: module.Indirect,
		Dir: module.Dir,
		GoMod: module.GoMod,
		GoVersion: module.GoVersion,
	}
	if module.Time != nil {
		created := *module.Time
		result.Time = &created
	}
	if module.Error != nil {
		result.Error = &goanalysis.ModuleError{Err: module.Error.Err}
	}
	return result, nil
}

// factProducingSteps reports, for each step, whether it declares facts or is
// a transitive prerequisite of a step that does. Only those steps affect the
// facts a package exports to its importers.
func (r *packageAnalyzerRule) factProducingSteps() []bool {
	needed := make(map[*goanalysis.Analyzer]bool, len(r.steps))
	result := make([]bool, len(r.steps))
	for index := len(r.steps) - 1; index >= 0; index-- {
		original := r.steps[index].original
		if len(original.FactTypes) == 0 && !needed[original] {
			continue
		}
		result[index] = true
		for _, required := range original.Requires {
			needed[required] = true
		}
	}
	return result
}

// isBuildSSA reports whether a step is buildssa, matched by its result type
// so that a copy made for an analyzer factory counts too.
func isBuildSSA(analyzer *goanalysis.Analyzer) bool {
	return analyzer.ResultType == reflect.TypeFor[*buildssa.SSA]()
}
