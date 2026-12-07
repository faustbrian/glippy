package analysis_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	goanalysis "golang.org/x/tools/go/analysis"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/source"
)

const pointCommentInput = "package sample\r\n\r\n" +
	"/* first\r\n   second */\r\n" +
	"func run() {}\r\n"

const pointComment = "/* first\r\n   second */"

// pointCommentAnalyzer reports every comment at its position alone.
func pointCommentAnalyzer() *goanalysis.Analyzer {
	return &goanalysis.Analyzer{
		Name: "pointcomment",
		Doc: "reports comments at their position",
		Run: func(pass *goanalysis.Pass) (any, error) {
			for _, file := range pass.Files {
				for _, group := range file.Comments {
					pass.Report(
						goanalysis.Diagnostic{
							Pos: group.Pos(),
							Message: "comment",
						},
					)
				}
			}
			return nil, nil
		},
	}
}

func pointCommentWant() source.Range {
	start := strings.Index(pointCommentInput, pointComment)
	return source.Range{Start: start, End: start + len(pointComment)}
}

func TestAdaptAnalyzerWidensAPointAtACRLFBlockCommentToItsPhysicalEnd(t *testing.T) {
	t.Parallel()

	adapted, err := analysis.AdaptAnalyzer(
		pointCommentAnalyzer(),
		adapterOptions("point-comment"),
	)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := rules.NewRegistry(adapted)
	if err != nil {
		t.Fatal(err)
	}
	file, err := source.Load("/project/sample.go", []byte(pointCommentInput))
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
	if len(result.Diagnostics) != 1 ||
		result.Diagnostics[0].Range != pointCommentWant() ||
		!result.Diagnostics[0].WidenedFromPoint {
		t.Fatalf("Run() diagnostics = %#v", result.Diagnostics)
	}
}

func TestAdaptAnalyzerWidensAPointAtACRLFBlockCommentInTypedPackages(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeTypesFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/sample\n\ngo 1.26.0\n",
	)
	path := filepath.Join(root, "sample.go")
	writeTypesFixture(t, path, pointCommentInput)
	options := adapterOptions("point-comment")
	options.Metadata.Requirement = rules.RequireTypes
	options.ReadOnlyAudited = true
	adapted, err := analysis.AdaptAnalyzer(pointCommentAnalyzer(), options)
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
	if len(result.Files) != 1 ||
		len(result.Files[0].Diagnostics) != 1 ||
		result.Files[0].Diagnostics[0].Range != pointCommentWant() ||
		!result.Files[0].Diagnostics[0].WidenedFromPoint {
		t.Fatalf("RunPackages() = %#v", result)
	}
}
