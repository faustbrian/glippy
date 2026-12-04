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

// TestRunReturnsReadErrors covers a source the pass cannot read, which fails
// the analysis instead of skipping the content check.
func TestRunReturnsReadErrors(t *testing.T) {
	t.Parallel()

	fileSet := token.NewFileSet()
	file, err := parser.ParseFile(fileSet, "/module/a/a.go", "package a\n", 0)
	if err != nil {
		t.Fatal(err)
	}
	analyzer, err := New(
		[]policy.PackageLayoutPolicy{
			{
				Pattern: "example.com/a",
				Contents: []policy.PackageLayoutContentPolicy{
					{Files: "*.go", Require: []string{"x"}},
				},
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	unreadable := errors.New("unreadable")
	pass := &analysis.Pass{
		Fset: fileSet,
		Files: []*ast.File{file},
		Pkg: types.NewPackage("example.com/a", "a"),
		ReadFile: func(string) ([]byte, error) {
			return nil, unreadable
		},
		Report: func(analysis.Diagnostic) {
			t.Fatal("unexpected report")
		},
	}
	if _, err := analyzer.Run(pass); !errors.Is(err, unreadable) {
		t.Fatalf("Run() = %v", err)
	}
}
