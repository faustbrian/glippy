package analysis

import (
	"context"
	"errors"
	"fmt"
	"go/types"
	"slices"
	"sort"

	"github.com/faustbrian/glippy/internal/cache"
	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/source"
	"golang.org/x/tools/go/packages"
)

// packageFactWaveSize bounds how many dependency packages one wave loads
// from source together. Each wave costs a go list run, so larger waves are
// faster; the loaded graph is released after each wave.
const packageFactWaveSize = 64

// packageFactWaveBytes bounds the compiled source one wave type-checks
// together, so heavy generated dependencies cannot fill a wave. Fact waves
// hold only dependencies loaded for facts, so the bound is looser than the
// SSA and purity waves' 8 MiB: on a large private module 32 MiB kept peak
// memory level with 8 MiB and with no byte bound, at the speed of either.
const packageFactWaveBytes int64 = 32 << 20

type packageFactPlan struct {
	dependencies []string
	roots []string
	owners map[string]string
	// reporting holds the owners of the files whose findings the run
	// reports: those of the roots whose results are not reused.
	reporting map[string]string
	// recompiled lists, in dependency order, the packages that are not roots
	// but that a test recompiles, such as a helper an external test imports
	// that imports the package under test. go vet analyzes each against
	// that test build. When only an external test is a root, as with a
	// file= pattern, the package under test's own test variant is listed
	// too, as go vet widens such a request to the whole directory.
	recompiled []packageFactRecompiled
}

// packageFactRecompiled is one dependency that a root's test recompiles.
type packageFactRecompiled struct {
	id string
	path string
	// forTest is the import path of the package whose test recompiles it.
	forTest string
}

func preparePackageFactPlan(loaded PackageLoadResult) (packageFactPlan, error) {
	dependencies, roots, err := packageFactSchedule(loaded.Packages)
	if err != nil {
		return packageFactPlan{}, err
	}
	packages_, err := canonicalPackages(loaded.Packages)
	if err != nil {
		return packageFactPlan{}, err
	}
	ownedFiles, err := canonicalTypedFiles(packages_, loaded.Sources)
	if err != nil {
		return packageFactPlan{}, err
	}
	owners := make(map[string]string, len(ownedFiles))
	for _, owned := range ownedFiles {
		owners[owned.file.path] = owned.package_.ID
	}
	// A root whose results are reused reports nothing; like a root with no
	// eligible file, it still produces facts for its importers.
	reporting := owners
	if loaded.analyze != nil {
		reporting = make(map[string]string, len(owners))
		for _, owned := range loaded.analyzedFiles(ownedFiles) {
			reporting[owned.file.path] = owned.package_.ID
		}
	}
	return packageFactPlan{
		dependencies: dependencies,
		roots: roots,
		owners: owners,
		reporting: reporting,
		recompiled: recompiledPackages(loaded.Packages, roots),
	}, nil
}

// recompiledPackages returns, in dependency order, the packages reachable
// from the loaded roots that are not roots themselves but that a test
// recompiles. They come from the package load, not the whole-run cache's
// listing, so a run lists the same ones with or without that cache. A
// package session that resolves a new import without tests can miss one.
func recompiledPackages(loaded []*packages.Package, roots []string) []packageFactRecompiled {
	isRoot := make(map[string]bool, len(roots))
	for _, id := range roots {
		isRoot[id] = true
	}
	var result []packageFactRecompiled
	packages.Visit(
		loaded,
		nil,
		func(pkg *packages.Package) {
			if pkg.ForTest == "" || isRoot[pkg.ID] {
				return
			}
			result = append(
				result,
				packageFactRecompiled{
					id: pkg.ID,
					path: pkg.PkgPath,
					forTest: pkg.ForTest,
				},
			)
		},
	)
	return result
}

// packageFactWaves splits dependencies, in order, into waves of at most
// packageFactWaveSize packages and packageFactWaveBytes of compiled source;
// a package larger than the byte bound forms a wave of its own.
func packageFactWaves(dependencies []string, sizes map[string]int64) [][]string {
	result := make([][]string, 0)
	var wave []string
	var bytes_ int64
	for _, dependency := range dependencies {
		size := sizes[dependency]
		if len(wave) > 0 &&
			(len(wave) == packageFactWaveSize || bytes_ + size > packageFactWaveBytes) {
			result = append(result, wave)
			wave, bytes_ = nil, 0
		}
		wave = append(wave, dependency)
		bytes_ += size
	}
	if len(wave) > 0 {
		result = append(result, wave)
	}
	return result
}

func packageFactWaveLoadOptions(
	options PackageLoadOptions,
	retained PackageSourceSet,
) (PackageLoadOptions, packageResourceLimits, error) {
	limits, err := resolvePackageResourceLimits(options)
	if err != nil {
		return PackageLoadOptions{}, packageResourceLimits{}, err
	}
	files, bytes_ := packageSourceUsage(retained)
	if files > limits.maxSourceFiles || bytes_ > limits.maxSourceBytes {
		return PackageLoadOptions{}, packageResourceLimits{}, fmt.Errorf(
			"retained package roots exceed %d-file/%d-byte source limits",
			limits.maxSourceFiles,
			limits.maxSourceBytes,
		)
	}
	// The wave load counts the retained sources itself, once each, so a
	// root the wave reads again does not take room twice.
	result := clonePackageLoadOptions(options)
	result.retainedSources = retained
	return result, limits, nil
}

func validatePackageFactWaveSources(
	retained PackageSourceSet,
	wave PackageSourceSet,
	limits packageResourceLimits,
) error {
	retainedFiles, retainedBytes := packageSourceUsage(retained)
	waveFiles, waveBytes := packageSourceUsageOutside(wave, retained)
	if retainedFiles + waveFiles > limits.maxSourceFiles {
		return fmt.Errorf(
			"package fact source set exceeds %d-file limit after retained roots",
			limits.maxSourceFiles,
		)
	}
	if waveBytes > limits.maxSourceBytes - retainedBytes {
		return fmt.Errorf(
			"package fact source set exceeds %d-byte limit after retained roots",
			limits.maxSourceBytes,
		)
	}
	return nil
}

func packageSourceUsage(sources PackageSourceSet) (int, int64) {
	bytes_ := int64(0)
	for _, file := range sources.files {
		bytes_ += file.ByteSize()
	}
	return len(sources.files), bytes_
}

// packageSourceUsageOutside counts the sources in sources that retained does
// not already hold, since the limits count each physical source once.
func packageSourceUsageOutside(sources, retained PackageSourceSet) (int, int64) {
	files := 0
	bytes_ := int64(0)
	for path, file := range sources.files {
		if _, held := retained.files[path]; held {
			continue
		}
		files++
		bytes_ += file.ByteSize()
	}
	return files, bytes_
}

func loadPackageFactRoots(
	ctx context.Context,
	options PackageLoadOptions,
	retainedSources PackageSourceSet,
	rootFiles map[string]string,
) (PackageLoadResult, PackageLoadOptions, error) {
	rootOptions := clonePackageLoadOptions(options)
	rootOptions.Requirement = rules.RequireTypes
	rootOptions.LoadDependencySyntax = false
	rootOptions.LoadEffectFacts = false
	rootOptions.LoadPurityFacts = false
	rootOptions.LoadNilabilityFacts = false
	rootOptions.compactDependencySource = false
	started := beginStatisticsMeasurement(statisticsFromContext(ctx))
	loaded, err := LoadPackages(ctx, rootOptions)
	if err != nil {
		return PackageLoadResult{}, PackageLoadOptions{}, fmt.Errorf(
			"reload package fact reporter roots: %w",
			err,
		)
	}
	statisticsFromContext(ctx).recordPackageLoad(started, loaded)
	retainedRoots := retainedSources
	if options.LoadDependencySyntax {
		// A native rule that needs dependency syntax made the first load keep
		// every dependency's sources too; the roots must still match.
		retainedRoots, err = packageSourceSubset(retainedSources, loaded.Sources, rootFiles)
		if err != nil {
			return PackageLoadResult{}, PackageLoadOptions{}, err
		}
	}
	if err := validateReloadedPackageFactSources(retainedRoots, loaded.Sources); err != nil {
		return PackageLoadResult{}, PackageLoadOptions{}, err
	}
	return loaded, rootOptions, nil
}

// packageSourceSubset returns the retained sources at the reloaded paths,
// failing when the retained set lacks one of them or when the reload lacks a
// first-load root file.
func packageSourceSubset(
	retained PackageSourceSet,
	reloaded PackageSourceSet,
	rootFiles map[string]string,
) (PackageSourceSet, error) {
	for path := range rootFiles {
		if _, found := reloaded.files[path]; !found {
			return PackageSourceSet{}, fmt.Errorf(
				"reloaded package fact roots lack source %q",
				path,
			)
		}
	}
	paths := reloaded.paths
	subset := PackageSourceSet{
		paths: slices.Clone(paths),
		files: make(map[string]*source.File, len(paths)),
	}
	for _, path := range paths {
		file, found := retained.files[path]
		if !found {
			return PackageSourceSet{}, fmt.Errorf(
				"reloaded package fact root source %q was not retained",
				path,
			)
		}
		subset.files[path] = file
	}
	return subset, nil
}

func validateReloadedPackageFactSources(
	retained PackageSourceSet,
	reloaded PackageSourceSet,
) error {
	if len(retained.paths) != len(reloaded.paths) {
		return fmt.Errorf(
			"reloaded package fact roots contain %d sources, want %d",
			len(reloaded.paths),
			len(retained.paths),
		)
	}
	for index, path := range retained.paths {
		if reloaded.paths[index] != path {
			return fmt.Errorf(
				"reloaded package fact root source %d is %q, want %q",
				index,
				reloaded.paths[index],
				path,
			)
		}
		retainedFile := retained.files[path]
		reloadedFile := reloaded.files[path]
		if retainedFile == nil ||
			reloadedFile == nil ||
			retainedFile.Digest() != reloadedFile.Digest() {
			return fmt.Errorf("reloaded package fact root source %q changed", path)
		}
	}
	return nil
}

// loadPackageFactWave loads one dependency wave from source, with the
// packages outside it read from export data.
func loadPackageFactWave(
	ctx context.Context,
	dependencyWave []string,
	retainedSources PackageSourceSet,
	loadOptions PackageLoadOptions,
) (PackageLoadResult, PackageLoadOptions, map[string]*packages.Package, error) {
	waveOptions, sourceLimits, err := packageFactWaveLoadOptions(loadOptions, retainedSources)
	if err != nil {
		return PackageLoadResult{}, PackageLoadOptions{}, nil, err
	}
	waveOptions.Patterns = dependencyWave
	waveOptions.Requirement = rules.RequireTypes
	waveOptions.Tests = false
	waveOptions.LoadDependencySyntax = false
	waveOptions.LoadEffectFacts = false
	waveOptions.LoadPurityFacts = false
	waveOptions.LoadNilabilityFacts = false
	waveOptions.compactDependencySource = false
	started := beginStatisticsMeasurement(statisticsFromContext(ctx))
	wave, err := LoadPackages(ctx, waveOptions)
	if limit := packageSourceLimitError(""); errors.As(err, &limit) {
		return PackageLoadResult{}, PackageLoadOptions{}, nil, fmt.Errorf(
			"load package fact wave after retained roots within %d-file/%d-byte source limits: %w",
			sourceLimits.maxSourceFiles,
			sourceLimits.maxSourceBytes,
			err,
		)
	}
	if err != nil {
		return PackageLoadResult{}, PackageLoadOptions{}, nil, fmt.Errorf(
			"load package fact wave after retained roots: %w",
			err,
		)
	}
	if err := validatePackageFactWaveSources(retainedSources, wave.Sources, sourceLimits);
		err != nil {
		return PackageLoadResult{}, PackageLoadOptions{}, nil, err
	}
	statisticsFromContext(ctx).recordPackageLoad(started, wave)
	byPath, err := packagesByTypePath(wave.Packages)
	if err != nil {
		return PackageLoadResult{}, PackageLoadOptions{}, nil, err
	}
	for _, path := range dependencyWave {
		if byPath[path] == nil {
			return PackageLoadResult{}, PackageLoadOptions{}, nil, fmt.Errorf(
				"package fact wave omitted %q",
				path,
			)
		}
	}
	return wave, waveOptions, byPath, nil
}

type retainedPackageFact struct {
	id string
	path string
	snapshots [][]byte
	cacheKey cache.Key
	cacheable bool
}

type retainedPackageFactStore struct {
	byID map[string]*retainedPackageFact
	byPath map[string][]*retainedPackageFact
}

func newRetainedPackageFactStore() *retainedPackageFactStore {
	return &retainedPackageFactStore{
		byID: make(map[string]*retainedPackageFact),
		byPath: make(map[string][]*retainedPackageFact),
	}
}

func (s *retainedPackageFactStore) put(entry *retainedPackageFact) error {
	if s == nil || entry == nil || entry.id == "" || entry.path == "" {
		return fmt.Errorf("retained package facts require an identified package")
	}
	if _, found := s.byID[entry.id]; found {
		return fmt.Errorf("retained package facts contain duplicate ID %q", entry.id)
	}
	s.byID[entry.id] = entry
	s.byPath[entry.path] = append(s.byPath[entry.path], entry)
	return nil
}

// remove drops the facts kept under id, if any.
func (s *retainedPackageFactStore) remove(id string) {
	entry := s.byID[id]
	if entry == nil {
		return
	}
	delete(s.byID, id)
	s.byPath[entry.path] = slices.DeleteFunc(
		s.byPath[entry.path],
		func(kept *retainedPackageFact) bool {
			return kept == entry
		},
	)
	if len(s.byPath[entry.path]) == 0 {
		delete(s.byPath, entry.path)
	}
}

func (s *retainedPackageFactStore) lookup(id, path string) (*retainedPackageFact, error) {
	if s == nil {
		return nil, nil
	}
	if id != "" {
		if entry := s.byID[id]; entry != nil {
			if path != "" && entry.path != path {
				return nil, fmt.Errorf(
					"package fact ID %q has path %q, want %q",
					id,
					entry.path,
					path,
				)
			}
			return entry, nil
		}
	}
	entries := s.byPath[path]
	if len(entries) == 0 {
		return nil, nil
	}
	if len(entries) == 1 {
		return entries[0], nil
	}
	for _, entry := range entries {
		if entry.id == path {
			return entry, nil
		}
	}
	return nil, fmt.Errorf(
		"package fact path %q is ambiguous across %d package IDs",
		path,
		len(entries),
	)
}

func packageFactSchedule(roots []*packages.Package) ([]string, []string, error) {
	rootPaths := make(map[string]struct{})
	rootIDsByPath := make(map[string][]string)
	nodes := make(map[string]map[string]struct{})
	var collect func(*types.Package)
	collect = func(pkg *types.Package) {
		if pkg == nil || pkg.Path() == "" || pkg.Path() == "C" {
			return
		}
		if _, collected := nodes[pkg.Path()]; collected {
			return
		}
		nodes[pkg.Path()] = make(map[string]struct{})
		for _, imported := range pkg.Imports() {
			if imported == nil || imported.Path() == "" || imported.Path() == "C" {
				continue
			}
			if imported.Path() != pkg.Path() {
				nodes[pkg.Path()][imported.Path()] = struct{}{}
			}
			collect(imported)
		}
	}
	for _, root := range roots {
		if root == nil || root.ID == "" || root.Types == nil || root.Types.Path() == "" {
			return nil, nil, fmt.Errorf(
				"package fact schedule contains an unidentified root",
			)
		}
		rootPaths[root.Types.Path()] = struct{}{}
		rootIDsByPath[root.Types.Path()] = append(rootIDsByPath[root.Types.Path()], root.ID)
		collect(root.Types)
	}
	state := make(map[string]uint8)
	order := make([]string, 0, len(nodes))
	var visit func(string) error
	visit = func(path string) error {
		switch state[path] {
		case 1:
			return fmt.Errorf("package fact graph contains an import cycle at %q", path)
		case 2:
			return nil
		}
		state[path] = 1
		imports := make([]string, 0, len(nodes[path]))
		for imported := range nodes[path] {
			imports = append(imports, imported)
		}
		sort.Strings(imports)
		for _, imported := range imports {
			if err := visit(imported); err != nil {
				return err
			}
		}
		state[path] = 2
		order = append(order, path)
		return nil
	}
	paths := make([]string, 0, len(nodes))
	for path := range nodes {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	for _, path := range paths {
		if err := visit(path); err != nil {
			return nil, nil, err
		}
	}
	dependencies := make([]string, 0, len(order))
	rootOrder := make([]string, 0, len(roots))
	for _, path := range order {
		if _, root := rootPaths[path]; !root {
			dependencies = append(dependencies, path)
			continue
		}
		ids := rootIDsByPath[path]
		sort.Strings(ids)
		rootOrder = append(rootOrder, ids...)
	}
	return dependencies, rootOrder, nil
}

func packagesByTypePath(packages_ []*packages.Package) (map[string]*packages.Package, error) {
	result := make(map[string]*packages.Package, len(packages_))
	for _, pkg := range packages_ {
		if pkg == nil || pkg.Types == nil || pkg.Types.Path() == "" {
			return nil, fmt.Errorf(
				"package fact wave contains an unidentified typed package",
			)
		}
		path := pkg.Types.Path()
		if _, duplicate := result[path]; duplicate {
			return nil, fmt.Errorf("package fact wave contains duplicate path %q", path)
		}
		result[path] = pkg
	}
	return result, nil
}

// packageCacheBaseMemo holds what one rule computes once for one load: the
// cache base key, which digests the export data of the load's whole graph,
// and the IDs of the load's packages by their types.
type packageCacheBaseMemo struct {
	done bool
	key cache.Key
	ok bool
	ids map[*types.Package]string
}

// packageIDs returns the IDs of every package in loaded that has types,
// keyed by those types, collecting them on first use.
func (m *packageCacheBaseMemo) packageIDs(loaded []*packages.Package) map[*types.Package]string {
	if m.ids == nil {
		m.ids = packageIDsByTypes(loaded)
	}
	return m.ids
}

func (m *packageCacheBaseMemo) get(
	r *packageAnalyzerRule,
	loaded PackageLoadResult,
	loadOptions PackageLoadOptions,
	plan *packageCachePlan,
) (cache.Key, bool) {
	if plan == nil {
		return cache.Key{}, false
	}
	if !m.done {
		m.key, m.ok = r.packageCacheBaseKey(loaded, loadOptions, plan)
		m.done = true
	}
	return m.key, m.ok
}

func (r *packageAnalyzerRule) runRetainedFactPackage(
	ctx context.Context,
	pkg *packages.Package,
	loaded PackageLoadResult,
	loadOptions PackageLoadOptions,
	cachePlan *packageCachePlan,
	owners map[string]string,
	severity rules.Severity,
	store *retainedPackageFactStore,
	factsOnly bool,
	base *packageCacheBaseMemo,
) ([]rules.Diagnostic, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// As go vet skips an analysis of a package with errors, an ill-typed
	// package yields no facts and no findings unless every step runs
	// despite errors; its load errors are reported on their own.
	if pkg.IllTyped {
		for _, step := range r.steps {
			if !step.original.RunDespiteErrors {
				return []rules.Diagnostic{}, nil
			}
		}
	}
	facts := newAnalyzerFactSet()
	if err := r.restoreImportedFactClosure(
		pkg,
		func() map[*types.Package]string {
			return base.packageIDs(loaded.Packages)
		},
		facts,
		store,
	);
		err != nil {
		return nil, err
	}
	files, err := packageSyntaxFiles(pkg, loaded.Sources)
	if err != nil {
		return nil, err
	}
	dependencyKeys, dependenciesCacheable, err := retainedDependencyCacheKeys(pkg, store)
	if err != nil {
		return nil, err
	}
	baseKey, baseCacheable := base.get(r, loaded, loadOptions, cachePlan)
	key, packageCacheable := r.packageCacheKey(
		pkg,
		cachePlan,
		loadOptions,
		baseKey,
		baseCacheable && dependenciesCacheable,
		dependencyKeys,
		factsOnly,
	)
	statistics := statisticsFromContext(ctx)
	invalidHit := false
	var produced []rules.Diagnostic
	if packageCacheable {
		encoded, found, err := cachePlan.options.Store.Get(ctx, key)
		if err != nil {
			return nil, fmt.Errorf("read package analyzer cache: %w", err)
		}
		if found {
			produced, err = r.restorePackageCacheEntry(
				pkg,
				loaded.Sources,
				owners,
				severity,
				facts,
				encoded,
			)
			if err == nil {
				statistics.recordCacheLookup(true, false)
			} else {
				invalidHit = true
				statistics.recordCacheLookup(false, true)
			}
		} else {
			statistics.recordCacheLookup(false, false)
		}
	}
	if produced == nil {
		produced, err = r.runPackage(
			ctx,
			pkg,
			files,
			loaded.Sources,
			owners,
			severity,
			facts,
			nil,
			factsOnly,
		)
		if err != nil {
			return nil, err
		}
		if packageCacheable {
			encoded, encodeErr := r.encodePackageCacheEntry(pkg, produced, facts)
			if encodeErr == nil {
				// An entry that failed to restore is replaced, or it
				// would miss on every run.
				write := cachePlan.options.Store.Put
				if invalidHit {
					write = cachePlan.options.Store.Replace
				}
				if err := write(ctx, key, encoded); err != nil {
					return nil, fmt.Errorf(
						"write package analyzer cache: %w",
						err,
					)
				}
				statistics.recordCacheWrite()
			}
		}
	}
	snapshots := make([][]byte, len(r.steps))
	for index, step := range r.steps {
		snapshot, err := facts.encodeImportablePackageFactSnapshot(step.original, pkg.Types)
		if err != nil {
			return nil, fmt.Errorf(
				"retain analyzer %q facts: %w",
				step.original.Name,
				err,
			)
		}
		snapshots[index] = snapshot
	}
	if err := store.put(
		&retainedPackageFact{
			id: pkg.ID,
			path: pkg.Types.Path(),
			snapshots: snapshots,
			cacheKey: key,
			cacheable: packageCacheable,
		},
	);
		err != nil {
		return nil, err
	}
	return produced, nil
}

func retainedDependencyCacheKeys(
	pkg *packages.Package,
	store *retainedPackageFactStore,
) (map[string]cache.Key, bool, error) {
	result := make(map[string]cache.Key)
	for _, imported := range pkg.Types.Imports() {
		entry, err := store.lookup(importedPackageID(pkg, imported.Path()), imported.Path())
		if err != nil {
			return nil, false, err
		}
		if entry == nil || !entry.cacheable {
			return result, false, nil
		}
		result[imported.Path()] = entry.cacheKey
	}
	return result, true, nil
}

// restoreImportedFactClosure attaches the retained facts of every package
// pkg imports, directly or not, to its types. An import is looked up by the
// ID of the loaded package whose types it is, so a package that has a test
// variant, such as a root's `p [p.test]` reached through another import,
// gets its own variant's facts rather than the non-test package's facts,
// which a lookup by path alone selects. packageIDs returns the IDs of the
// loaded packages by their types; it is called only where two variants
// share a path.
func (r *packageAnalyzerRule) restoreImportedFactClosure(
	pkg *packages.Package,
	packageIDs func() map[*types.Package]string,
	facts *analyzerFactSet,
	store *retainedPackageFactStore,
) error {
	visited := make(map[*types.Package]struct{})
	var restore func(*types.Package, string) error
	restore = func(current *types.Package, id string) error {
		if current == nil || current.Path() == "" {
			return nil
		}
		if _, found := visited[current]; found {
			return nil
		}
		visited[current] = struct{}{}
		if id == "" && len(store.byPath[current.Path()]) > 1 {
			id = packageIDs()[current]
		}
		imports := slices.Clone(current.Imports())
		sort.Slice(
			imports,
			func(left, right int) bool {
				return imports[left].Path() < imports[right].Path()
			},
		)
		for _, imported := range imports {
			if err := restore(imported, ""); err != nil {
				return err
			}
		}
		entry, err := store.lookup(id, current.Path())
		if err != nil {
			return err
		}
		wrapper := &packages.Package{ID: id, PkgPath: current.Path(), Types: current}
		for index, step := range r.steps {
			if entry == nil {
				if err := facts.beginObjectFacts(step.original, wrapper);
					err != nil {
					return err
				}
				continue
			}
			if index >= len(entry.snapshots) {
				return fmt.Errorf(
					"package fact snapshot plan for %q is incomplete",
					current.Path(),
				)
			}
			if err := facts.restoreImportablePackageFactSnapshot(
				step.original,
				wrapper,
				entry.snapshots[index],
			);
				err != nil {
				return fmt.Errorf(
					"restore imported facts for %q: %w",
					current.Path(),
					err,
				)
			}
		}
		return nil
	}
	imports := slices.Clone(pkg.Types.Imports())
	sort.Slice(
		imports,
		func(left, right int) bool {
			return imports[left].Path() < imports[right].Path()
		},
	)
	for _, imported := range imports {
		if err := restore(imported, importedPackageID(pkg, imported.Path())); err != nil {
			return err
		}
	}
	return nil
}

// packageIDsByTypes returns the ID of every package in the loaded graph that
// has types, keyed by those types.
func packageIDsByTypes(loaded []*packages.Package) map[*types.Package]string {
	ids := make(map[*types.Package]string)
	packages.Visit(
		loaded,
		nil,
		func(pkg *packages.Package) {
			if pkg.Types != nil && pkg.ID != "" {
				ids[pkg.Types] = pkg.ID
			}
		},
	)
	return ids
}

func importedPackageID(pkg *packages.Package, path string) string {
	if pkg != nil {
		if imported := pkg.Imports[path]; imported != nil {
			return imported.ID
		}
	}
	return ""
}
