package analysis_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/cache"
	"github.com/faustbrian/glippy/internal/contracts"
	"github.com/faustbrian/glippy/internal/rules"
)

func TestPackageSessionReloadKeepsWireTypes(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	path := filepath.Join(root, "wire.go")
	for name, content := range
		map[string]string{
			"go.mod": "module example.com/wire\n\ngo 1.26.0\n",
			"wire.go": "package wire\n\n//glippy:wire\ntype Order struct {\n\tID string `json:\"id\"`\n}\n",
		} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0o600);
			err != nil {
			t.Fatal(err)
		}
	}
	set, err := contracts.ParseFiles(
		[]contracts.File{
			{
				Path: "wire.toml",
				Bytes: []byte(
					"version = 1\n\n[[wire-types]]\nsymbol = \"example.com/wire.Order\"\n" +
						"fields = [{ field = \"ID\", key = \"json\", name = \"order_id\", type = \"string\" }]\n",
				),
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := rules.NewRegistry(rules.NewChangedWireTagRule())
	if err != nil {
		t.Fatal(err)
	}
	session := analysis.NewPackageSession()
	run := func(content string) []string {
		t.Helper()
		result, err := analysis.RunPackages(
			context.Background(),
			registry,
			analysis.RunOptions{
				Presets: []rules.Preset{},
				Overrides: map[string]rules.Severity{
					"changed-wire-tag": rules.SeverityWarn,
				},
				SourceGoVersion: "go1.26",
				PackageSession: session,
			},
			analysis.PackageLoadOptions{
				Dir: root,
				Patterns: []string{"file=" + path},
				Tests: true,
				ModuleMode: analysis.ModuleReadonly,
				Overlay: map[string][]byte{path: []byte(content)},
				Contracts: set,
			},
		)
		if err != nil {
			t.Fatal(err)
		}
		keys := make([]string, 0)
		for _, file := range result.Files {
			for _, diagnostic := range file.Diagnostics {
				keys = append(keys, diagnostic.MessageKey)
			}
		}
		return keys
	}
	original := "package wire\n\n//glippy:wire\ntype Order struct {\n\tID string `json:\"id\"`\n}\n"
	edited := "package wire\n\n// Order is edited.\n//\n//glippy:wire\ntype Order struct {\n\tID string `json:\"id\"`\n}\n"
	for _, content := range []string{original, edited} {
		if got := run(content); len(got) != 1 || got[0] != "renamed-wire-field" {
			t.Fatalf("diagnostics = %v, want one renamed-wire-field", got)
		}
	}
	if session.Statistics().IncrementalLoads == 0 {
		t.Fatalf(
			"session statistics = %#v, want an incremental reload",
			session.Statistics(),
		)
	}
}

func TestRunPackagesInvalidatesNativeCacheWhenAnExcludedFileChanges(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeTypesFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/wirecache\n\ngo 1.26.0\n",
	)
	writeTypesFixture(
		t,
		filepath.Join(root, "wire.go"),
		"package wirecache\n\n//glippy:wire\ntype Order struct {\n\tID string `json:\"id\"`\n}\n",
	)
	excluded := filepath.Join(root, "order_other.go")
	set, err := contracts.ParseFiles(
		[]contracts.File{
			{
				Path: "wire.toml",
				Bytes: []byte(
					"version = 1\n\n[[wire-types]]\nsymbol = \"example.com/wirecache.Order\"\n" +
						"fields = [{ field = \"ID\", key = \"json\", name = \"order_id\", type = \"string\" }]\n",
				),
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := rules.NewRegistry(rules.NewChangedWireTagRule())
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
	run := func(declared string) (int, analysis.StatisticsCache) {
		t.Helper()
		writeTypesFixture(
			t,
			excluded,
			"//go:build never\n\npackage wirecache\n\ntype " + declared + " struct{}\n",
		)
		loadOptions := packageAnalyzerCacheLoadOptions(root)
		loadOptions.Contracts = set
		statistics := analysis.NewStatistics()
		result, runErr := analysis.RunPackages(
			context.Background(),
			registry,
			analysis.RunOptions{
				Presets: []rules.Preset{},
				Overrides: map[string]rules.Severity{
					"changed-wire-tag": rules.SeverityWarn,
				},
				Cache: packageAnalyzerCacheOptions(store),
				Statistics: statistics,
			},
			loadOptions,
		)
		if runErr != nil {
			t.Fatal(runErr)
		}
		count := 0
		for _, file := range result.Files {
			count += len(file.Diagnostics)
		}
		return count, statistics.Snapshot().Cache
	}
	// Another target's declaration of Order makes it defined per target,
	// so it is not compared; once the excluded file stops declaring it,
	// the cached empty result is stale and must miss, and declaring it
	// again hits the first run's entry.
	if got, _ := run("Order"); got != 0 {
		t.Fatalf("diagnostics with a per-target Order = %d, want 0", got)
	}
	if got, statistics := run("Other");
		got != 1 || statistics.Hits != 0 || statistics.Misses == 0 {
		t.Fatalf(
			"after the excluded file changed: diagnostics = %d, cache = %#v",
			got,
			statistics,
		)
	}
	if got, statistics := run("Order"); got != 0 || statistics.Hits == 0 {
		t.Fatalf("after Order returned: diagnostics = %d, cache = %#v", got, statistics)
	}
}
