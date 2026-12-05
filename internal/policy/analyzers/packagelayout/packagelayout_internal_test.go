package packagelayout

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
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

// TestRequiredSubpackagesListTheDirectory covers the directory entries that
// can and cannot hold a required subpackage: only directories the go command
// would descend into count, whether or not they hold Go files.
func TestRequiredSubpackagesListTheDirectory(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	for _, directory := range []string{"model/sub", "_storage", ".storage", "testdata"} {
		if err := os.MkdirAll(filepath.Join(root, directory), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "api"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	diagnostics, _, err := runOnSource(
		t,
		filepath.Join(root, "a.go"),
		"package a\n",
		[]policy.PackageLayoutPolicy{
			{
				Pattern: "example.com/a",
				RequiredSubpackages: []string{"model", "*storage", "api"},
			},
		},
		func(string) ([]byte, error) {
			return nil, errors.New("unexpected read")
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	var missing []string
	for _, diagnostic := range diagnostics {
		_, rest, _ := strings.Cut(diagnostic.Message, "directory matching ")
		pattern, _, _ := strings.Cut(rest, ",")
		missing = append(missing, pattern)
	}
	want := []string{"*storage", "api"}
	if strings.Join(missing, " ") != strings.Join(want, " ") {
		t.Fatalf("missing = %q, want %q", missing, want)
	}
}

// TestRequiredSubpackagesReturnListingErrors covers a package directory that
// cannot be listed, which fails the analysis instead of reporting every
// required subpackage as missing.
func TestRequiredSubpackagesReturnListingErrors(t *testing.T) {
	t.Parallel()

	_, _, err := runOnSource(
		t,
		filepath.Join(t.TempDir(), "missing", "a.go"),
		"package a\n",
		[]policy.PackageLayoutPolicy{
			{Pattern: "example.com/a", RequiredSubpackages: []string{"model"}},
		},
		nil,
	)
	if !errors.Is(err, os.ErrNotExist) ||
		!strings.Contains(err.Error(), "list package directory") {
		t.Fatalf("Run() = %v", err)
	}
}

// runAncestorCheck analyzes the package example.com/a/x/y, whose file is
// a.go under root/a/x/y, with module as pass.Module.
func runAncestorCheck(
	t *testing.T,
	root string,
	module *analysis.Module,
	pattern string,
) ([]string, error) {
	t.Helper()
	fileSet := token.NewFileSet()
	file, err := parser.ParseFile(
		fileSet,
		filepath.Join(root, "a", "x", "y", "a.go"),
		"package y\n",
		0,
	)
	if err != nil {
		t.Fatal(err)
	}
	analyzer, err := New(
		[]policy.PackageLayoutPolicy{
			{Pattern: pattern, RequiredSubpackages: []string{"model"}},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	var messages []string
	_, err = analyzer.Run(
		&analysis.Pass{
			Fset: fileSet,
			Files: []*ast.File{file},
			Pkg: types.NewPackage("example.com/a/x/y", "y"),
			Module: module,
			Report: func(diagnostic analysis.Diagnostic) {
				messages = append(messages, diagnostic.Message)
			},
		},
	)
	return messages, err
}

// TestAncestorChecksStayInsideTheModule covers ancestors above the module
// root, whose import paths do not follow directories, and an ancestor
// inside the module, which the first descent reports for.
func TestAncestorChecksStayInsideTheModule(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "a", "x", "y"), 0o755); err != nil {
		t.Fatal(err)
	}
	module := &analysis.Module{Path: "example.com/a"}
	messages, err := runAncestorCheck(t, root, module, "example.com")
	if err != nil || len(messages) != 0 {
		t.Fatalf("outside-module ancestor = %q, %v", messages, err)
	}
	messages, err = runAncestorCheck(t, root, module, "example.com/a/x")
	want := "architecture/package-layout: package example.com/a/x has no subpackage directory matching model, as layout example.com/a/x requires"
	if err != nil || len(messages) != 1 || messages[0] != want {
		t.Fatalf("inside-module ancestor = %q, %v", messages, err)
	}
}

// TestAncestorChecksReturnListingErrors covers an ancestor directory that
// cannot be listed, which fails the analysis.
func TestAncestorChecksReturnListingErrors(t *testing.T) {
	t.Parallel()

	_, err := runAncestorCheck(t, filepath.Join(t.TempDir(), "missing"), nil, "example.com/a/x")
	if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Run() = %v", err)
	}
}

// TestAncestorDescentSkipsSubdirectoriesWithoutPackages covers an ancestor
// whose first subdirectory leads to no buildable package, such as a test-only
// or empty directory: the descent continues to the first subdirectory that
// does, so that directory cannot switch the ancestor's check off. A
// subdirectory that leads to a package deeper down still takes precedence.
func TestAncestorDescentSkipsSubdirectoriesWithoutPackages(t *testing.T) {
	t.Parallel()

	write := func(t *testing.T, path string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("package p\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want := "architecture/package-layout: package example.com/a/x has no subpackage directory matching model, as layout example.com/a/x requires"

	root := t.TempDir()
	write(t, filepath.Join(root, "a", "x", "arch", "dependencies_test.go"))
	write(t, filepath.Join(root, "a", "x", "empty", "deeper", "_ignored.go"))
	write(t, filepath.Join(root, "a", "x", "y", "a.go"))
	messages, err := runAncestorCheck(t, root, nil, "example.com/a/x")
	if err != nil || len(messages) != 1 || messages[0] != want {
		t.Fatalf("descent past package-less subdirectories = %q, %v", messages, err)
	}

	earlier := t.TempDir()
	write(t, filepath.Join(earlier, "a", "x", "b", "deeper", "b.go"))
	write(t, filepath.Join(earlier, "a", "x", "y", "a.go"))
	messages, err = runAncestorCheck(t, earlier, nil, "example.com/a/x")
	if err != nil || len(messages) != 0 {
		t.Fatalf(
			"an earlier subdirectory with a deeper package reports, not y: %q, %v",
			messages,
			err,
		)
	}
}

// TestAncestorDescentReturnsSiblingListingErrors covers an earlier sibling
// that cannot be listed, which fails the analysis rather than letting the
// later package report for the ancestor.
func TestAncestorDescentReturnsSiblingListingErrors(t *testing.T) {
	t.Parallel()

	if os.Geteuid() == 0 {
		t.Skip("root can list unreadable directories")
	}
	root := t.TempDir()
	locked := filepath.Join(root, "a", "x", "arch")
	if err := os.MkdirAll(locked, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "a", "x", "y"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(locked, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(
		func() {
			_ = os.Chmod(locked, 0o755)
		},
	)
	_, err := runAncestorCheck(t, root, nil, "example.com/a/x")
	if !errors.Is(err, os.ErrPermission) ||
		!strings.Contains(err.Error(), "list package directory") {
		t.Fatalf("Run() = %v", err)
	}
}
