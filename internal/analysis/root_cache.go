package analysis

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"slices"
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
	// index keys the groups; it runs once a run misses the whole-run cache.
	index func(effectLayers cache.Digest) error
	groups []packageRootGroup
}

// packageRootIdentity is what keying the groups needs of a listed root, so
// the listing itself is not kept through the run.
type packageRootIdentity struct {
	ID string
	PkgPath string
	ForTest string
}

// packageRootGroup is one root package with its test variants.
type packageRootGroup struct {
	path string
	members []string
	key cache.Key
}

// record digests one listed package after the packages it imports.
func (x *packageRootIndex) record(pkg *packages.Package, own []byte) {
	if x.closures == nil {
		x.closures = make(map[string]cache.Digest)
	}
	encoded := slices.Clone(own)
	for _, path := range slices.Sorted(maps.Keys(pkg.Imports)) {
		closure := x.closures[pkg.Imports[path].ID]
		encoded = append(encoded, closure[:]...)
	}
	x.closures[pkg.ID] = cache.DigestOf(encoded)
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
	request, err := digestPackageCacheJSON(
		[]any{
			options.Tests,
			loadsEveryTestVariant(options),
			options.LoadDependencySyntax,
			options.LoadEffectFacts,
			options.LoadPurityFacts,
			options.MaxPackages,
			options.MaxSourceFiles,
			options.MaxSourceBytes,
			cache.DigestOf(options.Contracts.CanonicalBytes()),
		},
	)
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
	byPath := make(map[string][]string)
	for _, pkg := range roots {
		path := pkg.PkgPath
		if pkg.ForTest != "" {
			path = pkg.ForTest
		}
		byPath[path] = append(byPath[path], pkg.ID)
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
		input.Namespace = "package-root-v3"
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
			packageRootGroup{path: path, members: members, key: key},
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
	effectLayers cache.Digest,
) (*packageRootReuse, error) {
	for _, selected := range selection {
		metadata, _ := registry.Metadata(selected.ID)
		if metadata.EffectiveScope() == rules.ScopeRun {
			return nil, nil
		}
	}
	if err := c.roots.index(effectLayers); err != nil {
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
		if encoded != nil && !bytes.Equal(encoded, packageRunOversizedMarker) {
			found[index] = encoded
			foundKeys[index] = key
		} else {
			misses++
		}
	}
	statistics := statisticsFromContext(ctx)
	reuse := &packageRootReuse{}
	// Analyzing most roots again costs about as much as analyzing all.
	if misses * 2 > len(c.roots.groups) {
		for index, group := range c.roots.groups {
			if found[index] == nil {
				statistics.recordCacheLookup(false, false)
				reuse.misses = append(reuse.misses, group)
			}
		}
		return reuse, nil
	}
	reuse.analyze = make(map[string]bool)
	reuse.reused = make(map[string]bool)
	for index, group := range c.roots.groups {
		statistics.recordCacheLookup(found[index] != nil, false)
		if found[index] != nil {
			reuse.entries = append(reuse.entries, found[index])
			reuse.entryGroups = append(reuse.entryGroups, group)
			reuse.entryKeys = append(reuse.entryKeys, foundKeys[index])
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

// covers reports whether every loaded root is either analyzed or reused.
// A root that appeared after the run was listed is neither.
func (r *packageRootReuse) covers(roots []*packages.Package) bool {
	for _, root := range roots {
		if !r.analyze[root.ID] && !r.reused[root.ID] {
			return false
		}
	}
	return true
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
		// Which local packages the effect layers load follows from every
		// root's direct imports, not from one root's closure.
		if cached.effectLayers != core.effectLayers {
			return errors.New("the effect layers loaded other packages")
		}
		for _, file := range cached.files {
			current, found := loaded[file.Path()]
			if !found || current.Digest() != file.Digest() {
				return fmt.Errorf("reused root file %q changed", file.Path())
			}
			core.byPath[file.Path()] = cached.byPath[file.Path()]
			restored[file.Path()] = true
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
func (c *packageRunCache) rejectedGroups(
	rejected []rejectedRootEntry,
	effectLayers cache.Digest,
) ([]packageRootGroup, error) {
	if err := c.roots.index(effectLayers); err != nil {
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
