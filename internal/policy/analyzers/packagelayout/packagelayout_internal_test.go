package packagelayout

import (
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"testing"

	"golang.org/x/tools/go/analysis"

	"github.com/faustbrian/glippy/internal/policy"
)

func runOnSource(
	t *testing.T,
	filename string,
	source string,
	layouts []policy.PackageLayoutPolicy,
	readFile func(string) ([]byte, error),
) ([]analysis.Diagnostic, *token.FileSet, error) {
	t.Helper()
	fileSet := token.NewFileSet()
	file, err := parser.ParseFile(fileSet, filename, source, 0)
	if err != nil {
		t.Fatal(err)
	}
	analyzer, err := New(layouts)
	if err != nil {
		t.Fatal(err)
	}
	var diagnostics []analysis.Diagnostic
	pass := &analysis.Pass{
		Fset: fileSet,
		Files: []*ast.File{file},
		Pkg: types.NewPackage("example.com/a", "a"),
		ReadFile: readFile,
		Report: func(diagnostic analysis.Diagnostic) {
			diagnostics = append(diagnostics, diagnostic)
		},
	}
	_, err = analyzer.Run(pass)
	return diagnostics, fileSet, err
}

// TestRunReturnsReadErrors covers a source the pass cannot read, which fails
// the analysis instead of skipping the content check.
func TestRunReturnsReadErrors(t *testing.T) {
	t.Parallel()

	unreadable := errors.New("unreadable")
	_, _, err := runOnSource(
		t,
		"/module/a/a.go",
		"package a\n",
		[]policy.PackageLayoutPolicy{
			{
				Pattern: "example.com/a",
				Contents: []policy.PackageLayoutContentPolicy{
					{Files: "*.go", Require: []string{"x"}},
				},
			},
		},
		func(string) ([]byte, error) {
			return nil, unreadable
		},
	)
	if !errors.Is(err, unreadable) {
		t.Fatalf("Run() = %v", err)
	}
}

func TestDenyRangeCoversTheDeniedText(t *testing.T) {
	t.Parallel()

	source := "package a\n\nvar text = \"needle\"\n"
	diagnostics, fileSet, err := runOnSource(
		t,
		"/module/a/a.go",
		source,
		[]policy.PackageLayoutPolicy{
			{
				Pattern: "example.com/a",
				Contents: []policy.PackageLayoutContentPolicy{
					{Files: "*.go", Deny: []string{"needle"}},
				},
			},
		},
		func(string) ([]byte, error) {
			return []byte(source), nil
		},
	)
	if err != nil || len(diagnostics) != 1 {
		t.Fatalf("diagnostics = %#v, %v", diagnostics, err)
	}
	start := fileSet.Position(diagnostics[0].Pos).Offset
	end := fileSet.Position(diagnostics[0].End).Offset
	if source[start:end] != "needle" {
		t.Fatalf("deny range = %q", source[start:end])
	}
}

// TestTestFilesAreNotPartOfTheLayout covers an augmented test variant that
// stands in for its package: its test files neither satisfy nor break the
// layout.
func TestTestFilesAreNotPartOfTheLayout(t *testing.T) {
	t.Parallel()

	diagnostics, _, err := runOnSource(
		t,
		"/module/a/a_test.go",
		"package a\n",
		[]policy.PackageLayoutPolicy{
			{Pattern: "example.com/a", RequiredFiles: []string{"*.go"}, Closed: true},
		},
		func(string) ([]byte, error) {
			return nil, errors.New("unexpected read")
		},
	)
	if err != nil || len(diagnostics) != 0 {
		t.Fatalf("diagnostics = %#v, %v", diagnostics, err)
	}
}

// TestTestFileDoesNotSatisfyRequiredFiles covers a test file beside a
// production file: a_test.go must not satisfy required-files a*.go.
func TestTestFileDoesNotSatisfyRequiredFiles(t *testing.T) {
	t.Parallel()

	fileSet := token.NewFileSet()
	var files []*ast.File
	for _, name := range []string{"/module/a/a_test.go", "/module/a/b.go"} {
		file, err := parser.ParseFile(fileSet, name, "package a\n", 0)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, file)
	}
	analyzer, err := New(
		[]policy.PackageLayoutPolicy{
			{Pattern: "example.com/a", RequiredFiles: []string{"a*.go"}},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	var messages []string
	pass := &analysis.Pass{
		Fset: fileSet,
		Files: files,
		Pkg: types.NewPackage("example.com/a", "a"),
		Report: func(diagnostic analysis.Diagnostic) {
			messages = append(messages, diagnostic.Message)
		},
	}
	if _, err := analyzer.Run(pass); err != nil {
		t.Fatal(err)
	}
	want := "architecture/package-layout: package example.com/a has no file matching a*.go, as layout example.com/a requires"
	if len(messages) != 1 || messages[0] != want {
		t.Fatalf("messages = %q, want %q", messages, want)
	}
}
