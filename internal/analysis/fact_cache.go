package analysis

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"

	goanalysis "golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/packages"

	"github.com/faustbrian/glippy/internal/cache"
	"github.com/faustbrian/glippy/internal/rules"
)

// dependencyFactCacheVersion versions the persisted dependency fact entry.
const dependencyFactCacheVersion = 1

// packageFactSourceStamp is one file's size and modification time.
type packageFactSourceStamp struct {
	path string
	size int64
	modified time.Time
	missing bool
}

// packageFactMetadata is what the dependency pass knows about each
// dependency before it loads any of them: its imports, the compiled source
// size that bounds a wave and, when the cache is on, a digest of the
// package's sources and, through its imports' digests, of every source it
// depends on.
type packageFactMetadata struct {
	// packages holds the listed graph by import path, which the
	// dependency fact filters read instead of listing it again.
	packages map[string]*packages.Package
	locations goSourceLocations
	// listed is when the metadata's go list run started.
	listed time.Time
	sizes map[string]int64
	sources map[string]cache.Digest
	imports map[string][]string
	ids map[string]string
	// stamps records each package's listed files' and directory's size and
	// modification time, and moduleStamps those of the module, workspace and
	// vendor files the digests read; an edit after go list started is too recent,
	// so a computed dependency is cached only when nothing it was keyed from
	// changed before it was analyzed.
	stamps map[string][]packageFactSourceStamp
	moduleStamps []packageFactSourceStamp
	// environment digests what every dependency's facts share: the go
	// command environment, the build request, the workspace and vendor
	// files, and the overlay entries no package's source digest covers.
	// Each package's own module, main or not, is part of its source digest.
	// cacheable is false when that identity cannot be built, which turns
	// the dependency fact cache off.
	environment cache.Digest
	cacheable bool
}

const packageFactGraphLoadMode = packageFactMetadataLoadMode |
	packages.NeedDeps |
	packages.NeedModule

// loadPackageFactMetadata reads the dependency graph with one go list run:
// every package's imports, which complete the schedule, and its compiled
// source size. With a cache it also lists the requested patterns, so module
// identity sees the main module, and digests every compiled source once.
func loadPackageFactMetadata(
	ctx context.Context,
	dependencies []string,
	options PackageLoadOptions,
	cachePlan *packageCachePlan,
) (packageFactMetadata, error) {
	metadata := packageFactMetadata{
		packages: make(map[string]*packages.Package),
		sizes: make(map[string]int64, len(dependencies)),
		sources: make(map[string]cache.Digest),
		imports: make(map[string][]string),
		ids: make(map[string]string),
		stamps: make(map[string][]packageFactSourceStamp),
	}
	if len(dependencies) == 0 {
		// Nothing reads the key listing then; it is released as on reuse.
		if cachePlan != nil {
			cachePlan.listing = nil
		}
		return metadata, nil
	}
	buildFlags, err := packageBuildFlags(options)
	if err != nil {
		return packageFactMetadata{}, err
	}
	mode := packageFactGraphLoadMode
	patterns := dependencies
	if cachePlan != nil {
		patterns = append(slices.Clone(dependencies), options.Patterns...)
	}
	// The whole-run cache's key listing of the same load already holds this
	// graph, so a run with one does not list it again.
	listed, loaded, reused := cachePlan.reusableListing(options, dependencies)
	if !reused {
		listed = time.Now()
		started := beginStatisticsMeasurement(statisticsFromContext(ctx))
		loaded, err = packages.Load(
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
			return packageFactMetadata{}, fmt.Errorf(
				"load package fact wave metadata: %w",
				err,
			)
		}
		statisticsFromContext(
			ctx,
		).recordPackageLoad(
			started,
			PackageLoadResult{Requirement: rules.RequireTypes, Packages: loaded},
		)
	}
	if cachePlan == nil {
		var sizeErr error
		packages.Visit(
			loaded,
			nil,
			func(pkg *packages.Package) {
				metadata.packages[pkg.PkgPath] = pkg
				metadata.imports[pkg.PkgPath] = packageFactImportPaths(pkg)
				for _, path := range pkg.CompiledGoFiles {
					stamp, err := stampPackageFactSource(path)
					if contents, found := options.Overlay[path]; found {
						stamp, err = packageFactSourceStamp{
							size: int64(len(contents)),
						}, nil
					}
					if err != nil && sizeErr == nil {
						sizeErr = fmt.Errorf(
							"size package fact source: %w",
							err,
						)
					}
					metadata.sizes[pkg.PkgPath] += stamp.size
				}
			},
		)
		return metadata, sizeErr
	}
	// A package's own module, with its go.mod and go.sum, is part of its
	// source digest rather than of the digest every key shares, so a run
	// whose graph holds other modules, or fewer main modules of a
	// workspace, still meets the same keys. go/packages decodes a module
	// once per package, so modules are memoized by what identifies them.
	type moduleDigestResult struct {
		digest cache.Digest
		err error
	}
	moduleDigests := make(map[string]moduleDigestResult)
	var moduleFiles []string
	moduleDigest := func(module *packages.Module) (cache.Digest, error) {
		if module == nil {
			return cache.Digest{}, nil
		}
		identity := fmt.Sprint(
			module.Path,
			"@",
			module.Version,
			"|",
			module.GoMod,
			"|",
			module.Main,
		)
		for replace := module.Replace; replace != nil; replace = replace.Replace {
			identity += fmt.Sprint(
				"=>",
				replace.Path,
				"@",
				replace.Version,
				"|",
				replace.GoMod,
			)
		}
		if result, found := moduleDigests[identity]; found {
			return result.digest, result.err
		}
		var encoded []byte
		err := addPackageModuleComponent(
			func(component cache.Component) error {
				encoded = appendDigestField(encoded, component.Identity)
				encoded = append(encoded, component.Digest[:]...)
				if filepath.IsAbs(component.Identity) {
					moduleFiles = append(moduleFiles, component.Identity)
				}
				return nil
			},
			module,
			make(map[string]struct{}),
		)
		moduleDigests[identity] = moduleDigestResult{cache.DigestOf(encoded), err}
		return cache.DigestOf(encoded), err
	}
	locations, err := readGoSourceLocations(ctx, options)
	if contextErr := ctx.Err(); contextErr != nil {
		return packageFactMetadata{}, contextErr
	}
	if err != nil {
		return packageFactMetadata{}, fmt.Errorf("read go source locations: %w", err)
	}
	metadata.locations = locations
	metadata.listed = listed
	digests := make(map[*packages.Package]cache.Digest)
	healthy := make(map[*packages.Package]bool)
	visiting := make(map[*packages.Package]bool)
	var visit func(*packages.Package) (cache.Digest, bool, error)
	visit = func(pkg *packages.Package) (cache.Digest, bool, error) {
		if digest, done := digests[pkg]; done {
			return digest, healthy[pkg], nil
		}
		if visiting[pkg] {
			return cache.Digest{}, false, fmt.Errorf(
				"package fact metadata has an import cycle at %q",
				pkg.ID,
			)
		}
		visiting[pkg] = true
		metadata.packages[pkg.PkgPath] = pkg
		// A package with load errors or an unreadable source, or one that
		// imports such a package, is never cached: its sources do not
		// describe what was analyzed.
		ok := len(pkg.Errors) == 0
		// The directory's stamp changes when a file is added or removed, and
		// the other listed files can change which files are compiled. A
		// stamp too recent to show a change made during this run unkeys it.
		stampPaths := slices.Concat(pkg.GoFiles, pkg.IgnoredFiles, pkg.OtherFiles)
		if len(pkg.GoFiles) > 0 {
			stampPaths = append(stampPaths, filepath.Dir(pkg.GoFiles[0]))
		}
		for _, path := range stampPaths {
			stamp, err := stampPackageFactSource(path)
			if err != nil || racyPackageFactStamp(stamp, listed) {
				ok = false
			}
			metadata.stamps[pkg.PkgPath] = append(metadata.stamps[pkg.PkgPath], stamp)
		}
		module, err := moduleDigest(pkg.Module)
		if err != nil {
			ok = false
		}
		var encoded []byte
		encoded = appendDigestField(encoded, pkg.ID)
		encoded = appendDigestField(encoded, pkg.PkgPath)
		encoded = appendDigestField(encoded, pkg.Name)
		encoded = append(encoded, module[:]...)
		var size int64
		for _, path := range pkg.CompiledGoFiles {
			contents, found := options.Overlay[path]
			// Files the go command keeps unchanged are identified without
			// reading them, as the whole-run cache does.
			if !found && (locations.immutable(path) || locations.generated(path)) {
				stamp, err := stampPackageFactSource(path)
				if err != nil {
					ok = false
					continue
				}
				size += stamp.size
				encoded = appendDigestField(encoded, path)
				if locations.immutable(path) {
					encoded = fmt.Appendf(
						encoded,
						"%d:%d",
						stamp.size,
						stamp.modified.UnixNano(),
					)
				}
				continue
			}
			if !found {
				stamp, statErr := stampPackageFactSource(path)
				var readErr error
				contents, readErr = os.ReadFile(path)
				if statErr != nil ||
					readErr != nil ||
					racyPackageFactStamp(stamp, listed) {
					// Still sized, so the package does not overfill a wave.
					size += max(int64(len(contents)), stamp.size)
					ok = false
					continue
				}
				metadata.stamps[pkg.PkgPath] = append(
					metadata.stamps[pkg.PkgPath],
					stamp,
				)
			}
			size += int64(len(contents))
			digest := cache.DigestOf(contents)
			encoded = appendDigestField(encoded, path)
			encoded = append(encoded, digest[:]...)
		}
		importPaths := make([]string, 0, len(pkg.Imports))
		for _, path := range slices.Sorted(maps.Keys(pkg.Imports)) {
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
	compiled := make(map[string]struct{})
	for pkg := range digests {
		if pkg.Module == nil || pkg.Module.Main {
			graph = append(graph, pkg)
		}
		for _, path := range pkg.CompiledGoFiles {
			compiled[path] = struct{}{}
		}
	}
	environment, files, err := packageFactEnvironmentDigest(options, graph, compiled)
	if err != nil {
		return metadata, nil
	}
	files = append(files, moduleFiles...)
	// A go.work that appears in a searched directory would change the
	// module graph, so each searched path below the one found is stamped.
	if goWork := environmentValue(packageLoadEnvironment(options), "GOWORK");
		goWork == "" || goWork == "auto" {
		for current := options.Dir; ; current = filepath.Dir(current) {
			candidate := filepath.Join(current, "go.work")
			if slices.Contains(files, candidate) || filepath.Dir(current) == current {
				break
			}
			files = append(files, candidate)
		}
	}
	// Stamp the module, workspace and vendor files the digest read. One
	// changed after the go list run started is too recent, which turns the
	// cache off; a file that does not exist must stay missing.
	for _, path := range files {
		stamp, err := stampPackageFactSource(path)
		if err != nil {
			stamp = packageFactSourceStamp{path: path, missing: true}
		}
		if racyPackageFactStamp(stamp, listed) {
			return metadata, nil
		}
		metadata.moduleStamps = append(metadata.moduleStamps, stamp)
	}
	metadata.environment = environment
	metadata.cacheable = true
	return metadata, nil
}

// packageFactEnvironmentDigest digests what every dependency's facts share
// and returns the workspace and vendor files it read. It holds only inputs
// of the whole process: the build request, the environment, the workspace
// and vendor selection, and the overlay entries no package's source digest
// covers. The main modules and the overlaid compiled files of listed
// packages reach a key through the source digests of the packages they
// belong to, so editing a root or narrowing the patterns keeps the keys of
// the dependencies that did not change.
func packageFactEnvironmentDigest(
	options PackageLoadOptions,
	graph []*packages.Package,
	compiled map[string]struct{},
) (cache.Digest, []string, error) {
	// The directory only selects the workspace and main modules, which the
	// workspace components and the source digests cover, unless GOFLAGS
	// holds a flag whose relative path resolves against it.
	dir := ""
	if environmentValue(packageLoadEnvironment(options), "GOFLAGS") != "" {
		dir = options.Dir
	}
	// A test file never builds into a dependency, which the listing loads
	// without tests.
	overlay := make(map[string][]byte, len(options.Overlay))
	for path, contents := range options.Overlay {
		if _, found := compiled[path]; !found && !strings.HasSuffix(path, "_test.go") {
			overlay[path] = contents
		}
	}
	return packageEnvironmentDigest(options, dir, overlay, graph, false)
}

// packageRunEnvironmentDigest digests what a whole run's result shares
// beyond its packages' sources: the request with its directory, the
// environment, every overlay entry, and the main modules, workspace and
// vendor manifest. It returns the module, workspace and vendor files it
// read.
func packageRunEnvironmentDigest(
	options PackageLoadOptions,
	graph []*packages.Package,
) (cache.Digest, []string, error) {
	return packageEnvironmentDigest(options, options.Dir, options.Overlay, graph, true)
}

func packageEnvironmentDigest(
	options PackageLoadOptions,
	dir string,
	overlay map[string][]byte,
	graph []*packages.Package,
	modules bool,
) (cache.Digest, []string, error) {
	components := make(map[string]cache.Component)
	var files []string
	add := func(component cache.Component) error {
		components[string(component.Kind) + "\x00" + component.Identity] = component
		if (component.Kind == cache.ComponentModule ||
			component.Kind == cache.ComponentWorkspace) &&
			filepath.IsAbs(component.Identity) {
			files = append(files, component.Identity)
		}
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
			Dir: dir,
			Requirement: options.Requirement.String(),
			LoadDependencySyntax: options.LoadDependencySyntax,
			LoadEffectFacts: options.LoadEffectFacts,
			BuildTags: sortedStrings(options.BuildTags),
			ModuleMode: options.ModuleMode,
			AllowNetwork: options.AllowNetwork,
		},
	)
	if err != nil {
		return cache.Digest{}, nil, err
	}
	if err := add(
		cache.Component{
			Kind: cache.ComponentBuildSelection,
			Identity: "request",
			Digest: request,
		},
	);
		err != nil {
		return cache.Digest{}, nil, err
	}
	if err := addPackageEnvironmentComponent(add, options); err != nil {
		return cache.Digest{}, nil, err
	}
	if err := addPackageOverlayComponents(add, overlay); err != nil {
		return cache.Digest{}, nil, err
	}
	addModules := addPackageWorkspaceComponents
	if modules {
		addModules = addPackageModuleComponents
	}
	if err := addModules(add, options, graph); err != nil {
		return cache.Digest{}, nil, err
	}
	var encoded []byte
	for _, name := range slices.Sorted(maps.Keys(components)) {
		encoded = appendDigestField(encoded, name)
		digest := components[name].Digest
		encoded = append(encoded, digest[:]...)
	}
	return cache.DigestOf(encoded), files, nil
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
		if err != nil ||
			current.size != stamp.size ||
			!current.modified.Equal(stamp.modified) {
			return false
		}
	}
	return true
}

// packageFactImportPaths returns the package paths a package imports, in
// import-path order.
func packageFactImportPaths(pkg *packages.Package) []string {
	paths := make([]string, 0, len(pkg.Imports))
	for _, path := range slices.Sorted(maps.Keys(pkg.Imports)) {
		paths = append(paths, pkg.Imports[path].PkgPath)
	}
	return paths
}

// expandPackageFactSchedule adds to the dependency schedule every package
// the go list graph shows a scheduled dependency importing, in dependency
// order. Export data lists only the packages its types mention, so a
// schedule read from it alone misses imports whose facts still flow on.
// A root that a dependency imports, as when a root's external test imports
// a helper that imports the root, runs as a dependency first, as go vet
// analyzes it before its importers; its root run comes later and replaces
// those facts with its own.
func expandPackageFactSchedule(plan packageFactPlan, metadata packageFactMetadata) []string {
	order := make([]string, 0, len(plan.dependencies))
	state := make(map[string]bool)
	var visit func(string)
	visit = func(path string) {
		if path == "C" {
			return
		}
		if _, seen := state[path]; seen {
			return
		}
		state[path] = false
		for _, imported := range metadata.imports[path] {
			visit(imported)
		}
		state[path] = true
		order = append(order, path)
	}
	for _, path := range plan.dependencies {
		visit(path)
	}
	return order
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
				{
					Kind: cache.ComponentEnvironment,
					Identity: "go/packages",
					Digest: environment,
				},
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

// canonicalDependencyFactSnapshot checks a cached snapshot without types, so
// an entry an importer would reject is a miss, and re-encodes its facts here:
// gob numbers types in each process's first-use order.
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
			return nil, fmt.Errorf(
				"fact snapshot contains undeclared type %s",
				identity,
			)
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
			err = fmt.Errorf("fact snapshot object belongs to another package")
		} else {
			persisted.Value, err = canonical(persisted.Type, persisted.Value)
		}
		if err != nil {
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
		canonical, err := canonicalDependencyFactSnapshot(
			step.original,
			path,
			entry.Snapshots[index],
		)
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
// some analyzer still has to compute. Only a complete dependency, as
// packageFactCompleteness defines it, is restored or stored: an incomplete
// one runs with an import's facts missing, so its facts depend on this run's
// schedule and not only on the sources its key covers. A dependency restored
// for every analyzer is not loaded, so per-wave source limits do not count it.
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
			completeness.complete[path] = true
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
	filtered map[string]bool
}

func (c *packageFactCompleteness) importsComplete(path string) bool {
	c.filtered = make(map[string]bool)
	return c.allAvailable(path)
}

func (c *packageFactCompleteness) allAvailable(path string) bool {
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
	if result, done := c.filtered[path]; done {
		return result
	}
	c.filtered[path] = false
	result := c.allAvailable(path)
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
		if !errors.Is(err, cache.ErrConflict) {
			return fmt.Errorf("write dependency fact cache: %w", err)
		}
		// The store keeps the first entry under a key. Equal facts written
		// by another process stay; different facts mean the key misses an
		// input. An entry that no longer decodes is replaced, or it would
		// miss on every run.
		existing, found, getErr := plan.options.Store.Get(ctx, key)
		if getErr != nil {
			return fmt.Errorf("write dependency fact cache: %w", getErr)
		}
		replace := func() error {
			if err := plan.options.Store.Replace(ctx, key, encoded); err != nil {
				return fmt.Errorf("write dependency fact cache: %w", err)
			}
			statisticsFromContext(ctx).recordCacheWrite()
			return nil
		}
		var entry dependencyFactCacheEntry
		if !found {
			return nil
		}
		if json.Unmarshal(existing, &entry) != nil ||
			entry.Version != dependencyFactCacheVersion ||
			entry.RuleID != r.metadata.ID ||
			entry.PackagePath != path ||
			entry.PackageID != retained.id ||
			len(entry.Snapshots) != len(r.steps) {
			return replace()
		}
		for index, step := range r.steps {
			canonical, canonicalErr := canonicalDependencyFactSnapshot(
				step.original,
				path,
				entry.Snapshots[index],
			)
			if canonicalErr != nil {
				return replace()
			}
			if !bytes.Equal(canonical, retained.snapshots[index]) {
				return fmt.Errorf(
					"dependency %q facts differ from the cached entry: %w",
					path,
					err,
				)
			}
		}
		return nil
	}
	statisticsFromContext(ctx).recordCacheWrite()
	return nil
}
