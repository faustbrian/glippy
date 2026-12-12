package analysis_test

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	pkgfactanalyzer "golang.org/x/tools/go/analysis/passes/pkgfact"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rules"
)

// TestRunPackagesGivesARootsFactsToTheHelperItsExternalTestImports covers a
// root p whose external test imports helper, which imports p: as go vet
// does, p is analyzed before helper, so helper's facts include p's and the
// external test sees them.
func TestRunPackagesGivesARootsFactsToTheHelperItsExternalTestImports(t *testing.T) {
	t.Parallel()

	result, err := runExternalTestOrder(t, 0)
	if err != nil {
		t.Fatal(err)
	}
	var messages []string
	for _, file := range result.Files {
		if filepath.Base(file.Path) != "p_test.go" {
			continue
		}
		for _, diagnostic := range file.Diagnostics {
			messages = append(messages, diagnostic.Message)
		}
	}
	if len(messages) != 1 || !strings.Contains(messages[0], `p="root"`) {
		t.Fatalf(
			"p_test's import of helper = %q, want helper's facts to include p's",
			messages,
		)
	}
}

// TestRunPackagesCountsARootTheFactWaveReloadsOnce covers the same root
// under a file limit equal to its unique sources: p_test.go, p.go, helper.go
// and the test main. helper's fact wave reads p again, and the limit counts
// p.go once, as it counts every physical source.
func TestRunPackagesCountsARootTheFactWaveReloadsOnce(t *testing.T) {
	t.Parallel()

	if _, err := runExternalTestOrder(t, 3); err == nil {
		t.Fatal("a limit below the unique sources passed")
	}
	if _, err := runExternalTestOrder(t, 4); err != nil {
		t.Fatalf("a limit equal to the unique sources failed: %v", err)
	}
}

// runExternalTestOrder runs pkgfact on a root p whose external test imports
// helper, which imports p, with maxSourceFiles as the file limit.
func runExternalTestOrder(t *testing.T, maxSourceFiles int) (analysis.PackageResult, error) {
	t.Helper()
	root := t.TempDir()
	for path, contents := range
		map[string]string{
			"go.mod": "module example.com/order\n\ngo 1.26.0\n",
			"p/p.go": "package p\n\nconst _p_ = \"root\"\n",
			"helper/helper.go": "package helper\n\nimport _ \"example.com/order/p\"\n\nconst _h_ = \"helper\"\n",
			"p/p_test.go": "package p_test\n\nimport _ \"example.com/order/helper\"\n",
		} {
		writeTypesFixture(t, filepath.Join(root, path), contents)
	}
	options := adapterOptions("external-test-order")
	options.Metadata.Requirement = rules.RequireTypes
	options.ReadOnlyAudited = true
	adapted, err := analysis.AdaptAnalyzer(pkgfactanalyzer.Analyzer, options)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := rules.NewRegistry(adapted)
	if err != nil {
		t.Fatal(err)
	}
	return analysis.RunPackages(
		context.Background(),
		registry,
		analysis.RunOptions{Preset: rules.PresetCorrectness},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"./p"},
			Tests: true,
			ModuleMode: analysis.ModuleReadonly,
			Env: append(os.Environ(), "CGO_ENABLED=0", "GOENV=off"),
			GOOS: runtime.GOOS,
			GOARCH: runtime.GOARCH,
			MaxSourceFiles: maxSourceFiles,
		},
	)
}
