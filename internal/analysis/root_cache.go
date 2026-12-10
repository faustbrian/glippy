package analysis

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"

	"golang.org/x/tools/go/packages"

	"github.com/faustbrian/glippy/internal/cache"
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
	// imports holds, by package ID, the IDs of the packages it imports.
	imports map[string][]string
	paths map[string]string
	// variants holds, by package path, the IDs of every listed variant of
	// the package.
	variants map[string][]string
	groups []packageRootGroup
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
		x.imports = make(map[string][]string)
		x.paths = make(map[string]string)
		x.variants = make(map[string][]string)
	}
	x.paths[pkg.ID] = pkg.PkgPath
	for _, imported := range pkg.Imports {
		x.imports[pkg.ID] = append(x.imports[pkg.ID], imported.ID)
	}
	x.variants[pkg.PkgPath] = append(x.variants[pkg.PkgPath], pkg.ID)
	encoded := slices.Clone(own)
	for _, path := range slices.Sorted(maps.Keys(pkg.Imports)) {
		closure := x.closures[pkg.Imports[path].ID]
		encoded = append(encoded, closure[:]...)
	}
	x.closures[pkg.ID] = cache.DigestOf(encoded)
}

// index groups the listed roots and keys each group. The key includes the
// run's set of roots: which packages are roots decides what a root's rules
// see, such as whether a function of an imported package never returns.
func (x *packageRootIndex) index(
	loaded []*packages.Package,
	keyInput cache.KeyInput,
	environment cache.Digest,
	options PackageLoadOptions,
	ruleIdentity cache.Digest,
) error {
	roots, err := canonicalPackages(loaded)
	if err != nil {
		return err
	}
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
		for _, id := range x.reachable(members) {
			closure := x.closures[id]
			encoded = appendDigestField(encoded, id)
			encoded = append(encoded, closure[:]...)
		}
		input := keyInput
		input.Namespace = "package-root-v1"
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

// reachable returns, sorted, the IDs of every listed package the members
// reach, other than the members. Facts are joined across a package's
// variants, so reaching a package path reaches every variant of it, and
// what those variants import too.
func (x *packageRootIndex) reachable(members []string) []string {
	visited := make(map[string]bool)
	for _, id := range members {
		visited[id] = true
	}
	pending := slices.Clone(members)
	reached := make([]string, 0)
	reach := func(id string) {
		if !visited[id] {
			visited[id] = true
			reached = append(reached, id)
			pending = append(pending, id)
		}
	}
	for len(pending) > 0 {
		id := pending[len(pending) - 1]
		pending = pending[:len(pending) - 1]
		for _, imported := range x.imports[id] {
			reach(imported)
			for _, variant := range x.variants[x.paths[imported]] {
				reach(variant)
			}
		}
	}
	slices.Sort(reached)
	return reached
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
	// released its load.
	entries [][]byte
}

// reuseRoots looks up every root group of a run that missed the whole-run
// cache. It returns nil when a selected rule reads the whole run. The run
// analyzes every root when none or most of them must be analyzed again.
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
	found := make([][]byte, len(c.roots.groups))
	misses := 0
	for index, group := range c.roots.groups {
		encoded, hit, err := c.plan.options.Store.Get(ctx, group.key)
		if err != nil {
			return nil, fmt.Errorf("read package root cache: %w", err)
		}
		if hit {
			found[index] = encoded
		} else {
			misses++
		}
	}
	statistics := statisticsFromContext(ctx)
	reuse := &packageRootReuse{}
	// Analyzing most roots again costs about as much as analyzing all.
	if misses == 0 || misses * 2 > len(c.roots.groups) {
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
	core *packageRunCore,
) error {
	loaded := make(map[string]*source.File, len(core.files))
	for _, file := range core.files {
		loaded[file.Path()] = file
	}
	restored := make(map[string]bool)
	for _, entry := range r.entries {
		cached, _, _, ok := c.decode(registry, selection, overlay, entry)
		if !ok {
			return errors.New("a reused root result no longer decodes")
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
// that belongs to it. A run that read directories, or had any load or
// source problem, is not split, since those belong to the whole run.
func (c *packageRunCache) storeRoots(
	ctx context.Context,
	result PackageResult,
	core packageRunCore,
	groups []packageRootGroup,
) error {
	if len(result.DirectoryReads) > 0 ||
		len(result.LoadDiagnostics) > 0 ||
		len(result.SourceProblems) > 0 ||
		!c.storable(result) {
		return nil
	}
	cores := make([]packageRunCore, len(groups))
	sources := make([]PackageSourceSet, len(groups))
	owner := make(map[string]int)
	for index, group := range groups {
		for _, id := range group.members {
			owner[id] = index
		}
		cores[index] = packageRunCore{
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
		encoded, err := encodePackageRunEntry(
			PackageResult{
				Sources: sources[index],
				SourceProblems: []PackageSourceProblem{},
				LoadDiagnostics: []PackageDiagnostic{},
			},
			cores[index],
		)
		if err != nil {
			return err
		}
		if encoded == nil {
			continue
		}
		if err := c.plan.options.Store.Put(ctx, group.key, encoded); err != nil {
			if errors.Is(err, cache.ErrConflict) {
				continue
			}
			return fmt.Errorf("write package root cache: %w", err)
		}
		statisticsFromContext(ctx).recordCacheWrite()
	}
	return nil
}
