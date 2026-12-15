package analysis

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	goversion "go/version"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/faustbrian/glippy/internal/contracts"
	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/source"
	"golang.org/x/tools/go/packages"
)

const (
	maximumPackageSessionEntries = 8
	maximumPackageSessionBytes int64 = 128 << 20
	packageSessionSourceFactor int64 = 16
	packageSessionPackageWeight int64 = 64 << 10
	// packageSessionFileWeight approximates one retained token.File apart
	// from its line table: its name, base, size, lock and line cache.
	packageSessionFileWeight int64 = 256
)

// PackageSessionStatistics reports how a persistent typed-analysis session
// satisfied package loading requests.
type PackageSessionStatistics struct {
	FullLoads uint64
	IncrementalLoads uint64
	ImportLoads uint64
}

type packageSessionImportLoader func(
	context.Context,
	PackageLoadOptions,
	[]string,
) (PackageLoadResult, error)

type packageSessionKey [sha256.Size]byte

type packageSessionVariant struct {
	root packages.Package
	availableImports map[string]*packages.Package
	rootFiles map[string]struct{}
}

type packageSessionEntry struct {
	variants []packageSessionVariant
	effectFacts *nativeEffectFacts
	rootFiles map[string]struct{}
	rootBuildConstraints map[string][]packageSessionBuildConstraint
	rootIgnoredInputs map[string]packageSessionFileIdentity
	dependencyFiles map[string]struct{}
	dependencyDirs map[string]struct{}
	mutableDependencyFiles map[string]struct{}
	mutableDependencyBuildConstraints map[string][]packageSessionBuildConstraint
	dependencyInputs map[string]packageSessionFileIdentity
	dependencyNames map[string][]string
	directoryNames map[string][]string
	controlFiles map[string]packageSessionFileIdentity
	accountedBytes int64
	used uint64
}

type packageSessionFileIdentity struct {
	digest source.Digest
	exists bool
}

type packageSessionBuildConstraint struct {
	offset int
	raw string
}

// PackageSession owns bounded typed state that may be reused by successive
// editor snapshots. It retains compact dependency type graphs, never
// dependency syntax or type-value maps.
type PackageSession struct {
	mu sync.Mutex
	entries map[packageSessionKey]packageSessionEntry
	clock uint64
	generation uint64
	statistics PackageSessionStatistics
	loadPackages func(context.Context, PackageLoadOptions) (PackageLoadResult, error)
	loadImports packageSessionImportLoader
}

// NewPackageSession creates one empty persistent typed-analysis session.
func NewPackageSession() *PackageSession {
	return &PackageSession{entries: make(map[packageSessionKey]packageSessionEntry)}
}

// Statistics returns one immutable session snapshot.
func (s *PackageSession) Statistics() PackageSessionStatistics {
	if s == nil {
		return PackageSessionStatistics{}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.statistics
}

// InvalidateAll drops every retained typed graph. Editor file notifications
// use this conservative boundary when disk or project metadata may have
// changed outside an exact document overlay.
func (s *PackageSession) InvalidateAll() {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.entries = make(map[packageSessionKey]packageSessionEntry)
	s.generation++
}

func (s *PackageSession) load(
	ctx context.Context,
	sourceGoVersion string,
	options PackageLoadOptions,
) (PackageLoadResult, error) {
	if s == nil {
		return LoadPackages(ctx, options)
	}
	key, err := packageSessionIdentity(sourceGoVersion, options)
	if err != nil {
		return PackageLoadResult{}, err
	}
	s.mu.Lock()
	if err := ctx.Err(); err != nil {
		s.mu.Unlock()
		return PackageLoadResult{}, err
	}
	entry, found := s.entries[key]
	generation := s.generation
	loadPackages := s.loadPackages
	loadImports := s.loadImports
	s.mu.Unlock()
	if found {
		if loadImports == nil {
			loadImports = loadPackageSessionImports
		}
		resolveImports := func(
			ctx context.Context,
			options PackageLoadOptions,
			paths []string,
		) (PackageLoadResult, error) {
			s.mu.Lock()
			s.statistics.ImportLoads++
			s.mu.Unlock()
			selected := packageSessionImportLoadOptions(options, paths)
			return loadImports(ctx, selected, paths)
		}
		loaded, reusable, reloadErr := entry.reload(
			ctx,
			sourceGoVersion,
			options,
			resolveImports,
		)
		if reloadErr != nil {
			return PackageLoadResult{}, reloadErr
		}
		// An import resolved without tests can leave out a package a test
		// recompiles; a full load lists it.
		if reusable && missesRecompiledDependency(loaded.Packages) {
			reusable = false
		}
		if reusable {
			s.mu.Lock()
			if s.generation != generation {
				generation = s.generation
				loadPackages = s.loadPackages
				s.mu.Unlock()
			} else {
				s.mu.Unlock()
				retained, retain := newPackageSessionEntry(loaded, options)
				if !retain {
					retained, retain = entry.refreshed(loaded, options.Dir)
				}
				s.mu.Lock()
				if s.generation == generation {
					s.statistics.IncrementalLoads++
					s.store(key, retained, retain)
					s.mu.Unlock()
					return loaded, nil
				}
				generation = s.generation
				loadPackages = s.loadPackages
				s.mu.Unlock()
			}
		}
	}
	s.mu.Lock()
	s.statistics.FullLoads++
	s.mu.Unlock()
	if loadPackages == nil {
		loadPackages = LoadPackages
	}
	loaded, err := loadPackages(ctx, options)
	if err != nil {
		s.mu.Lock()
		if s.generation == generation {
			delete(s.entries, key)
		}
		s.mu.Unlock()
		return PackageLoadResult{}, err
	}
	retained, retain := newPackageSessionEntry(loaded, options)
	s.mu.Lock()
	if s.generation == generation {
		s.store(key, retained, retain)
	}
	s.mu.Unlock()
	return loaded, nil
}

func (s *PackageSession) store(key packageSessionKey, entry packageSessionEntry, retain bool) {
	if !retain {
		delete(s.entries, key)
		return
	}
	s.clock++
	entry.used = s.clock
	s.entries[key] = entry
	s.bound()
}

func (s *PackageSession) bound() {
	type candidate struct {
		key packageSessionKey
		entry packageSessionEntry
	}
	candidates := make([]candidate, 0, len(s.entries))
	for key, entry := range s.entries {
		candidates = append(candidates, candidate{key: key, entry: entry})
	}
	sort.Slice(
		candidates,
		func(left, right int) bool {
			if candidates[left].entry.used != candidates[right].entry.used {
				return candidates[left].entry.used > candidates[right].entry.used
			}
			return bytes.Compare(candidates[left].key[:], candidates[right].key[:]) < 0
		},
	)
	bounded := make(map[packageSessionKey]packageSessionEntry)
	var retained int64
	for _, candidate := range candidates {
		if len(bounded) == maximumPackageSessionEntries {
			break
		}
		weight := candidate.entry.accountedBytes
		if weight > maximumPackageSessionBytes ||
			retained > maximumPackageSessionBytes - weight {
			continue
		}
		bounded[candidate.key] = candidate.entry
		retained += weight
	}
	s.entries = bounded
}

func packageSessionIdentity(
	sourceGoVersion string,
	options PackageLoadOptions,
) (packageSessionKey, error) {
	tags := slices.Clone(options.BuildTags)
	slices.Sort(tags)
	tags = slices.Compact(tags)
	type identity struct {
		Dir string
		Patterns []string
		Requirement uint8
		Tests bool
		LoadDependencySyntax bool
		LoadEffectFacts bool
		LoadPurityFacts bool
		LoadNilabilityFacts bool
		BuildTags []string
		ModuleMode ModuleMode
		Environment []string
		AllowNetwork bool
		GOOS string
		GOARCH string
		MaxPackages int
		MaxSourceFiles int
		MaxSourceBytes int64
		Contracts []byte
		SourceGoVersion string
	}
	encoded, err := json.Marshal(
		identity{
			Dir: options.Dir,
			Patterns: slices.Clone(options.Patterns),
			Requirement: uint8(options.Requirement),
			Tests: options.Tests,
			LoadDependencySyntax: options.LoadDependencySyntax,
			LoadEffectFacts: options.LoadEffectFacts,
			LoadPurityFacts: options.LoadPurityFacts,
			LoadNilabilityFacts: options.LoadNilabilityFacts,
			BuildTags: tags,
			ModuleMode: options.ModuleMode,
			Environment: packageLoadEnvironment(options),
			AllowNetwork: options.AllowNetwork,
			GOOS: options.GOOS,
			GOARCH: options.GOARCH,
			MaxPackages: options.MaxPackages,
			MaxSourceFiles: options.MaxSourceFiles,
			MaxSourceBytes: options.MaxSourceBytes,
			Contracts: options.Contracts.CanonicalBytes(),
			SourceGoVersion: sourceGoVersion,
		},
	)
	if err != nil {
		return packageSessionKey{}, fmt.Errorf("encode package session identity: %w", err)
	}
	return packageSessionKey(sha256.Sum256(encoded)), nil
}

func newPackageSessionEntry(
	loaded PackageLoadResult,
	options PackageLoadOptions,
) (packageSessionEntry, bool) {
	if len(loaded.Diagnostics) != 0 || len(loaded.Sources.problems) != 0 {
		return packageSessionEntry{}, false
	}
	roots, ok := packageSessionRootFamily(loaded.Packages)
	if !ok {
		return packageSessionEntry{}, false
	}
	rootFiles := make(map[string]struct{})
	allRootFiles := make(map[string]struct{})
	rootIgnoredFiles := make(map[string]struct{})
	rootDirectories := make(map[string]struct{})
	loadedNames := make(map[string]map[string]struct{})
	familyDirectory := ""
	for _, root := range roots {
		if !validPackageSessionRoot(root) {
			return packageSessionEntry{}, false
		}
		if familyDirectory == "" {
			familyDirectory = root.Dir
		} else if root.Dir != familyDirectory {
			return packageSessionEntry{}, false
		}
		variantFiles := make(map[string]struct{}, len(root.GoFiles))
		for _, path := range root.GoFiles {
			path = filepath.Clean(path)
			if !filepath.IsAbs(path) || filepath.Dir(path) != root.Dir {
				return packageSessionEntry{}, false
			}
			variantFiles[path] = struct{}{}
			rootFiles[path] = struct{}{}
			allRootFiles[path] = struct{}{}
		}
		for _, path := range root.IgnoredFiles {
			path = filepath.Clean(path)
			if !filepath.IsAbs(path) || filepath.Dir(path) != root.Dir {
				return packageSessionEntry{}, false
			}
			rootIgnoredFiles[path] = struct{}{}
			allRootFiles[path] = struct{}{}
		}
		if len(root.CompiledGoFiles) == 0 {
			return packageSessionEntry{}, false
		}
		for _, path := range root.CompiledGoFiles {
			if _, found := variantFiles[filepath.Clean(path)]; !found {
				return packageSessionEntry{}, false
			}
		}
		rootDirectories[root.Dir] = struct{}{}
		names := loadedNames[root.Dir]
		if names == nil {
			names = make(map[string]struct{})
			loadedNames[root.Dir] = names
		}
		for _, name := range packageSessionLoadedGoNames(root) {
			names[name] = struct{}{}
		}
	}
	if !validPackageSessionVariantImports(roots) {
		return packageSessionEntry{}, false
	}
	for path := range rootFiles {
		delete(rootIgnoredFiles, path)
	}
	buildConstraints := make(map[string][]packageSessionBuildConstraint, len(rootFiles))
	var accounted int64
	for path := range rootFiles {
		file, found := loaded.Sources.Lookup(path)
		if !found || file == nil || !file.CanFormat() {
			return packageSessionEntry{}, false
		}
		buildConstraints[path] = packageSessionBuildConstraints(file)
		size := file.ByteSize()
		if size > (maximumPackageSessionBytes - accounted) / packageSessionSourceFactor {
			return packageSessionEntry{}, false
		}
		accounted += size * packageSessionSourceFactor
	}
	variants := make([]packageSessionVariant, 0, len(roots))
	dependencyFiles := make(map[string]struct{})
	dependencyDirs := make(map[string]struct{})
	mutableDependencyFiles := make(map[string]struct{})
	mutableDependencyIgnoredFiles := make(map[string]struct{})
	mutableDependencyDirs := make(map[string][]string)
	packageCount := 0
	// The variants share one dependency graph, as a cold load's do.
	cloned := make(map[*packages.Package]*packages.Package)
	for _, root := range roots {
		compactRoot, variantDependencyFiles, variantDependencyDirs, variantMutableFiles, variantMutableIgnoredFiles, variantMutableDirs, variantPackageCount, ok := compactPackageSessionRoot(
			root,
			options.Dir,
			cloned,
		)
		if !ok {
			return packageSessionEntry{}, false
		}
		availableImports, ok := packageSessionAvailableImports(&compactRoot)
		if !ok {
			return packageSessionEntry{}, false
		}
		variantFiles := make(map[string]struct{}, len(root.GoFiles))
		for _, path := range root.GoFiles {
			variantFiles[filepath.Clean(path)] = struct{}{}
		}
		variants = append(
			variants,
			packageSessionVariant{
				root: compactRoot,
				availableImports: availableImports,
				rootFiles: variantFiles,
			},
		)
		mergePackageSessionSet(dependencyFiles, variantDependencyFiles)
		mergePackageSessionSet(dependencyDirs, variantDependencyDirs)
		mergePackageSessionSet(mutableDependencyFiles, variantMutableFiles)
		mergePackageSessionSet(mutableDependencyIgnoredFiles, variantMutableIgnoredFiles)
		if !mergePackageSessionNames(mutableDependencyDirs, variantMutableDirs) {
			return packageSessionEntry{}, false
		}
		packageCount += variantPackageCount
	}
	if int64(packageCount) >
		(maximumPackageSessionBytes - accounted) / packageSessionPackageWeight {
		return packageSessionEntry{}, false
	}
	accounted += int64(packageCount) * packageSessionPackageWeight
	accounted, ok = packageSessionAccount(
		accounted,
		packageSessionFileSetBytes(variants, allRootFiles),
	)
	if !ok {
		return packageSessionEntry{}, false
	}
	for path := range allRootFiles {
		delete(dependencyFiles, path)
		delete(mutableDependencyFiles, path)
		delete(mutableDependencyIgnoredFiles, path)
	}
	for directory := range rootDirectories {
		names := loadedNames[directory]
		for _, name := range mutableDependencyDirs[directory] {
			names[name] = struct{}{}
		}
		delete(dependencyDirs, directory)
		delete(mutableDependencyDirs, directory)
	}
	directoryNames := make(map[string][]string, len(rootDirectories))
	controlFiles := make(map[string]packageSessionFileIdentity)
	for directory := range rootDirectories {
		current, err := packageSessionGoNames(directory)
		if err != nil || !equalPackageSessionNameSet(current, loadedNames[directory]) {
			return packageSessionEntry{}, false
		}
		directoryNames[directory] = current
		controls, err := capturePackageSessionControlFiles(options.Dir, directory)
		if err != nil || !mergePackageSessionFileIdentities(controlFiles, controls) {
			return packageSessionEntry{}, false
		}
	}
	ignoredByDirectory := make(map[string][]string)
	for path := range rootIgnoredFiles {
		directory := filepath.Dir(path)
		ignoredByDirectory[directory] = append(ignoredByDirectory[directory], path)
	}
	rootIgnoredInputs := make(map[string]packageSessionFileIdentity)
	for directory, paths := range ignoredByDirectory {
		captured, err := capturePackageSessionFiles(directory, paths)
		if err != nil || !mergePackageSessionFileIdentities(rootIgnoredInputs, captured) {
			return packageSessionEntry{}, false
		}
	}
	dependencyInputs, dependencyNames, err := capturePackageSessionDependencies(
		loaded.Sources,
		mutableDependencyFiles,
		mutableDependencyIgnoredFiles,
		mutableDependencyDirs,
		options.Overlay,
	)
	if err != nil {
		return packageSessionEntry{}, false
	}
	mutableDependencySources := make(map[string]struct{})
	mutableDependencyBuildConstraints := make(map[string][]packageSessionBuildConstraint)
	for path := range mutableDependencyFiles {
		if filepath.Ext(path) != ".go" {
			continue
		}
		file, found := loaded.Sources.Lookup(path)
		if !found || file == nil || !file.CanFormat() {
			return packageSessionEntry{}, false
		}
		mutableDependencySources[path] = struct{}{}
		mutableDependencyBuildConstraints[path] = packageSessionBuildConstraints(file)
	}
	return packageSessionEntry{
		variants: variants,
		effectFacts: cloneNativeEffectFacts(loaded.effectFacts),
		rootFiles: rootFiles,
		rootBuildConstraints: buildConstraints,
		rootIgnoredInputs: rootIgnoredInputs,
		dependencyFiles: dependencyFiles,
		dependencyDirs: dependencyDirs,
		mutableDependencyFiles: mutableDependencySources,
		mutableDependencyBuildConstraints: mutableDependencyBuildConstraints,
		dependencyInputs: dependencyInputs,
		dependencyNames: dependencyNames,
		directoryNames: directoryNames,
		controlFiles: controlFiles,
		accountedBytes: accounted,
	}, !retainsStaleRootCopy(variants)
}

func (entry packageSessionEntry) refreshed(
	loaded PackageLoadResult,
	projectRoot string,
) (packageSessionEntry, bool) {
	if len(loaded.Diagnostics) != 0 || len(loaded.Sources.problems) != 0 {
		return packageSessionEntry{}, false
	}
	roots, ok := packageSessionRootFamily(loaded.Packages)
	if !ok || len(roots) != len(entry.variants) {
		return packageSessionEntry{}, false
	}
	variants := make([]packageSessionVariant, 0, len(roots))
	dependencyFiles := make(map[string]struct{})
	dependencyDirs := make(map[string]struct{})
	packageCount := 0
	cloned := make(map[*packages.Package]*packages.Package)
	for index, root := range roots {
		previous := entry.variants[index]
		if !validPackageSessionRoot(root) ||
			root.ID != previous.root.ID ||
			root.PkgPath != previous.root.PkgPath ||
			root.Name != previous.root.Name ||
			root.ForTest != previous.root.ForTest ||
			root.Dir != previous.root.Dir ||
			len(root.CompiledGoFiles) == 0 {
			return packageSessionEntry{}, false
		}
		rootFiles := make(map[string]struct{}, len(root.GoFiles))
		for _, path := range root.GoFiles {
			rootFiles[filepath.Clean(path)] = struct{}{}
		}
		if !equalPackageSessionSet(rootFiles, previous.rootFiles) {
			return packageSessionEntry{}, false
		}
		for _, path := range root.CompiledGoFiles {
			if _, found := rootFiles[filepath.Clean(path)]; !found {
				return packageSessionEntry{}, false
			}
		}
		compactRoot, variantDependencyFiles, variantDependencyDirs, _, _, _, variantPackageCount, ok := compactPackageSessionRoot(
			root,
			projectRoot,
			cloned,
		)
		if !ok {
			return packageSessionEntry{}, false
		}
		availableImports, ok := packageSessionAvailableImports(&compactRoot)
		if !ok {
			return packageSessionEntry{}, false
		}
		variants = append(
			variants,
			packageSessionVariant{
				root: compactRoot,
				availableImports: availableImports,
				rootFiles: rootFiles,
			},
		)
		mergePackageSessionSet(dependencyFiles, variantDependencyFiles)
		mergePackageSessionSet(dependencyDirs, variantDependencyDirs)
		packageCount += variantPackageCount
	}
	if !validPackageSessionVariantImports(roots) {
		return packageSessionEntry{}, false
	}
	for path := range entry.rootFiles {
		delete(dependencyFiles, path)
	}
	for directory := range entry.directoryNames {
		delete(dependencyDirs, directory)
	}
	if !equalPackageSessionSet(dependencyFiles, entry.dependencyFiles) ||
		!equalPackageSessionSet(dependencyDirs, entry.dependencyDirs) {
		return packageSessionEntry{}, false
	}
	var accounted int64
	for path := range entry.rootFiles {
		file, found := loaded.Sources.Lookup(path)
		if !found || file == nil || !file.CanFormat() {
			return packageSessionEntry{}, false
		}
		size := file.ByteSize()
		if size > (maximumPackageSessionBytes - accounted) / packageSessionSourceFactor {
			return packageSessionEntry{}, false
		}
		accounted += size * packageSessionSourceFactor
	}
	if int64(packageCount) >
		(maximumPackageSessionBytes - accounted) / packageSessionPackageWeight {
		return packageSessionEntry{}, false
	}
	accounted += int64(packageCount) * packageSessionPackageWeight
	accounted, ok = packageSessionAccount(
		accounted,
		packageSessionFileSetBytes(variants, entry.rootFiles),
	)
	if !ok {
		return packageSessionEntry{}, false
	}
	entry.variants = variants
	entry.effectFacts = cloneNativeEffectFacts(loaded.effectFacts)
	entry.accountedBytes = accounted
	return entry, !retainsStaleRootCopy(variants)
}

// packageSessionAccount adds weight to the bytes an entry accounts for,
// or reports false when the sum exceeds what a session retains.
func packageSessionAccount(accounted, weight int64) (int64, bool) {
	if weight > maximumPackageSessionBytes - accounted {
		return accounted, false
	}
	return accounted + weight, true
}

// packageSessionFileSetBytes approximates what the file sets of an
// entry's retained dependencies hold, which their positions resolve
// against after a root is re-checked with a new file set: each file and
// each distinct line table, counted once however many files share it, as
// the files read from export data do. A root file is left out; its
// source is accounted with packageSessionSourceFactor.
func packageSessionFileSetBytes(
	variants []packageSessionVariant,
	rootFiles map[string]struct{},
) int64 {
	fileSets := make(map[*token.FileSet]struct{})
	for index := range variants {
		packages.Visit(
			[]*packages.Package{&variants[index].root},
			nil,
			func(pkg *packages.Package) {
				if pkg.Fset != nil {
					fileSets[pkg.Fset] = struct{}{}
				}
			},
		)
	}
	files := make(map[*token.File]struct{})
	tables := make(map[*int]int)
	for fileSet := range fileSets {
		fileSet.Iterate(
			func(file *token.File) bool {
				if _, root := rootFiles[filepath.Clean(file.Name())]; root {
					return true
				}
				files[file] = struct{}{}
				lines := file.Lines()
				if len(lines) > 0 && len(lines) > tables[&lines[0]] {
					tables[&lines[0]] = len(lines)
				}
				return true
			},
		)
	}
	total := int64(len(files)) * packageSessionFileWeight
	for _, lines := range tables {
		total += int64(lines) * strconv.IntSize / 8
	}
	return total
}

func validPackageSessionRoot(root *packages.Package) bool {
	return root != nil &&
		!root.IllTyped &&
		root.ID != "" &&
		root.Name != "" &&
		root.PkgPath != "" &&
		root.Dir != "" &&
		filepath.IsAbs(root.Dir) &&
		filepath.Clean(root.Dir) == root.Dir &&
		root.Types != nil &&
		root.TypesInfo != nil &&
		root.TypesSizes != nil &&
		root.Fset != nil &&
		len(root.Errors) == 0 &&
		len(root.TypeErrors) == 0
}

func equalPackageSessionSet(left, right map[string]struct{}) bool {
	if len(left) != len(right) {
		return false
	}
	for value := range left {
		if _, found := right[value]; !found {
			return false
		}
	}
	return true
}

func packageSessionRootFamily(roots []*packages.Package) ([]*packages.Package, bool) {
	if len(roots) == 0 || len(roots) > 3 {
		return nil, false
	}
	testPath, baseName, ok := packageSessionRootIdentity(roots[0])
	if !ok {
		return nil, false
	}
	result := slices.Clone(roots)
	seenRanks := make(map[int]struct{})
	seenIDs := make(map[string]struct{})
	for _, root := range result {
		rank := packageSessionRootRank(testPath, baseName, root)
		if rank < 0 || root.ID == "" {
			return nil, false
		}
		if _, duplicate := seenRanks[rank]; duplicate {
			return nil, false
		}
		seenRanks[rank] = struct{}{}
		if _, duplicate := seenIDs[root.ID]; duplicate {
			return nil, false
		}
		seenIDs[root.ID] = struct{}{}
	}
	sort.Slice(
		result,
		func(left, right int) bool {
			leftRank := packageSessionRootRank(testPath, baseName, result[left])
			rightRank := packageSessionRootRank(testPath, baseName, result[right])
			if leftRank != rightRank {
				return leftRank < rightRank
			}
			return result[left].ID < result[right].ID
		},
	)
	return result, true
}

func validPackageSessionVariantImports(roots []*packages.Package) bool {
	if len(roots) < 2 {
		return true
	}
	testPath, baseName, ok := packageSessionRootIdentity(roots[0])
	if !ok {
		return false
	}
	rootIDs := make(map[string]struct{}, len(roots))
	for _, root := range roots {
		rootIDs[root.ID] = struct{}{}
	}
	for _, root := range roots {
		if packageSessionRootRank(testPath, baseName, root) != 2 {
			continue
		}
		imported := root.Imports[testPath]
		if imported == nil {
			continue
		}
		if _, selected := rootIDs[imported.ID]; !selected {
			return false
		}
	}
	return true
}

func packageSessionRootIdentity(root *packages.Package) (string, string, bool) {
	if root == nil || root.PkgPath == "" || root.Name == "" {
		return "", "", false
	}
	if root.ForTest == "" {
		return root.PkgPath, root.Name, true
	}
	if root.PkgPath == root.ForTest {
		return root.ForTest, root.Name, true
	}
	if root.PkgPath == root.ForTest + "_test" &&
		strings.HasSuffix(root.Name, "_test") &&
		len(root.Name) > len("_test") {
		return root.ForTest, strings.TrimSuffix(root.Name, "_test"), true
	}
	return "", "", false
}

func packageSessionRootRank(testPath, baseName string, root *packages.Package) int {
	if root == nil {
		return -1
	}
	if root.ForTest == "" && root.PkgPath == testPath && root.Name == baseName {
		return 0
	}
	if root.ForTest != testPath {
		return -1
	}
	if root.PkgPath == testPath && root.Name == baseName {
		return 1
	}
	if root.PkgPath == testPath + "_test" && root.Name == baseName + "_test" {
		return 2
	}
	return -1
}

func mergePackageSessionSet(target, source_ map[string]struct{}) {
	for value := range source_ {
		target[value] = struct{}{}
	}
}

func mergePackageSessionNames(target, source_ map[string][]string) bool {
	for directory, names := range source_ {
		if previous, found := target[directory]; found && !slices.Equal(previous, names) {
			return false
		}
		target[directory] = slices.Clone(names)
	}
	return true
}

func mergePackageSessionFileIdentities(
	target map[string]packageSessionFileIdentity,
	source_ map[string]packageSessionFileIdentity,
) bool {
	for path, identity := range source_ {
		if previous, found := target[path]; found && previous != identity {
			return false
		}
		target[path] = identity
	}
	return true
}

func equalPackageSessionNameSet(names []string, expected map[string]struct{}) bool {
	if len(names) != len(expected) {
		return false
	}
	for _, name := range names {
		if _, found := expected[name]; !found {
			return false
		}
	}
	return true
}

// compactPackageSessionRoot copies root without its syntax and its
// imports without theirs. The copies of the imports go into cloned, which
// the variants of one root family share, so every variant imports the same
// copy of a package, as in a cold load's graph; a variant with its own
// copy gave a reload's graph two packages with one ID (DEVELOP-7464). The
// count is the root and the copies this call added. The returned
// dependency files, directories and mutable sets likewise cover only the
// packages this call copied, so a caller compacting several variants
// takes the union of every call's sets.
func compactPackageSessionRoot(
	root *packages.Package,
	projectRoot string,
	cloned map[*packages.Package]*packages.Package,
) (
	packages.Package,
	map[string]struct{},
	map[string]struct{},
	map[string]struct{},
	map[string]struct{},
	map[string][]string,
	int,
	bool,
) {
	clonedBefore := len(cloned)
	dependencyFiles := make(map[string]struct{})
	dependencyDirs := make(map[string]struct{})
	mutableDependencyFiles := make(map[string]struct{})
	mutableDependencyIgnoredFiles := make(map[string]struct{})
	mutableDependencyDirs := make(map[string][]string)
	var cloneDependency func(*packages.Package) (*packages.Package, bool)
	cloneDependency = func(pkg *packages.Package) (*packages.Package, bool) {
		if pkg == nil || pkg.ID == "" || pkg.PkgPath == "" || pkg.Types == nil {
			return nil, false
		}
		if existing := cloned[pkg]; existing != nil {
			return existing, true
		}
		copy_ := *pkg
		copy_.Errors = nil
		copy_.TypeErrors = nil
		copy_.Syntax = nil
		copy_.TypesInfo = nil
		// The file set stays: the retained types' positions resolve
		// against it after the root is re-checked with a new one.
		copy_.Imports = make(map[string]*packages.Package, len(pkg.Imports))
		cloned[pkg] = &copy_
		mutable := packageSessionDependencyIsMutable(projectRoot, pkg)
		goFiles := make(map[string]struct{}, len(pkg.GoFiles))
		for _, path := range pkg.GoFiles {
			path = filepath.Clean(path)
			goFiles[path] = struct{}{}
			dependencyFiles[path] = struct{}{}
			if mutable {
				mutableDependencyFiles[path] = struct{}{}
			}
		}
		if mutable {
			for _, path := range pkg.IgnoredFiles {
				path = filepath.Clean(path)
				if !filepath.IsAbs(path) || filepath.Dir(path) != pkg.Dir {
					return nil, false
				}
				mutableDependencyIgnoredFiles[path] = struct{}{}
			}
		}
		if mutable {
			if pkg.Dir == "" ||
				!filepath.IsAbs(pkg.Dir) ||
				filepath.Clean(pkg.Dir) != pkg.Dir {
				return nil, false
			}
			if pkg.Module != nil && pkg.Module.GoMod != "" {
				goMod := filepath.Clean(pkg.Module.GoMod)
				if !filepath.IsAbs(goMod) {
					return nil, false
				}
				mutableDependencyFiles[goMod] = struct{}{}
				mutableDependencyFiles[filepath.Join(
					filepath.Dir(goMod),
					"go.sum",
				)] = struct{}{}
			}
			for _, path := range pkg.CompiledGoFiles {
				if _, sourceBacked := goFiles[filepath.Clean(path)]; !sourceBacked {
					return nil, false
				}
			}
		}
		if pkg.Dir != "" {
			directory := filepath.Clean(pkg.Dir)
			dependencyDirs[directory] = struct{}{}
			if mutable {
				expected := packageSessionLoadedGoNames(pkg)
				if previous, found := mutableDependencyDirs[directory];
					found && !slices.Equal(previous, expected) {
					return nil, false
				}
				mutableDependencyDirs[directory] = expected
			}
		}
		paths := make([]string, 0, len(pkg.Imports))
		for path := range pkg.Imports {
			paths = append(paths, path)
		}
		slices.Sort(paths)
		for _, path := range paths {
			imported, ok := cloneDependency(pkg.Imports[path])
			if !ok {
				return nil, false
			}
			copy_.Imports[path] = imported
		}
		return &copy_, true
	}
	copy_ := *root
	copy_.Errors = nil
	copy_.TypeErrors = nil
	copy_.Types = nil
	copy_.Fset = nil
	copy_.IllTyped = false
	copy_.Syntax = nil
	copy_.TypesInfo = nil
	copy_.Imports = make(map[string]*packages.Package, len(root.Imports))
	paths := make([]string, 0, len(root.Imports))
	for path := range root.Imports {
		paths = append(paths, path)
	}
	slices.Sort(paths)
	for _, path := range paths {
		imported, ok := cloneDependency(root.Imports[path])
		if !ok {
			return packages.Package{}, nil, nil, nil, nil, nil, 0, false
		}
		copy_.Imports[path] = imported
	}
	return copy_, dependencyFiles, dependencyDirs, mutableDependencyFiles, mutableDependencyIgnoredFiles, mutableDependencyDirs, len(
		cloned,
	) -
		clonedBefore +
		1, true
}

func packageSessionDependencyIsMutable(root string, pkg *packages.Package) bool {
	if pkg == nil {
		return false
	}
	if packageSessionPathWithin(root, pkg.Dir) {
		return true
	}
	module := pkg.Module
	if module == nil {
		return false
	}
	if module.Main {
		return true
	}
	return module.Replace != nil && module.Replace.Dir != "" && module.Replace.Version == ""
}

func packageSessionAvailableImports(root *packages.Package) (map[string]*packages.Package, bool) {
	if root == nil || root.PkgPath == "" {
		return nil, false
	}
	result := make(map[string]*packages.Package)
	seen := make(map[*packages.Package]struct{})
	stack := []*packages.Package{root}
	for len(stack) > 0 {
		pkg := stack[len(stack) - 1]
		stack = stack[:len(stack) - 1]
		if pkg == nil {
			return nil, false
		}
		if _, found := seen[pkg]; found {
			continue
		}
		seen[pkg] = struct{}{}
		paths := make([]string, 0, len(pkg.Imports))
		for path := range pkg.Imports {
			paths = append(paths, path)
		}
		slices.Sort(paths)
		for _, path := range paths {
			imported := pkg.Imports[path]
			if imported == nil || imported.Types == nil || imported.PkgPath == "" {
				return nil, false
			}
			if pkg == root || packageSessionImportAllowed(root.PkgPath, path) {
				if previous := result[path];
					previous != nil && previous.Types != imported.Types {
					return nil, false
				}
				result[path] = imported
			}
			stack = append(stack, imported)
		}
	}
	return result, true
}

func packageSessionImportAllowed(rootPath, importPath string) bool {
	if rootPath == "" || importPath == "" || importPath == rootPath {
		return false
	}
	if importPath == "vendor" ||
		strings.HasPrefix(importPath, "vendor/") ||
		strings.Contains(importPath, "/vendor/") ||
		strings.HasSuffix(importPath, "/vendor") {
		return false
	}
	if strings.HasPrefix(importPath, "internal/") || importPath == "internal" {
		return false
	}
	marker := "/internal/"
	index := strings.LastIndex(importPath, marker)
	if index < 0 && strings.HasSuffix(importPath, "/internal") {
		index = len(importPath) - len("/internal")
	}
	if index < 0 {
		return true
	}
	parent := importPath[:index]
	return rootPath == parent || strings.HasPrefix(rootPath, parent + "/")
}

func loadPackageSessionImports(
	ctx context.Context,
	options PackageLoadOptions,
	_ []string,
) (PackageLoadResult, error) {
	return LoadPackages(ctx, options)
}

func packageSessionImportLoadOptions(
	options PackageLoadOptions,
	paths []string,
) PackageLoadOptions {
	selected := clonePackageLoadOptions(options)
	exact := slices.Clone(paths)
	slices.Sort(exact)
	exact = slices.Compact(exact)
	selected.Patterns = make([]string, len(exact))
	for index, path := range exact {
		selected.Patterns[index] = "pattern=" + path
	}
	selected.Requirement = rules.RequireTypes
	selected.Tests = false
	selected.LoadDependencySyntax = false
	selected.LoadEffectFacts = false
	selected.LoadPurityFacts = false
	selected.LoadNilabilityFacts = false
	return selected
}

func packageSessionResolvedImports(
	loaded PackageLoadResult,
	paths []string,
) (map[string]*packages.Package, bool) {
	if len(loaded.Diagnostics) != 0 || len(loaded.Sources.problems) != 0 {
		return nil, false
	}
	resolved := make(map[string]*packages.Package, len(loaded.Packages))
	for _, pkg := range loaded.Packages {
		if !validPackageSessionRoot(pkg) || pkg.ForTest != "" {
			return nil, false
		}
		if previous := resolved[pkg.PkgPath]; previous != nil && previous.ID != pkg.ID {
			return nil, false
		}
		resolved[pkg.PkgPath] = pkg
	}
	for _, path := range paths {
		if resolved[path] == nil {
			return nil, false
		}
	}
	return resolved, true
}

func mergePackageSessionResolvedImports(
	target map[string]*packages.Package,
	imports map[string]*packages.Package,
) bool {
	for path, pkg := range imports {
		if pkg == nil || pkg.PkgPath != path {
			return false
		}
		if previous := target[path]; previous != nil && previous.ID != pkg.ID {
			return false
		}
		target[path] = pkg
	}
	return true
}

func packageSessionImportGraphWithinLimit(
	variants []packageSessionVariant,
	imports map[string]*packages.Package,
	maximum int,
) bool {
	if maximum <= 0 {
		return false
	}
	stack := make([]*packages.Package, 0, len(variants) + len(imports))
	for index := len(variants) - 1; index >= 0; index-- {
		root := &variants[index].root
		stack = append(stack, root)
	}
	paths := make([]string, 0, len(imports))
	for path := range imports {
		paths = append(paths, path)
	}
	slices.Sort(paths)
	for index := len(paths) - 1; index >= 0; index-- {
		stack = append(stack, imports[paths[index]])
	}
	seen := make(map[string]string)
	for len(stack) > 0 {
		pkg := stack[len(stack) - 1]
		stack = stack[:len(stack) - 1]
		if pkg == nil || pkg.ID == "" || pkg.PkgPath == "" {
			return false
		}
		if previous, visited := seen[pkg.ID]; visited {
			if previous != pkg.PkgPath {
				return false
			}
			continue
		}
		seen[pkg.ID] = pkg.PkgPath
		if len(seen) > maximum {
			return false
		}
		for _, imported := range pkg.Imports {
			stack = append(stack, imported)
		}
	}
	return true
}

func packageSessionMissingMutableImportSyntax(
	projectRoot string,
	roots map[string]*packages.Package,
	loadedPaths map[string]struct{},
) ([]string, bool) {
	paths := make([]string, 0, len(roots))
	for path := range roots {
		paths = append(paths, path)
	}
	slices.Sort(paths)
	stack := make([]*packages.Package, 0, len(paths))
	for index := len(paths) - 1; index >= 0; index-- {
		stack = append(stack, roots[paths[index]])
	}
	seen := make(map[string]string)
	missing := make(map[string]struct{})
	for len(stack) > 0 {
		pkg := stack[len(stack) - 1]
		stack = stack[:len(stack) - 1]
		if pkg == nil || pkg.ID == "" || pkg.PkgPath == "" || pkg.Types == nil {
			return nil, false
		}
		if previous, visited := seen[pkg.ID]; visited {
			if previous != pkg.PkgPath {
				return nil, false
			}
			continue
		}
		seen[pkg.ID] = pkg.PkgPath
		if packageSessionDependencyIsMutable(projectRoot, pkg) && len(pkg.Syntax) == 0 {
			if _, loaded := loadedPaths[pkg.PkgPath]; loaded {
				return nil, false
			}
			missing[pkg.PkgPath] = struct{}{}
		}
		imports := make([]string, 0, len(pkg.Imports))
		for path := range pkg.Imports {
			imports = append(imports, path)
		}
		slices.Sort(imports)
		for index := len(imports) - 1; index >= 0; index-- {
			stack = append(stack, pkg.Imports[imports[index]])
		}
	}
	result := make([]string, 0, len(missing))
	for path := range missing {
		result = append(result, path)
	}
	slices.Sort(result)
	return result, true
}

func (entry packageSessionEntry) reload(
	ctx context.Context,
	sourceGoVersion string,
	options PackageLoadOptions,
	loadImports packageSessionImportLoader,
) (PackageLoadResult, bool, error) {
	if options.LoadDependencySyntax {
		return PackageLoadResult{}, false, nil
	}
	if err := ctx.Err(); err != nil {
		return PackageLoadResult{}, false, err
	}
	currentControls := make(map[string]packageSessionFileIdentity)
	for directory, expected := range entry.directoryNames {
		currentNames, err := packageSessionGoNames(directory)
		if err != nil || !slices.Equal(currentNames, expected) {
			return PackageLoadResult{}, false, nil
		}
		controls, err := capturePackageSessionControlFiles(options.Dir, directory)
		if err != nil || !mergePackageSessionFileIdentities(currentControls, controls) {
			return PackageLoadResult{}, false, nil
		}
	}
	if !equalPackageSessionControlFiles(currentControls, entry.controlFiles) {
		return PackageLoadResult{}, false, nil
	}
	dependencySources, dependencyBytes, changedDependencies, current, dependencySourceErr := entry.loadDependencySources(
		ctx,
		options,
	)
	if dependencySourceErr != nil {
		return PackageLoadResult{}, false, dependencySourceErr
	}
	if !current {
		return PackageLoadResult{}, false, nil
	}
	if !packageSessionDependenciesCurrent(entry.rootIgnoredInputs, nil) {
		return PackageLoadResult{}, false, nil
	}
	for path := range options.Overlay {
		if _, dependency := entry.dependencyFiles[path]; dependency {
			if _, mutable := entry.mutableDependencyFiles[path]; !mutable {
				return PackageLoadResult{}, false, nil
			}
			continue
		}
		if _, dependency := entry.dependencyDirs[filepath.Dir(path)]; dependency {
			return PackageLoadResult{}, false, nil
		}
		if _, rootDirectory := entry.directoryNames[filepath.Dir(path)]; rootDirectory {
			if _, rootFile := entry.rootFiles[path]; !rootFile {
				return PackageLoadResult{}, false, nil
			}
		}
	}
	files := make(map[string]*source.File, len(entry.rootFiles))
	bytesByPath := make(map[string][]byte, len(entry.rootFiles))
	paths := make([]string, 0, len(entry.rootFiles))
	for path := range entry.rootFiles {
		if err := ctx.Err(); err != nil {
			return PackageLoadResult{}, false, err
		}
		input, overlaid := options.Overlay[path]
		if !overlaid {
			var readErr error
			input, readErr = source.ReadFile(path)
			if readErr != nil {
				return PackageLoadResult{}, false, nil
			}
		}
		physical, sourceErr := source.Load(path, input)
		if sourceErr != nil || physical == nil || !physical.CanFormat() {
			return PackageLoadResult{}, false, nil
		}
		if !slices.Equal(
			packageSessionBuildConstraints(physical),
			entry.rootBuildConstraints[path],
		) {
			return PackageLoadResult{}, false, nil
		}
		files[path] = physical
		bytesByPath[path] = physical.Bytes()
		paths = append(paths, path)
	}
	slices.Sort(paths)
	variants := slices.Clone(entry.variants)
	missingByVariant := make([][]string, len(variants))
	missingSet := make(map[string]struct{})
	for index := range variants {
		missing, valid := variants[index].missingImports(bytesByPath)
		if !valid {
			return PackageLoadResult{}, false, nil
		}
		missingByVariant[index] = missing
		for _, path := range missing {
			missingSet[path] = struct{}{}
		}
	}
	retainedImportGraph := make(map[string]*packages.Package)
	dependencyImports := make(map[string][]string)
	retainedDependencyImports := make(map[string]*packages.Package)
	if len(changedDependencies) > 0 {
		var valid bool
		retainedImportGraph, valid = packageSessionRetainedImports(variants)
		if !valid {
			return PackageLoadResult{}, false, nil
		}
		dependencyImports, retainedDependencyImports, valid = packageSessionDependencyAddedImports(
			variants,
			retainedImportGraph,
			dependencyBytes,
			changedDependencies,
		)
		if !valid {
			return PackageLoadResult{}, false, nil
		}
	}
	for _, imports := range dependencyImports {
		for _, path := range imports {
			if retainedDependencyImports[path] == nil {
				missingSet[path] = struct{}{}
			}
		}
	}
	sources := PackageSourceSet{paths: paths, files: files}
	mergedSources, mergeErr := MergePackageSourceSets(sources, dependencySources)
	if mergeErr != nil {
		return PackageLoadResult{}, false, nil
	}
	sources = mergedSources
	resolvedImports := make(map[string]*packages.Package)
	if len(missingSet) > 0 {
		if loadImports == nil {
			return PackageLoadResult{}, false, nil
		}
		missing := make([]string, 0, len(missingSet))
		for path := range missingSet {
			missing = append(missing, path)
		}
		slices.Sort(missing)
		loadedPaths := make(map[string]struct{})
		limits, limitErr := resolvePackageResourceLimits(options)
		if limitErr != nil {
			return PackageLoadResult{}, false, limitErr
		}
		for len(missing) > 0 {
			loadedImports, importErr := loadImports(ctx, options, missing)
			if contextErr := ctx.Err(); contextErr != nil {
				return PackageLoadResult{}, false, contextErr
			}
			if importErr != nil {
				return PackageLoadResult{}, false, nil
			}
			resolved, valid := packageSessionResolvedImports(loadedImports, missing)
			if !valid ||
				!mergePackageSessionResolvedImports(resolvedImports, resolved) {
				return PackageLoadResult{}, false, nil
			}
			if !packageSessionImportGraphWithinLimit(
				variants,
				resolvedImports,
				limits.maxPackages,
			) {
				return PackageLoadResult{}, false, nil
			}
			for _, path := range missing {
				loadedPaths[path] = struct{}{}
			}
			merged, mergeErr := MergePackageSourceSets(sources, loadedImports.Sources)
			if mergeErr != nil {
				return PackageLoadResult{}, false, nil
			}
			sources = merged
			withinLimits, sourceLimitErr := packageSessionSourcesWithinLimits(
				sources,
				options,
			)
			if sourceLimitErr != nil {
				return PackageLoadResult{}, false, sourceLimitErr
			}
			if !withinLimits {
				return PackageLoadResult{}, false, nil
			}
			missing, valid = packageSessionMissingMutableImportSyntax(
				options.Dir,
				resolvedImports,
				loadedPaths,
			)
			if !valid {
				return PackageLoadResult{}, false, nil
			}
		}
		// A resolved import that imports a root, as a helper that a root's
		// test newly imports does, holds its own copy of that root, which
		// the reload below does not replace. A cold load builds the helper
		// over the root, or over its test variant when the test recompiles
		// it, so the edit loads in full (DEVELOP-7472).
		resolved := make([]*packages.Package, 0, len(resolvedImports))
		for _, pkg := range resolvedImports {
			resolved = append(resolved, pkg)
		}
		if importsPackageSessionRoot(variants, resolved) {
			return PackageLoadResult{}, false, nil
		}
		for index, variantMissing := range missingByVariant {
			if len(variantMissing) == 0 {
				continue
			}
			available := make(
				map[string]*packages.Package,
				len(variants[index].availableImports) + len(variantMissing),
			)
			for path, imported := range variants[index].availableImports {
				available[path] = imported
			}
			for _, path := range variantMissing {
				available[path] = resolvedImports[path]
			}
			variants[index].availableImports = available
		}
	}
	withinLimits, limitErr := packageSessionSourcesWithinLimits(sources, options)
	if limitErr != nil {
		return PackageLoadResult{}, false, limitErr
	}
	if !withinLimits {
		return PackageLoadResult{}, false, nil
	}
	dependencyReloadBytes := dependencyBytes
	if len(changedDependencies) > 0 {
		dependencyReloadBytes = make(map[string][]byte, len(dependencyBytes))
		for path, input := range dependencyBytes {
			dependencyReloadBytes[path] = input
		}
		seenImportBytes := make(map[string]struct{})
		importStack := make([]*packages.Package, 0, len(resolvedImports))
		for _, pkg := range resolvedImports {
			importStack = append(importStack, pkg)
		}
		for len(importStack) > 0 {
			pkg := importStack[len(importStack) - 1]
			importStack = importStack[:len(importStack) - 1]
			if pkg == nil || pkg.ID == "" || pkg.PkgPath == "" {
				return PackageLoadResult{}, false, nil
			}
			if _, visited := seenImportBytes[pkg.ID]; visited {
				continue
			}
			seenImportBytes[pkg.ID] = struct{}{}
			if packageSessionDependencyIsMutable(options.Dir, pkg) {
				for _, path := range pkg.CompiledGoFiles {
					path = filepath.Clean(path)
					file, found := sources.Lookup(path)
					if !found || file == nil {
						return PackageLoadResult{}, false, nil
					}
					dependencyReloadBytes[path] = file.Bytes()
				}
			}
			for _, imported := range pkg.Imports {
				importStack = append(importStack, imported)
			}
		}
	}
	// Every package the reload parses goes into one file set, as a cold
	// load's do: the run's SSA builds the roots' variants together and
	// requires it (DEVELOP-7465).
	fileSet := token.NewFileSet()
	freshByID, reusable, dependencyErr := reloadPackageSessionDependencies(
		ctx,
		sourceGoVersion,
		fileSet,
		options.Dir,
		variants,
		dependencyReloadBytes,
		changedDependencies,
		dependencyImports,
		retainedDependencyImports,
		retainedImportGraph,
		resolvedImports,
		options.LoadEffectFacts,
	)
	if dependencyErr != nil || !reusable {
		return PackageLoadResult{}, reusable, dependencyErr
	}
	packages_ := make([]*packages.Package, 0, len(entry.variants))
	for _, variant := range variants {
		root, reusable, err := variant.reload(
			ctx,
			sourceGoVersion,
			fileSet,
			bytesByPath,
			freshByID,
		)
		if err != nil || !reusable {
			return PackageLoadResult{}, reusable, err
		}
		freshByID[root.ID] = root
		packages_ = append(packages_, root)
	}
	// A retained package that an edit newly makes import a root, as a
	// helper of a root's external test, was type-checked against the root
	// from before the reload, so the graph holds two copies of the root.
	// Every run walks its graph for conflicting packages and stops on one;
	// a reload that builds such a graph loads in full instead, as a cold
	// run does (DEVELOP-7473).
	if _, _, err := packageGraphPaths(packages_); err != nil {
		return PackageLoadResult{}, false, nil
	}
	// Declarations are checked against the loaded packages, which an edit
	// to a root changes: a field gains an owning type, such as an alias,
	// or a contracted function goes away. The reused facts never saw it,
	// so they are checked again and a failure loads in full, where it
	// fails as a cold run does (DEVELOP-7442).
	if options.LoadEffectFacts && options.Contracts.HasResolvedDeclarations() {
		if _, err := contracts.Resolve(options.Contracts, effectTypePackages(packages_));
			err != nil {
			return PackageLoadResult{}, false, nil
		}
	}
	effectFacts := cloneNativeEffectFacts(entry.effectFacts)
	// A newly imported package may be named by contracts and library
	// models that the session's facts, resolved against its first import
	// graph, never bound, such as a model's noreturn for a logger's Fatal,
	// and a newly imported local package has no facts yet, so the facts
	// are loaded again as a cold run loads them (DEVELOP-7380).
	fullEffects := len(dependencyImports) > 0 || len(missingSet) > 0
	// The imports' summaries were solved against the roots' writes into
	// other packages' variables, so an edit that changes those writes
	// solves them again. The retained imports keep no syntax to solve,
	// so unless the dependencies reload anyway, the facts load again as
	// a cold run of the edited tree loads them (DEVELOP-7387).
	if options.LoadNilabilityFacts &&
		len(changedDependencies) == 0 &&
		!slices.Equal(
			rootGlobalWrites(packages_, effectModulePrefixes(packages_)),
			effectFacts.rootGlobalWrites,
		) {
		fullEffects = true
	}
	if options.LoadEffectFacts && (len(changedDependencies) > 0 || fullEffects) {
		// A rebuild solves only what a cold load's layers would hold.
		fullEffects = fullEffects || !freshLayersMatchColdLoad(packages_, freshByID)
		var effectErr error
		if fullEffects {
			effectFacts, effectErr = loadNativeEffectFacts(
				ctx,
				options,
				packages_,
				sources,
			)
		} else {
			effectFacts, effectErr = rebuildPackageSessionEffectFacts(
				ctx,
				options,
				packages_,
				sources,
				freshByID,
			)
		}
		if effectErr != nil {
			if contextErr := ctx.Err(); contextErr != nil {
				return PackageLoadResult{}, false, contextErr
			}
			if fullEffects {
				return PackageLoadResult{}, false, nil
			}
			return PackageLoadResult{}, false, effectErr
		}
	}
	return PackageLoadResult{
		Requirement: options.Requirement,
		Tests: loadsEveryTestVariant(options),
		Packages: packages_,
		Diagnostics: []PackageDiagnostic{},
		Sources: sources,
		effectFacts: effectFacts,
		wireTypes: options.Contracts.WireTypes(),
		constrainedTypes: constrainedTypesByPackage(
			packages_,
			options.Contracts.WireTypes(),
		),
		builds: newPackageBuildMemo(),
		overlay: cloneOverlay(options.Overlay),
	}, true, nil
}

func packageSessionSourcesWithinLimits(
	sources PackageSourceSet,
	options PackageLoadOptions,
) (bool, error) {
	limits, err := resolvePackageResourceLimits(options)
	if err != nil {
		return false, err
	}
	paths := sources.Paths()
	if len(paths) > limits.maxSourceFiles {
		return false, nil
	}
	var bytes int64
	for _, path := range paths {
		file, found := sources.Lookup(path)
		if !found || file == nil {
			return false, nil
		}
		if file.ByteSize() > limits.maxSourceBytes - bytes {
			return false, nil
		}
		bytes += file.ByteSize()
	}
	return true, nil
}

func (entry packageSessionEntry) loadDependencySources(
	ctx context.Context,
	options PackageLoadOptions,
) (PackageSourceSet, map[string][]byte, map[string]struct{}, bool, error) {
	if !packageSessionDependencyNamesCurrent(entry.dependencyNames) {
		return PackageSourceSet{}, nil, nil, false, nil
	}
	paths := make([]string, 0, len(entry.mutableDependencyFiles))
	for path := range entry.mutableDependencyFiles {
		paths = append(paths, path)
	}
	slices.Sort(paths)
	files := make(map[string]*source.File, len(paths))
	bytesByPath := make(map[string][]byte, len(paths))
	changed := make(map[string]struct{})
	for _, path := range paths {
		if err := ctx.Err(); err != nil {
			return PackageSourceSet{}, nil, nil, false, err
		}
		input, overlaid := options.Overlay[path]
		if !overlaid {
			var err error
			input, err = source.ReadFile(path)
			if err != nil {
				return PackageSourceSet{}, nil, nil, false, nil
			}
		}
		physical, err := source.Load(path, input)
		if err != nil || physical == nil || !physical.CanFormat() {
			return PackageSourceSet{}, nil, nil, false, nil
		}
		if !slices.Equal(
			packageSessionBuildConstraints(physical),
			entry.mutableDependencyBuildConstraints[path],
		) {
			return PackageSourceSet{}, nil, nil, false, nil
		}
		identity := entry.dependencyInputs[path]
		if !identity.exists || physical.Digest() != identity.digest {
			changed[path] = struct{}{}
		}
		files[path] = physical
		bytesByPath[path] = physical.Bytes()
	}
	for path, expected := range entry.dependencyInputs {
		if _, active := entry.mutableDependencyFiles[path]; active {
			continue
		}
		input, err := source.ReadFile(path)
		if errors.Is(err, os.ErrNotExist) {
			if expected.exists {
				return PackageSourceSet{}, nil, nil, false, nil
			}
			continue
		}
		if err != nil ||
			!expected.exists ||
			source.Digest(sha256.Sum256(input)) != expected.digest {
			return PackageSourceSet{}, nil, nil, false, nil
		}
	}
	return PackageSourceSet{paths: paths, files: files}, bytesByPath, changed, true, nil
}

func packageSessionDependencyNamesCurrent(directories map[string][]string) bool {
	for directory, expected := range directories {
		current, err := packageSessionGoNames(directory)
		if err != nil || !slices.Equal(current, expected) {
			return false
		}
	}
	return true
}

func packageSessionRetainedImports(
	variants []packageSessionVariant,
) (map[string]*packages.Package, bool) {
	result := make(map[string]*packages.Package)
	seen := make(map[string]*packages.Package)
	stack := make([]*packages.Package, 0)
	for _, variant := range variants {
		for _, imported := range variant.root.Imports {
			stack = append(stack, imported)
		}
	}
	for len(stack) > 0 {
		pkg := stack[len(stack) - 1]
		stack = stack[:len(stack) - 1]
		if pkg == nil || pkg.ID == "" || pkg.PkgPath == "" || pkg.Types == nil {
			return nil, false
		}
		if previous, visited := seen[pkg.ID]; visited {
			if previous.PkgPath != pkg.PkgPath || previous.Types != pkg.Types {
				return nil, false
			}
			continue
		}
		seen[pkg.ID] = pkg
		if previous := result[pkg.PkgPath];
			previous != nil && (previous.ID != pkg.ID || previous.Types != pkg.Types) {
			return nil, false
		}
		result[pkg.PkgPath] = pkg
		for _, imported := range pkg.Imports {
			stack = append(stack, imported)
		}
	}
	return result, true
}

func packageSessionDependencyAddedImports(
	variants []packageSessionVariant,
	available map[string]*packages.Package,
	bytesByPath map[string][]byte,
	changedPaths map[string]struct{},
) (map[string][]string, map[string]*packages.Package, bool) {
	changedPackages := make(map[string]*packages.Package)
	seen := make(map[string]struct{})
	stack := make([]*packages.Package, 0)
	for _, variant := range variants {
		for _, imported := range variant.root.Imports {
			stack = append(stack, imported)
		}
	}
	for len(stack) > 0 {
		pkg := stack[len(stack) - 1]
		stack = stack[:len(stack) - 1]
		if pkg == nil || pkg.ID == "" || pkg.PkgPath == "" || pkg.Name == "" {
			return nil, nil, false
		}
		if _, visited := seen[pkg.ID]; visited {
			continue
		}
		seen[pkg.ID] = struct{}{}
		for _, path := range pkg.GoFiles {
			if _, changed := changedPaths[filepath.Clean(path)]; changed {
				changedPackages[pkg.ID] = pkg
				break
			}
		}
		for _, imported := range pkg.Imports {
			stack = append(stack, imported)
		}
	}
	ids := make([]string, 0, len(changedPackages))
	for id := range changedPackages {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	result := make(map[string][]string)
	retained := make(map[string]*packages.Package)
	for _, id := range ids {
		pkg := changedPackages[id]
		added, valid := packageSessionMissingImports(
			pkg.Name,
			pkg.PkgPath,
			pkg.CompiledGoFiles,
			pkg.Imports,
			bytesByPath,
		)
		if !valid {
			return nil, nil, false
		}
		if len(added) == 0 {
			continue
		}
		for _, path := range added {
			imported := available[path]
			if imported == nil || !packageSessionImportAllowed(pkg.PkgPath, path) {
				continue
			}
			if previous := retained[path];
				previous != nil &&
					(previous.ID != imported.ID ||
						previous.Types != imported.Types) {
				return nil, nil, false
			}
			retained[path] = imported
		}
		result[id] = added
	}
	return result, retained, true
}

func addPackageSessionImportGraph(
	target map[string]*packages.Package,
	roots map[string]*packages.Package,
) bool {
	paths := make([]string, 0, len(roots))
	for path := range roots {
		paths = append(paths, path)
	}
	slices.Sort(paths)
	stack := make([]*packages.Package, 0, len(paths))
	for index := len(paths) - 1; index >= 0; index-- {
		stack = append(stack, roots[paths[index]])
	}
	for len(stack) > 0 {
		pkg := stack[len(stack) - 1]
		stack = stack[:len(stack) - 1]
		if pkg == nil || pkg.ID == "" || pkg.PkgPath == "" || pkg.Types == nil {
			return false
		}
		if existing := target[pkg.ID]; existing != nil {
			if existing.PkgPath != pkg.PkgPath {
				return false
			}
			continue
		}
		target[pkg.ID] = pkg
		imports := make([]string, 0, len(pkg.Imports))
		for path := range pkg.Imports {
			imports = append(imports, path)
		}
		slices.Sort(imports)
		for index := len(imports) - 1; index >= 0; index-- {
			stack = append(stack, pkg.Imports[imports[index]])
		}
	}
	return true
}

func reconcilePackageSessionImportGraph(
	ctx context.Context,
	sourceGoVersion string,
	fileSet *token.FileSet,
	projectRoot string,
	roots map[string]*packages.Package,
	retained map[string]*packages.Package,
	bytesByPath map[string][]byte,
) (map[string]*packages.Package, bool, error) {
	freshByID := make(map[string]*packages.Package)
	if !addPackageSessionImportGraph(freshByID, roots) {
		return nil, false, nil
	}
	for path, pkg := range retained {
		if pkg == nil || pkg.PkgPath != path || pkg.ID == "" || pkg.Types == nil {
			return nil, false, nil
		}
		if loaded := freshByID[pkg.ID]; loaded != nil {
			if loaded.PkgPath != path {
				return nil, false, nil
			}
			freshByID[pkg.ID] = pkg
		}
	}
	type visitState uint8
	const (
		visitActive visitState = iota + 1
		visitComplete
	)
	states := make(map[string]visitState)
	var reconcile func(*packages.Package) (bool, error)
	reconcile = func(pkg *packages.Package) (bool, error) {
		if pkg == nil || pkg.ID == "" || pkg.PkgPath == "" || pkg.Types == nil {
			return false, nil
		}
		if retainedPkg := retained[pkg.PkgPath]; retainedPkg != nil {
			if retainedPkg.ID != pkg.ID || retainedPkg.Types == nil {
				return false, nil
			}
			freshByID[pkg.ID] = retainedPkg
			states[pkg.ID] = visitComplete
			return true, nil
		}
		switch states[pkg.ID] {
		case visitActive:
			return false, nil
		case visitComplete:
			return true, nil
		}
		states[pkg.ID] = visitActive
		if !packageSessionDependencyIsMutable(projectRoot, pkg) {
			states[pkg.ID] = visitComplete
			return true, nil
		}
		paths := make([]string, 0, len(pkg.Imports))
		for path := range pkg.Imports {
			paths = append(paths, path)
		}
		slices.Sort(paths)
		available := make(map[string]*packages.Package, len(paths))
		for _, path := range paths {
			imported := pkg.Imports[path]
			if retainedPkg := retained[path];
				retainedPkg != nil &&
					packageSessionImportAllowed(pkg.PkgPath, path) {
				if retainedPkg.ID != imported.ID || retainedPkg.Types == nil {
					return false, nil
				}
				available[path] = retainedPkg
				continue
			}
			valid, err := reconcile(imported)
			if err != nil || !valid {
				return valid, err
			}
			available[path] = imported
		}
		fresh, valid, err := reloadPackageSessionPackage(
			ctx,
			sourceGoVersion,
			fileSet,
			pkg,
			bytesByPath,
			freshByID,
			available,
		)
		if err != nil || !valid {
			return valid, err
		}
		freshByID[pkg.ID] = fresh
		states[pkg.ID] = visitComplete
		return true, nil
	}
	paths := make([]string, 0, len(roots))
	for path := range roots {
		paths = append(paths, path)
	}
	slices.Sort(paths)
	for _, path := range paths {
		valid, err := reconcile(roots[path])
		if err != nil || !valid {
			return nil, valid, err
		}
	}
	return freshByID, true, nil
}

func reloadPackageSessionDependencies(
	ctx context.Context,
	sourceGoVersion string,
	fileSet *token.FileSet,
	projectRoot string,
	variants []packageSessionVariant,
	bytesByPath map[string][]byte,
	changedPaths map[string]struct{},
	addedImports map[string][]string,
	retainedImports map[string]*packages.Package,
	retainedGraph map[string]*packages.Package,
	resolvedImports map[string]*packages.Package,
	refreshAllMutable bool,
) (map[string]*packages.Package, bool, error) {
	if len(changedPaths) == 0 {
		return map[string]*packages.Package{}, true, nil
	}
	freshByID, valid, err := reconcilePackageSessionImportGraph(
		ctx,
		sourceGoVersion,
		fileSet,
		projectRoot,
		resolvedImports,
		retainedGraph,
		bytesByPath,
	)
	if err != nil || !valid {
		return nil, valid, err
	}
	additionalImports := make(map[string]map[string]*packages.Package, len(addedImports))
	for id, paths := range addedImports {
		available := make(map[string]*packages.Package, len(paths))
		for _, path := range paths {
			imported := retainedImports[path]
			if imported == nil {
				imported = resolvedImports[path]
			}
			if imported == nil {
				return nil, false, nil
			}
			available[path] = imported
		}
		additionalImports[id] = available
	}
	directlyChanged := make(map[string]struct{})
	seen := make(map[string]struct{})
	stack := make([]*packages.Package, 0)
	for _, variant := range variants {
		for _, imported := range variant.root.Imports {
			stack = append(stack, imported)
		}
	}
	for len(stack) > 0 {
		pkg := stack[len(stack) - 1]
		stack = stack[:len(stack) - 1]
		if pkg == nil || pkg.ID == "" {
			return nil, false, nil
		}
		if _, visited := seen[pkg.ID]; visited {
			continue
		}
		seen[pkg.ID] = struct{}{}
		for _, path := range pkg.GoFiles {
			if _, changed := changedPaths[filepath.Clean(path)]; changed {
				directlyChanged[pkg.ID] = struct{}{}
			}
		}
		if refreshAllMutable && packageSessionDependencyIsMutable(projectRoot, pkg) {
			directlyChanged[pkg.ID] = struct{}{}
		}
		for _, imported := range pkg.Imports {
			stack = append(stack, imported)
		}
	}
	if len(directlyChanged) == 0 {
		return nil, false, nil
	}
	type visitState uint8
	const (
		visitActive visitState = iota + 1
		visitComplete
	)
	states := make(map[string]visitState)
	impacted := make(map[string]bool)
	var refresh func(*packages.Package) (bool, bool, error)
	refresh = func(pkg *packages.Package) (bool, bool, error) {
		if pkg == nil || pkg.ID == "" {
			return false, false, nil
		}
		switch states[pkg.ID] {
		case visitActive:
			return false, false, nil
		case visitComplete:
			return impacted[pkg.ID], true, nil
		}
		states[pkg.ID] = visitActive
		changed := false
		if _, direct := directlyChanged[pkg.ID]; direct {
			changed = true
		}
		paths := make([]string, 0, len(pkg.Imports))
		for path := range pkg.Imports {
			paths = append(paths, path)
		}
		slices.Sort(paths)
		for _, path := range paths {
			importChanged, valid, err := refresh(pkg.Imports[path])
			if err != nil || !valid {
				return false, valid, err
			}
			changed = changed || importChanged
		}
		if changed {
			if !packageSessionDependencyIsMutable(projectRoot, pkg) {
				return false, false, nil
			}
			fresh, valid, err := reloadPackageSessionPackage(
				ctx,
				sourceGoVersion,
				fileSet,
				pkg,
				bytesByPath,
				freshByID,
				additionalImports[pkg.ID],
			)
			if err != nil || !valid {
				return false, valid, err
			}
			freshByID[pkg.ID] = fresh
		}
		states[pkg.ID] = visitComplete
		impacted[pkg.ID] = changed
		return changed, true, nil
	}
	for _, variant := range variants {
		paths := make([]string, 0, len(variant.root.Imports))
		for path := range variant.root.Imports {
			paths = append(paths, path)
		}
		slices.Sort(paths)
		for _, path := range paths {
			_, valid, err := refresh(variant.root.Imports[path])
			if err != nil || !valid {
				return nil, valid, err
			}
		}
	}
	return freshByID, true, nil
}

// freshLayersMatchColdLoad reports whether the fresh local packages a
// session rebuild solves are the layers a cold load would load. A cold load
// loads its layers without tests, so a local package recompiled for a
// root's test, such as a helper an external test imports that imports the
// root, is a layer only as its ordinary package; and it loads every package
// under the roots' modules that they import, which the session refreshes
// only when it can change. Otherwise the session loads the facts as a cold
// load does.
func freshLayersMatchColdLoad(
	roots []*packages.Package,
	freshByID map[string]*packages.Package,
) bool {
	isRoot := make(map[string]bool, len(roots))
	for _, root := range roots {
		if root != nil {
			isRoot[root.ID] = true
		}
	}
	freshPaths := make(map[string]bool, len(freshByID))
	for id, pkg := range freshByID {
		if pkg != nil && !isRoot[id] && pkg.ForTest != "" {
			return false
		}
		if pkg != nil {
			freshPaths[pkg.PkgPath] = true
		}
	}
	// A cold load's layers are every package under the roots' modules that
	// they import, such as a versioned module nested under the main
	// module's path; one the session never refreshed would drop out.
	seen := make(map[string]struct{}, len(roots))
	for _, root := range roots {
		if root != nil {
			seen[root.PkgPath] = struct{}{}
		}
	}
	closure, err := localEffectClosure(roots, effectModulePrefixes(roots), seen)
	if err != nil {
		return false
	}
	inClosure := make(map[string]bool, len(closure))
	for _, path := range closure {
		if !freshPaths[path] {
			return false
		}
		inClosure[path] = true
	}
	// Nor does a cold load solve a local package the roots reach only
	// through a third-party one, such as a vendored package importing the
	// main module, which the session refreshes anyway.
	prefixes := effectModulePrefixes(roots)
	for id, pkg := range freshByID {
		if pkg != nil &&
			!isRoot[id] &&
			effectPathWithinModules(pkg.PkgPath, prefixes) &&
			!inClosure[pkg.PkgPath] {
			return false
		}
	}
	return true
}

func rebuildPackageSessionEffectFacts(
	ctx context.Context,
	options PackageLoadOptions,
	roots []*packages.Package,
	rootSources PackageSourceSet,
	freshByID map[string]*packages.Package,
) (*nativeEffectFacts, error) {
	facts := newNativeEffectFacts()
	resolved, err := contracts.Resolve(options.Contracts, effectTypePackages(roots))
	if err != nil {
		return nil, fmt.Errorf("resolve incremental project semantic contracts: %w", err)
	}
	facts.addContracts(resolved)
	goVersion, err := goCommandVersion(ctx, options)
	if err != nil {
		return nil, err
	}
	modelSet, err := resolveNilabilityModelsFor(goVersion, roots)
	if err != nil {
		return nil, err
	}
	facts.addModelNoReturns(modelSet, resolved)
	facts.addModelReturnStates(modelSet)
	if options.LoadNilabilityFacts {
		facts.contracts = resolved
		facts.models = modelSet
	}
	prefixes := effectModulePrefixes(roots)
	selected := make([]*packages.Package, 0, len(freshByID))
	seen := make(map[string]struct{})
	rootIDs := make(map[string]struct{}, len(roots))
	for _, root := range roots {
		if root != nil {
			rootIDs[root.ID] = struct{}{}
		}
	}
	for id, pkg := range freshByID {
		if pkg == nil || pkg.ID != id || !effectPathWithinModules(pkg.PkgPath, prefixes) {
			continue
		}
		if _, root := rootIDs[pkg.ID]; root {
			continue
		}
		if _, duplicate := seen[pkg.ID]; duplicate {
			continue
		}
		seen[pkg.ID] = struct{}{}
		selected = append(selected, pkg)
	}
	slices.SortFunc(
		selected,
		func(left, right *packages.Package) int {
			if compared := strings.Compare(left.PkgPath, right.PkgPath); compared != 0 {
				return compared
			}
			return strings.Compare(left.ID, right.ID)
		},
	)
	// This never solves a fresh non-root test variant, which
	// freshLayersMatchColdLoad rejects, sending the session to a cold load.
	// The fresh local packages are the layers a cold load would load, so
	// they are solved the same way: each layer's own contracts and models,
	// the layers' digest and nilability marks, test variants and writes to
	// other packages' variables (DEVELOP-7425).
	var layers [][]*packages.Package
	if len(selected) > 0 {
		layers = [][]*packages.Package{selected}
	}
	if err := solveNativeEffectLayers(
		ctx,
		options,
		goVersion,
		roots,
		rootSources,
		prefixes,
		layers,
		nil,
		facts,
		true,
	);
		err != nil {
		return nil, err
	}
	return facts, nil
}

func reloadPackageSessionPackage(
	ctx context.Context,
	sourceGoVersion string,
	fileSet *token.FileSet,
	pkg *packages.Package,
	bytesByPath map[string][]byte,
	freshByID map[string]*packages.Package,
	additionalImports map[string]*packages.Package,
) (*packages.Package, bool, error) {
	if pkg == nil || pkg.TypesSizes == nil || len(pkg.CompiledGoFiles) == 0 {
		return nil, false, nil
	}
	syntax := make([]*ast.File, 0, len(pkg.CompiledGoFiles))
	usedImports := make(map[string]*packages.Package)
	availableImports := make(
		map[string]*packages.Package,
		len(pkg.Imports) + len(additionalImports),
	)
	for path, imported := range pkg.Imports {
		availableImports[path] = imported
	}
	for path, imported := range additionalImports {
		if imported == nil {
			return nil, false, nil
		}
		availableImports[path] = imported
	}
	importer := packageSessionImporter{packages: availableImports, freshByID: freshByID}
	for _, path := range pkg.CompiledGoFiles {
		if err := ctx.Err(); err != nil {
			return nil, false, err
		}
		input, found := bytesByPath[filepath.Clean(path)]
		if !found {
			return nil, false, nil
		}
		parsed, err := parser.ParseFile(
			fileSet,
			path,
			input,
			parser.ParseComments | parser.SkipObjectResolution,
		)
		if err != nil ||
			parsed == nil ||
			parsed.Name == nil ||
			parsed.Name.Name != pkg.Name {
			return nil, false, nil
		}
		for _, specification := range parsed.Imports {
			importPath, err := strconv.Unquote(specification.Path.Value)
			if err != nil || importPath == "C" {
				return nil, false, nil
			}
			imported := importer.packageFor(importPath)
			if imported == nil || imported.Types == nil {
				return nil, false, nil
			}
			usedImports[importPath] = imported
		}
		syntax = append(syntax, parsed)
	}
	information := newPackageSessionTypesInfo()
	configuration := types.Config{
		Importer: importer,
		Sizes: pkg.TypesSizes,
		GoVersion: packageSessionGoVersion(sourceGoVersion),
	}
	checked, typeErr := configuration.Check(pkg.PkgPath, fileSet, syntax, information)
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	if typeErr != nil || checked == nil {
		return nil, false, nil
	}
	fresh := *pkg
	fresh.Types = checked
	fresh.Fset = fileSet
	fresh.Syntax = syntax
	fresh.TypesInfo = information
	fresh.Imports = usedImports
	fresh.Errors = nil
	fresh.TypeErrors = nil
	fresh.IllTyped = false
	return &fresh, true, nil
}

func newPackageSessionTypesInfo() *types.Info {
	return &types.Info{
		Types: make(map[ast.Expr]types.TypeAndValue),
		Instances: make(map[*ast.Ident]types.Instance),
		Defs: make(map[*ast.Ident]types.Object),
		Uses: make(map[*ast.Ident]types.Object),
		Implicits: make(map[ast.Node]types.Object),
		Scopes: make(map[ast.Node]*types.Scope),
		Selections: make(map[*ast.SelectorExpr]*types.Selection),
		FileVersions: make(map[*ast.File]string),
	}
}

func (variant packageSessionVariant) missingImports(
	bytesByPath map[string][]byte,
) ([]string, bool) {
	return packageSessionMissingImports(
		variant.root.Name,
		variant.root.PkgPath,
		variant.root.CompiledGoFiles,
		variant.availableImports,
		bytesByPath,
	)
}

func packageSessionMissingImports(
	packageName string,
	packagePath string,
	compiledFiles []string,
	availableImports map[string]*packages.Package,
	bytesByPath map[string][]byte,
) ([]string, bool) {
	missing := make([]string, 0)
	seen := make(map[string]struct{})
	for _, path := range compiledFiles {
		input, found := bytesByPath[filepath.Clean(path)]
		if !found {
			return nil, false
		}
		parsed, err := parser.ParseFile(
			token.NewFileSet(),
			path,
			input,
			parser.ImportsOnly | parser.SkipObjectResolution,
		)
		if err != nil ||
			parsed == nil ||
			parsed.Name == nil ||
			parsed.Name.Name != packageName {
			return nil, false
		}
		for _, specification := range parsed.Imports {
			importPath, unquoteErr := strconv.Unquote(specification.Path.Value)
			if unquoteErr != nil || importPath == "C" {
				return nil, false
			}
			if availableImports[importPath] != nil {
				continue
			}
			if !packageSessionImportAllowed(packagePath, importPath) {
				return nil, false
			}
			if _, found := seen[importPath]; found {
				continue
			}
			seen[importPath] = struct{}{}
			missing = append(missing, importPath)
		}
	}
	slices.Sort(missing)
	return missing, true
}

func (variant packageSessionVariant) reload(
	ctx context.Context,
	sourceGoVersion string,
	fileSet *token.FileSet,
	bytesByPath map[string][]byte,
	freshByID map[string]*packages.Package,
) (*packages.Package, bool, error) {
	syntax := make([]*ast.File, 0, len(variant.root.CompiledGoFiles))
	usedImports := make(map[string]*packages.Package)
	importer := packageSessionImporter{packages: variant.availableImports, freshByID: freshByID}
	for _, path := range variant.root.CompiledGoFiles {
		if err := ctx.Err(); err != nil {
			return nil, false, err
		}
		input, found := bytesByPath[path]
		if !found {
			return nil, false, nil
		}
		parsed, parseErr := parser.ParseFile(
			fileSet,
			path,
			input,
			parser.ParseComments | parser.SkipObjectResolution,
		)
		if parseErr != nil ||
			parsed == nil ||
			parsed.Name == nil ||
			parsed.Name.Name != variant.root.Name {
			return nil, false, nil
		}
		for _, specification := range parsed.Imports {
			importPath, unquoteErr := strconv.Unquote(specification.Path.Value)
			if unquoteErr != nil || importPath == "C" {
				return nil, false, nil
			}
			imported := importer.packageFor(importPath)
			if imported == nil || imported.Types == nil {
				return nil, false, nil
			}
			usedImports[importPath] = imported
		}
		syntax = append(syntax, parsed)
	}
	information := &types.Info{
		Types: make(map[ast.Expr]types.TypeAndValue),
		Instances: make(map[*ast.Ident]types.Instance),
		Defs: make(map[*ast.Ident]types.Object),
		Uses: make(map[*ast.Ident]types.Object),
		Implicits: make(map[ast.Node]types.Object),
		Scopes: make(map[ast.Node]*types.Scope),
		Selections: make(map[*ast.SelectorExpr]*types.Selection),
		FileVersions: make(map[*ast.File]string),
	}
	configuration := types.Config{
		Importer: importer,
		Sizes: variant.root.TypesSizes,
		GoVersion: packageSessionGoVersion(sourceGoVersion),
	}
	checked, typeErr := configuration.Check(variant.root.PkgPath, fileSet, syntax, information)
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	if typeErr != nil || checked == nil {
		return nil, false, nil
	}
	root := variant.root
	root.Types = checked
	root.Fset = fileSet
	root.Syntax = syntax
	root.TypesInfo = information
	root.Imports = usedImports
	root.Errors = nil
	root.TypeErrors = nil
	root.IllTyped = false
	return &root, true, nil
}

func packageSessionBuildConstraints(file *source.File) []packageSessionBuildConstraint {
	if file == nil {
		return nil
	}
	result := make([]packageSessionBuildConstraint, 0)
	for _, directive := range file.Directives() {
		if directive.Kind == source.DirectiveBuildConstraint {
			result = append(
				result,
				packageSessionBuildConstraint{
					offset: directive.Range.Start,
					// Raw slices the whole file's text; a clone keeps
					// the session entry from holding all of it.
					raw: strings.Clone(directive.Raw),
				},
			)
		}
	}
	return result
}

type packageSessionImporter struct {
	packages map[string]*packages.Package
	freshByID map[string]*packages.Package
}

func (i packageSessionImporter) packageFor(path string) *packages.Package {
	imported := i.packages[path]
	if imported == nil {
		return nil
	}
	if fresh := i.freshByID[imported.ID]; fresh != nil {
		return fresh
	}
	return imported
}

func (i packageSessionImporter) Import(path string) (*types.Package, error) {
	return i.ImportFrom(path, "", 0)
}

func (i packageSessionImporter) ImportFrom(
	path string,
	directory string,
	mode types.ImportMode,
) (*types.Package, error) {
	if imported := i.packageFor(path); imported != nil && imported.Types != nil {
		return imported.Types, nil
	}
	return nil, fmt.Errorf("incremental package import %q is unavailable", path)
}

var _ types.ImporterFrom = packageSessionImporter{}

func packageSessionGoVersion(value string) string {
	if value == "" {
		return ""
	}
	if !strings.HasPrefix(value, "go") {
		value = "go" + value
	}
	return goversion.Lang(value)
}

func packageSessionGoNames(directory string) ([]string, error) {
	entries, err := os.ReadDir(directory)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0)
	for _, entry := range entries {
		if filepath.Ext(entry.Name()) == ".go" {
			names = append(names, entry.Name())
		}
	}
	slices.Sort(names)
	return names, nil
}

func packageSessionLoadedGoNames(pkg *packages.Package) []string {
	if pkg == nil {
		return nil
	}
	names := make([]string, 0, len(pkg.GoFiles) + len(pkg.IgnoredFiles))
	for _, path := range append(slices.Clone(pkg.GoFiles), pkg.IgnoredFiles...) {
		if filepath.Ext(path) == ".go" {
			names = append(names, filepath.Base(path))
		}
	}
	slices.Sort(names)
	return slices.Compact(names)
}

func capturePackageSessionControlFiles(
	projectRoot string,
	packageDirectory string,
) (map[string]packageSessionFileIdentity, error) {
	paths := []string{
		filepath.Join(projectRoot, "go.mod"),
		filepath.Join(projectRoot, "go.sum"),
		filepath.Join(projectRoot, "go.work"),
		filepath.Join(projectRoot, "go.work.sum"),
	}
	moduleRoot := packageDirectory
	for {
		_, err := source.ReadFile(filepath.Join(moduleRoot, "go.mod"))
		if err == nil {
			paths = append(
				paths,
				filepath.Join(moduleRoot, "go.mod"),
				filepath.Join(moduleRoot, "go.sum"),
			)
			break
		}
		if !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		parent := filepath.Dir(moduleRoot)
		if parent == moduleRoot {
			break
		}
		moduleRoot = parent
	}
	result := make(map[string]packageSessionFileIdentity)
	for _, path := range paths {
		if _, duplicate := result[path]; duplicate {
			continue
		}
		contents, err := source.ReadFile(path)
		if errors.Is(err, os.ErrNotExist) {
			result[path] = packageSessionFileIdentity{}
			continue
		}
		if err != nil {
			return nil, err
		}
		result[path] = packageSessionFileIdentity{
			digest: source.Digest(sha256.Sum256(contents)),
			exists: true,
		}
	}
	return result, nil
}

func equalPackageSessionControlFiles(left, right map[string]packageSessionFileIdentity) bool {
	if len(left) != len(right) {
		return false
	}
	for path, identity := range left {
		if right[path] != identity {
			return false
		}
	}
	return true
}

func capturePackageSessionDependencies(
	sources PackageSourceSet,
	files map[string]struct{},
	ignoredFiles map[string]struct{},
	directories map[string][]string,
	overlay map[string][]byte,
) (map[string]packageSessionFileIdentity, map[string][]string, error) {
	inputs := make(map[string]packageSessionFileIdentity)
	for path := range files {
		contents, overlaid := overlay[path]
		if !overlaid {
			var err error
			contents, err = source.ReadFile(path)
			if errors.Is(err, os.ErrNotExist) && filepath.Base(path) == "go.sum" {
				inputs[path] = packageSessionFileIdentity{}
				continue
			}
			if err != nil {
				return nil, nil, err
			}
		}
		digest := source.Digest(sha256.Sum256(contents))
		file, found := sources.Lookup(path)
		if filepath.Ext(path) == ".go" && !found {
			return nil, nil, fmt.Errorf(
				"mutable dependency source %q was not captured by the package load",
				path,
			)
		}
		if found && file.Digest() != digest {
			return nil, nil, fmt.Errorf(
				"mutable dependency %q changed during package load",
				path,
			)
		}
		inputs[path] = packageSessionFileIdentity{digest: digest, exists: true}
	}
	for path := range ignoredFiles {
		contents, err := source.ReadFile(path)
		if err != nil {
			return nil, nil, err
		}
		inputs[path] = packageSessionFileIdentity{
			digest: source.Digest(sha256.Sum256(contents)),
			exists: true,
		}
	}
	names := make(map[string][]string)
	for directory, expected := range directories {
		current, err := packageSessionGoNames(directory)
		if err != nil {
			return nil, nil, err
		}
		if !slices.Equal(current, expected) {
			return nil, nil, fmt.Errorf(
				"mutable dependency Go-file membership changed during package load",
			)
		}
		names[directory] = current
	}
	return inputs, names, nil
}

func capturePackageSessionFiles(
	directory string,
	paths []string,
) (map[string]packageSessionFileIdentity, error) {
	result := make(map[string]packageSessionFileIdentity, len(paths))
	for _, path := range paths {
		path = filepath.Clean(path)
		if !filepath.IsAbs(path) || filepath.Dir(path) != directory {
			return nil, fmt.Errorf(
				"package session file %q is outside %q",
				path,
				directory,
			)
		}
		contents, err := source.ReadFile(path)
		if err != nil {
			return nil, err
		}
		result[path] = packageSessionFileIdentity{
			digest: source.Digest(sha256.Sum256(contents)),
			exists: true,
		}
	}
	return result, nil
}

func packageSessionDependenciesCurrent(
	inputs map[string]packageSessionFileIdentity,
	directories map[string][]string,
) bool {
	for path, expected := range inputs {
		contents, err := source.ReadFile(path)
		if err != nil ||
			!expected.exists ||
			source.Digest(sha256.Sum256(contents)) != expected.digest {
			return false
		}
	}
	for directory, expected := range directories {
		current, err := packageSessionGoNames(directory)
		if err != nil || !slices.Equal(current, expected) {
			return false
		}
	}
	return true
}

func packageSessionPathWithin(root, path string) bool {
	relative, err := filepath.Rel(root, path)
	return err == nil &&
		relative != ".." &&
		!strings.HasPrefix(relative, ".." + string(filepath.Separator))
}

// retainsStaleRootCopy reports whether a package the roots reach, other
// than a root, imports a root, as a helper that a root's test recompiles
// (helper [p.test]) or a helper that p's external test imports does. A
// session re-type-checks only the roots after a root edit, so such a
// package would keep the root from before the edit, with its types and
// facts. A session with one is not kept, so every run loads in full
// (DEVELOP-7454).
func retainsStaleRootCopy(variants []packageSessionVariant) bool {
	from := make([]*packages.Package, len(variants))
	for index := range variants {
		from[index] = &variants[index].root
	}
	return importsPackageSessionRoot(variants, from)
}

// importsPackageSessionRoot reports whether a package reachable from
// from, other than one of the variants' roots, imports a root. Such a
// package was type-checked against a copy of the root that the session's
// reload of the roots does not replace.
func importsPackageSessionRoot(variants []packageSessionVariant, from []*packages.Package) bool {
	roots := make(map[string]bool, len(variants))
	for _, variant := range variants {
		roots[variant.root.ID] = true
	}
	found := false
	packages.Visit(
		from,
		nil,
		func(pkg *packages.Package) {
			if roots[pkg.ID] {
				return
			}
			for _, dependency := range pkg.Imports {
				found = found || roots[dependency.ID]
			}
		},
	)
	return found
}
