package analysis

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"path/filepath"
	"slices"
	"strings"

	"github.com/faustbrian/glippy/internal/cache"
	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/source"
)

// syntaxResultCache keeps files' syntax-rule diagnostics under their paths
// and contents, with the run's rules and configuration. Syntax rules see
// only the file they report on, so files with the same contents report the
// same again. Each entry holds a chunk of one directory's files, about
// syntaxChunkSpread of them, so the store's entry count stays well below
// the number of files while an edit re-checks only the edited file's
// chunk.
type syntaxResultCache struct {
	store *cache.Store
	keyInput cache.KeyInput
	ruleIdentity cache.Digest
}

// newSyntaxResultCache returns the run's syntax result cache, or nil for an
// uncached run. It needs no whole-run key, so a run that cannot be keyed
// as a whole, such as one right after a save, still reuses the results of
// its unchanged files.
func newSyntaxResultCache(
	plan *packageCachePlan,
	options PackageLoadOptions,
	ruleIdentity cache.Digest,
) *syntaxResultCache {
	if plan == nil {
		return nil
	}
	return &syntaxResultCache{
		store: plan.options.Store,
		keyInput: plan.keyInput(options),
		ruleIdentity: ruleIdentity,
	}
}

type syntaxCacheEntry struct {
	Files []syntaxCacheFile `json:"files"`
}

type syntaxCacheFile struct {
	Path string `json:"path"`
	Diagnostics []persistedDiagnostic `json:"diagnostics"`
}

// run returns each file's syntax-rule diagnostics by path, restoring a
// chunk's from the cache when they are kept and each is still exactly
// what its rule reports at that place now.
func (c *syntaxResultCache) run(
	ctx context.Context,
	files []*source.File,
	registry *rules.Registry,
	selection []rules.Selection,
) (map[string][]rules.Diagnostic, error) {
	byPath := make(map[string][]rules.Diagnostic, len(files))
	if c == nil || len(selection) == 0 {
		for _, file := range files {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			diagnostics, err := RunSyntax(ctx, file, registry, selection)
			if err != nil {
				return nil, err
			}
			byPath[file.Path()] = diagnostics
		}
		return byPath, nil
	}
	directories := make(map[string][]*source.File)
	for _, file := range files {
		directory := filepath.Dir(file.Path())
		directories[directory] = append(directories[directory], file)
	}
	names := make([]string, 0, len(directories))
	for directory := range directories {
		names = append(names, directory)
	}
	slices.Sort(names)
	for _, directory := range names {
		for _, chunk := range syntaxChunks(directories[directory]) {
			if err := c.runChunk(ctx, chunk, registry, selection, byPath); err != nil {
				return nil, err
			}
		}
	}
	return byPath, nil
}

// syntaxChunkSpread is the average number of files in a chunk.
const syntaxChunkSpread = 16

// syntaxChunks splits a directory's files, sorted by path, into chunks that
// end after each file whose path hashes to a multiple of syntaxChunkSpread.
// A chunk's bounds depend only on its own files' paths, so editing a file
// changes only the chunk that holds it, and adding or removing one changes
// at most that chunk and the next.
func syntaxChunks(files []*source.File) [][]*source.File {
	files = slices.Clone(files)
	slices.SortFunc(
		files,
		func(left, right *source.File) int {
			return strings.Compare(left.Path(), right.Path())
		},
	)
	var chunks [][]*source.File
	start := 0
	for index, file := range files {
		hash := fnv.New32a()
		_, _ = hash.Write([]byte(file.Path()))
		if hash.Sum32() % syntaxChunkSpread == 0 || index == len(files) - 1 {
			chunks = append(chunks, files[start:index + 1])
			start = index + 1
		}
	}
	return chunks
}

// runChunk restores or runs the syntax rules of one chunk of files.
func (c *syntaxResultCache) runChunk(
	ctx context.Context,
	files []*source.File,
	registry *rules.Registry,
	selection []rules.Selection,
	byPath map[string][]rules.Diagnostic,
) error {
	input := c.keyInput
	input.Namespace = "syntax-results-v1"
	input.Components = make([]cache.Component, 0, len(files) + 1)
	for _, file := range files {
		input.Components = append(
			input.Components,
			cache.Component{
				Kind: cache.ComponentSource,
				Identity: file.Path(),
				Digest: cache.Digest(file.Digest()),
			},
		)
	}
	input.Components = append(
		input.Components,
		cache.Component{
			Kind: cache.ComponentBuildSelection,
			Identity: "rules",
			Digest: c.ruleIdentity,
		},
	)
	key, err := cache.BuildKey(input)
	if err != nil {
		return fmt.Errorf("build syntax result key: %w", err)
	}
	statistics := statisticsFromContext(ctx)
	encoded, found, err := c.store.Get(ctx, key)
	if err != nil {
		return fmt.Errorf("read syntax result cache: %w", err)
	}
	invalidHit := false
	if found {
		if restored, ok := restoreSyntaxEntry(encoded, files, registry, selection); ok {
			statistics.recordCacheLookup(true, false)
			for path, diagnostics := range restored {
				byPath[path] = diagnostics
			}
			return nil
		}
		invalidHit = true
		statistics.recordCacheLookup(false, true)
	} else {
		statistics.recordCacheLookup(false, false)
	}
	entry := syntaxCacheEntry{Files: make([]syntaxCacheFile, len(files))}
	for index, file := range files {
		if err := ctx.Err(); err != nil {
			return err
		}
		diagnostics, err := RunSyntax(ctx, file, registry, selection)
		if err != nil {
			return err
		}
		byPath[file.Path()] = diagnostics
		persisted := make([]persistedDiagnostic, len(diagnostics))
		for position, diagnostic := range diagnostics {
			persisted[position] = persistDiagnostic(diagnostic)
		}
		entry.Files[index] = syntaxCacheFile{Path: file.Path(), Diagnostics: persisted}
	}
	payload, err := json.Marshal(entry)
	if err != nil {
		return fmt.Errorf("encode syntax results: %w", err)
	}
	if len(payload) > cache.MaxEntrySize {
		return nil
	}
	if err := c.store.Put(ctx, key, payload); err != nil {
		// The store keeps the first entry under a key; one that no longer
		// restores stays in place and the chunk is checked each run.
		if !invalidHit || !errors.Is(err, cache.ErrConflict) {
			return fmt.Errorf("write syntax result cache: %w", err)
		}
		return nil
	}
	statistics.recordCacheWrite()
	return nil
}

// restoreSyntaxEntry restores a chunk's kept results when they cover
// exactly its current files and every diagnostic validates against them.
func restoreSyntaxEntry(
	encoded []byte,
	files []*source.File,
	registry *rules.Registry,
	selection []rules.Selection,
) (map[string][]rules.Diagnostic, bool) {
	var entry syntaxCacheEntry
	if json.Unmarshal(encoded, &entry) != nil || len(entry.Files) != len(files) {
		return nil, false
	}
	active := make(map[string]rules.Selection, len(selection))
	for _, selected := range selection {
		active[selected.ID] = selected
	}
	restored := make(map[string][]rules.Diagnostic, len(files))
	for index, file := range files {
		kept := entry.Files[index]
		if kept.Path != file.Path() || kept.Diagnostics == nil {
			return nil, false
		}
		owned := map[string]*source.File{file.Path(): file}
		diagnostics := make([]rules.Diagnostic, 0, len(kept.Diagnostics))
		for _, persisted := range kept.Diagnostics {
			diagnostic, ok := restoreValidatedDiagnostic(
				persisted,
				owned,
				registry,
				active,
			)
			if !ok {
				return nil, false
			}
			diagnostics = append(diagnostics, diagnostic)
		}
		restored[file.Path()] = diagnostics
	}
	return restored, true
}
