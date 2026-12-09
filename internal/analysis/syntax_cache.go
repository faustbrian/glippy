package analysis

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/faustbrian/glippy/internal/cache"
	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/source"
)

// syntaxResultCache keeps each file's syntax-rule diagnostics under its path
// and contents, with the run's rules and configuration. Syntax rules read
// only the file they report on, so a file with the same contents reports
// the same again.
type syntaxResultCache struct {
	store *cache.Store
	keyInput cache.KeyInput
}

// syntaxResultCache returns the run's syntax result cache, or nil for an
// uncached run.
func (c *packageRunCache) syntaxResultCache() *syntaxResultCache {
	if c == nil {
		return nil
	}
	return &syntaxResultCache{store: c.plan.options.Store, keyInput: c.keyInput}
}

// run returns a file's syntax-rule diagnostics, from the cache when they are
// kept and still exactly what the rules report now.
func (c *syntaxResultCache) run(
	ctx context.Context,
	file *source.File,
	registry *rules.Registry,
	selection []rules.Selection,
) ([]rules.Diagnostic, error) {
	if c == nil || len(selection) == 0 {
		return RunSyntax(ctx, file, registry, selection)
	}
	input := c.keyInput
	input.Namespace = "syntax-results-v1"
	digest := file.Digest()
	input.Components = []cache.Component{
		{Kind: cache.ComponentSource, Identity: file.Path(), Digest: cache.Digest(digest)},
	}
	key, err := cache.BuildKey(input)
	if err != nil {
		return nil, fmt.Errorf("build syntax result key: %w", err)
	}
	encoded, found, err := c.store.Get(ctx, key)
	if err != nil {
		return nil, fmt.Errorf("read syntax result cache: %w", err)
	}
	if found {
		if diagnostics, ok := restoreSyntaxDiagnostics(encoded, file, registry, selection);
			ok {
			return diagnostics, nil
		}
	}
	diagnostics, err := RunSyntax(ctx, file, registry, selection)
	if err != nil {
		return nil, err
	}
	persisted := make([]persistedDiagnostic, len(diagnostics))
	for index, diagnostic := range diagnostics {
		persisted[index] = persistDiagnostic(diagnostic)
	}
	payload, err := json.Marshal(persisted)
	if err != nil {
		return nil, fmt.Errorf("encode syntax results: %w", err)
	}
	if len(payload) <= cache.MaxEntrySize {
		if err := c.store.Put(ctx, key, payload);
			err != nil && !errors.Is(err, cache.ErrConflict) {
			return nil, fmt.Errorf("write syntax result cache: %w", err)
		}
	}
	return diagnostics, nil
}

func restoreSyntaxDiagnostics(
	encoded []byte,
	file *source.File,
	registry *rules.Registry,
	selection []rules.Selection,
) ([]rules.Diagnostic, bool) {
	var persisted []persistedDiagnostic
	if json.Unmarshal(encoded, &persisted) != nil {
		return nil, false
	}
	active := make(map[string]rules.Selection, len(selection))
	for _, selected := range selection {
		active[selected.ID] = selected
	}
	files := map[string]*source.File{file.Path(): file}
	diagnostics := make([]rules.Diagnostic, 0, len(persisted))
	for _, entry := range persisted {
		diagnostic, ok := restoreValidatedDiagnostic(entry, files, registry, active)
		if !ok {
			return nil, false
		}
		diagnostics = append(diagnostics, diagnostic)
	}
	return diagnostics, true
}
