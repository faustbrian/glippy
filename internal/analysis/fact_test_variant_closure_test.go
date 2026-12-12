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

// TestRunPackagesGivesATestVariantItsOwnFactsThroughAnotherImport covers a
// root p with an internal test file whose external test imports a, which
// imports p, before p itself. Restoring a's imports reaches the types of
// `p [p.test]` first; they must get that variant's facts, which include the
// internal test file's, as go vet reports: p="root" t="test".
func TestRunPackagesGivesATestVariantItsOwnFactsThroughAnotherImport(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	for path, contents := range
		map[string]string{
			"go.mod": "module example.com/order\n\ngo 1.26.0\n",
			"p/p.go": "package p\n\nconst _p_ = \"root\"\n",
			"p/p_internal_test.go": "package p\n\nconst _t_ = \"test\"\n",
			"a/a.go": "package a\n\nimport _ \"example.com/order/p\"\n\nconst _a_ = \"a\"\n",
			"p/p_test.go": "package p_test\n\nimport (\n\t_ \"example.com/order/a\"\n\t_ \"example.com/order/p\"\n)\n",
		} {
		writeTypesFixture(t, filepath.Join(root, path), contents)
	}
	options := adapterOptions("test-variant-closure")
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
	// The import of a reports a's facts, which leave out the internal test
	// file's, since the in-process scheduler analyzes a against p's non-test
	// build; the import of p reports p's test variant.
	if len(messages) != 2 ||
		messages[0] != `a="a" p="root"` ||
		messages[1] != `p="root" t="test"` {
		t.Fatalf("p_test's imports = %q, want p's test variant facts for p", messages)
	}
}
