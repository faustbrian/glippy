package analysis

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/gob"
	"encoding/hex"
	"fmt"
	"go/token"
	"go/types"
	"reflect"
	"sort"
	"strings"

	goanalysis "golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/packages"

	"github.com/faustbrian/glippy/internal/cache"
	"github.com/faustbrian/glippy/internal/rules"
)

type packageFactKey struct {
	analyzer *goanalysis.Analyzer
	package_ *types.Package
	type_ reflect.Type
}

type objectFactViewKey struct {
	analyzer *goanalysis.Analyzer
	package_ *types.Package
}

type objectFactKey struct {
	object types.Object
	type_ reflect.Type
}

type objectFactView struct {
	values map[objectFactKey][]byte
	order map[objectFactKey]int
}

type analyzerFactSet struct {
	packageValues map[packageFactKey][]byte
	objectViews map[objectFactViewKey]*objectFactView
	packages map[*types.Package]*packages.Package
}

func newAnalyzerFactSet() *analyzerFactSet {
	return &analyzerFactSet{
		packageValues: make(map[packageFactKey][]byte),
		objectViews: make(map[objectFactViewKey]*objectFactView),
		packages: make(map[*types.Package]*packages.Package),
	}
}

func (r *packageAnalyzerRule) usesFacts() bool {
	for _, step := range r.steps {
		if len(step.original.FactTypes) != 0 {
			return true
		}
	}
	return false
}

// packageFactRun is one fact analyzer's state in a shared fact pass.
type packageFactRun struct {
	analyzer activePackageAnalyzer
	store *retainedPackageFactStore
	dependencies map[string]struct{}
	// restored holds the admitted dependencies whose facts came from the
	// cache before any wave loaded, and cacheKeys the key each other
	// admitted dependency's computed facts are stored under.
	restored map[string]struct{}
	cacheKeys map[string]cache.Key
	computed []string
	// cost sums the analyzer's own work across the shared pass, so its
	// statistics cover preparation, its dependency runs and its roots.
	cost StatisticsMetric
}

// runPackageFactGraphs runs every fact analyzer in one shared pass: each
// dependency wave and the roots are loaded once for all of them, and each
// analyzer runs on the packages its own dependency filter admits. It returns
// each analyzer's diagnostics in the order given.
func runPackageFactGraphs(
	ctx context.Context,
	plan packageFactPlan,
	retainedSources PackageSourceSet,
	loadOptions PackageLoadOptions,
	cachePlan *packageCachePlan,
	analyzers []activePackageAnalyzer,
) ([][]rules.Diagnostic, error) {
	statistics := statisticsFromContext(ctx)
	// The metadata stamps sources before the filters read them, and its
	// go list graph completes the schedule read from export data.
	metadata, err := loadPackageFactMetadata(ctx, plan.dependencies, loadOptions, cachePlan)
	if err != nil {
		return nil, err
	}
	plan.dependencies = expandPackageFactSchedule(plan, metadata)
	runs := make([]packageFactRun, len(analyzers))
	needed := make(map[string]struct{}, len(plan.dependencies))
	for index, analyzer := range analyzers {
		started := beginStatisticsMeasurement(statistics)
		store := newRetainedPackageFactStore()
		dependencies, err := analyzer.rule.prepareDependencyFactCandidates(
			ctx,
			metadata.packages,
			&dependencyFilterMemo{
				ctx: ctx,
				plan: cachePlan,
				locations: metadata.locations,
				listed: metadata.listed,
			},
			plan.dependencies,
			retainedSources,
			loadOptions,
			cachePlan,
			store,
		)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", analyzer.metadata.ID, err)
		}
		run := &runs[index]
		run.analyzer = analyzer
		run.store = store
		run.dependencies = make(map[string]struct{}, len(dependencies))
		for _, dependency := range dependencies {
			run.dependencies[dependency] = struct{}{}
			needed[dependency] = struct{}{}
		}
		addStatisticsMetric(&run.cost, finishStatisticsMeasurement(started))
	}
	// The plan lists dependencies before their importers, and the union
	// keeps that order, so every analyzer still sees its imports' facts first.
	union := make([]string, 0, len(needed))
	for _, dependency := range plan.dependencies {
		if _, found := needed[dependency]; found {
			union = append(union, dependency)
		}
	}
	pending, err := restoreCachedDependencyFacts(
		ctx,
		plan,
		runs,
		union,
		metadata,
		cachePlan,
		loadOptions,
	)
	if err != nil {
		return nil, err
	}
	for _, dependencyWave := range packageFactWaves(pending, metadata.sizes) {
		wave, waveOptions, byPath, err := loadPackageFactWave(
			ctx,
			dependencyWave,
			retainedSources,
			loadOptions,
		)
		if err != nil {
			return nil, err
		}
		for index := range runs {
			run := &runs[index]
			started := beginStatisticsMeasurement(statistics)
			base := &packageCacheBaseMemo{}
			for _, path := range dependencyWave {
				if _, admitted := run.dependencies[path]; !admitted {
					continue
				}
				if _, restored := run.restored[path]; restored {
					continue
				}
				// A keyed dependency skips the rarely reused wave entry.
				packageCachePlan := cachePlan
				if _, keyed := run.cacheKeys[path]; keyed {
					packageCachePlan = nil
				}
				if _, err := run.analyzer.rule.runRetainedFactPackage(
					ctx,
					byPath[path],
					wave,
					waveOptions,
					packageCachePlan,
					map[string]string{},
					run.analyzer.severity,
					run.store,
					true,
					base,
				);
					err != nil {
					return nil, fmt.Errorf(
						"%s: %w",
						run.analyzer.metadata.ID,
						err,
					)
				}
				// A skipped ill-typed dependency keeps no facts, so there is
				// nothing to store.
				if _, keyed := run.cacheKeys[path];
					keyed && len(run.store.byPath[path]) > 0 {
					run.computed = append(run.computed, path)
				}
			}
			addStatisticsMetric(&run.cost, finishStatisticsMeasurement(started))
		}
	}
	// A computed dependency is stored, and keys its importers' entries,
	// only when nothing its key digested changed before it was analyzed.
	unchanged := make(map[string]bool)
	for index := range runs {
		run := &runs[index]
		for _, path := range run.computed {
			if !metadata.closureUnchanged(path, unchanged) {
				continue
			}
			if err := run.analyzer.rule.storeDependencyFacts(
				ctx,
				cachePlan,
				run.cacheKeys[path],
				path,
				run.store,
			);
				err != nil {
				return nil, fmt.Errorf("%s: %w", run.analyzer.metadata.ID, err)
			}
		}
	}
	loaded, rootOptions, err := loadPackageFactRoots(
		ctx,
		loadOptions,
		retainedSources,
		plan.owners,
	)
	if err != nil {
		return nil, err
	}
	recompiled, err := checkRecompiledPackages(plan, loaded, rootOptions)
	if err != nil {
		return nil, err
	}
	result := make([][]rules.Diagnostic, len(runs))
	for index := range runs {
		run := &runs[index]
		started := beginStatisticsMeasurement(statistics)
		produced, err := run.analyzer.rule.runPackageFactRoots(
			ctx,
			plan,
			recompiled,
			loaded,
			rootOptions,
			cachePlan,
			run.analyzer.metadata,
			run.analyzer.severity,
			run.store,
		)
		addStatisticsMetric(&run.cost, finishStatisticsMeasurement(started))
		run.cost.Calls = 1
		statistics.recordRuleMetric(
			run.analyzer.metadata.ID,
			run.analyzer.metadata.Requirement,
			run.cost,
		)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", run.analyzer.metadata.ID, err)
		}
		result[index] = produced
	}
	return result, nil
}

// runPackageFactRoots runs the analyzer on the reloaded roots, reporting on
// the eligible ones and keeping the facts of the others their importers need.
func (r *packageAnalyzerRule) runPackageFactRoots(
	ctx context.Context,
	plan packageFactPlan,
	recompiled *recompiledChecks,
	loaded PackageLoadResult,
	rootOptions PackageLoadOptions,
	cachePlan *packageCachePlan,
	metadata rules.Metadata,
	severity rules.Severity,
	store *retainedPackageFactStore,
) ([]rules.Diagnostic, error) {
	base := &packageCacheBaseMemo{}
	rootsByID := make(map[string]*packages.Package, len(loaded.Packages))
	for _, root := range loaded.Packages {
		if root != nil {
			rootsByID[root.ID] = root
		}
	}
	imported := importedPackagePaths(loaded.Packages)
	limits, err := resolvePackageResourceLimits(rootOptions)
	if err != nil {
		return nil, err
	}
	ran := make(map[string]bool)
	diagnostics := make([]rules.Diagnostic, 0)
	for _, id := range plan.roots {
		root := rootsByID[id]
		if root == nil {
			return nil, fmt.Errorf("package fact schedule omitted root %q", id)
		}
		// A root a dependency imports already ran as a dependency, so its
		// importers had its facts; the root run produces them again.
		store.remove(root.ID)
		files, err := packageSyntaxFiles(root, loaded.Sources)
		if err != nil {
			return nil, err
		}
		if root.IllTyped && !metadata.RunDespiteTypeErrors {
			continue
		}
		// A root with no eligible reporting file, such as one made only of
		// generated files, still produces facts for its importers, exactly as
		// a dependency does: it runs without reporting owners and its
		// diagnostics are discarded.
		eligible := packageAnalyzerOwnsEligibleFile(
			root.ID,
			files,
			plan.reporting,
			metadata,
		)
		if !eligible && root.IllTyped {
			continue
		}
		owners := plan.reporting
		if !eligible {
			// Nothing reads the facts of a root that no other package imports.
			if _, needed := imported[root.PkgPath]; !needed {
				continue
			}
			// A root the dependency fact filter rules out cannot export
			// facts, so it keeps empty facts the way a dependency does.
			if r.dependencyFactFilter != nil && len(root.Errors) == 0 {
				_, components, mayExport, err := r.inspectDependencyFactCandidate(
					root,
					PackageSourceSet{},
					loaded.Sources,
					rootOptions,
					limits,
					nil,
				)
				if err != nil {
					return nil, err
				}
				if !mayExport {
					if err := r.retainEmptyDependencyFacts(
						root,
						components,
						rootOptions,
						cachePlan,
						store,
					);
						err != nil {
						return nil, err
					}
					continue
				}
			}
			owners = map[string]string{}
		}
		if err := r.runRecompiledBefore(
			ctx,
			recompiled,
			ran,
			root,
			loaded,
			rootOptions,
			cachePlan,
			severity,
			store,
			base,
		);
			err != nil {
			return nil, err
		}
		produced, err := r.runRetainedFactPackage(
			ctx,
			root,
			loaded,
			rootOptions,
			cachePlan,
			owners,
			severity,
			store,
			!eligible,
			base,
		)
		if err != nil {
			return nil, err
		}
		if eligible {
			diagnostics = append(diagnostics, produced...)
		}
	}
	return diagnostics, nil
}

// importedPackagePaths returns the path of every package that another package
// reachable from the roots imports.
func importedPackagePaths(roots []*packages.Package) map[string]struct{} {
	imported := make(map[string]struct{})
	visited := make(map[*types.Package]struct{})
	var visit func(*types.Package)
	visit = func(pkg *types.Package) {
		if pkg == nil {
			return
		}
		if _, seen := visited[pkg]; seen {
			return
		}
		visited[pkg] = struct{}{}
		for _, dependency := range pkg.Imports() {
			if dependency != nil && dependency.Path() != pkg.Path() {
				imported[dependency.Path()] = struct{}{}
				visit(dependency)
			}
		}
	}
	for _, root := range roots {
		if root != nil {
			visit(root.Types)
		}
	}
	return imported
}

func (r *packageAnalyzerRule) packageCacheKey(
	pkg *packages.Package,
	plan *packageCachePlan,
	loadOptions PackageLoadOptions,
	base cache.Key,
	baseCacheable bool,
	dependencyKeys map[string]cache.Key,
	factsOnly bool,
) (cache.Key, bool) {
	if plan == nil || !baseCacheable {
		return cache.Key{}, false
	}
	components := make([]cache.Component, 0, len(pkg.Imports) + 1)
	components = append(
		components,
		cache.Component{
			Kind: cache.ComponentBuildSelection,
			Identity: "analysis-input-manifest",
			Digest: cache.Digest(base),
		},
	)
	imports := make([]string, 0, len(pkg.Types.Imports()))
	for _, imported := range pkg.Types.Imports() {
		imports = append(imports, imported.Path())
	}
	sort.Strings(imports)
	for _, path := range imports {
		key, found := dependencyKeys[path]
		if !found {
			return cache.Key{}, false
		}
		components = append(
			components,
			cache.Component{
				Kind: cache.ComponentFact,
				Identity: path,
				Digest: cache.Digest(key),
			},
		)
	}
	// A facts-only entry holds no diagnostics, so it must never answer a run
	// that reports on the package.
	namespace := "typed-analyzer-v2:"
	if factsOnly {
		namespace = "typed-analyzer-facts-v2:"
	}
	key, err := cache.BuildKey(
		cache.KeyInput{
			Namespace: namespace +
				r.metadata.ID +
				":" +
				r.filePolicyIdentity() +
				":" +
				r.fixMappingIdentity() +
				":" +
				pkg.ID,
			ToolVersion: plan.options.ToolVersion,
			BuildGoVersion: plan.options.BuildGoVersion,
			SourceGoVersion: plan.options.SourceGoVersion,
			Configuration: plan.options.Configuration,
			Rules: plan.rules,
			BuildTags: loadOptions.BuildTags,
			GOOS: loadOptions.GOOS,
			GOARCH: loadOptions.GOARCH,
			CGOEnabled: plan.options.CGOEnabled,
			FormatterMode: plan.options.FormatterMode,
			Components: components,
		},
	)
	if err != nil {
		return cache.Key{}, false
	}
	return key, true
}

func (r *packageAnalyzerRule) packageCacheBaseKey(
	loaded PackageLoadResult,
	loadOptions PackageLoadOptions,
	plan *packageCachePlan,
) (cache.Key, bool) {
	if plan == nil {
		return cache.Key{}, false
	}
	key, err := buildPackageCacheKey(
		packageCacheKeyInput{
			Namespace: "typed-analyzer-input-v2:" +
				r.metadata.ID +
				":" +
				r.dependencyFactFilterIdentity(),
			ToolVersion: plan.options.ToolVersion,
			BuildGoVersion: plan.options.BuildGoVersion,
			SourceGoVersion: plan.options.SourceGoVersion,
			Configuration: plan.options.Configuration,
			Rules: plan.rules,
			CGOEnabled: plan.options.CGOEnabled,
			FormatterMode: plan.options.FormatterMode,
			LoadOptions: loadOptions,
			Loaded: loaded,
			Facts: map[string]cache.Digest{},
		},
	)
	if err != nil {
		return cache.Key{}, false
	}
	return key, true
}

// filePolicyIdentity records which files the rule reports on, so a cached
// result is not restored after its generated-file or type-error policy
// changes.
func (r *packageAnalyzerRule) filePolicyIdentity() string {
	return fmt.Sprintf(
		"generated=%t,type-errors=%t",
		r.metadata.RunOnGenerated,
		r.metadata.RunDespiteTypeErrors,
	)
}

// fixMappingIdentity digests the rule's suggested-fix mappings, so a cached
// result whose fixes were built from an earlier mapping, such as a stale
// required-import list, is not restored.
func (r *packageAnalyzerRule) fixMappingIdentity() string {
	messages := make([]string, 0, len(r.fixes))
	for message := range r.fixes {
		messages = append(messages, message)
	}
	sort.Strings(messages)
	var identity strings.Builder
	for _, message := range messages {
		fix := r.fixes[message]
		fmt.Fprintf(&identity, "%q %q %q", message, fix.name, fix.safety)
		for _, requirement := range fix.requiredImports {
			fmt.Fprintf(&identity, " %q %q", requirement.Path, requirement.Name)
		}
		identity.WriteString("\n")
	}
	digest := sha256.Sum256([]byte(identity.String()))
	return "fixes=" + hex.EncodeToString(digest[:])
}

func (r *packageAnalyzerRule) dependencyFactFilterIdentity() string {
	if r == nil || r.dependencyFactFilter == nil {
		return "unfiltered"
	}
	return r.dependencyFactFilter.Identity
}

func (s *analyzerFactSet) importPackageFact(
	analyzer *goanalysis.Analyzer,
	package_ *types.Package,
	fact goanalysis.Fact,
) bool {
	if package_ == nil {
		panic("package fact import requires a package")
	}
	type_, err := declaredFactType(analyzer, fact)
	if err != nil {
		panic(err)
	}
	encoded, found := s.packageValues[packageFactKey{
		analyzer: analyzer,
		package_: package_,
		type_: type_,
	}]
	if !found {
		return false
	}
	if err := decodeFact(encoded, fact); err != nil {
		panic(fmt.Errorf("decode package fact %T: %w", fact, err))
	}
	return true
}

func (s *analyzerFactSet) exportPackageFact(
	analyzer *goanalysis.Analyzer,
	package_ *types.Package,
	fact goanalysis.Fact,
) {
	type_, err := declaredFactType(analyzer, fact)
	if err != nil {
		panic(err)
	}
	encoded, err := encodeFact(fact)
	if err != nil {
		panic(err)
	}
	s.packageValues[packageFactKey{analyzer: analyzer, package_: package_, type_: type_}] = encoded
}

func (s *analyzerFactSet) allPackageFacts(
	analyzer *goanalysis.Analyzer,
	current *types.Package,
) []goanalysis.PackageFact {
	visible := make(map[*types.Package]struct{}, len(current.Imports()) + 1)
	visible[current] = struct{}{}
	for _, imported := range current.Imports() {
		visible[imported] = struct{}{}
	}
	keys := make([]packageFactKey, 0)
	for key := range s.packageValues {
		if _, found := visible[key.package_]; key.analyzer == analyzer && found {
			keys = append(keys, key)
		}
	}
	sort.Slice(
		keys,
		func(left, right int) bool {
			if keys[left].package_.Path() != keys[right].package_.Path() {
				return keys[left].package_.Path() < keys[right].package_.Path()
			}
			return lessFactType(keys[left].type_, keys[right].type_)
		},
	)
	result := make([]goanalysis.PackageFact, len(keys))
	for index, key := range keys {
		fact := reflect.New(key.type_.Elem()).Interface().(goanalysis.Fact)
		if !s.importPackageFact(analyzer, key.package_, fact) {
			panic("package fact disappeared during enumeration")
		}
		result[index] = goanalysis.PackageFact{Package: key.package_, Fact: fact}
	}
	return result
}

func (s *analyzerFactSet) beginObjectFacts(
	analyzer *goanalysis.Analyzer,
	pkg *packages.Package,
) error {
	if analyzer == nil || pkg == nil || pkg.Types == nil {
		return fmt.Errorf("object facts require an analyzer and typed package")
	}
	key := objectFactViewKey{analyzer: analyzer, package_: pkg.Types}
	if _, found := s.objectViews[key]; found {
		return nil
	}
	s.packages[pkg.Types] = pkg
	view := &objectFactView{
		values: make(map[objectFactKey][]byte),
		order: make(map[objectFactKey]int),
	}
	imports := append([]*types.Package(nil), pkg.Types.Imports()...)
	sort.Slice(
		imports,
		func(left, right int) bool {
			return imports[left].Path() < imports[right].Path()
		},
	)
	for _, imported := range imports {
		dependency, found := s.objectViews[objectFactViewKey{
			analyzer: analyzer,
			package_: imported,
		}]
		if !found {
			return fmt.Errorf(
				"analyzer %q object facts for dependency %q did not run",
				analyzer.Name,
				imported.Path(),
			)
		}
		for factKey, encoded := range dependency.values {
			if !objectFactExportedFrom(factKey.object, imported) {
				continue
			}
			if previous, duplicate := view.values[factKey];
				duplicate && !bytes.Equal(previous, encoded) {
				return fmt.Errorf(
					"analyzer %q inherited conflicting object fact %T for %s",
					analyzer.Name,
					reflect.New(factKey.type_.Elem()).Interface(),
					types.ObjectString(factKey.object, packagePath),
				)
			}
			view.values[factKey] = encoded
			if ordinal, ordered := dependency.order[factKey]; ordered {
				if previous, duplicate := view.order[factKey];
					duplicate && previous != ordinal {
					return fmt.Errorf(
						"analyzer %q inherited conflicting object fact order for %s",
						analyzer.Name,
						types.ObjectString(factKey.object, packagePath),
					)
				}
				view.order[factKey] = ordinal
			}
		}
	}
	s.objectViews[key] = view
	return nil
}

func (s *analyzerFactSet) importObjectFact(
	analyzer *goanalysis.Analyzer,
	current *types.Package,
	object types.Object,
	fact goanalysis.Fact,
) bool {
	if object == nil {
		panic("object fact import requires an object")
	}
	type_, err := declaredFactType(analyzer, fact)
	if err != nil {
		panic(err)
	}
	view, found := s.objectViews[objectFactViewKey{analyzer: analyzer, package_: current}]
	if !found {
		panic("object fact view was not initialized")
	}
	encoded, found := view.values[objectFactKey{object: object, type_: type_}]
	if !found {
		return false
	}
	if err := decodeFact(encoded, fact); err != nil {
		panic(fmt.Errorf("decode object fact %T: %w", fact, err))
	}
	return true
}

func (s *analyzerFactSet) exportObjectFact(
	analyzer *goanalysis.Analyzer,
	current *types.Package,
	object types.Object,
	fact goanalysis.Fact,
) {
	if object == nil {
		panic("object fact export requires an object")
	}
	if object.Pkg() != current {
		panic(
			fmt.Sprintf(
				"analyzer %q cannot export object fact for %s outside package %q",
				analyzer.Name,
				types.ObjectString(object, packagePath),
				current.Path(),
			),
		)
	}
	type_, err := declaredFactType(analyzer, fact)
	if err != nil {
		panic(err)
	}
	encoded, err := encodeFact(fact)
	if err != nil {
		panic(err)
	}
	view, found := s.objectViews[objectFactViewKey{analyzer: analyzer, package_: current}]
	if !found {
		panic("object fact view was not initialized")
	}
	key := objectFactKey{object: object, type_: type_}
	view.values[key] = encoded
	delete(view.order, key)
}

func (s *analyzerFactSet) allObjectFacts(
	analyzer *goanalysis.Analyzer,
	current *types.Package,
) []goanalysis.ObjectFact {
	view, found := s.objectViews[objectFactViewKey{analyzer: analyzer, package_: current}]
	if !found {
		panic("object fact view was not initialized")
	}
	keys := make([]objectFactKey, 0, len(view.values))
	for key := range view.values {
		keys = append(keys, key)
	}
	sort.Slice(
		keys,
		func(left, right int) bool {
			return s.lessObjectFact(view, keys[left], keys[right])
		},
	)
	result := make([]goanalysis.ObjectFact, len(keys))
	for index, key := range keys {
		fact := reflect.New(key.type_.Elem()).Interface().(goanalysis.Fact)
		if err := decodeFact(view.values[key], fact); err != nil {
			panic(fmt.Errorf("decode object fact %T: %w", fact, err))
		}
		result[index] = goanalysis.ObjectFact{Object: key.object, Fact: fact}
	}
	return result
}

func (s *analyzerFactSet) lessObjectFact(
	view *objectFactView,
	left objectFactKey,
	right objectFactKey,
) bool {
	leftPackage, rightPackage := "", ""
	if left.object.Pkg() != nil {
		leftPackage = left.object.Pkg().Path()
	}
	if right.object.Pkg() != nil {
		rightPackage = right.object.Pkg().Path()
	}
	if leftPackage != rightPackage {
		return leftPackage < rightPackage
	}
	leftOrder, leftOrdered := view.order[left]
	rightOrder, rightOrdered := view.order[right]
	if leftOrdered && rightOrdered && leftOrder != rightOrder {
		return leftOrder < rightOrder
	}
	leftPosition := s.objectFactPosition(left.object)
	rightPosition := s.objectFactPosition(right.object)
	if leftPosition.Filename != rightPosition.Filename {
		return leftPosition.Filename < rightPosition.Filename
	}
	if leftPosition.Offset != rightPosition.Offset {
		return leftPosition.Offset < rightPosition.Offset
	}
	leftObject := types.ObjectString(left.object, packagePath)
	rightObject := types.ObjectString(right.object, packagePath)
	if leftObject != rightObject {
		return leftObject < rightObject
	}
	if left.type_ != right.type_ {
		return lessFactType(left.type_, right.type_)
	}
	return bytes.Compare(view.values[left], view.values[right]) < 0
}

// objectFactPosition returns where an object is declared, from the file
// set of the package that declares it. An editor session keeps that file
// set for a retained dependency (DEVELOP-7418), so such an object has its
// real position, as in a CLI run, and its facts order as they do there,
// where they had no position before.
func (s *analyzerFactSet) objectFactPosition(object types.Object) token.Position {
	if object.Pkg() == nil {
		return token.Position{}
	}
	pkg := s.packages[object.Pkg()]
	if pkg == nil || pkg.Fset == nil {
		return token.Position{}
	}
	return pkg.Fset.PositionFor(object.Pos(), false)
}

func objectFactExportedFrom(object types.Object, pkg *types.Package) bool {
	switch object := object.(type) {
	case *types.Func:
		return object.Exported() && object.Pkg() == pkg || object.Signature().Recv() != nil
	case *types.Var:
		return object.IsField() || object.Pkg() == pkg
	case *types.TypeName, *types.Const:
		return true
	default:
		return false
	}
}

func packagePath(pkg *types.Package) string {
	if pkg == nil {
		return ""
	}
	return pkg.Path()
}

func declaredFactType(analyzer *goanalysis.Analyzer, fact goanalysis.Fact) (reflect.Type, error) {
	if analyzer == nil || fact == nil {
		return nil, fmt.Errorf("analysis fact requires an analyzer and non-nil fact")
	}
	type_ := reflect.TypeOf(fact)
	value := reflect.ValueOf(fact)
	if type_.Kind() != reflect.Pointer || value.IsNil() {
		return nil, fmt.Errorf("analysis fact %T must be a non-nil pointer", fact)
	}
	for _, declared := range analyzer.FactTypes {
		if reflect.TypeOf(declared) == type_ {
			return type_, nil
		}
	}
	return nil, fmt.Errorf("analyzer %q did not declare fact type %T", analyzer.Name, fact)
}

func lessFactType(left, right reflect.Type) bool {
	if left.PkgPath() != right.PkgPath() {
		return left.PkgPath() < right.PkgPath()
	}
	if left.Elem().PkgPath() != right.Elem().PkgPath() {
		return left.Elem().PkgPath() < right.Elem().PkgPath()
	}
	return left.String() < right.String()
}

func encodeFact(fact goanalysis.Fact) ([]byte, error) {
	encode := func() ([]byte, error) {
		var output bytes.Buffer
		if err := gob.NewEncoder(&output).Encode(fact); err != nil {
			return nil, fmt.Errorf("encode analysis fact %T: %w", fact, err)
		}
		return output.Bytes(), nil
	}
	first, err := encode()
	if err != nil {
		return nil, err
	}
	second, err := encode()
	if err != nil {
		return nil, err
	}
	if !bytes.Equal(first, second) {
		return nil, fmt.Errorf("analysis fact %T encoding is nondeterministic", fact)
	}
	return first, nil
}

func decodeFact(encoded []byte, fact goanalysis.Fact) error {
	value := reflect.ValueOf(fact)
	value.Elem().Set(reflect.Zero(value.Elem().Type()))
	return gob.NewDecoder(bytes.NewReader(encoded)).Decode(fact)
}
