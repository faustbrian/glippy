package analysis

import (
	"os"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"time"

	"golang.org/x/tools/go/packages"

	"github.com/faustbrian/glippy/internal/cache"
	"github.com/faustbrian/glippy/internal/policy/analyzers/packagelayout"
	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/source"
)

// packageRunCacheVersion versions the persisted whole-run entry.
const packageRunCacheVersion = 1

// packageRunCore is what a run's analysis produces before each file's
// suppressions, file policy and syntax rules are applied: the diagnostics of
// every typed tier and analyzer by file, and what the result assembly needs
// to know about the load.
type packageRunCore struct {
	files []*source.File
	byPath map[string][]rules.Diagnostic
	abstentions []packageAbstention
	packageIDsByPath map[string]string
	importNames map[string]map[string]string
	dotImports map[string]map[string][]string
	moduleFilePaths []string
	// effectLayers identifies the packages the effect layers loaded, which
	// the roots' direct imports choose; facts come only from those.
	effectLayers cache.Digest
	// directoryReads holds, by package ID and rule, the directory listings
	// each package's findings rest on.
	directoryReads map[string]map[string]map[string]cache.Digest
}

// packageRunEmbeds keeps what a package's embed patterns left out when the
// key was built, to check again before storing.
type packageRunEmbeds struct {
	pkg *packages.Package
	exclusions []rules.EmbedExclusion
}

// packageRunCache keys a whole run before anything is loaded or
// type-checked: one go list run over the requested patterns gives every
// package's compiled sources and imports, and the key digests them all, so
// a run whose sources, environment and configuration are unchanged restores
// its analysis without loading.
type packageRunCache struct {
	plan *packageCachePlan
	key cache.Key
	stamps []packageFactSourceStamp
	embeds []packageRunEmbeds
	roots packageRootIndex
	// effectLayers identifies, from the listing, the local packages that
	// are not roots and that a full load reaches through the roots' local
	// imports, which the effect layers load. It keys the roots' results.
	effectLayers cache.Digest
	// effectPrefixes are the local module paths the whole run's effect
	// layers follow, which a load of only some roots follows too.
	effectPrefixes []string
}

type packageRunCacheEntry struct {
	Version int `json:"version"`
	Sources []packageRunCacheSource `json:"sources"`
	Problems []PackageSourceProblem `json:"problems"`
	Files []string `json:"files"`
	LoadDiagnostics []PackageDiagnostic `json:"loadDiagnostics"`
	RootPackagePaths []string `json:"rootPackagePaths"`
	DependencyPackagePaths []string `json:"dependencyPackagePaths"`
	PackageIDsByPath map[string]string `json:"packageIDsByPath"`
	ImportNames map[string]map[string]string `json:"importNames"`
	DotImports map[string]map[string][]string `json:"dotImports"`
	ModuleFilePaths []string `json:"moduleFilePaths"`
	Abstentions []packageAbstention `json:"abstentions"`
	Diagnostics []persistedDiagnostic `json:"diagnostics"`
	DirectoryReads map[string]map[string]cache.Digest `json:"directoryReads"`
	EffectLayers cache.Digest `json:"effectLayers"`
}

type packageRunCacheSource struct {
	Path string `json:"path"`
	Digest source.Digest `json:"digest"`
}

// preparePackageRunCache lists the run's package graph and builds its key.
// It returns nil when the run cannot be keyed, which leaves the run
// uncached; a file modified too recently to trust its stamp is one reason.
func preparePackageRunCache(
	ctx context.Context,
	plan *packageCachePlan,
	options PackageLoadOptions,
	ruleIdentity cache.Digest,
	needsBuild bool,
) (*packageRunCache, error) {
	if plan == nil || !plan.options.WholeRun || len(options.Patterns) == 0 {
		return nil, nil
	}
	buildFlags, err := packageBuildFlags(options)
	if err != nil {
		return nil, err
	}
	listed := time.Now()
	started := beginStatisticsMeasurement(statisticsFromContext(ctx))
	loaded, err := packages.Load(
		&packages.Config{
			Context: ctx,
			Mode: packageFactGraphLoadMode |
				packages.NeedForTest |
				packages.NeedEmbedPatterns |
				packages.NeedEmbedFiles,
			Dir: options.Dir,
			Env: packageLoadEnvironment(options),
			BuildFlags: buildFlags,
			Tests: options.Tests,
			Overlay: cloneOverlay(options.Overlay),
		},
		options.Patterns...,
	)
	if contextErr := ctx.Err(); contextErr != nil {
		return nil, contextErr
	}
	if err != nil {
		// The package load reports this failure in its usual form.
		return nil, nil
	}
	statisticsFromContext(
		ctx,
	).recordPackageLoad(
		started,
		PackageLoadResult{Requirement: rules.RequireTypes, Packages: loaded},
	)
	run := &packageRunCache{plan: plan}
	var encoded []byte
	var graph []*packages.Package
	keyable := true
	locations, err := readGoSourceLocations(ctx, options)
	if err != nil {
		return nil, nil
	}
	immutable, generated := locations.immutable, locations.generated
	// A cache program names its outputs itself, so the listing cannot tell
	// which sources the go command generated.
	if len(locations.roots) == 4 && locations.roots[3] != "" {
		run.roots.unmeasured = true
	}
	stamp := func(path string, required bool) (packageFactSourceStamp, bool) {
		current, err := stampPackageFactSource(path)
		if err != nil {
			if required {
				return current, false
			}
			current = packageFactSourceStamp{path: path, missing: true}
		}
		if racyPackageFactStamp(current, listed) {
			return current, false
		}
		run.stamps = append(run.stamps, current)
		return current, true
	}
	packages.Visit(
		loaded,
		nil,
		func(pkg *packages.Package) {
			graph = append(graph, pkg)
			start := len(encoded)
			defer func() {
				run.roots.record(pkg, encoded[start:])
			}()
			encoded = appendDigestField(encoded, pkg.ID)
			encoded = appendDigestField(encoded, pkg.Name)
			for _, path := range slices.Sorted(maps.Keys(pkg.Imports)) {
				encoded = appendDigestField(
					encoded,
					path + "=" + pkg.Imports[path].ID,
				)
			}
			for _, list := range [][]string{pkg.EmbedPatterns, pkg.EmbedFiles} {
				encoded = appendDigestField(
					encoded,
					strings.Join(sortedStrings(list), "\x00"),
				)
			}
			for _, problem := range pkg.Errors {
				encoded = appendDigestField(encoded, problem.Error())
			}
			if needsBuild {
				build, err := packageBuild(pkg)
				if err != nil {
					keyable = false
					return
				}
				digest, err := digestPackageCacheJSON(build)
				if err != nil {
					keyable = false
					return
				}
				encoded = append(encoded, digest[:]...)
				if len(pkg.EmbedPatterns) > 0 {
					run.embeds = append(
						run.embeds,
						packageRunEmbeds{
							pkg: &packages.Package{
								ID: pkg.ID,
								GoFiles: pkg.GoFiles,
								CompiledGoFiles: pkg.CompiledGoFiles,
								EmbedPatterns: pkg.EmbedPatterns,
							},
							exclusions: build.EmbedExclusions,
						},
					)
				}
			}
			paths := slices.Concat(
				pkg.GoFiles,
				pkg.IgnoredFiles,
				pkg.OtherFiles,
				pkg.EmbedFiles,
			)
			for _, path := range pkg.CompiledGoFiles {
				if !slices.Contains(pkg.GoFiles, path) {
					paths = append(paths, path)
				}
			}
			if len(pkg.GoFiles) > 0 && !generated(pkg.GoFiles[0]) {
				if _, ok := stamp(filepath.Dir(pkg.GoFiles[0]), true); !ok {
					keyable = false
				}
			}
			for _, path := range paths {
				encoded = appendDigestField(encoded, path)
				// The typed load's limits count overlays and generated test
				// mains too, so a partial load's check counts them.
				if contents, found := options.Overlay[path]; found {
					digest := cache.DigestOf(contents)
					encoded = append(encoded, digest[:]...)
					run.roots.addSource(path, int64(len(contents)))
					continue
				}
				if generated(path) {
					info, err := os.Stat(path)
					if err != nil {
						// An unmeasured file keeps the run from loading
						// only some roots.
						run.roots.unmeasured = true
						continue
					}
					run.roots.addSource(path, info.Size())
					continue
				}
				current, ok := stamp(path, true)
				if !ok {
					keyable = false
					continue
				}
				run.roots.addSource(path, current.size)
				if immutable(path) {
					encoded = fmt.Appendf(
						encoded,
						"%d:%d",
						current.size,
						current.modified.UnixNano(),
					)
					continue
				}
				digest, err := digestPackageCacheFile(path)
				if err != nil {
					keyable = false
					continue
				}
				encoded = append(encoded, digest[:]...)
			}
		},
	)
	if !keyable {
		return nil, nil
	}
	environment, files, err := packageFactEnvironmentDigest(options, graph)
	if err != nil {
		return nil, nil
	}
	// A go.work that appears in a searched directory would change the
	// module graph, so each searched path is stamped while it is absent.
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
	for _, path := range files {
		if _, ok := stamp(path, false); !ok {
			return nil, nil
		}
	}
	request, err := digestPackageCacheJSON(
		struct {
			Patterns []string
			Tests bool
			LoadDependencySyntax bool
			LoadEffectFacts bool
			LoadPurityFacts bool
			LoadNilabilityFacts bool
			MaxPackages int
			MaxSourceFiles int
			MaxSourceBytes int64
			Contracts cache.Digest
		}{
			Patterns: sortedStrings(options.Patterns),
			Tests: options.Tests,
			LoadDependencySyntax: options.LoadDependencySyntax,
			LoadEffectFacts: options.LoadEffectFacts,
			LoadPurityFacts: options.LoadPurityFacts,
			LoadNilabilityFacts: options.LoadNilabilityFacts,
			MaxPackages: options.MaxPackages,
			MaxSourceFiles: options.MaxSourceFiles,
			MaxSourceBytes: options.MaxSourceBytes,
			Contracts: cache.DigestOf(options.Contracts.CanonicalBytes()),
		},
	)
	if err != nil {
		return nil, err
	}
	keyInput := plan.keyInput(options)
	// The root groups are keyed only once the whole run misses.
	listedRoots, err := canonicalPackages(loaded)
	if err != nil {
		return nil, err
	}
	run.roots.rootPaths, run.roots.dependencyPaths, err = packageGraphPaths(listedRoots)
	if err != nil {
		return nil, err
	}
	rootIdentities := make([]packageRootIdentity, len(listedRoots))
	for index, pkg := range listedRoots {
		identity := packageRootIdentity{
			ID: pkg.ID,
			PkgPath: pkg.PkgPath,
			ForTest: pkg.ForTest,
		}
		// A directory that holds only tests lists a package with no files.
		identity.Dir = pkg.Dir
		if identity.Dir == "" && len(pkg.GoFiles) > 0 {
			identity.Dir = filepath.Dir(pkg.GoFiles[0])
		}
		if module := pkg.Module; module != nil && module.Main {
			identity.GoMod = module.GoMod
		}
		rootIdentities[index] = identity
	}
	run.effectPrefixes = effectModulePrefixes(listedRoots)
	for _, root := range listedRoots {
		if !effectModuleProvidesLocalSource(root.Module) {
			run.roots.outsideModules = true
		}
	}
	// The go command generates some roots' sources into the build cache,
	// such as a test binary's main, which belongs to the group of the
	// package it tests. The canonical roots leave test mains out.
	for _, root := range loaded {
		for _, path := range slices.Concat(root.GoFiles, root.CompiledGoFiles) {
			if !generated(path) {
				continue
			}
			group := root.PkgPath
			if root.ForTest != "" {
				group = root.ForTest
			} else if root.Name == "main" &&
				strings.HasSuffix(root.PkgPath, ".test") &&
				len(root.GoFiles) > 0 &&
				generated(root.GoFiles[0]) {
				group = strings.TrimSuffix(root.PkgPath, ".test")
			}
			if run.roots.generatedSources == nil {
				run.roots.generatedSources = make(map[string][]string)
			}
			if !slices.Contains(run.roots.generatedSources[group], path) {
				run.roots.generatedSources[group] = append(
					run.roots.generatedSources[group],
					path,
				)
			}
		}
	}
	run.effectLayers = listedEffectLayers(
		listedRoots,
		run.effectPrefixes,
		options.LoadEffectFacts,
	)
	run.roots.index = func() error {
		return run.roots.key(
			rootIdentities,
			run.effectLayers,
			keyInput,
			environment,
			options,
			ruleIdentity,
		)
	}
	runKey := keyInput
	runKey.Namespace = "package-run-v1"
	runKey.Components = []cache.Component{
		{
			Kind: cache.ComponentSource,
			Identity: "package-graph",
			Digest: cache.DigestOf(encoded),
		},
		{Kind: cache.ComponentEnvironment, Identity: "go/packages", Digest: environment},
		{Kind: cache.ComponentBuildSelection, Identity: "request", Digest: request},
		{Kind: cache.ComponentBuildSelection, Identity: "rules", Digest: ruleIdentity},
	}
	run.key, err = cache.BuildKey(runKey)
	if err != nil {
		return nil, err
	}
	return run, nil
}

// store persists a run's core, unless a stamped file changed after the
// metadata read, when the result may describe sources the key does not.
func (c *packageRunCache) store(
	ctx context.Context,
	result PackageResult,
	core packageRunCore,
) error {
	if !c.storable(result) {
		return nil
	}
	encoded, err := encodePackageRunEntry(result, core)
	if err != nil || encoded == nil {
		return err
	}
	// The run key names the directories the result read; the result itself
	// is stored under a key that adds their current listings, so a changed
	// listing gets a new entry instead of meeting the old one.
	directories := make(map[string][]string, len(result.DirectoryReads))
	for ruleID, reads := range result.DirectoryReads {
		directories[ruleID] = slices.Sorted(maps.Keys(reads))
	}
	manifest, err := json.Marshal(directories)
	if err != nil {
		return fmt.Errorf("encode package run cache manifest: %w", err)
	}
	// The result is stored under the listings it actually read, so it is
	// found only when the directories look the same again.
	resultKey, ok := c.resultKey(result.DirectoryReads)
	if !ok {
		return nil
	}
	for _, write := range
		[]struct {
			key cache.Key
			payload []byte
		}{{c.key, manifest}, {resultKey, encoded}} {
		if err := c.plan.options.Store.Put(ctx, write.key, write.payload); err != nil {
			// The store keeps the first entry under a key. A different one
			// means the run read other directories or produced another
			// result from the same inputs; the run is then left uncached.
			if errors.Is(err, cache.ErrConflict) {
				return nil
			}
			return fmt.Errorf("write package run cache: %w", err)
		}
		statisticsFromContext(ctx).recordCacheWrite()
	}
	return nil
}

// storable reports whether a run's result may be stored under keys built
// from the metadata read.
func (c *packageRunCache) storable(result PackageResult) bool {
	if !packageFactSourcesUnchanged(c.stamps) {
		return false
	}
	// The key lists packages but never builds them, so it cannot see a
	// load that failed while compiling; such a run is not stored. A cgo
	// boundary diagnostic follows from the sources and is kept.
	for _, diagnostic := range result.LoadDiagnostics {
		if !diagnostic.IsCgoBoundary() {
			return false
		}
	}
	// What an embed pattern leaves out comes from walking directories no
	// stamp covers; if it changed since the key was built, the result may
	// not match the key.
	for _, embeds := range c.embeds {
		current, err := embedExclusions(embeds.pkg)
		if err != nil || !slices.Equal(current, embeds.exclusions) {
			return false
		}
	}
	return true
}

// encodePackageRunEntry encodes a result and its core, or returns nil when
// the entry exceeds the store's size limit.
func encodePackageRunEntry(result PackageResult, core packageRunCore) ([]byte, error) {
	entry := packageRunCacheEntry{
		Version: packageRunCacheVersion,
		Problems: result.SourceProblems,
		LoadDiagnostics: result.LoadDiagnostics,
		RootPackagePaths: result.RootPackagePaths,
		DependencyPackagePaths: result.DependencyPackagePaths,
		PackageIDsByPath: core.packageIDsByPath,
		ImportNames: core.importNames,
		DotImports: core.dotImports,
		ModuleFilePaths: core.moduleFilePaths,
		Abstentions: core.abstentions,
		DirectoryReads: result.DirectoryReads,
		EffectLayers: core.effectLayers,
	}
	for _, path := range result.Sources.Paths() {
		file, _ := result.Sources.Lookup(path)
		entry.Sources = append(
			entry.Sources,
			packageRunCacheSource{Path: path, Digest: file.Digest()},
		)
	}
	for _, file := range core.files {
		entry.Files = append(entry.Files, file.Path())
		for _, diagnostic := range core.byPath[file.Path()] {
			entry.Diagnostics = append(entry.Diagnostics, persistDiagnostic(diagnostic))
		}
	}
	encoded, err := json.Marshal(entry)
	if err != nil {
		return nil, fmt.Errorf("encode package run cache entry: %w", err)
	}
	if len(encoded) > cache.MaxEntrySize {
		return nil, nil
	}
	return encoded, nil
}

// resultKey adds the listing digest of each directory a run read to the
// run key. Only package-layout's listings are known; any other read makes
// the run uncacheable.
func (c *packageRunCache) resultKey(reads map[string]map[string]cache.Digest) (cache.Key, bool) {
	return readsKey(c.key, reads)
}

// readsKey adds the listing digest of each directory a result read to a
// key.
func readsKey(base cache.Key, reads map[string]map[string]cache.Digest) (cache.Key, bool) {
	encoded := slices.Clone(base[:])
	for _, ruleID := range slices.Sorted(maps.Keys(reads)) {
		if ruleID != packagelayout.Rule.ID {
			return cache.Key{}, false
		}
		for _, directory := range slices.Sorted(maps.Keys(reads[ruleID])) {
			digest := reads[ruleID][directory]
			encoded = appendDigestField(encoded, directory)
			encoded = append(encoded, digest[:]...)
		}
	}
	return cache.Key(cache.DigestOf(encoded)), true
}

// currentListings lists again each directory a manifest names.
func currentListings(directories map[string][]string) (map[string]map[string]cache.Digest, bool) {
	reads := make(map[string]map[string]cache.Digest, len(directories))
	for ruleID, paths := range directories {
		if ruleID != packagelayout.Rule.ID {
			return nil, false
		}
		reads[ruleID] = make(map[string]cache.Digest, len(paths))
		for _, directory := range paths {
			digest, err := packagelayout.ListingDigest(directory)
			if err != nil {
				return nil, false
			}
			reads[ruleID][directory] = digest
		}
	}
	return reads, true
}

// restore returns the cached core and fills the load-derived fields of
// result. Any problem with the entry, or a source or directory that no
// longer matches it, is a miss.
func (c *packageRunCache) restore(
	ctx context.Context,
	registry *rules.Registry,
	selection []rules.Selection,
	overlay map[string][]byte,
	result *PackageResult,
) (packageRunCore, bool, error) {
	statistics := statisticsFromContext(ctx)
	manifest, found, err := c.plan.options.Store.Get(ctx, c.key)
	if err != nil {
		return packageRunCore{}, false, fmt.Errorf("read package run cache: %w", err)
	}
	var directories map[string][]string
	if found && json.Unmarshal(manifest, &directories) != nil {
		statistics.recordCacheLookup(false, true)
		return packageRunCore{}, false, nil
	}
	var encoded []byte
	if found {
		reads, ok := currentListings(directories)
		var resultKey cache.Key
		if ok {
			resultKey, ok = c.resultKey(reads)
		}
		if !ok {
			statistics.recordCacheLookup(false, true)
			return packageRunCore{}, false, nil
		}
		encoded, found, err = c.plan.options.Store.Get(ctx, resultKey)
		if err != nil {
			return packageRunCore{}, false, fmt.Errorf(
				"read package run cache: %w",
				err,
			)
		}
	}
	if !found {
		statistics.recordCacheLookup(false, false)
		return packageRunCore{}, false, nil
	}
	core, sources, entry, ok := c.decode(registry, selection, overlay, encoded)
	if !ok {
		statistics.recordCacheLookup(false, true)
		return packageRunCore{}, false, nil
	}
	statistics.recordCacheLookup(true, false)
	result.LoadDiagnostics = entry.LoadDiagnostics
	result.SourceProblems = entry.Problems
	result.Sources = sources
	result.RootPackagePaths = entry.RootPackagePaths
	result.DependencyPackagePaths = entry.DependencyPackagePaths
	result.DirectoryReads = entry.DirectoryReads
	return core, true, nil
}

func (c *packageRunCache) decode(
	registry *rules.Registry,
	selection []rules.Selection,
	overlay map[string][]byte,
	encoded []byte,
) (packageRunCore, PackageSourceSet, packageRunCacheEntry, bool) {
	var entry packageRunCacheEntry
	if json.Unmarshal(encoded, &entry) != nil || entry.Version != packageRunCacheVersion {
		return packageRunCore{}, PackageSourceSet{}, entry, false
	}
	// The result key already holds the current listing of every directory
	// the entry read.
	for ruleID := range entry.DirectoryReads {
		if ruleID != packagelayout.Rule.ID {
			return packageRunCore{}, PackageSourceSet{}, entry, false
		}
	}
	sources := PackageSourceSet{files: make(map[string]*source.File, len(entry.Sources))}
	for _, recorded := range entry.Sources {
		input, found := overlay[recorded.Path]
		if !found {
			var err error
			if input, err = source.ReadFile(recorded.Path); err != nil {
				return packageRunCore{}, PackageSourceSet{}, entry, false
			}
		}
		file, err := source.Load(recorded.Path, input)
		if file == nil ||
			file.Digest() != recorded.Digest ||
			(err != nil) !=
				slices.ContainsFunc(
					entry.Problems,
					func(problem PackageSourceProblem) bool {
						return problem.Path == recorded.Path
					},
				) {
			return packageRunCore{}, PackageSourceSet{}, entry, false
		}
		sources.paths = append(sources.paths, recorded.Path)
		sources.files[recorded.Path] = file
	}
	sources.problems = entry.Problems
	active := make(map[string]rules.Selection, len(selection))
	for _, selected := range selection {
		active[selected.ID] = selected
	}
	core := packageRunCore{
		byPath: make(map[string][]rules.Diagnostic),
		abstentions: entry.Abstentions,
		packageIDsByPath: entry.PackageIDsByPath,
		importNames: entry.ImportNames,
		dotImports: entry.DotImports,
		moduleFilePaths: entry.ModuleFilePaths,
		effectLayers: entry.EffectLayers,
	}
	for _, path := range entry.Files {
		file, found := sources.files[path]
		if !found {
			return packageRunCore{}, PackageSourceSet{}, entry, false
		}
		core.files = append(core.files, file)
	}
	for _, persisted := range entry.Diagnostics {
		diagnostic, ok := restoreValidatedDiagnostic(
			persisted,
			sources.files,
			registry,
			active,
		)
		if !ok {
			return packageRunCore{}, PackageSourceSet{}, entry, false
		}
		core.byPath[diagnostic.Path] = append(core.byPath[diagnostic.Path], diagnostic)
	}
	return core, sources, entry, true
}

// goSourceLocations tells which listed files the go command keeps unchanged:
// those in the module cache or the Go root, and outputs of its build cache.
type goSourceLocations struct {
	roots []string
}

func readGoSourceLocations(
	ctx context.Context,
	options PackageLoadOptions,
) (goSourceLocations, error) {
	roots, err := goEnvironmentPaths(
		ctx,
		options,
		"GOROOT",
		"GOMODCACHE",
		"GOCACHE",
		"GOCACHEPROG",
	)
	if err != nil {
		return goSourceLocations{}, err
	}
	for index, root := range roots[:3] {
		if root != "" {
			roots[index] = filepath.Clean(root)
		}
	}
	return goSourceLocations{roots: roots}, nil
}

// immutable reports whether a file is in the module cache or the Go root,
// which never change in place, so its size and time identify it.
func (l goSourceLocations) immutable(path string) bool {
	return len(l.roots) == 4 &&
		slices.ContainsFunc(
			l.roots[:2],
			func(root string) bool {
				return root != "" &&
					strings.HasPrefix(path, root + string(filepath.Separator))
			},
		)
}

// generated reports whether a file is an output the go command wrote into
// its disk build cache, such as a test main. Such an output is named
// hh/<sha256>-d after a digest of its contents, so its path identifies it.
// The cache's directories change with every build, and the go command
// refreshes an output's time when it reuses it, so neither is stamped. A
// cache program names outputs itself.
func (l goSourceLocations) generated(path string) bool {
	if len(l.roots) != 4 {
		return false
	}
	relative, err := filepath.Rel(l.roots[2], path)
	return l.roots[2] != "" &&
		l.roots[3] == "" &&
		err == nil &&
		cacheOutputPath.MatchString(filepath.ToSlash(relative))
}

// cacheOutputPath matches an output of the go command's disk build cache,
// relative to the cache directory.
var cacheOutputPath = regexp.MustCompile(`^[0-9a-f]{2}/[0-9a-f]{64}-d$`)

// goEnvironmentPaths asks the go command the run uses for settings.
func goEnvironmentPaths(
	ctx context.Context,
	options PackageLoadOptions,
	names ...string,
) ([]string, error) {
	command := exec.CommandContext(ctx, "go", append([]string{"env"}, names...)...)
	command.Dir = options.Dir
	command.Env = packageLoadEnvironment(options)
	output, err := command.Output()
	paths := strings.Split(strings.TrimSuffix(string(output), "\n"), "\n")
	if err != nil || len(paths) != len(names) {
		return nil, fmt.Errorf("read go environment %v: %v", names, err)
	}
	return paths, nil
}

// restoreValidatedDiagnostic restores a persisted diagnostic and checks it is
// exactly what its rule would report now at that place in the current file,
// with the selected severity.
func restoreValidatedDiagnostic(
	persisted persistedDiagnostic,
	files map[string]*source.File,
	registry *rules.Registry,
	active map[string]rules.Selection,
) (rules.Diagnostic, bool) {
	diagnostic, err := restorePersistedDiagnostic(persisted)
	if err != nil {
		return rules.Diagnostic{}, false
	}
	selected, found := active[diagnostic.RuleID]
	file, owned := files[diagnostic.Path]
	metadata, known := registry.Metadata(diagnostic.RuleID)
	if !found || !owned || !known {
		return rules.Diagnostic{}, false
	}
	validated, err := diagnosticForFinding(
		file,
		metadata,
		selected.Severity,
		rules.Finding{
			MessageKey: diagnostic.MessageKey,
			Message: diagnostic.Message,
			Range: diagnostic.Range,
			Label: diagnostic.Label,
			Related: diagnostic.Related,
			Notes: diagnostic.Notes,
			Help: diagnostic.Help,
			Fixes: diagnostic.Fixes,
			WithheldFixes: diagnostic.WithheldFixes,
			WidenedFromPoint: diagnostic.WidenedFromPoint,
		},
	)
	if err != nil || !reflect.DeepEqual(validated, diagnostic) {
		return rules.Diagnostic{}, false
	}
	return diagnostic, true
}
