package analysis

import (
	"bytes"
	"context"
	"go/ast"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"
	"testing"

	"github.com/faustbrian/glippy/internal/cache"
	"github.com/faustbrian/glippy/internal/rules"
)

// oversizedTypesRule reports each file with a message too large for one
// cache entry, and counts its runs.
type oversizedTypesRule struct {
	runs *atomic.Int64
}

func (oversizedTypesRule) Metadata() rules.Metadata {
	return rules.Metadata{
		ID: "oversized-native",
		Summary: "reports a message too large to cache",
		Documentation: "Reports a message too large to cache.",
		DefaultSeverity: rules.SeverityWarn,
		Presets: []rules.Preset{rules.PresetCorrectness},
		MinimumGoVersion: "1.22",
		Requirement: rules.RequireTypes,
		NodeInterests: []rules.NodeKind{rules.NodeFile},
		Categories: []rules.Category{rules.CategoryCorrectness},
		Examples: []rules.Example{{Incorrect: "bad()", Correct: "good()"}},
	}
}

func (r oversizedTypesRule) RunTypes(
	ctx *rules.TypesContext,
	node ast.Node,
) ([]rules.Finding, error) {
	r.runs.Add(1)
	range_, err := ctx.Range(node)
	if err != nil {
		return nil, err
	}
	return []rules.Finding{
		{
			MessageKey: "large",
			Message: strings.Repeat("x", cache.MaxEntrySize),
			Range: range_,
		},
	}, nil
}

// TestNativeAnalysisCacheMarksAnOversizedEntry covers a run whose native
// analysis entry exceeds the store's size limit: the run keeps its
// findings, a marker takes the entry's place, and the next run with the
// same key finds the marker and writes nothing.
func TestNativeAnalysisCacheMarksAnOversizedEntry(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	for path, contents := range
		map[string]string{
			"go.mod": "module example.com/oversized\n\ngo 1.26.0\n",
			"p/p.go": "package p\n",
		} {
		full := filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(filepath.Join(root, "p", "p.go"), old, old); err != nil {
		t.Fatal(err)
	}
	runs := &atomic.Int64{}
	registry, err := rules.NewRegistry(oversizedTypesRule{runs: runs})
	if err != nil {
		t.Fatal(err)
	}
	directory := filepath.Join(t.TempDir(), "cache")
	store, err := cache.Open(directory)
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
	lint := func() (PackageResult, StatisticsCache) {
		t.Helper()
		statistics := NewStatistics()
		result, err := RunPackages(
			context.Background(),
			registry,
			RunOptions{
				Preset: rules.PresetCorrectness,
				Statistics: statistics,
				Cache: &PackageCacheOptions{
					Store: store,
					ToolVersion: "v0.1.0",
					BuildGoVersion: "go1.27",
					SourceGoVersion: "1.26",
					Configuration: cache.DigestOf([]byte("configuration")),
					FormatterMode: "glippy-v1",
				},
			},
			PackageLoadOptions{
				Dir: root,
				Patterns: []string{"./..."},
				ModuleMode: ModuleReadonly,
				Env: append(os.Environ(), "CGO_ENABLED=0", "GOENV=off"),
				GOOS: "linux",
				GOARCH: "amd64",
			},
		)
		if err != nil {
			t.Fatal(err)
		}
		return result, statistics.Snapshot().Cache
	}
	findings := func(result PackageResult) int {
		count := 0
		for _, file := range result.Files {
			count += len(file.Diagnostics)
		}
		return count
	}
	first, _ := lint()
	if findings(first) != 1 || runs.Load() != 1 {
		t.Fatalf(
			"first run: %d findings, %d rule runs, want 1 and 1",
			findings(first),
			runs.Load(),
		)
	}
	marked := false
	err = filepath.WalkDir(
		directory,
		func(path string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() {
				return err
			}
			contents, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			marked = marked || bytes.Contains(contents, nativeAnalysisOversizedMarker)
			return nil
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if !marked {
		t.Fatal("the store holds no oversized marker")
	}
	second, statistics := lint()
	if findings(second) != 1 || runs.Load() != 2 {
		t.Fatalf(
			"second run: %d findings, %d rule runs in all, want 1 and 2",
			findings(second),
			runs.Load(),
		)
	}
	if statistics.Writes != 0 || statistics.Invalidations != 0 {
		t.Fatalf("second run cache = %+v, want no write and no invalid entry", statistics)
	}
}
