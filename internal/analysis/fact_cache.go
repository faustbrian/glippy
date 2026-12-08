package analysis

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"

	"golang.org/x/tools/go/packages"

	"github.com/faustbrian/glippy/internal/cache"
	"github.com/faustbrian/glippy/internal/rules"
)

// dependencyFactCacheVersion versions the persisted dependency fact entry.
const dependencyFactCacheVersion = 1

// packageFactMetadata is what the dependency pass knows about each
// dependency before it loads any of them: the compiled source size that
// bounds a wave, and a digest of the package's sources and, through its
// imports' digests, of every source it depends on.
type packageFactMetadata struct {
	sizes map[string]int64
	sources map[string]cache.Digest
	// environment digests what every dependency's facts share: the go
	// command environment, the overlay, the build request and every
	// module's metadata, go.mod and go.sum.
	environment cache.Digest
}

const packageFactGraphLoadMode = packageFactMetadataLoadMode |
	packages.NeedDeps |
	packages.NeedModule

// loadPackageFactMetadata reads the dependency graph's file lists with one
// go list run and digests every compiled source once.
func loadPackageFactMetadata(
	ctx context.Context,
	dependencies []string,
	options PackageLoadOptions,
) (packageFactMetadata, error) {
	metadata := packageFactMetadata{
		sizes: make(map[string]int64, len(dependencies)),
		sources: make(map[string]cache.Digest, len(dependencies)),
	}
	if len(dependencies) == 0 {
		return metadata, nil
	}
	buildFlags, err := packageBuildFlags(options)
	if err != nil {
		return packageFactMetadata{}, err
	}
	started := beginStatisticsMeasurement(statisticsFromContext(ctx))
	loaded, err := packages.Load(
		&packages.Config{
			Context: ctx,
			Mode: packageFactGraphLoadMode,
			Dir: options.Dir,
			Env: packageLoadEnvironment(options),
			BuildFlags: buildFlags,
			Tests: false,
			Overlay: cloneOverlay(options.Overlay),
		},
		dependencies...,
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
	var visit func(*packages.Package) (cache.Digest, bool, error)
	visiting := make(map[*packages.Package]bool)
	digests := make(map[*packages.Package]cache.Digest)
	broken := make(map[*packages.Package]bool)
	visit = func(pkg *packages.Package) (cache.Digest, bool, error) {
		if digest, done := digests[pkg]; done {
			return digest, !broken[pkg], nil
		}
		if visiting[pkg] {
			return cache.Digest{}, false, fmt.Errorf("package fact metadata has an import cycle at %q", pkg.ID)
		}
		visiting[pkg] = true
		// A package with load errors, or one that imports such a package,
		// is never cached: its sources do not describe what was analyzed.
		healthy := len(pkg.Errors) == 0
		var encoded []byte
		encoded = appendDigestField(encoded, pkg.ID)
		encoded = appendDigestField(encoded, pkg.PkgPath)
		encoded = appendDigestField(encoded, pkg.Name)
		var size int64
		for _, path := range pkg.CompiledGoFiles {
			contents, found := options.Overlay[path]
			if !found {
				contents, err = os.ReadFile(path)
				if err != nil {
					return cache.Digest{}, false, fmt.Errorf("read package fact source: %w", err)
				}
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
		for _, path := range imports {
			digest, cacheable, err := visit(pkg.Imports[path])
			if err != nil {
				return cache.Digest{}, false, err
			}
			healthy = healthy && cacheable
			encoded = appendDigestField(encoded, path)
			encoded = append(encoded, digest[:]...)
		}
		digest := cache.DigestOf(encoded)
		digests[pkg] = digest
		broken[pkg] = !healthy
		visiting[pkg] = false
		metadata.sizes[pkg.PkgPath] = size
		if healthy {
			metadata.sources[pkg.PkgPath] = digest
		}
		return digest, healthy, nil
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
	for pkg := range digests {
		graph = append(graph, pkg)
	}
	metadata.environment, err = packageFactEnvironmentDigest(options, graph)
	if err != nil {
		return packageFactMetadata{}, err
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

// restoreDependencyFacts puts a cached dependency's facts into the store
// without loading the package. Any problem with the entry is a miss.
func (r *packageAnalyzerRule) restoreDependencyFacts(
	ctx context.Context,
	plan *packageCachePlan,
	key cache.Key,
	path string,
	store *retainedPackageFactStore,
) (restored bool, invalid bool, err error) {
	encoded, found, err := plan.options.Store.Get(ctx, key)
	if err != nil {
		return false, false, fmt.Errorf("read dependency fact cache: %w", err)
	}
	if !found {
		statisticsFromContext(ctx).recordCacheLookup(false, false)
		return false, false, nil
	}
	var entry dependencyFactCacheEntry
	if json.Unmarshal(encoded, &entry) != nil ||
		entry.Version != dependencyFactCacheVersion ||
		entry.RuleID != r.metadata.ID ||
		entry.PackagePath != path ||
		entry.PackageID == "" ||
		len(entry.Snapshots) != len(r.steps) {
		statisticsFromContext(ctx).recordCacheLookup(false, true)
		return false, true, nil
	}
	for index, step := range r.steps {
		snapshot, err := decodePackageFactSnapshot(entry.Snapshots[index])
		if err != nil || snapshot.Analyzer != step.original.Name || snapshot.PackagePath != path {
			statisticsFromContext(ctx).recordCacheLookup(false, true)
			return false, true, nil
		}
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
		return false, false, err
	}
	statisticsFromContext(ctx).recordCacheLookup(true, false)
	return true, false, nil
}

// restoreCachedDependencyFacts looks up every admitted dependency's facts
// before any wave loads and returns, in plan order, the dependencies that
// some analyzer still has to compute.
func restoreCachedDependencyFacts(
	ctx context.Context,
	runs []packageFactRun,
	union []string,
	metadata packageFactMetadata,
	cachePlan *packageCachePlan,
	loadOptions PackageLoadOptions,
) ([]string, error) {
	pending := make(map[string]struct{}, len(union))
	for index := range runs {
		run := &runs[index]
		run.restored = make(map[string]struct{})
		run.cacheKeys = make(map[string]cache.Key)
		run.invalidKeys = make(map[cache.Key]struct{})
		started := beginStatisticsMeasurement(statisticsFromContext(ctx))
		for _, path := range union {
			if _, admitted := run.dependencies[path]; !admitted {
				continue
			}
			sources, cacheable := metadata.sources[path]
			if cachePlan == nil || !cacheable {
				pending[path] = struct{}{}
				continue
			}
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
			restored, invalid, err := run.analyzer.rule.restoreDependencyFacts(
				ctx,
				cachePlan,
				key,
				path,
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
			if invalid {
				run.invalidKeys[key] = struct{}{}
			}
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

// storeDependencyFacts persists the facts the pass just computed for one
// dependency and marks them cacheable under key for importers' keys.
func (r *packageAnalyzerRule) storeDependencyFacts(
	ctx context.Context,
	plan *packageCachePlan,
	key cache.Key,
	path string,
	store *retainedPackageFactStore,
	replacesInvalid bool,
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
		// The store keeps the first entry under a key, so an entry that
		// failed validation stays a miss rather than becoming an error.
		if replacesInvalid && errors.Is(err, cache.ErrConflict) {
			return nil
		}
		return fmt.Errorf("write dependency fact cache: %w", err)
	}
	statisticsFromContext(ctx).recordCacheWrite()
	return nil
}
