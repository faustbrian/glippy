package analysis

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/cache"
	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/source"
)

// TestPackageRunCacheMarksAnOversizedRun covers a run whose entry exceeds
// the store's size limit: a marker takes its place under the run key, the
// next store does not encode it again, and a lookup misses.
func TestPackageRunCacheMarksAnOversizedRun(t *testing.T) {
	t.Parallel()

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
	ctx := context.Background()
	c := &packageRunCache{
		plan: &packageCachePlan{options: PackageCacheOptions{Store: store}},
		key: cache.Key(cache.DigestOf([]byte("oversized run"))),
	}
	file, err := source.Load("/m/big.go", []byte("package big\n"))
	if err != nil {
		t.Fatal(err)
	}
	core := packageRunCore{
		files: []*source.File{file},
		byPath: map[string][]rules.Diagnostic{
			file.Path(): {
				{
					RuleID: "large",
					MessageKey: "large",
					Message: strings.Repeat("x", cache.MaxEntrySize + 1),
					Path: file.Path(),
					Severity: rules.SeverityWarn,
				},
			},
		},
	}
	for range 2 {
		if err := c.store(ctx, PackageResult{}, core); err != nil {
			t.Fatal(err)
		}
	}
	marked, found, err := store.Get(ctx, c.key)
	if err != nil || !found || !bytes.Equal(marked, packageRunOversizedMarker) {
		t.Fatalf("run key holds %q, %t, %v, want the oversized marker", marked, found, err)
	}
	var result PackageResult
	if _, hit, err := c.restore(ctx, nil, nil, nil, &result); err != nil || hit {
		t.Fatalf("restore() over the marker = %t, %v, want a miss", hit, err)
	}
}
