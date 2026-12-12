package analysis_test

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	pkgfactanalyzer "golang.org/x/tools/go/analysis/passes/pkgfact"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rules"
)

// TestRunPackagesGivesATestRecompiledDependencyItsNonTestPackageFacts pins a
// documented limit of in-process fact rules. Root p has an internal test
// file, and its external test imports helper, which imports p. go vet
// analyzes helper recompiled for p's test, so helper's package facts include
// those of p's internal test file: go vet reports h="helper" p="root"
// t="test". The in-process scheduler analyzes helper once, against p's
// non-test build, so its package facts leave t out, as
// docs/go-vet-compatibility.md describes.
func TestRunPackagesGivesATestRecompiledDependencyItsNonTestPackageFacts(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	for path, contents := range
		map[string]string{
			"go.mod": "module example.com/order\n\ngo 1.26.0\n",
			"p/p.go": "package p\n\nconst _p_ = \"root\"\n",
			"p/p_internal_test.go": "package p\n\nconst _t_ = \"test\"\n",
			"helper/helper.go": "package helper\n\nimport _ \"example.com/order/p\"\n\nconst _h_ = \"helper\"\n",
			"p/p_test.go": "package p_test\n\nimport _ \"example.com/order/helper\"\n",
		} {
		writeTypesFixture(t, filepath.Join(root, path), contents)
	}
	options := adapterOptions("test-recompiled-dependency")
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
	result, err := analysis.RunPackages(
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
		},
	)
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
	if len(messages) != 1 || messages[0] != `h="helper" p="root"` {
		t.Fatalf(
			"p_test's import of helper = %q, want helper's non-test package facts",
			messages,
		)
	}
}
