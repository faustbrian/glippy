package analysis_test

import (
	"context"
	"errors"
	"go/ast"
	"path/filepath"
	"strings"
	"testing"

	goanalysis "golang.org/x/tools/go/analysis"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/source"
)

const pointAdapterInput = `package sample

func run(value int) int {
	value = value
	return value
}
`

// pointAssignmentAnalyzer reports the first assignment at its position alone,
// as the standard assign analyzer reports a self-assignment.
func pointAssignmentAnalyzer() *goanalysis.Analyzer {
	return &goanalysis.Analyzer{
		Name: "pointassign",
		Doc: "reports assignments at their position",
		Run: func(pass *goanalysis.Pass) (any, error) {
			for _, file := range pass.Files {
				ast.Inspect(
					file,
					func(node ast.Node) bool {
						if assignment, ok := node.(*ast.AssignStmt); ok {
							pass.Report(
								goanalysis.Diagnostic{
									Pos: assignment.Pos(),
									Message: "assignment",
									Related: []goanalysis.RelatedInformation{
										{
											Pos: assignment.
												Rhs[0].
												Pos(),
											Message: "value",
										},
									},
								},
							)
						}
						return true
					},
				)
			}
			return nil, nil
		},
	}
}

func pointAdapterWant() (source.Range, source.Range) {
	start := strings.Index(pointAdapterInput, "value = value")
	related := start + len("value = ")
	return source.Range{
		Start: start,
		End: start + len("value = value"),
	}, source.Range{Start: related, End: related}
}

func TestAdaptAnalyzerWidensPointDiagnosticsInSyntaxFiles(t *testing.T) {
	t.Parallel()

	adapted, err := analysis.AdaptAnalyzer(
		pointAssignmentAnalyzer(),
		adapterOptions("point-assignment"),
	)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := rules.NewRegistry(adapted)
	if err != nil {
		t.Fatal(err)
	}
	file, err := source.Load("/project/sample.go", []byte(pointAdapterInput))
	if err != nil {
		t.Fatal(err)
	}
	result, err := analysis.Run(
		context.Background(),
		file,
		registry,
		analysis.RunOptions{Preset: rules.PresetCorrectness},
	)
	if err != nil {
		t.Fatal(err)
	}
	primary, related := pointAdapterWant()
	if len(result.Diagnostics) != 1 ||
		result.Diagnostics[0].Range != primary ||
		!result.Diagnostics[0].WidenedFromPoint ||
		len(result.Diagnostics[0].Related) != 1 ||
		result.Diagnostics[0].Related[0].Range != related {
		t.Fatalf("Run() diagnostics = %#v", result.Diagnostics)
	}
}

func TestAdaptAnalyzerWidensPointDiagnosticsInTypedPackages(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeTypesFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/sample\n\ngo 1.26.0\n",
	)
	path := filepath.Join(root, "sample.go")
	writeTypesFixture(t, path, pointAdapterInput)
	options := adapterOptions("point-assignment")
	options.Metadata.Requirement = rules.RequireTypes
	options.ReadOnlyAudited = true
	adapted, err := analysis.AdaptAnalyzer(pointAssignmentAnalyzer(), options)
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
			Patterns: []string{"."},
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	primary, related := pointAdapterWant()
	if len(result.Files) != 1 ||
		len(result.Files[0].Diagnostics) != 1 ||
		result.Files[0].Diagnostics[0].Path != path ||
		result.Files[0].Diagnostics[0].Range != primary ||
		!result.Files[0].Diagnostics[0].WidenedFromPoint ||
		len(result.Files[0].Diagnostics[0].Related) != 1 ||
		result.Files[0].Diagnostics[0].Related[0].Range != related {
		t.Fatalf("RunPackages() = %#v", result)
	}
}

func TestAdaptAnalyzerWidensPointDiagnosticsFromExternalFactRunner(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeTypesFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/sample\n\ngo 1.26.0\n",
	)
	path := filepath.Join(root, "sample.go")
	writeTypesFixture(t, path, pointAdapterInput)
	analyzer := &goanalysis.Analyzer{
		Name: "externalpoint",
		Doc: "runs through an exact external fact driver",
		Run: func(*goanalysis.Pass) (any, error) {
			return nil, errors.New("in-process fact analyzer executed")
		},
		FactTypes: []goanalysis.Fact{new(adapterFact)},
	}
	options := adapterOptions("external-point")
	options.Metadata.Requirement = rules.RequireTypes
	options.ReadOnlyAudited = true
	options.ExternalFactExecution = &analysis.AnalyzerExternalFactExecution{
		Identity: "externalpoint-v1",
		Analyzer: "externalpoint",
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
	primary, _ := pointAdapterWant()
	brace := strings.LastIndex(pointAdapterInput, "}")
	runner := packageFactAnalyzerRunnerFunc(
		func(
			context.Context,
			analysis.PackageFactAnalyzerRequest,
		) ([]analysis.PackageFactAnalyzerDiagnostic, error) {
			return []analysis.PackageFactAnalyzerDiagnostic{
				{
					Analyzer: "externalpoint",
					Path: path,
					Range: source.Range{
						Start: primary.Start,
						End: primary.Start,
					},
					Message: "external point diagnostic",
				},
				{
					Analyzer: "externalpoint",
					Path: path,
					Range: primary,
					Message: "external span diagnostic",
				},
				{
					Analyzer: "externalpoint",
					Path: path,
					Range: source.Range{Start: brace, End: brace},
					Message: "external brace diagnostic",
				},
			}, nil
		},
	)
	result, err := analysis.RunPackages(
		analysis.WithPackageFactAnalyzerRunner(context.Background(), runner),
		registry,
		analysis.RunOptions{Preset: rules.PresetCorrectness},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 3 {
		t.Fatalf("RunPackages() = %#v", result)
	}
	widened := map[string]bool{}
	ranges := map[string]source.Range{}
	for _, diagnostic := range result.Files[0].Diagnostics {
		widened[diagnostic.Message] = diagnostic.WidenedFromPoint
		ranges[diagnostic.Message] = diagnostic.Range
	}
	if !widened["external point diagnostic"] ||
		ranges["external point diagnostic"] != primary ||
		widened["external span diagnostic"] ||
		ranges["external span diagnostic"] != primary ||
		widened["external brace diagnostic"] ||
		ranges["external brace diagnostic"] != (source.Range{Start: brace, End: brace}) {
		t.Fatalf("external diagnostics = %#v", result.Files[0].Diagnostics)
	}
}
