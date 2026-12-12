package analysis

import (
	"context"
	"encoding/hex"
	"fmt"
	"path/filepath"
	"slices"
	"testing"

	"github.com/faustbrian/glippy/internal/cache"
	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/source"
)

// TestRestoreSyntaxEntryRejectsEntriesThatDoNotMatchTheChunk covers kept
// entries that no longer describe the chunk's files: each makes the
// chunk run its syntax rules again.
func TestRestoreSyntaxEntryRejectsEntriesThatDoNotMatchTheChunk(t *testing.T) {
	t.Parallel()

	first, err := source.Load("/m/a/a.go", []byte("package a\n"))
	if err != nil {
		t.Fatal(err)
	}
	second, err := source.Load("/m/a/b.go", []byte("package a\n"))
	if err != nil {
		t.Fatal(err)
	}
	registry, err := rules.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	files := []*source.File{first, second}
	digest := first.Digest()
	if _, ok := restoreSyntaxEntry(
		[]byte(
			`{"files":[{"path":"/m/a/a.go","diagnostics":[]},{"path":"/m/a/b.go","diagnostics":[]}]}`,
		),
		files,
		registry,
		nil,
	);
		!ok {
		t.Fatal("an entry matching the chunk did not restore")
	}
	for name, encoded := range
		map[string]string{
			"malformed": `{"files":`,
			"missing file": `{"files":[{"path":"/m/a/a.go","diagnostics":[]}]}`,
			"other path": `{"files":[{"path":"/m/a/a.go","diagnostics":[]},{"path":"/m/a/c.go","diagnostics":[]}]}`,
			"no diagnostics list": `{"files":[{"path":"/m/a/a.go"},{"path":"/m/a/b.go","diagnostics":[]}]}`,
			"unselected rule": `{"files":[{"path":"/m/a/a.go","diagnostics":[{"rule":"gone","path":"/m/a/a.go","digest":"` +
				hex.EncodeToString(digest[:]) +
				`"}]},{"path":"/m/a/b.go","diagnostics":[]}]}`,
		} {
		if _, ok := restoreSyntaxEntry([]byte(encoded), files, registry, nil); ok {
			t.Errorf("%s: entry restored, want it rejected", name)
		}
	}
}

// TestSyntaxChunksDependOnlyOnTheirOwnFiles covers the chunk bounds: chunks
// cover every file once in path order, and an edit keeps every bound. Where
// path hashes end the chunks, as in this directory, a new file changes at
// most the chunk it joins and the one after; a run of files the size cap
// ends may shift further.
func TestSyntaxChunksDependOnlyOnTheirOwnFiles(t *testing.T) {
	t.Parallel()

	load := func(index int, contents string) *source.File {
		t.Helper()
		file, err := source.Load(fmt.Sprintf("/m/d/f%03d.go", index), []byte(contents))
		if err != nil {
			t.Fatal(err)
		}
		return file
	}
	paths := func(chunks [][]*source.File) [][]string {
		result := make([][]string, len(chunks))
		for index, chunk := range chunks {
			for _, file := range chunk {
				result[index] = append(result[index], file.Path())
			}
		}
		return result
	}
	var files []*source.File
	for index := 0; index < 200; index += 2 {
		files = append(files, load(index, "package d\n"))
	}
	slices.Reverse(files)
	chunks := paths(syntaxChunks(files))
	if len(chunks) < 2 || len(chunks) == len(files) {
		t.Fatalf(
			"100 files split into %d chunks, want several files per chunk",
			len(chunks),
		)
	}
	var flat []string
	for _, chunk := range chunks {
		flat = append(flat, chunk...)
	}
	if !slices.IsSorted(flat) || len(flat) != len(files) {
		t.Fatalf("chunks do not cover each file once in path order: %v", flat)
	}
	edited := slices.Clone(files)
	edited[10] = load(178, "package d\n\nconst X = 1\n")
	if got := paths(syntaxChunks(edited)); !slices.EqualFunc(got, chunks, slices.Equal) {
		t.Fatalf("an edit moved chunk bounds:\n%v\n%v", got, chunks)
	}
	added := paths(syntaxChunks(append(slices.Clone(files), load(101, "package d\n"))))
	changed := 0
	for _, chunk := range added {
		if !slices.ContainsFunc(
			chunks,
			func(kept []string) bool {
				return slices.Equal(kept, chunk)
			},
		) {
			changed++
		}
	}
	if changed == 0 || changed > 2 {
		t.Fatalf("adding a file changed %d chunks, want 1 or 2", changed)
	}
}

type countingFileRule struct {
	metadata rules.Metadata
	checked *int
}

func (r countingFileRule) Metadata() rules.Metadata {
	return r.metadata
}

func (r countingFileRule) RunSyntaxFile(*rules.Context) ([]rules.Finding, error) {
	*r.checked++
	return nil, nil
}

// TestSyntaxResultCacheReplacesAChunkEntryThatDoesNotRestore covers an entry
// under a chunk's key that no longer restores: the run counts it invalid,
// checks the chunk and replaces the entry, so the next run restores it.
func TestSyntaxResultCacheReplacesAChunkEntryThatDoesNotRestore(t *testing.T) {
	t.Parallel()

	file, err := source.Load("/m/a/a.go", []byte("package a\n"))
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	rule := countingFileRule{
		metadata: rules.Metadata{
			ID: "counted",
			Summary: "counts files",
			Documentation: "Counts the files it checks.",
			DefaultSeverity: rules.SeverityWarn,
			Presets: []rules.Preset{rules.PresetCorrectness},
			MinimumGoVersion: "1.22",
			Requirement: rules.RequireSyntax,
			NodeInterests: []rules.NodeKind{rules.NodeFile},
			Categories: []rules.Category{rules.CategoryCorrectness},
			Examples: []rules.Example{{Incorrect: "bad()", Correct: "good()"}},
			Scope: rules.ScopeFile,
		},
		checked: &checked,
	}
	registry, err := rules.NewRegistry(rule)
	if err != nil {
		t.Fatal(err)
	}
	selection, err := registry.Resolve(rules.PresetCorrectness, nil)
	if err != nil {
		t.Fatal(err)
	}
	store, err := cache.Open(filepath.Join(t.TempDir(), "cache"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(
		func() {
			if err := store.Close(); err != nil {
				t.Error(err)
			}
		},
	)
	syntaxCache := &syntaxResultCache{
		store: store,
		keyInput: cache.KeyInput{
			ToolVersion: "v0.1.0",
			BuildGoVersion: "go1.27",
			SourceGoVersion: "1.26",
			Configuration: cache.DigestOf([]byte("configuration")),
			GOOS: "linux",
			GOARCH: "amd64",
			FormatterMode: "glippy-v1",
		},
		ruleIdentity: cache.DigestOf([]byte("rules")),
	}
	key, err := syntaxCache.chunkKey([]*source.File{file})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Put(context.Background(), key, []byte(`{"files":[]}`)); err != nil {
		t.Fatal(err)
	}
	statistics := NewStatistics()
	ctx := withStatistics(context.Background(), statistics)
	for range 2 {
		if _, err := syntaxCache.run(ctx, []*source.File{file}, registry, selection);
			err != nil {
			t.Fatal(err)
		}
	}
	// The first run checks the chunk and replaces the entry; the second
	// restores it.
	counts := statistics.Snapshot().Cache
	if checked != 1 || counts.Invalidations != 1 || counts.Writes != 1 || counts.Hits != 1 {
		t.Fatalf(
			"runs over an unrestorable entry checked %d times with %+v, want 1 check, 1 invalidation, 1 write and 1 hit",
			checked,
			counts,
		)
	}
}

// TestSyntaxResultCacheRunsRulesWiderThanTheFileEachTime covers a syntax
// rule that declares a scope wider than its file: its findings may change
// while the file does not, so they are never kept.
func TestSyntaxResultCacheRunsRulesWiderThanTheFileEachTime(t *testing.T) {
	t.Parallel()

	file, err := source.Load("/m/a/a.go", []byte("package a\n"))
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	rule := countingFileRule{
		metadata: rules.Metadata{
			ID: "counted",
			Summary: "counts files",
			Documentation: "Counts the files it checks.",
			DefaultSeverity: rules.SeverityWarn,
			Presets: []rules.Preset{rules.PresetCorrectness},
			MinimumGoVersion: "1.22",
			Requirement: rules.RequireSyntax,
			NodeInterests: []rules.NodeKind{rules.NodeFile},
			Categories: []rules.Category{rules.CategoryCorrectness},
			Examples: []rules.Example{{Incorrect: "bad()", Correct: "good()"}},
			Scope: rules.ScopePackage,
		},
		checked: &checked,
	}
	registry, err := rules.NewRegistry(rule)
	if err != nil {
		t.Fatal(err)
	}
	selection, err := registry.Resolve(rules.PresetCorrectness, nil)
	if err != nil {
		t.Fatal(err)
	}
	store, err := cache.Open(filepath.Join(t.TempDir(), "cache"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(
		func() {
			if err := store.Close(); err != nil {
				t.Error(err)
			}
		},
	)
	syntaxCache := &syntaxResultCache{
		store: store,
		keyInput: cache.KeyInput{
			ToolVersion: "v0.1.0",
			BuildGoVersion: "go1.27",
			SourceGoVersion: "1.26",
			Configuration: cache.DigestOf([]byte("configuration")),
			GOOS: "linux",
			GOARCH: "amd64",
			FormatterMode: "glippy-v1",
		},
		ruleIdentity: cache.DigestOf([]byte("rules")),
	}
	statistics := NewStatistics()
	ctx := withStatistics(context.Background(), statistics)
	for range 2 {
		if _, err := syntaxCache.run(ctx, []*source.File{file}, registry, selection);
			err != nil {
			t.Fatal(err)
		}
	}
	if counts := statistics.Snapshot().Cache; checked != 2 || counts.Lookups != 0 {
		t.Fatalf(
			"a package-scoped rule checked %d times with %d lookups, want 2 and none",
			checked,
			counts.Lookups,
		)
	}
}
