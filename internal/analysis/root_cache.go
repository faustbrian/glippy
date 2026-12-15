package analysis

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"golang.org/x/tools/go/packages"

	"github.com/faustbrian/glippy/internal/cache"
	"github.com/faustbrian/glippy/internal/policy/analyzers/packagelayout"
	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/source"
)

// packageRootIndex keys each root package of a run, together with its test
// variants, by its own inputs and those of everything it imports, so a run
// that misses the whole-run cache reuses the rule results of roots no
// change reached. The run still loads every root and derives every fact a
// full run does, so only rule results are reused.
type packageRootIndex struct {
	// closures holds, by package ID, a digest of the package's own inputs
	// and of every package it imports, transitively.
	closures map[string]cache.Digest
	// recent holds, by package ID, whether the package or one it imports,
	// transitively, has a source modified too recently for its stamp to show
	// a later edit. A root that reads one is never reused, so an edit the
	// stamps miss cannot leave reused and analyzed roots seeing different
	// versions of it.
	recent map[string]bool
	// index keys the groups; it runs once a run misses the whole-run cache.
	index func() error
	groups []packageRootGroup
	// rootPaths and dependencyPaths are the run's package paths from the
	// listing, which a run that loads only some roots reports.
	rootPaths []string
	dependencyPaths []string
	// unmeasured records a listed file whose size is unknown, so the load
	// limits cannot be checked before the load.
	unmeasured bool
	// generatedSources holds, by root group, the listed sources the go
	// command generates for it, such as a test binary's main, whose paths
	// name the build cache of this run.
	generatedSources map[string][]string
	// outsideModules records a root outside any module that provides local
	// source, such as a GOPATH package, which the effect layers do not
	// reach when it loads as a dependency.
	outsideModules bool
	// cgo records a listed root that cgo builds. Its load reports a cgo
	// boundary that no root group stores, so a load that leaves the root
	// out would leave the boundary out too.
	cgo bool
	// crossesIntoLocal records that a listed package outside the run's own
	// source imports a package inside it. The effect layers reach such a
	// local package only through a root that imports it directly, so which
	// roots load would decide whether a root sees its facts.
	crossesIntoLocal bool
	// packages counts every listed package, and sources holds the size of
	// every listed Go file: bounds on what a full load of the run reads.
	packages int
	sources map[string]int64
}

// packageRootIdentity is what keying the groups needs of a listed root, so
// the listing itself is not kept through the run.
type packageRootIdentity struct {
	ID string
	PkgPath string
	ForTest string
	// Dir is the directory that loads the root again, and GoMod the go.mod
	// file of its main module, if any.
	Dir string
	GoMod string
}

// packageRootGroup is one root package with its test variants.
type packageRootGroup struct {
	path string
	// pattern is the directory pattern, relative to the run's directory,
	// that loads the group again, or "" when there is none.
	pattern string
	members []string
	// goMods holds the go.mod files of the main modules owning the group.
	goMods []string
	key cache.Key
}

// addSource records a listed Go file's size.
func (x *packageRootIndex) addSource(path string, size int64) {
	if x.sources == nil {
		x.sources = make(map[string]int64)
	}
	x.sources[path] = size
}

// record digests one listed package after the packages it imports.
func (x *packageRootIndex) record(pkg *packages.Package, own []byte, recent bool) {
	if x.closures == nil {
		x.closures = make(map[string]cache.Digest)
		x.recent = make(map[string]bool)
	}
	x.packages++
	if !effectModuleProvidesLocalSource(pkg.Module) {
		for _, imported := range pkg.Imports {
			if imported != nil && effectModuleProvidesLocalSource(imported.Module) {
				x.crossesIntoLocal = true
			}
		}
	}
	encoded := slices.Clone(own)
	for _, path := range slices.Sorted(maps.Keys(pkg.Imports)) {
		closure := x.closures[pkg.Imports[path].ID]
		encoded = append(encoded, closure[:]...)
		recent = recent || x.recent[pkg.Imports[path].ID]
	}
	x.closures[pkg.ID] = cache.DigestOf(encoded)
	x.recent[pkg.ID] = recent
}

// key groups the listed roots and keys each group. The key includes the
// run's set of roots: which packages are roots decides what a root's rules
// see, such as whether a function of an imported package never returns.
// A root's own closure suffices otherwise: the facts a root reads are
// joined across an imported package's variants, but its test files add no
// fact about the functions the root can call. Nilability facts of test
// variants are kept apart under their own identities (variantIdentity),
// and a package recompiled for a test reads the ordinary package's facts
// (recompiledForTest), so test files cannot reach what importers see.
func (x *packageRootIndex) key(
	roots []packageRootIdentity,
	effectLayers cache.Digest,
	keyInput cache.KeyInput,
	environment cache.Digest,
	options PackageLoadOptions,
	ruleIdentity cache.Digest,
) error {
	fields := []any{
		options.Tests,
		loadsEveryTestVariant(options),
		options.LoadDependencySyntax,
		options.LoadEffectFacts,
		options.LoadPurityFacts,
		options.MaxPackages,
		options.MaxSourceFiles,
		options.MaxSourceBytes,
		cache.DigestOf(options.Contracts.CanonicalBytes()),
	}
	// A configured target keeps build-variant facts that other runs
	// withhold; other runs' keys stay as they were.
	if options.ConfiguredTarget {
		fields = append(fields, "configured-target")
	}
	request, err := digestPackageCacheJSON(fields)
	if err != nil {
		return err
	}
	ids := make([]string, len(roots))
	for index, pkg := range roots {
		ids[index] = pkg.ID
	}
	slices.Sort(ids)
	var rootSet []byte
	for _, id := range ids {
		rootSet = appendDigestField(rootSet, id)
	}
	directory, err := filepath.Abs(options.Dir)
	if err != nil {
		return err
	}
	byPath := make(map[string][]string)
	patterns := make(map[string]string)
	goMods := make(map[string][]string)
	for _, pkg := range roots {
		path := pkg.PkgPath
		if pkg.ForTest != "" {
			path = pkg.ForTest
		}
		byPath[path] = append(byPath[path], pkg.ID)
		if pkg.GoMod != "" {
			goMods[path] = append(goMods[path], pkg.GoMod)
		}
		// A group loads again by its directory, relative to the run's.
		if _, found := patterns[path]; found {
			continue
		}
		patterns[path] = ""
		if pkg.Dir == "" || path == "command-line-arguments" {
			continue
		}
		relative, err := filepath.Rel(directory, pkg.Dir)
		if err != nil || relative != "." && !filepath.IsLocal(relative) {
			continue
		}
		patterns[path] = "./" + filepath.ToSlash(relative)
		if relative == "." {
			patterns[path] = "."
		}
	}
	for _, path := range slices.Sorted(maps.Keys(byPath)) {
		members := slices.Sorted(slices.Values(byPath[path]))
		var encoded []byte
		for _, id := range members {
			closure := x.closures[id]
			encoded = appendDigestField(encoded, id)
			encoded = append(encoded, closure[:]...)
		}
		input := keyInput
		input.Namespace = "package-root-v5"
		input.Components = []cache.Component{
			{
				Kind: cache.ComponentSource,
				Identity: "root-closure",
				Digest: cache.DigestOf(encoded),
			},
			{
				Kind: cache.ComponentEnvironment,
				Identity: "go/packages",
				Digest: environment,
			},
			{Kind: cache.ComponentBuildSelection, Identity: "request", Digest: request},
			{
				Kind: cache.ComponentBuildSelection,
				Identity: "roots",
				Digest: cache.DigestOf(rootSet),
			},
			{
				Kind: cache.ComponentBuildSelection,
				Identity: "effect-layers",
				Digest: effectLayers,
			},
			{
				Kind: cache.ComponentBuildSelection,
				Identity: "rules",
				Digest: ruleIdentity,
			},
		}
		key, err := cache.BuildKey(input)
		if err != nil {
			return err
		}
		x.groups = append(
			x.groups,
			packageRootGroup{
				path: path,
				pattern: patterns[path],
				members: members,
				goMods: slices.Compact(slices.Sorted(slices.Values(goMods[path]))),
				key: key,
			},
		)
	}
	return nil
}

// packageRootReuse is the cached rule results of the roots a run reuses.
// When analyze is nil the run analyzes every root, and misses still names
// the groups the run should store.
type packageRootReuse struct {
	// analyze holds the IDs of the root packages the run analyzes, and
	// reused those of the roots whose stored results it reuses.
	analyze map[string]bool
	reused map[string]bool
	misses []packageRootGroup
	// hits records, per root group, whether its lookup found a result.
	hits []bool
	// reusedGroups holds the paths of the groups whose results are reused.
	reusedGroups []string
	// entries holds the stored results, decoded only once the run has
	// released its load, with the group each belongs to and the key it was
	// found under.
	entries [][]byte
	entryGroups []packageRootGroup
	entryKeys []cache.Key
}

// rejectedRootEntry names a root group the run that analyzes every root
// stores again: one whose stored result no longer decodes, with the key it
// was found under, or one the failed attempt analyzed, with no found key.
type rejectedRootEntry struct {
	group cache.Key
	found cache.Key
}

// rootDecodeError reports the reused root results that no longer decode.
type rootDecodeError struct {
	rejected []rejectedRootEntry
}

func (e *rootDecodeError) Error() string {
	return "a reused root result no longer decodes"
}

// reuseRoots looks up every root group of a run that missed the whole-run
// cache. It returns nil when a selected rule reads the whole run. The run
// analyzes every root when most of them must be analyzed again. When none
// must, as when the whole run's entry is too large to store, every root is
// reused.
func (c *packageRunCache) reuseRoots(
	ctx context.Context,
	registry *rules.Registry,
	selection []rules.Selection,
	overlay map[string][]byte,
) (*packageRootReuse, error) {
	for _, selected := range selection {
		metadata, _ := registry.Metadata(selected.ID)
		if metadata.EffectiveScope() == rules.ScopeRun {
			return nil, nil
		}
	}
	if err := c.roots.index(); err != nil {
		return nil, err
	}
	found := make([][]byte, len(c.roots.groups))
	foundKeys := make([]cache.Key, len(c.roots.groups))
	misses := 0
	listings := make(map[string]cache.Digest)
	for index, group := range c.roots.groups {
		encoded, key, err := c.lookupManifestChain(ctx, group.key, listings)
		if err != nil {
			return nil, fmt.Errorf("read package root cache: %w", err)
		}
		if encoded != nil &&
			!bytes.Equal(encoded, packageRunOversizedMarker) &&
			!slices.ContainsFunc(
				group.members,
				func(id string) bool {
					return c.roots.recent[id]
				},
			) {
			found[index] = encoded
			foundKeys[index] = key
		} else {
			misses++
		}
	}
	reuse := &packageRootReuse{}
	// Analyzing most roots again costs about as much as analyzing all.
	if misses * 2 > len(c.roots.groups) {
		for index, group := range c.roots.groups {
			if found[index] == nil {
				reuse.hits = append(reuse.hits, false)
				reuse.misses = append(reuse.misses, group)
			}
		}
		return reuse, nil
	}
	reuse.analyze = make(map[string]bool)
	reuse.reused = make(map[string]bool)
	for index, group := range c.roots.groups {
		reuse.hits = append(reuse.hits, found[index] != nil)
		if found[index] != nil {
			reuse.entries = append(reuse.entries, found[index])
			reuse.entryGroups = append(reuse.entryGroups, group)
			reuse.entryKeys = append(reuse.entryKeys, foundKeys[index])
			reuse.reusedGroups = append(reuse.reusedGroups, group.path)
			for _, id := range group.members {
				reuse.reused[id] = true
			}
			continue
		}
		reuse.misses = append(reuse.misses, group)
		for _, id := range group.members {
			reuse.analyze[id] = true
		}
	}
	return reuse, nil
}

// covers reports whether every loaded root is either analyzed or reused,
// and every root to analyze loaded. A root that appeared after the run was
// listed is neither; one that vanished did not load.
func (r *packageRootReuse) covers(roots []*packages.Package) bool {
	loaded := make(map[string]bool, len(roots))
	for _, root := range roots {
		if !r.analyze[root.ID] && !r.reused[root.ID] {
			return false
		}
		loaded[root.ID] = true
	}
	for id := range r.analyze {
		if !loaded[id] {
			return false
		}
	}
	return true
}

// recordLookups counts each root group's cache lookup once the run applies
// the reuse.
func (r *packageRootReuse) recordLookups(statistics *Statistics) {
	for _, hit := range r.hits {
		statistics.recordCacheLookup(hit, false)
	}
}

// merge adds the reused roots' rule results to a run that analyzed only the
// others. A stored result that no longer decodes, or a reused file that is
// not the one the run loaded, is an error, and the run then analyzes every
// root.
func (r *packageRootReuse) merge(
	c *packageRunCache,
	registry *rules.Registry,
	selection []rules.Selection,
	overlay map[string][]byte,
	partial bool,
	result *PackageResult,
	core *packageRunCore,
) error {
	loaded := make(map[string]*source.File, len(core.files))
	for _, file := range core.files {
		loaded[file.Path()] = file
	}
	// The stored results were keyed by the sources as listed; a source
	// that changed since then could leave reused and analyzed roots seeing
	// different versions of it.
	if !packageFactSourcesUnchanged(c.stamps) {
		return errors.New("a listed source changed during the run")
	}
	restored := make(map[string]bool)
	merge := func(cached packageRunCore, stored packageRunCacheEntry) error {
		// The entry was found under its listings as they are now; the
		// run's result keeps them for the whole-run key.
		for ruleID, listings := range stored.DirectoryReads {
			if result.DirectoryReads == nil {
				result.DirectoryReads = make(map[string]map[string]cache.Digest)
			}
			if result.DirectoryReads[ruleID] == nil {
				result.DirectoryReads[ruleID] = make(map[string]cache.Digest)
			}
			// A directory that listed differently while the run analyzed
			// other roots would key the run by listings it did not see.
			for directory, digest := range listings {
				if read, found := result.DirectoryReads[ruleID][directory];
					found && read != digest {
					return fmt.Errorf(
						"directory %q changed during the run",
						directory,
					)
				}
				result.DirectoryReads[ruleID][directory] = digest
			}
		}
		// Which local packages the effect layers load follows from the
		// roots' local imports, not from one root's closure.
		if cached.effectLayers != core.effectLayers {
			return errors.New("the effect layers loaded other packages")
		}
		for _, file := range cached.files {
			current, found := loaded[file.Path()]
			// A partial load did not load the reused roots: their files,
			// as decoded from the current sources, join the run's.
			if !found && partial {
				core.files = append(core.files, file)
				core.packageIDsByPath[file.Path()] = cached.packageIDsByPath[file.Path()]
				if _, listed := result.Sources.files[file.Path()]; !listed {
					result.Sources.paths = append(
						result.Sources.paths,
						file.Path(),
					)
				}
				result.Sources.files[file.Path()] = file
			} else if !found || current.Digest() != file.Digest() {
				return fmt.Errorf("reused root file %q changed", file.Path())
			}
			core.byPath[file.Path()] = cached.byPath[file.Path()]
			restored[file.Path()] = true
		}
		if partial {
			maps.Copy(core.importNames, cached.importNames)
			maps.Copy(core.dotImports, cached.dotImports)
			core.moduleFilePaths = append(
				core.moduleFilePaths,
				cached.moduleFilePaths...,
			)
		}
		core.abstentions = append(core.abstentions, cached.abstentions...)
		return nil
	}
	// Every entry that no longer decodes is named, so the run that analyzes
	// every root replaces each one; each entry is decoded once.
	var rejected []rejectedRootEntry
	var failed error
	for index, entry := range r.entries {
		cached, _, stored, ok := c.decode(registry, selection, overlay, entry)
		if !ok {
			rejected = append(
				rejected,
				rejectedRootEntry{
					group: r.entryGroups[index].key,
					found: r.entryKeys[index],
				},
			)
			continue
		}
		if len(rejected) > 0 || failed != nil {
			continue
		}
		failed = merge(cached, stored)
	}
	if len(rejected) > 0 {
		// The groups the run analyzed are stored too, as they would have
		// been.
		for _, group := range r.misses {
			rejected = append(rejected, rejectedRootEntry{group: group.key})
		}
		return &rootDecodeError{rejected: rejected}
	}
	if failed != nil {
		return failed
	}
	if partial {
		// The sources the go command generated for the reused roots, such
		// as a test binary's main, join the run's as this run listed them.
		for _, group := range r.reusedGroups {
			for _, path := range c.roots.generatedSources[group] {
				if _, found := result.Sources.files[path]; found {
					continue
				}
				input, err := source.ReadFile(path)
				if err != nil {
					return err
				}
				file, err := source.Load(path, input)
				if err != nil {
					return err
				}
				result.Sources.paths = append(result.Sources.paths, path)
				result.Sources.files[path] = file
			}
		}
		slices.SortFunc(
			core.files,
			func(left, right *source.File) int {
				return strings.Compare(left.Path(), right.Path())
			},
		)
		slices.Sort(result.Sources.paths)
		slices.Sort(core.moduleFilePaths)
		core.moduleFilePaths = slices.Compact(core.moduleFilePaths)
	}
	// A file added to a reused root after the run was listed has no stored
	// result.
	for path, id := range core.packageIDsByPath {
		if r.reused[id] && !restored[path] {
			return fmt.Errorf("reused root file %q has no stored result", path)
		}
	}
	return nil
}

// storeRoots stores, for each given root group, the part of a run's result
// that belongs to it, keyed by the directory listings its packages'
// findings rest on. A run with any load or source problem is not split,
// since those belong to the whole run, except for cgo boundaries: each one
// follows from its own root's sources, which that root's key covers, and
// every run's load reports them again, so they are never stored with a
// group.
func (c *packageRunCache) storeRoots(
	ctx context.Context,
	result PackageResult,
	core packageRunCore,
	groups []packageRootGroup,
) error {
	if len(result.SourceProblems) > 0 ||
		!onlyCgoBoundaries(result.LoadDiagnostics) ||
		!c.storable(result) {
		return nil
	}
	cores := make([]packageRunCore, len(groups))
	sources := make([]PackageSourceSet, len(groups))
	// Each directory is listed at most once across all groups stored.
	listings := make(map[string]cache.Digest)
	owner := make(map[string]int)
	for index, group := range groups {
		for _, id := range group.members {
			owner[id] = index
		}
		cores[index] = packageRunCore{
			effectLayers: core.effectLayers,
			moduleFilePaths: groups[index].goMods,
			byPath: make(map[string][]rules.Diagnostic),
			packageIDsByPath: make(map[string]string),
			importNames: make(map[string]map[string]string),
			dotImports: make(map[string]map[string][]string),
		}
		sources[index] = PackageSourceSet{files: make(map[string]*source.File)}
		for _, id := range group.members {
			if names, found := core.importNames[id]; found {
				cores[index].importNames[id] = names
			}
			if exports, found := core.dotImports[id]; found {
				cores[index].dotImports[id] = exports
			}
		}
	}
	for _, file := range core.files {
		id := core.packageIDsByPath[file.Path()]
		index, found := owner[id]
		if !found {
			continue
		}
		cores[index].files = append(cores[index].files, file)
		cores[index].byPath[file.Path()] = core.byPath[file.Path()]
		cores[index].packageIDsByPath[file.Path()] = id
		sources[index].paths = append(sources[index].paths, file.Path())
		sources[index].files[file.Path()] = file
	}
	for index := range sources {
		slices.Sort(sources[index].paths)
	}
	for _, abstention := range core.abstentions {
		if index, found := owner[abstention.PackageID]; found {
			cores[index].abstentions = append(cores[index].abstentions, abstention)
		}
	}
	for index, group := range groups {
		// The group keeps the directory listings its packages' findings
		// rest on.
		var reads map[string]map[string]cache.Digest
		consistent := true
		for _, id := range group.members {
			for ruleID, listed := range core.directoryReads[id] {
				if reads == nil {
					reads = make(map[string]map[string]cache.Digest)
				}
				if reads[ruleID] == nil {
					reads[ruleID] = make(map[string]cache.Digest)
				}
				// Members that saw one directory list differently read it
				// at different times; no listing keys both.
				for directory, digest := range listed {
					if read, found := reads[ruleID][directory];
						found && read != digest {
						consistent = false
					}
					reads[ruleID][directory] = digest
				}
			}
		}
		if !consistent {
			continue
		}
		// A group whose entry was too large once is too large again under
		// the same key and listings, so it is not encoded again.
		markerKey, ok := readsKey(group.key, reads)
		if !ok {
			continue
		}
		marked, err := c.markedOversized(ctx, markerKey)
		if err != nil {
			return fmt.Errorf("read package root cache: %w", err)
		}
		if marked {
			continue
		}
		encoded, err := encodePackageRunEntry(
			PackageResult{
				Sources: sources[index],
				SourceProblems: []PackageSourceProblem{},
				LoadDiagnostics: []PackageDiagnostic{},
				DirectoryReads: reads,
			},
			cores[index],
		)
		if err != nil {
			return err
		}
		if encoded == nil {
			if err := c.markOversized(ctx, markerKey); err != nil {
				return fmt.Errorf("write package root cache: %w", err)
			}
			continue
		}
		if err := c.storeRoot(ctx, group, reads, encoded, listings); err != nil {
			return err
		}
	}
	return nil
}

// absentDirectory stands for the listing of a directory that no longer
// exists.
var absentDirectory = cache.DigestOf([]byte("absent directory"))

// maxRootManifests bounds the chain of manifests a root group's key, or a
// whole run's, leads to.
const maxRootManifests = 8

// rootManifest names, by rule, the directories the result stored behind a
// root group's key, or a whole run's, read.
type rootManifest struct {
	Directories map[string][]string `json:"directories"`
}

// lookupRoot returns a root group's stored result, or nil; see
// lookupManifestChain.
func (c *packageRunCache) lookupRoot(
	ctx context.Context,
	group packageRootGroup,
	listings map[string]cache.Digest,
) ([]byte, error) {
	encoded, _, err := c.lookupManifestChain(ctx, group.key, listings)
	if err != nil {
		return nil, fmt.Errorf("read package root cache: %w", err)
	}
	return encoded, nil
}

// storeRoot stores a root group's result; see storeManifestChain.
func (c *packageRunCache) storeRoot(
	ctx context.Context,
	group packageRootGroup,
	reads map[string]map[string]cache.Digest,
	encoded []byte,
	listings map[string]cache.Digest,
) error {
	if _, err := c.storeManifestChain(ctx, group.key, reads, encoded, listings); err != nil {
		return fmt.Errorf("write package root cache: %w", err)
	}
	return nil
}

// lookupManifestChain returns the result stored under base, or nil. The base
// key holds a manifest of the directories the stored result read, and the
// result is stored under a key that adds their listings, so a changed
// listing is a miss that stores a new entry. When the directories
// themselves change, the new manifest is stored under the key the old one
// leads to, so a lookup follows the chain. A result that read no directory
// is stored at the base key itself. listings memoizes each directory's
// listing for the run.
func (c *packageRunCache) lookupManifestChain(
	ctx context.Context,
	base cache.Key,
	listings map[string]cache.Digest,
) ([]byte, cache.Key, error) {
	key := base
	for range maxRootManifests {
		payload, found, err := c.plan.options.Store.Get(ctx, key)
		if err != nil {
			return nil, cache.Key{}, err
		}
		if !found {
			return nil, cache.Key{}, nil
		}
		var manifest rootManifest
		if json.Unmarshal(payload, &manifest) != nil || manifest.Directories == nil {
			return payload, key, nil
		}
		reads, ok := listManifest(manifest, listings)
		if !ok {
			return nil, cache.Key{}, nil
		}
		if key, ok = readsKey(base, reads); !ok {
			return nil, cache.Key{}, nil
		}
	}
	return nil, cache.Key{}, nil
}

// storeManifestChain stores a result under the listings it read, following
// base's chain of manifests to one naming the same directories, or to the
// first free key, where it stores its own.
func (c *packageRunCache) storeManifestChain(
	ctx context.Context,
	base cache.Key,
	reads map[string]map[string]cache.Digest,
	encoded []byte,
	listings map[string]cache.Digest,
) (string, error) {
	directories := make(map[string][]string, len(reads))
	for ruleID, listed := range reads {
		directories[ruleID] = slices.Sorted(maps.Keys(listed))
	}
	resultKey, ok := readsKey(base, reads)
	if !ok {
		return "unlisted-reads", nil
	}
	// put stores a payload and names a conflict: the store keeps the first
	// entry under a key, and a different one means the same inputs produced
	// another manifest or result, which is left uncached.
	put := func(key cache.Key, payload []byte, conflict string) (string, error) {
		// An entry that failed to restore is replaced, or it would miss on
		// every run.
		write := c.plan.options.Store.Put
		if c.rejected[key] {
			write = c.plan.options.Store.Replace
		}
		if err := write(ctx, key, payload); err != nil {
			if errors.Is(err, cache.ErrConflict) {
				return conflict, nil
			}
			return "", err
		}
		statisticsFromContext(ctx).recordCacheWrite()
		return "", nil
	}
	// A directory that changed since the result read it would file the
	// result under listings it did not see.
	current, ok := listManifest(rootManifest{Directories: directories}, listings)
	if !ok || !maps.EqualFunc(current, reads, maps.Equal) {
		return "listing-changed", nil
	}
	// Whether a result reads any directory follows from what its key
	// covers, so a result that read none is stored at the key itself.
	if len(directories) == 0 {
		return put(base, encoded, "result-conflict")
	}
	key := base
	for range maxRootManifests {
		payload, found, err := c.plan.options.Store.Get(ctx, key)
		if err != nil {
			return "", err
		}
		// A rejected entry at a manifest's place, which no manifest
		// replaced, counts as free.
		if !found || c.rejected[key] {
			manifest, err := json.Marshal(rootManifest{Directories: directories})
			if err != nil {
				return "", fmt.Errorf("encode cache manifest: %w", err)
			}
			manifestSkipped, err := put(key, manifest, "manifest-conflict")
			if err != nil {
				return "", err
			}
			// The result is stored even when the manifest conflicted, as
			// before; the conflict is still counted.
			skipped, err := put(resultKey, encoded, "result-conflict")
			if err != nil || skipped != "" {
				return skipped, err
			}
			return manifestSkipped, nil
		}
		var manifest rootManifest
		if json.Unmarshal(payload, &manifest) != nil || manifest.Directories == nil {
			return "manifest-unreadable", nil
		}
		if maps.EqualFunc(manifest.Directories, directories, slices.Equal) {
			return put(resultKey, encoded, "result-conflict")
		}
		current, ok := listManifest(manifest, listings)
		if !ok {
			return "manifest-unreadable", nil
		}
		if key, ok = readsKey(base, current); !ok {
			return "manifest-unreadable", nil
		}
	}
	return "manifest-chain-full", nil
}

// listManifest lists again each directory a manifest names.
func listManifest(
	manifest rootManifest,
	listings map[string]cache.Digest,
) (map[string]map[string]cache.Digest, bool) {
	reads := make(map[string]map[string]cache.Digest, len(manifest.Directories))
	for ruleID, paths := range manifest.Directories {
		if ruleID != packagelayout.Rule.ID {
			return nil, false
		}
		reads[ruleID] = make(map[string]cache.Digest, len(paths))
		for _, directory := range paths {
			digest, listed := listings[directory]
			if !listed {
				var err error
				digest, err = packagelayout.ListingDigest(directory)
				// A directory a manifest names may be gone; no stored result
				// read a directory that could not be listed, so its absence
				// only leads to a key no result is stored under.
				if errors.Is(err, fs.ErrNotExist) ||
					errors.Is(err, syscall.ENOTDIR) {
					digest, err = absentDirectory, nil
				}
				if err != nil {
					return nil, false
				}
				listings[directory] = digest
			}
			reads[ruleID][directory] = digest
		}
	}
	return reads, true
}

// rejectedGroups returns the root groups whose stored results an earlier
// attempt of this run could not decode, and marks those results for
// replacement.
func (c *packageRunCache) rejectedGroups(rejected []rejectedRootEntry) ([]packageRootGroup, error) {
	if err := c.roots.index(); err != nil {
		return nil, err
	}
	groups := make(map[cache.Key]bool, len(rejected))
	for _, entry := range rejected {
		groups[entry.group] = true
		if entry.found != (cache.Key{}) {
			c.reject(entry.found)
		}
	}
	var result []packageRootGroup
	for _, group := range c.roots.groups {
		if groups[group.key] {
			result = append(result, group)
		}
	}
	return result, nil
}

// partialRootInvariant names the rules that read their imports' source or
// dependency syntax and still report the same in a partial load: with
// dependency syntax the unchanged roots load as dependencies with their
// syntax, and ImportSources reads the same listed files whether an import
// is a root or not, while each root's key covers its imports' source text.
// Each rule's root-set invariance is tested in
// internal/rulecatalog/partial_invariance_test.go, which also checks this
// list against its cases. Any other such rule loads every root.
var partialRootInvariant = map[string]bool{
	"callee-drops-context": true,
	"deprecated-identifier-use": true,
	"missing-enum-map-key": true,
	"missing-enum-switch-case": true,
	"odd-pair-argument": true,
}

// partialPatterns returns the directory patterns that load only the roots
// a run must analyze again, when the run may leave the others unloaded:
// what those roots report must then not depend on which roots load. It
// returns false, and the run loads every root, when
//
//   - the run's patterns are not all directories, since a directory selects
//     every test variant of its package while a file selects only those
//     that compile it;
//   - a package outside the run's source imports one inside it, which the
//     effect layers reach only through a root that imports it directly;
//   - a root is built with cgo, whose load reports a cgo boundary that no
//     root group stores;
//   - every root is reused, so there is no root to load;
//   - a root lies outside a module that provides local source, such as a
//     GOPATH package, whose facts the effect layers reach only as a root;
//   - the run has an overlay, which makes the load parse every dependency
//     from source, so its sources follow which roots load;
//   - a selected rule reads its imports' source or dependency syntax and
//     its findings are not tested to stay the same in a partial load
//     (partialRootInvariant), or the run loads nilability facts, whose
//     layers still bind only the roots' models and contracts;
//   - a control-flow or SSA rule runs without effect facts, since a root
//     then knows that an imported function never returns only when its
//     package loads with it;
//   - the listing exceeds a load limit, which a partial load could pass,
//     or holds a file whose size it does not know;
//   - a root to analyze has no directory to load it by.
func (c *packageRunCache) partialPatterns(
	reuse *packageRootReuse,
	options PackageLoadOptions,
	registry *rules.Registry,
	selection []rules.Selection,
) ([]string, bool) {
	if !c.plan.options.PartialRoots ||
		reuse == nil ||
		reuse.analyze == nil ||
		c.roots.crossesIntoLocal ||
		c.roots.cgo ||
		c.roots.unmeasured ||
		c.roots.outsideModules ||
		len(options.Overlay) > 0 {
		return nil, false
	}
	for _, pattern := range options.Patterns {
		if pattern != "." && !strings.HasPrefix(pattern, "./") {
			return nil, false
		}
	}
	// Layer nilability still binds only the roots' models and contracts
	// (DEVELOP-7388), so nilability facts load every root.
	if options.LoadNilabilityFacts {
		return nil, false
	}
	for _, selected := range selection {
		metadata, _ := registry.Metadata(selected.ID)
		if (metadata.ReadsImportSource || metadata.RequiresDependencySyntax) &&
			!partialRootInvariant[selected.ID] {
			return nil, false
		}
		if !options.LoadEffectFacts &&
			(metadata.Requirement == rules.RequireControlFlow ||
				metadata.Requirement == rules.RequireSSA) {
			return nil, false
		}
	}
	var total int64
	for _, size := range c.roots.sources {
		total += size
	}
	if c.roots.packages > cmp.Or(options.MaxPackages, DefaultMaxPackages) ||
		len(c.roots.sources) > cmp.Or(options.MaxSourceFiles, DefaultMaxSourceFiles) ||
		total > cmp.Or(options.MaxSourceBytes, DefaultMaxSourceBytes) {
		return nil, false
	}
	// A run that reuses every root loads none of them; the run that does
	// so needs every root loaded.
	if len(reuse.misses) == 0 {
		return nil, false
	}
	patterns := make([]string, 0, len(reuse.misses))
	for _, group := range reuse.misses {
		if group.pattern == "" {
			return nil, false
		}
		patterns = append(patterns, group.pattern)
	}
	slices.Sort(patterns)
	return slices.Compact(patterns), true
}

// PartialRootInvariantRules returns the rules partialRootInvariant names.
func PartialRootInvariantRules() []string {
	return slices.Sorted(maps.Keys(partialRootInvariant))
}

// PartialRootInvariant reports whether a rule that reads its imports'
// source or dependency syntax is tested to report the same in a partial
// load, so it does not keep a run from loading only some roots.
func PartialRootInvariant(id string) bool {
	return partialRootInvariant[id]
}
