package analysis

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"time"

	"golang.org/x/tools/go/packages"

	"github.com/faustbrian/glippy/internal/cache"
	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/source"
)

const packageFactMetadataLoadMode = packages.NeedName |
	packages.NeedFiles |
	packages.NeedCompiledGoFiles |
	packages.NeedImports |
	packages.NeedForTest |
	packages.NeedModule

func (r *packageAnalyzerRule) prepareDependencyFactCandidates(
	ctx context.Context,
	graph map[string]*packages.Package,
	memo *dependencyFilterMemo,
	dependencies []string,
	retainedSources PackageSourceSet,
	options PackageLoadOptions,
	cachePlan *packageCachePlan,
	store *retainedPackageFactStore,
) ([]string, error) {
	if r == nil || r.dependencyFactFilter == nil || len(dependencies) == 0 {
		return slices.Clone(dependencies), nil
	}
	started := beginStatisticsMeasurement(statisticsFromContext(ctx))
	loaded := make([]*packages.Package, 0, len(dependencies))
	byPath := make(map[string]*packages.Package, len(dependencies))
	for _, path := range dependencies {
		if pkg := graph[path]; pkg != nil {
			loaded = append(loaded, pkg)
			byPath[path] = pkg
		}
	}
	limits, err := resolvePackageResourceLimits(options)
	if err != nil {
		return nil, err
	}
	statisticPaths := make([]string, 0)
	candidates := make([]string, 0, len(dependencies))
	for _, path := range dependencies {
		pkg := byPath[path]
		if pkg == nil {
			return nil, fmt.Errorf("package fact candidate metadata omitted %q", path)
		}
		files, components, mayExport, err := r.inspectDependencyFactCandidate(
			pkg,
			retainedSources,
			PackageSourceSet{},
			options,
			limits,
			memo,
		)
		if err != nil {
			return nil, err
		}
		statisticPaths = append(statisticPaths, files...)
		if mayExport || len(pkg.Errors) > 0 {
			candidates = append(candidates, path)
			continue
		}
		if err := r.retainEmptyDependencyFacts(pkg, components, options, cachePlan, store);
			err != nil {
			return nil, err
		}
	}
	sort.Strings(statisticPaths)
	statisticPaths = slices.Compact(statisticPaths)
	statisticsFromContext(
		ctx,
	).recordPackageLoad(
		started,
		PackageLoadResult{
			Requirement: rules.RequireTypes,
			Packages: loaded,
			Sources: PackageSourceSet{paths: statisticPaths},
		},
	)
	return candidates, nil
}

// dependencyFilterMemo lets the dependency fact filter's answer for a
// package be kept in the cache under what identifies its sources, so a later
// run neither reads unchanged sources nor runs the filter on them again.
type dependencyFilterMemo struct {
	ctx context.Context
	plan *packageCachePlan
	locations goSourceLocations
	listed time.Time
}

// inspectDependencyFactCandidate asks the dependency fact filter whether a
// package may export facts. A path that known already holds, such as a root's
// digest-checked source, is read from there; any other path, such as a cgo
// output, comes from the overlay or disk. With a memo, a source the go
// command keeps unchanged is identified by its size, time or name, and is
// read only when the filter must run.
func (r *packageAnalyzerRule) inspectDependencyFactCandidate(
	pkg *packages.Package,
	retainedSources PackageSourceSet,
	known PackageSourceSet,
	options PackageLoadOptions,
	limits packageResourceLimits,
	memo *dependencyFilterMemo,
) ([]string, []cache.Component, bool, error) {
	paths := slices.Clone(pkg.CompiledGoFiles)
	sort.Strings(paths)
	paths = slices.Compact(paths)
	retainedFiles, retainedBytes := packageSourceUsage(retainedSources)
	// A candidate source the retained set already holds is counted there.
	added := 0
	for _, path := range paths {
		if _, held := retainedSources.files[filepath.Clean(path)]; !held {
			added++
		}
	}
	if retainedFiles + added > limits.maxSourceFiles {
		return nil, nil, false, fmt.Errorf(
			"package fact candidate source set exceeds %d-file limit after retained roots",
			limits.maxSourceFiles,
		)
	}
	components := make([]cache.Component, 0, len(paths) + 1)
	sources := make([]AnalyzerDependencyFactSource, 0, len(paths))
	components = append(
		components,
		cache.Component{
			Kind: cache.ComponentBuildSelection,
			Identity: "dependency-fact-filter",
			Digest: cache.DigestOf([]byte(r.dependencyFactFilter.Identity)),
		},
	)
	totalBytes := retainedBytes
	var deferred []int
	var stamps []packageFactSourceStamp
	// deferredSizes holds the stated size of each deferred source.
	var deferredSizes []int64
	for _, path := range paths {
		path = filepath.Clean(path)
		if !filepath.IsAbs(path) || path == "" {
			return nil, nil, false, fmt.Errorf(
				"package fact candidate %q has invalid source path %q",
				pkg.PkgPath,
				path,
			)
		}
		input, found := options.Overlay[path]
		file, retained := known.files[path]
		var size int64
		var digest cache.Digest
		switch {
		case retained:
			input = slices.Clone(file.Bytes())
		case found:
			input = slices.Clone(input)
		case memo != nil &&
			(memo.locations.immutable(path) || memo.locations.generated(path)):
			stamp, err := stampPackageFactSource(path)
			if err != nil {
				return nil, nil, false, fmt.Errorf(
					"stat package fact candidate source %q: %w",
					path,
					err,
				)
			}
			size = stamp.size
			identity := path
			// A build-cache output is named after its contents, and the go
			// command refreshes its time when it reuses it, so it is not
			// stamped.
			if memo.locations.immutable(path) {
				stamps = append(stamps, stamp)
				identity = fmt.Sprintf(
					"%s:%d:%d",
					path,
					stamp.size,
					stamp.modified.UnixNano(),
				)
			}
			digest = cache.DigestOf([]byte(identity))
			deferred = append(deferred, len(sources))
			deferredSizes = append(deferredSizes, stamp.size)
		default:
			var err error
			input, err = os.ReadFile(path)
			if err != nil {
				return nil, nil, false, fmt.Errorf(
					"read package fact candidate source %q: %w",
					path,
					err,
				)
			}
		}
		if input != nil || retained || found {
			size = int64(len(input))
			digest = cache.DigestOf(input)
		}
		if err := source.ValidateSize(size); err != nil {
			return nil, nil, false, fmt.Errorf(
				"package fact candidate source %q: %w",
				path,
				err,
			)
		}
		if _, held := retainedSources.files[path]; !held {
			totalBytes += size
		}
		if totalBytes > limits.maxSourceBytes {
			return nil, nil, false, fmt.Errorf(
				"package fact candidate source set exceeds %d-byte limit after retained roots",
				limits.maxSourceBytes,
			)
		}
		sources = append(sources, AnalyzerDependencyFactSource{Path: path, Bytes: input})
		components = append(
			components,
			cache.Component{
				Kind: cache.ComponentSource,
				Identity: path,
				Digest: digest,
			},
		)
	}
	var key cache.Key
	// unusable reports a stored answer of the wrong shape, which the
	// computed answer replaces.
	unusable := false
	if memo != nil && memo.plan != nil {
		var err error
		key, err = cache.BuildKey(
			cache.KeyInput{
				Namespace: "dependency-fact-filter-v1:" + r.metadata.ID,
				ToolVersion: memo.plan.options.ToolVersion,
				BuildGoVersion: memo.plan.options.BuildGoVersion,
				SourceGoVersion: memo.plan.options.SourceGoVersion,
				Configuration: memo.plan.options.Configuration,
				BuildTags: slices.Clone(options.BuildTags),
				GOOS: options.GOOS,
				GOARCH: options.GOARCH,
				CGOEnabled: memo.plan.options.CGOEnabled,
				FormatterMode: memo.plan.options.FormatterMode,
				Components: components,
			},
		)
		if err != nil {
			return nil, nil, false, fmt.Errorf(
				"build dependency fact filter key: %w",
				err,
			)
		}
		answer, hit, err := memo.plan.options.Store.Get(memo.ctx, key)
		if err != nil {
			return nil, nil, false, fmt.Errorf(
				"read dependency fact filter cache: %w",
				err,
			)
		}
		if hit && len(answer) == 1 {
			return paths, components, answer[0] == 1, nil
		}
		unusable = hit
	}
	for index, source := range deferred {
		input, err := os.ReadFile(sources[source].Path)
		if err != nil {
			return nil, nil, false, fmt.Errorf(
				"read package fact candidate source %q: %w",
				sources[source].Path,
				err,
			)
		}
		// A file read at another size than it was stated at changed in
		// between; its answer is not stored under the earlier stat.
		if int64(len(input)) != deferredSizes[index] {
			memo = nil
		}
		sources[source].Bytes = input
	}
	mayExport, err := callDependencyFactFilter(r.dependencyFactFilter, sources)
	if err != nil {
		return nil, nil, false, err
	}
	// An answer is stored only when no source it was keyed by changed
	// during the run or so close to its listing that a change could keep
	// the same stamp.
	if memo != nil &&
		memo.plan != nil &&
		packageFactSourcesUnchanged(stamps) &&
		!slices.ContainsFunc(
			stamps,
			func(stamp packageFactSourceStamp) bool {
				return racyPackageFactStamp(stamp, memo.listed)
			},
		) {
		answer := []byte{0}
		if mayExport {
			answer[0] = 1
		}
		write := memo.plan.options.Store.Put
		if unusable {
			write = memo.plan.options.Store.Replace
		}
		err := write(memo.ctx, key, answer)
		if errors.Is(err, cache.ErrConflict) {
			return nil, nil, false, fmt.Errorf(
				"dependency fact filter %q answered differently for unchanged sources of %q",
				r.dependencyFactFilter.Identity,
				pkg.PkgPath,
			)
		}
		if err != nil {
			return nil, nil, false, fmt.Errorf(
				"write dependency fact filter cache: %w",
				err,
			)
		}
	}
	return paths, components, mayExport, nil
}

func callDependencyFactFilter(
	filter *AnalyzerDependencyFactFilter,
	sources []AnalyzerDependencyFactSource,
) (result bool, err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			err = fmt.Errorf(
				"dependency fact filter %q panicked: %v",
				filter.Identity,
				recovered,
			)
		}
	}()
	return filter.PackageMayExport(sources)
}

func (r *packageAnalyzerRule) retainEmptyDependencyFacts(
	pkg *packages.Package,
	components []cache.Component,
	options PackageLoadOptions,
	cachePlan *packageCachePlan,
	store *retainedPackageFactStore,
) error {
	snapshots := make([][]byte, len(r.steps))
	for index, step := range r.steps {
		snapshot, err := encodeEmptyPackageFactSnapshot(step.original, pkg.PkgPath)
		if err != nil {
			return fmt.Errorf(
				"retain empty analyzer %q facts: %w",
				step.original.Name,
				err,
			)
		}
		snapshots[index] = snapshot
	}
	key, cacheable, err := r.emptyDependencyFactKey(pkg, components, options, cachePlan)
	if err != nil {
		return err
	}
	return store.put(
		&retainedPackageFact{
			id: pkg.ID,
			path: pkg.PkgPath,
			snapshots: snapshots,
			cacheKey: key,
			cacheable: cacheable,
		},
	)
}

func (r *packageAnalyzerRule) emptyDependencyFactKey(
	pkg *packages.Package,
	components []cache.Component,
	options PackageLoadOptions,
	plan *packageCachePlan,
) (cache.Key, bool, error) {
	if plan == nil {
		return cache.Key{}, false, nil
	}
	components = append(
		slices.Clone(components),
		cache.Component{
			Kind: cache.ComponentBuildSelection,
			Identity: "package",
			Digest: cache.DigestOf([]byte(pkg.ID + "\x00" + pkg.PkgPath)),
		},
	)
	key, err := cache.BuildKey(
		cache.KeyInput{
			Namespace: "typed-analyzer-empty-facts-v1:" + r.metadata.ID,
			ToolVersion: plan.options.ToolVersion,
			BuildGoVersion: plan.options.BuildGoVersion,
			SourceGoVersion: plan.options.SourceGoVersion,
			Configuration: plan.options.Configuration,
			Rules: slices.Clone(plan.rules),
			BuildTags: slices.Clone(options.BuildTags),
			GOOS: options.GOOS,
			GOARCH: options.GOARCH,
			CGOEnabled: plan.options.CGOEnabled,
			FormatterMode: plan.options.FormatterMode,
			Components: components,
		},
	)
	if err != nil {
		return cache.Key{}, false, fmt.Errorf("build empty dependency fact key: %w", err)
	}
	return key, true, nil
}
