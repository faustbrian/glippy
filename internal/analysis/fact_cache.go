package analysis

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"time"

	goanalysis "golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/packages"

	"github.com/faustbrian/glippy/internal/cache"
	"github.com/faustbrian/glippy/internal/rules"
)

// dependencyFactCacheVersion versions the persisted dependency fact entry.
const dependencyFactCacheVersion = 1

// packageFactMetadata is what the dependency pass knows about each
// dependency before it loads any of them: the compiled source size that
// bounds a wave and, when the cache is on, a digest of the package's sources
// and, through its imports' digests, of every source it depends on.
type packageFactSourceStamp struct {
	path string
	size int64
	modified time.Time
	missing bool
}

type packageFactMetadata struct {
	sizes map[string]int64
	sources map[string]cache.Digest
	imports map[string][]string
	ids map[string]string
	// stamps records, for each package, its source files' and directory's
	// size and modification time, and moduleStamps the module files',
	// taken before they were read, so a computed dependency is cached only
	// when nothing it was keyed from changed before it was analyzed.
	stamps map[string][]packageFactSourceStamp
	moduleStamps []packageFactSourceStamp
	// environment digests what every dependency's facts share: the go
	// command environment, the overlay, the build request and every
	// module's metadata, go.mod and go.sum. cacheable is false when that
	// identity cannot be built, which turns the dependency fact cache off.
	environment cache.Digest
	cacheable bool
}

const packageFactGraphLoadMode = packageFactMetadataLoadMode |
	packages.NeedDeps |
	packages.NeedModule

// loadPackageFactMetadata reads the dependency file lists with one go list
// run. Without a cache it only sizes the dependencies; with one it also
// lists the requested patterns, so module identity sees the main module,
// and digests every compiled source in the graph once.
func loadPackageFactMetadata(
	ctx context.Context,
	dependencies []string,
	options PackageLoadOptions,
	cachePlan *packageCachePlan,
) (packageFactMetadata, error) {
	metadata := packageFactMetadata{
		sizes: make(map[string]int64, len(dependencies)),
		sources: make(map[string]cache.Digest),
		imports: make(map[string][]string),
		ids: make(map[string]string),
		stamps: make(map[string][]packageFactSourceStamp),
	}
	if len(dependencies) == 0 {
		return metadata, nil
	}
	buildFlags, err := packageBuildFlags(options)
	if err != nil {
		return packageFactMetadata{}, err
	}
	mode := packageFactMetadataLoadMode
	patterns := dependencies
	if cachePlan != nil {
		mode = packageFactGraphLoadMode
		patterns = append(slices.Clone(dependencies), options.Patterns...)
	}
	listed := time.Now()
	started := beginStatisticsMeasurement(statisticsFromContext(ctx))
	loaded, err := packages.Load(
		&packages.Config{
			Context: ctx,
			Mode: mode,
			Dir: options.Dir,
			Env: packageLoadEnvironment(options),
			BuildFlags: buildFlags,
			Tests: false,
			Overlay: cloneOverlay(options.Overlay),
		},
		patterns...,
	)
	if contextErr := ctx.Err(); contextErr != nil {
		return packageFactMetadata{}, contextErr
	}
	if err != nil {
		return packageFactMetadata{}, fmt.Errorf("load package fact wave metadata: %w", err)
	}
	statisticsFromContext(ctx).recordPackageLoad(
		started,
		PackageLoadResult{Requirement: rules.RequireTypes, Packages: loaded},
	)
	if cachePlan == nil {
		for _, pkg := range loaded {
			if pkg == nil {
				continue
			}
			for _, path := range pkg.CompiledGoFiles {
				if contents, found := options.Overlay[path]; found {
					metadata.sizes[pkg.PkgPath] += int64(len(contents))
					continue
				}
				info, err := os.Stat(path)
				if err != nil {
					return packageFactMetadata{}, fmt.Errorf("size package fact source: %w", err)
				}
				metadata.sizes[pkg.PkgPath] += info.Size()
			}
		}
		return metadata, nil
	}
	digests := make(map[*packages.Package]cache.Digest)
	healthy := make(map[*packages.Package]bool)
	visiting := make(map[*packages.Package]bool)
	var visit func(*packages.Package) (cache.Digest, bool, error)
	visit = func(pkg *packages.Package) (cache.Digest, bool, error) {
		if digest, done := digests[pkg]; done {
			return digest, healthy[pkg], nil
		}
		if visiting[pkg] {
			return cache.Digest{}, false, fmt.Errorf("package fact metadata has an import cycle at %q", pkg.ID)
		}
		visiting[pkg] = true
		// A package with load errors or an unreadable source, or one that
		// imports such a package, is never cached: its sources do not
		// describe what was analyzed.
		ok := len(pkg.Errors) == 0
		// The directory's stamp changes when a file is added or removed;
		// the other listed files can change which files are compiled.
		// A stamp too close to the go list run cannot show a change made
		// during it, so such a package is not keyed this run.
		var stampPaths []string
		if len(pkg.GoFiles) > 0 {
			stampPaths = append(stampPaths, filepath.Dir(pkg.GoFiles[0]))
		}
		stampPaths = append(stampPaths, pkg.GoFiles...)
		stampPaths = append(stampPaths, pkg.IgnoredFiles...)
		stampPaths = append(stampPaths, pkg.OtherFiles...)
		for _, path := range stampPaths {
			stamp, err := stampPackageFactSource(path)
			if err != nil || racyPackageFactStamp(stamp, listed) {
				ok = false
			}
			metadata.stamps[pkg.PkgPath] = append(metadata.stamps[pkg.PkgPath], stamp)
		}
		var encoded []byte
		encoded = appendDigestField(encoded, pkg.ID)
		encoded = appendDigestField(encoded, pkg.PkgPath)
		encoded = appendDigestField(encoded, pkg.Name)
		var size int64
		for _, path := range pkg.CompiledGoFiles {
			contents, found := options.Overlay[path]
			if !found {
				stamp, statErr := stampPackageFactSource(path)
				var readErr error
				contents, readErr = os.ReadFile(path)
				if statErr != nil || readErr != nil || racyPackageFactStamp(stamp, listed) {
					ok = false
					continue
				}
				metadata.stamps[pkg.PkgPath] = append(metadata.stamps[pkg.PkgPath], stamp)
			}
			size += int64(len(contents))
			digest := cache.DigestOf(contents)
			encoded = appendDigestField(encoded, path)
			encoded = append(encoded, digest[:]...)
		}
		imports := make([]string, 0, len(pkg.Imports))
		for path := range pkg.Imports {
			imports = append(imports, path)
		}
		sort.Strings(imports)
		importPaths := make([]string, 0, len(imports))
		for _, path := range imports {
			imported := pkg.Imports[path]
			digest, importOK, err := visit(imported)
			if err != nil {
				return cache.Digest{}, false, err
			}
			ok = ok && importOK
			importPaths = append(importPaths, imported.PkgPath)
			encoded = appendDigestField(encoded, path)
			encoded = append(encoded, digest[:]...)
		}
		digest := cache.DigestOf(encoded)
		digests[pkg] = digest
		visiting[pkg] = false
		metadata.sizes[pkg.PkgPath] = size
		metadata.imports[pkg.PkgPath] = importPaths
		metadata.ids[pkg.PkgPath] = pkg.ID
		healthy[pkg] = ok
		if ok {
			metadata.sources[pkg.PkgPath] = digest
		}
		return digest, ok, nil
	}
	for _, pkg := range loaded {
		if pkg == nil {
			continue
		}
		if _, _, err := visit(pkg); err != nil {
			return packageFactMetadata{}, err
		}
	}
	graph := make([]*packages.Package, 0, len(digests))
	modules := make(map[string]struct{})
	for pkg := range digests {
		graph = append(graph, pkg)
		for module := pkg.Module; module != nil; module = module.Replace {
			if module.GoMod != "" {
				directory := filepath.Dir(module.GoMod)
				modules[module.GoMod] = struct{}{}
				modules[filepath.Join(directory, "go.sum")] = struct{}{}
				if module.Main {
					modules[filepath.Join(directory, "vendor", "modules.txt")] = struct{}{}
				}
			}
		}
	}
	if workspace := environmentValue(packageLoadEnvironment(options), "GOWORK"); workspace != "" &&
		workspace != "off" {
		modules[workspace] = struct{}{}
		modules[workspace + ".sum"] = struct{}{}
	}
	// Taken before the environment digest reads the module files; a file
	// that does not exist is stamped missing and must stay missing.
	for path := range modules {
		stamp, err := stampPackageFactSource(path)
		if err != nil {
			stamp = packageFactSourceStamp{path: path, missing: true}
		}
		if racyPackageFactStamp(stamp, listed) {
			return metadata, nil
		}
		metadata.moduleStamps = append(metadata.moduleStamps, stamp)
	}
	environment, err := packageFactEnvironmentDigest(options, graph)
	if err == nil {
		metadata.environment = environment
		metadata.cacheable = true
	}
	return metadata, nil
}

func packageFactEnvironmentDigest(
	options PackageLoadOptions,
	graph []*packages.Package,
) (cache.Digest, error) {
	components := make(map[packageCacheComponentKey]cache.Component)
	add := func(component cache.Component) error {
		key := packageCacheComponentKey{kind: component.Kind, identity: component.Identity}
		if previous, found := components[key]; found && previous.Digest != component.Digest {
			return fmt.Errorf(
				"package fact cache component %s %q has conflicting digests",
				component.Kind,
				component.Identity,
			)
		}
		components[key] = component
		return nil
	}
	request, err := digestPackageCacheJSON(
		struct {
			Dir string
			Requirement string
			LoadDependencySyntax bool
			LoadEffectFacts bool
			BuildTags []string
			ModuleMode ModuleMode
			AllowNetwork bool
		}{
			Dir: options.Dir,
			Requirement: options.Requirement.String(),
			LoadDependencySyntax: options.LoadDependencySyntax,
			LoadEffectFacts: options.LoadEffectFacts,
			BuildTags: sortedStrings(options.BuildTags),
			ModuleMode: options.ModuleMode,
			AllowNetwork: options.AllowNetwork,
		},
	)
	if err != nil {
		return cache.Digest{}, err
	}
	if err := add(
		cache.Component{Kind: cache.ComponentBuildSelection, Identity: "request", Digest: request},
	);
		err != nil {
		return cache.Digest{}, err
	}
	if err := addPackageEnvironmentComponent(add, options); err != nil {
		return cache.Digest{}, err
	}
	if err := addPackageOverlayComponents(add, options.Overlay); err != nil {
		return cache.Digest{}, err
	}
	if err := addPackageModuleComponents(add, options, graph); err != nil {
		return cache.Digest{}, err
	}
	ordered := make([]cache.Component, 0, len(components))
	for _, component := range components {
		ordered = append(ordered, component)
	}
	sort.Slice(
		ordered,
		func(i, j int) bool {
			if ordered[i].Kind != ordered[j].Kind {
				return ordered[i].Kind < ordered[j].Kind
			}
			return ordered[i].Identity < ordered[j].Identity
		},
	)
	var encoded []byte
	for _, component := range ordered {
		encoded = appendDigestField(encoded, string(component.Kind))
		encoded = appendDigestField(encoded, component.Identity)
		encoded = append(encoded, component.Digest[:]...)
	}
	return cache.DigestOf(encoded), nil
}

func stampPackageFactSource(path string) (packageFactSourceStamp, error) {
	info, err := os.Stat(path)
	if err != nil {
		return packageFactSourceStamp{}, err
	}
	return packageFactSourceStamp{path: path, size: info.Size(), modified: info.ModTime()}, nil
}

// packageFactStampGrace covers file systems whose modification times are
// as coarse as two seconds.
const packageFactStampGrace = 2 * time.Second

// racyPackageFactStamp reports whether a file was modified so close to the
// go list run that a later change might keep the same stamp.
func racyPackageFactStamp(stamp packageFactSourceStamp, listed time.Time) bool {
	return !stamp.missing && !stamp.modified.Before(listed.Add(-packageFactStampGrace))
}

// packageFactSourcesUnchanged reports whether every stamped file still has
// its recorded size and modification time.
func packageFactSourcesUnchanged(stamps []packageFactSourceStamp) bool {
	for _, stamp := range stamps {
		current, err := stampPackageFactSource(stamp.path)
		if stamp.missing {
			if !errors.Is(err, os.ErrNotExist) {
				return false
			}
			continue
		}
		if err != nil || current.size != stamp.size || !current.modified.Equal(stamp.modified) {
			return false
		}
	}
	return true
}

func appendDigestField(encoded []byte, value string) []byte {
	encoded = fmt.Appendf(encoded, "%d:", len(value))
	return append(encoded, value...)
}

// dependencyFactCacheKey identifies one rule's facts for one dependency.
// The source digest covers the package and everything it imports, and the
// plan binds the tool, configuration, rules and build target.
func (r *packageAnalyzerRule) dependencyFactCacheKey(
	plan *packageCachePlan,
	loadOptions PackageLoadOptions,
	path string,
	sources cache.Digest,
	environment cache.Digest,
) (cache.Key, error) {
	return cache.BuildKey(
		cache.KeyInput{
			Namespace: "typed-analyzer-dependency-facts-v1:" +
				r.metadata.ID +
				":" +
				r.dependencyFactFilterIdentity(),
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
			Components: []cache.Component{
				{Kind: cache.ComponentSource, Identity: path, Digest: sources},
				{Kind: cache.ComponentEnvironment, Identity: "go/packages", Digest: environment},
			},
		},
	)
}

type dependencyFactCacheEntry struct {
	Version int `json:"version"`
	RuleID string `json:"ruleID"`
	PackageID string `json:"packageID"`
	PackagePath string `json:"packagePath"`
	Snapshots [][]byte `json:"snapshots"`
}

// canonicalDependencyFactSnapshot checks a cached snapshot as far as is
// possible without the package's types, so that an entry an importer would
// reject is a miss instead, and re-encodes its fact values in this process.
// Gob numbers types in the order a process first uses them, so another
// process may have written the same facts as different bytes.
func canonicalDependencyFactSnapshot(
	analyzer *goanalysis.Analyzer,
	path string,
	encoded []byte,
) ([]byte, error) {
	snapshot, err := decodePackageFactSnapshot(encoded)
	if err != nil {
		return nil, err
	}
	if snapshot.Analyzer != analyzer.Name || snapshot.PackagePath != path {
		return nil, fmt.Errorf("dependency fact snapshot identity is stale")
	}
	if err := validateFactSnapshotOrder(snapshot); err != nil {
		return nil, err
	}
	typesByIdentity, err := declaredFactTypeIdentities(analyzer)
	if err != nil {
		return nil, err
	}
	canonical := func(identity factTypeIdentity, value []byte) ([]byte, error) {
		type_, found := typesByIdentity[identity]
		if !found {
			return nil, fmt.Errorf("fact snapshot contains undeclared type %s", identity)
		}
		fact := reflect.New(type_.Elem()).Interface().(goanalysis.Fact)
		if err := decodeFact(value, fact); err != nil {
			return nil, fmt.Errorf("decode persisted fact %s: %w", type_, err)
		}
		return encodeFact(fact)
	}
	for index := range snapshot.PackageFacts {
		persisted := &snapshot.PackageFacts[index]
		if persisted.Value, err = canonical(persisted.Type, persisted.Value); err != nil {
			return nil, err
		}
	}
	for index := range snapshot.ObjectFacts {
		persisted := &snapshot.ObjectFacts[index]
		if persisted.Object.PackagePath != path {
			return nil, fmt.Errorf("fact snapshot object belongs to another package")
		}
		if persisted.Value, err = canonical(persisted.Type, persisted.Value); err != nil {
			return nil, err
		}
	}
	result, err := json.Marshal(snapshot)
	if err != nil {
		return nil, fmt.Errorf("encode dependency fact snapshot: %w", err)
	}
	return result, nil
}

// restoreDependencyFacts puts a cached dependency's facts into the store
// without loading the package. Any problem with the entry is a miss.
func (r *packageAnalyzerRule) restoreDependencyFacts(
	ctx context.Context,
	plan *packageCachePlan,
	key cache.Key,
	path string,
	metadataID string,
	store *retainedPackageFactStore,
) (bool, error) {
	encoded, found, err := plan.options.Store.Get(ctx, key)
	if err != nil {
		return false, fmt.Errorf("read dependency fact cache: %w", err)
	}
	if !found {
		statisticsFromContext(ctx).recordCacheLookup(false, false)
		return false, nil
	}
	var entry dependencyFactCacheEntry
	if json.Unmarshal(encoded, &entry) != nil ||
		entry.Version != dependencyFactCacheVersion ||
		entry.RuleID != r.metadata.ID ||
		entry.PackagePath != path ||
		entry.PackageID != metadataID ||
		len(entry.Snapshots) != len(r.steps) {
		statisticsFromContext(ctx).recordCacheLookup(false, true)
		return false, nil
	}
	for index, step := range r.steps {
		canonical, err := canonicalDependencyFactSnapshot(step.original, path, entry.Snapshots[index])
		if err != nil {
			statisticsFromContext(ctx).recordCacheLookup(false, true)
			return false, nil
		}
		entry.Snapshots[index] = canonical
	}
	if err := store.put(
		&retainedPackageFact{
			id: entry.PackageID,
			path: path,
			snapshots: entry.Snapshots,
			cacheKey: key,
			cacheable: true,
		},
	);
		err != nil {
		return false, err
	}
	statisticsFromContext(ctx).recordCacheLookup(true, false)
	return true, nil
}

// restoreCachedDependencyFacts looks up every admitted dependency's facts
// before any wave loads and returns, in plan order, the dependencies that
// some analyzer still has to compute.
//
// Only a complete dependency is restored or stored: one whose every import
// has its facts in the store by the time the dependency runs, from an
// earlier complete dependency or from an empty entry for a package the
// analyzer's filter rules out. A dependency whose import is a root, or is
// missing from the schedule or ordered after it, runs with that import's
// facts missing, so its facts depend on this run's schedule and not only
// on the sources its key covers.
//
// A restored dependency is never loaded, so the per-wave source limits,
// which bound what one wave holds in memory, do not count it.
func restoreCachedDependencyFacts(
	ctx context.Context,
	plan packageFactPlan,
	runs []packageFactRun,
	union []string,
	metadata packageFactMetadata,
	cachePlan *packageCachePlan,
	loadOptions PackageLoadOptions,
) ([]string, error) {
	scheduled := make(map[string]struct{}, len(plan.dependencies))
	for _, path := range plan.dependencies {
		scheduled[path] = struct{}{}
	}
	pending := make(map[string]struct{}, len(union))
	for index := range runs {
		run := &runs[index]
		run.restored = make(map[string]struct{})
		run.cacheKeys = make(map[string]cache.Key)
		started := beginStatisticsMeasurement(statisticsFromContext(ctx))
		completeness := &packageFactCompleteness{
			imports: metadata.imports,
			admitted: run.dependencies,
			scheduled: scheduled,
			complete: make(map[string]bool),
			filteredEpoch: -1,
		}
		for _, path := range union {
			if _, admitted := run.dependencies[path]; !admitted {
				continue
			}
			sources, digested := metadata.sources[path]
			if cachePlan == nil ||
				!metadata.cacheable ||
				!digested ||
				!completeness.importsComplete(path) {
				pending[path] = struct{}{}
				continue
			}
			completeness.markComplete(path)
			key, err := run.analyzer.rule.dependencyFactCacheKey(
				cachePlan,
				loadOptions,
				path,
				sources,
				metadata.environment,
			)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", run.analyzer.metadata.ID, err)
			}
			restored, err := run.analyzer.rule.restoreDependencyFacts(
				ctx,
				cachePlan,
				key,
				path,
				metadata.ids[path],
				run.store,
			)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", run.analyzer.metadata.ID, err)
			}
			if restored {
				run.restored[path] = struct{}{}
				continue
			}
			run.cacheKeys[path] = key
			pending[path] = struct{}{}
		}
		addStatisticsMetric(&run.cost, finishStatisticsMeasurement(started))
	}
	ordered := make([]string, 0, len(pending))
	for _, path := range union {
		if _, found := pending[path]; found {
			ordered = append(ordered, path)
		}
	}
	return ordered, nil
}

// packageFactCompleteness decides, in schedule order, which dependencies
// will have complete facts in the store when an importer runs: an admitted
// dependency once it ran with complete imports, and a scheduled dependency
// the filter ruled out, which holds an empty entry, when its own imports
// are complete, because importers still see its imports' facts through it.
// cgo's pseudo-package C has no facts.
type packageFactCompleteness struct {
	imports map[string][]string
	admitted map[string]struct{}
	scheduled map[string]struct{}
	complete map[string]bool
	// filtered memoizes ruled-out dependencies for the current epoch; a
	// result can only change when another dependency becomes complete.
	filtered map[string]bool
	epoch int
	filteredEpoch int
}

func (c *packageFactCompleteness) markComplete(path string) {
	c.complete[path] = true
	c.epoch++
}

func (c *packageFactCompleteness) importsComplete(path string) bool {
	for _, imported := range c.imports[path] {
		if !c.available(imported) {
			return false
		}
	}
	return true
}

func (c *packageFactCompleteness) available(path string) bool {
	if path == "C" {
		return true
	}
	if _, found := c.admitted[path]; found {
		return c.complete[path]
	}
	if _, found := c.scheduled[path]; !found {
		return false
	}
	if c.filteredEpoch != c.epoch {
		c.filtered = make(map[string]bool)
		c.filteredEpoch = c.epoch
	}
	if result, done := c.filtered[path]; done {
		return result
	}
	c.filtered[path] = false
	result := c.importsComplete(path)
	c.filtered[path] = result
	return result
}

// closureUnchanged reports whether the module files, the package's sources
// and directory, and those of everything it imports still match the stamps
// taken before they were digested. memo holds this wave's answers.
func (m packageFactMetadata) closureUnchanged(path string, memo map[string]bool) bool {
	modules, checked := memo[""]
	if !checked {
		modules = packageFactSourcesUnchanged(m.moduleStamps)
		memo[""] = modules
	}
	if !modules {
		return false
	}
	var check func(string) bool
	check = func(path string) bool {
		if result, done := memo[path]; done {
			return result
		}
		memo[path] = false
		result := packageFactSourcesUnchanged(m.stamps[path])
		for _, imported := range m.imports[path] {
			if result && imported != "C" {
				result = check(imported)
			}
		}
		memo[path] = result
		return result
	}
	return check(path)
}

// storeDependencyFacts persists the facts the pass just computed for one
// dependency and marks them cacheable under key for importers' keys.
func (r *packageAnalyzerRule) storeDependencyFacts(
	ctx context.Context,
	plan *packageCachePlan,
	key cache.Key,
	path string,
	store *retainedPackageFactStore,
) error {
	entries := store.byPath[path]
	if len(entries) != 1 {
		return fmt.Errorf("dependency %q has %d retained fact entries", path, len(entries))
	}
	retained := entries[0]
	encoded, err := json.Marshal(
		dependencyFactCacheEntry{
			Version: dependencyFactCacheVersion,
			RuleID: r.metadata.ID,
			PackageID: retained.id,
			PackagePath: path,
			Snapshots: retained.snapshots,
		},
	)
	if err != nil {
		return fmt.Errorf("encode dependency fact cache entry: %w", err)
	}
	retained.cacheKey = key
	retained.cacheable = true
	if len(encoded) > cache.MaxEntrySize {
		return nil
	}
	if err := plan.options.Store.Put(ctx, key, encoded); err != nil {
		// The store keeps the first entry under a key. Another process may
		// have written the same facts first, with gob numbering their
		// types differently, so a conflict leaves that entry in place.
		if errors.Is(err, cache.ErrConflict) {
			return nil
		}
		return fmt.Errorf("write dependency fact cache: %w", err)
	}
	statisticsFromContext(ctx).recordCacheWrite()
	return nil
}
