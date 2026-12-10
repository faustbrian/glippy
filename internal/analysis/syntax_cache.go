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
// and contents, with the run's rules and configuration, when every selected
// syntax rule declares file scope: its findings depend only on the file it
// reports on, so files with the same contents report the same again. Each
// entry holds a chunk of one directory's files, so the store's entry count
// stays well below the number of files while an edit re-checks only the
// edited file's chunk.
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
// chunk's from the cache when they are kept and each is still exactly what
// its rule reports at that place now. Files are checked in the order given,
// as an uncached run checks them, so the first failure is the same.
func (c *syntaxResultCache) run(
	ctx context.Context,
	files []*source.File,
	registry *rules.Registry,
	selection []rules.Selection,
) (map[string][]rules.Diagnostic, error) {
	byPath := make(map[string][]rules.Diagnostic, len(files))
	if c == nil || len(selection) == 0 || !fileScoped(registry, selection) {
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
	statistics := statisticsFromContext(ctx)
	type missedChunk struct {
		key cache.Key
		files []*source.File
		invalid bool
	}
	var missed []missedChunk
	pending := make(map[string]bool)
	for _, chunk := range syntaxChunks(files) {
		key, err := c.chunkKey(chunk)
		if err != nil {
			return nil, err
		}
		encoded, found, err := c.store.Get(ctx, key)
		if err != nil {
			return nil, fmt.Errorf("read syntax result cache: %w", err)
		}
		if found {
			if restored, ok := restoreSyntaxEntry(encoded, chunk, registry, selection);
				ok {
				statistics.recordCacheLookup(true, false)
				for path, diagnostics := range restored {
					byPath[path] = diagnostics
				}
				continue
			}
		}
		statistics.recordCacheLookup(false, found)
		missed = append(missed, missedChunk{key: key, files: chunk, invalid: found})
		for _, file := range chunk {
			pending[file.Path()] = true
		}
	}
	for _, file := range files {
		if !pending[file.Path()] {
			continue
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		diagnostics, err := RunSyntax(ctx, file, registry, selection)
		if err != nil {
			return nil, err
		}
		byPath[file.Path()] = diagnostics
	}
	for _, chunk := range missed {
		if err := c.keep(ctx, chunk.key, chunk.files, byPath, chunk.invalid); err != nil {
			return nil, err
		}
	}
	return byPath, nil
}

// fileScoped reports whether every selected rule declares that its findings
// depend only on the file they report on; only then are they kept per file
// contents.
func fileScoped(registry *rules.Registry, selection []rules.Selection) bool {
	for _, selected := range selection {
		metadata, known := registry.Metadata(selected.ID)
		if !known || metadata.EffectiveScope() != rules.ScopeFile {
			return false
		}
	}
	return true
}

// syntaxChunkSpread is the average number of files in a chunk, and
// syntaxChunkLimit the most it holds.
const (
	syntaxChunkSpread = 16
	syntaxChunkLimit = 32
)

// syntaxChunks splits files into chunks of one directory each, in path
// order. A chunk ends after each file whose path hashes to a multiple of
// syntaxChunkSpread, or once it holds syntaxChunkLimit files. Its bounds
// depend only on file paths, so editing a file changes only the chunk that
// holds it.
func syntaxChunks(files []*source.File) [][]*source.File {
	files = slices.Clone(files)
	slices.SortFunc(
		files,
		func(left, right *source.File) int {
			return strings.Compare(left.Path(), right.Path())
		},
	)
	var chunks [][]*source.File
	var chunk []*source.File
	for index, file := range files {
		chunk = append(chunk, file)
		hash := fnv.New32a()
		_, _ = hash.Write([]byte(file.Path()))
		last := index == len(files) - 1
		if last ||
			filepath.Dir(files[index + 1].Path()) != filepath.Dir(file.Path()) ||
			hash.Sum32() % syntaxChunkSpread == 0 ||
			len(chunk) == syntaxChunkLimit {
			chunks = append(chunks, chunk)
			chunk = nil
		}
	}
	return chunks
}

// chunkKey keys a chunk by its files' paths and contents, with the run's
// rules, their metadata and configuration.
func (c *syntaxResultCache) chunkKey(files []*source.File) (cache.Key, error) {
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
		return cache.Key{}, fmt.Errorf("build syntax result key: %w", err)
	}
	return key, nil
}

// keep stores a chunk's results. The store keeps the first entry under a
// key, so an entry that no longer restores stays in place and its chunk is
// checked on each run.
func (c *syntaxResultCache) keep(
	ctx context.Context,
	key cache.Key,
	files []*source.File,
	byPath map[string][]rules.Diagnostic,
	invalid bool,
) error {
	entry := syntaxCacheEntry{Files: make([]syntaxCacheFile, len(files))}
	for index, file := range files {
		diagnostics := byPath[file.Path()]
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
		if invalid && errors.Is(err, cache.ErrConflict) {
			return nil
		}
		return fmt.Errorf("write syntax result cache: %w", err)
	}
	statisticsFromContext(ctx).recordCacheWrite()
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
