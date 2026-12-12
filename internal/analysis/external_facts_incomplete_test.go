package analysis_test

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	goanalysis "golang.org/x/tools/go/analysis"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rules"
)

// TestRunPackagesRunsExternalFactRuleInProcessWhenGoVetIsIncomplete covers a
// load where one package imports a module that is missing, as while
// editing: go vet then vets nothing, so the rule runs in process, skips the
// ill-typed packages and still reports the healthy one.
func TestRunPackagesRunsExternalFactRuleInProcessWhenGoVetIsIncomplete(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeTypesFixture(t, filepath.Join(root, "go.mod"), "module example.com/incomplete\n\ngo 1.26.0\n")
	writeTypesFixture(t, filepath.Join(root, "broken", "broken.go"), "package broken\n\nimport _ \"example.com/missing/pkg\"\n")
	writeTypesFixture(t, filepath.Join(root, "healthy", "healthy.go"), "package healthy\n\nfunc run() {}\n")
	analyzer := &goanalysis.Analyzer{
		Name: "externalfacts",
		Doc: "runs through an exact external fact driver",
		Run: func(pass *goanalysis.Pass) (any, error) {
			if pass.Pkg.Path() == "example.com/incomplete/healthy" {
				pass.ReportRangef(pass.Files[0].Name, "in-process finding")
			}
			return nil, nil
		},
		FactTypes: []goanalysis.Fact{new(adapterFact)},
	}
	options := adapterOptions("external-package-facts")
	options.Metadata.Requirement = rules.RequireTypes
	options.ReadOnlyAudited = true
	options.ExternalFactExecution = &analysis.AnalyzerExternalFactExecution{
		Identity: "externalfacts-v1",
		Analyzer: "externalfacts",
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
	requests := 0
	runner := packageFactAnalyzerRunnerFunc(
		func(
			_ context.Context,
			request analysis.PackageFactAnalyzerRequest,
		) ([]analysis.PackageFactAnalyzerDiagnostic, error) {
			requests++
			if !request.PackageErrors {
				t.Fatal("the request does not report the load's package errors")
			}
			return nil, analysis.ErrPackageFactAnalyzerIncomplete
		},
	)
	result, err := analysis.RunPackages(
		analysis.WithPackageFactAnalyzerRunner(context.Background(), runner),
		registry,
		analysis.RunOptions{Preset: rules.PresetCorrectness},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"./..."},
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if requests != 1 {
		t.Fatalf("external runner requests = %d, want 1", requests)
	}
	if len(result.LoadDiagnostics) == 0 {
		t.Fatal("the missing module produced no load diagnostic")
	}
	var found []string
	for _, file := range result.Files {
		for _, diagnostic := range file.Diagnostics {
			if diagnostic.RuleID == "external-package-facts" {
				found = append(found, filepath.Base(file.Path) + ": " + diagnostic.Message)
			}
		}
	}
	if !slices.Equal(found, []string{"healthy.go: in-process finding"}) {
		t.Fatalf("findings = %s, want only the healthy package's", strings.Join(found, "; "))
	}
}
