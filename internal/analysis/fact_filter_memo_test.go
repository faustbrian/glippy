package analysis_test

import (
	"bytes"
	"context"
	"path/filepath"
	"sync/atomic"
	"testing"

	goanalysis "golang.org/x/tools/go/analysis"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/cache"
	"github.com/faustbrian/glippy/internal/rules"
)

type memoExportFact struct{}

func (*memoExportFact) AFact() {}

// TestRunPackagesKeepsDependencyFactFilterAnswers covers the dependency fact
// filter's answers: a later run reuses them without filtering unchanged
// dependencies again, and an edited dependency is filtered anew.
func TestRunPackagesKeepsDependencyFactFilterAnswers(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeTypesFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/memo\n\ngo 1.26.0\n",
	)
	writeTypesFixture(
		t,
		filepath.Join(root, "dep", "dep.go"),
		"package dep\n\nconst Value = 1\n",
	)
	writeTypesFixture(
		t,
		filepath.Join(root, "memo.go"),
		"package memo\n\nimport \"example.com/memo/dep\"\n\nvar _ = dep.Value\n",
	)
	backdate(t, root)
	analyzer := &goanalysis.Analyzer{
		Name: "memoexports",
		Doc: "reports when an import exports the fact",
		Run: func(pass *goanalysis.Pass) (any, error) {
			for _, file := range pass.Files {
				for _, comment := range file.Comments {
					if bytes.Contains(
						[]byte(comment.Text()),
						[]byte("EXPORTS"),
					) {
						pass.ExportPackageFact(&memoExportFact{})
					}
				}
			}
			for _, imported := range pass.Pkg.Imports() {
				if pass.ImportPackageFact(imported, new(memoExportFact)) {
					pass.Reportf(pass.Files[0].Package, "import exports")
				}
			}
			return nil, nil
		},
		FactTypes: []goanalysis.Fact{new(memoExportFact)},
	}
	var filtered atomic.Int64
	options := adapterOptions("memo-exports")
	options.Metadata.Requirement = rules.RequireTypes
	options.ReadOnlyAudited = true
	options.DependencyFactFilter = &analysis.AnalyzerDependencyFactFilter{
		Identity: "memo-exports-v1",
		PackageMayExport: func(
			sources []analysis.AnalyzerDependencyFactSource,
		) (bool, error) {
			filtered.Add(1)
			for _, source := range sources {
				if bytes.Contains(source.Bytes, []byte("EXPORTS")) {
					return true, nil
				}
			}
			return false, nil
		},
		Audited: true,
	}
	adapted, err := analysis.AdaptAnalyzer(analyzer, options)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := rules.NewRegistry(adapted)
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
	run := func() (string, int64) {
		t.Helper()
		filtered.Store(0)
		result, err := analysis.RunPackages(
			context.Background(),
			registry,
			analysis.RunOptions{
				Preset: rules.PresetCorrectness,
				Cache: packageAnalyzerCacheOptions(store),
			},
			packageAnalyzerCacheLoadOptions(root),
		)
		if err != nil {
			t.Fatal(err)
		}
		messages := ""
		for _, file := range result.Files {
			for _, diagnostic := range file.Diagnostics {
				messages += diagnostic.Message + "\n"
			}
		}
		return messages, filtered.Load()
	}
	if messages, calls := run(); messages != "" || calls == 0 {
		t.Fatalf("cold run: messages %q, filter calls %d", messages, calls)
	}
	if messages, calls := run(); messages != "" || calls != 0 {
		t.Fatalf("warm run: messages %q, filter calls %d, want none", messages, calls)
	}
	writeTypesFixture(
		t,
		filepath.Join(root, "dep", "dep.go"),
		"package dep\n\n// EXPORTS\nconst Value = 1\n",
	)
	backdate(t, root)
	if messages, calls := run(); messages != "import exports\n" || calls == 0 {
		t.Fatalf("after editing dep: messages %q, filter calls %d", messages, calls)
	}
}
