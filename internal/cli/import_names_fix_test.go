package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/lsp"
	glippyreport "github.com/faustbrian/glippy/internal/report"
	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/source"
)

// versionedImportFixture imports a package whose path ends in a version
// element, so only the recorded package name, rand, shows that the fix
// removes its last use.
const versionedImportFixture = `package sample

import "math/rand/v2"

func run() int { return target(rand.IntN(6)) }

func target(int) int { return 0 }

func primary() int { return 1 }
`

func writeVersionedImportModule(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	writeChangedCLIFile(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/versioned\n\ngo 1.26.0\n",
	)
	writeChangedCLIFile(t, filepath.Join(root, "sample.go"), versionedImportFixture)
	return root
}

func TestRunLintFixRemovesAnImportByItsRecordedPackageName(t *testing.T) {
	t.Parallel()

	root := writeVersionedImportModule(t)
	path := filepath.Join(root, "sample.go")
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	exitCode := runLintFix(
		context.Background(),
		lintInvocation{
			fix: true,
			paths: []string{filepath.Join(root, "...")},
			reporter: glippyreport.Text,
		},
		&stdout,
		&stderr,
		newCLITypesFixRegistry(t, "primary"),
	)
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if exitCode != ExitSuccess ||
		stderr.Len() != 0 ||
		bytes.Contains(got, []byte("math/rand/v2")) ||
		!bytes.Contains(got, []byte("return primary()")) {
		t.Fatalf(
			"runLintFix() = exit %d, stdout %q, stderr %q, source %q",
			exitCode,
			stdout.String(),
			stderr.String(),
			got,
		)
	}
}

func TestLSPFixRemovesAnImportByItsRecordedPackageName(t *testing.T) {
	t.Parallel()

	root := writeVersionedImportModule(t)
	path := filepath.Join(root, "sample.go")
	backend := &lspBackend{registry: newCLITypesFixRegistry(t, "primary")}
	document := lsp.Document{
		URI: "file://" + filepath.ToSlash(path),
		Path: path,
		Version: 1,
		Text: []byte(versionedImportFixture),
	}
	analyzed, err := backend.Analyze(context.Background(), document)
	if err != nil {
		t.Fatal(err)
	}
	actions, err := backend.CodeActions(
		context.Background(),
		document,
		analyzed,
		source.Range{Start: 0, End: len(versionedImportFixture)},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(actions) == 0 {
		t.Fatalf("CodeActions() = no actions for %#v", analyzed.Diagnostics)
	}
	for _, action := range actions {
		if bytes.Contains(action.NewText, []byte("math/rand/v2")) ||
			!bytes.Contains(action.NewText, []byte("return primary()")) {
			t.Fatalf("CodeActions() action %q = %q", action.Title, action.NewText)
		}
	}
}

func TestMergeTargetFileResultsUnitesImportNames(t *testing.T) {
	t.Parallel()

	left := analysis.Result{
		Path: "/project/source.go",
		Digest: source.Digest{1},
		ImportNames: map[string]string{
			"math/rand/v2": "rand",
			"example.com/platform": "linux",
		},
	}
	right := analysis.Result{
		Path: "/project/source.go",
		Digest: source.Digest{1},
		ImportNames: map[string]string{
			"gopkg.in/yaml.v3": "yaml",
			"example.com/platform": "darwin",
			"math/rand/v2": "rand",
		},
	}
	merged, err := mergeTargetFileResults(left, right)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"math/rand/v2": "rand", "gopkg.in/yaml.v3": "yaml"}
	if !reflect.DeepEqual(merged.ImportNames, want) {
		t.Fatalf("merged import names = %#v, want %#v", merged.ImportNames, want)
	}
	untyped, err := mergeTargetFileResults(
		analysis.Result{Path: left.Path, Digest: left.Digest},
		analysis.Result{Path: left.Path, Digest: left.Digest},
	)
	if err != nil || untyped.ImportNames != nil {
		t.Fatalf("untyped merged import names = %#v, error %v", untyped.ImportNames, err)
	}
}

// standardImportFixture removes the last strings use through a syntax rule
// while prefix, declared in another file, stays unresolved in this one, so
// only the module path shows that strings is the standard library package.
const standardImportFixture = `package sample

import "strings"

func run(text string) string { return prefix.Value + target(strings.TrimSpace(text)) }
`

func writeStandardImportModule(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	writeChangedCLIFile(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/standard\n\ngo 1.26.0\n",
	)
	writeChangedCLIFile(t, filepath.Join(root, "sample.go"), standardImportFixture)
	writeChangedCLIFile(
		t,
		filepath.Join(root, "other.go"),
		"package sample\n\nvar prefix struct{ Value string }\n\n" +
			"func target(string) string { return \"\" }\n\n" +
			"func primary() string { return \"\" }\n",
	)
	return root
}

func TestRunLintFixPassesTheModulePathForStandardImports(t *testing.T) {
	t.Parallel()

	root := writeStandardImportModule(t)
	path := filepath.Join(root, "sample.go")
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	exitCode := runLintFix(
		context.Background(),
		lintInvocation{
			fix: true,
			paths: []string{filepath.Join(root, "...")},
			reporter: glippyreport.Text,
		},
		&stdout,
		&stderr,
		newCLIFixRegistry(t, rules.FixSafe),
	)
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if exitCode != ExitSuccess ||
		stderr.Len() != 0 ||
		bytes.Contains(got, []byte(`"strings"`)) ||
		!bytes.Contains(got, []byte("prefix.Value + primary()")) {
		t.Fatalf(
			"runLintFix() = exit %d, stdout %q, stderr %q, source %q",
			exitCode,
			stdout.String(),
			stderr.String(),
			got,
		)
	}
}

func TestLSPFixPassesTheModulePathForStandardImports(t *testing.T) {
	t.Parallel()

	root := writeStandardImportModule(t)
	path := filepath.Join(root, "sample.go")
	backend := &lspBackend{registry: newCLIFixRegistry(t, rules.FixSafe)}
	document := lsp.Document{
		URI: "file://" + filepath.ToSlash(path),
		Path: path,
		Version: 1,
		Text: []byte(standardImportFixture),
	}
	analyzed, err := backend.Analyze(context.Background(), document)
	if err != nil {
		t.Fatal(err)
	}
	actions, err := backend.CodeActions(
		context.Background(),
		document,
		analyzed,
		source.Range{Start: 0, End: len(standardImportFixture)},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(actions) == 0 {
		t.Fatalf("CodeActions() = no actions for %#v", analyzed.Diagnostics)
	}
	for _, action := range actions {
		if bytes.Contains(action.NewText, []byte(`"strings"`)) ||
			!bytes.Contains(action.NewText, []byte("prefix.Value + primary()")) {
			t.Fatalf("CodeActions() action %q = %q", action.Title, action.NewText)
		}
	}
}

func TestFixModulePathPrefersTheRecordedModule(t *testing.T) {
	t.Parallel()

	root := writeStandardImportModule(t)
	path := filepath.Join(root, "sample.go")
	if got := fixModulePath(analysis.Result{}, path); got != "example.com/standard" {
		t.Fatalf("fixModulePath(go.mod) = %q", got)
	}
	recorded := analysis.Result{ModulePath: "example.com/recorded"}
	if got := fixModulePath(recorded, path); got != "example.com/recorded" {
		t.Fatalf("fixModulePath(recorded) = %q", got)
	}
	if got := fixModulePath(analysis.Result{}, filepath.Join(t.TempDir(), "x.go")); got != "" {
		t.Fatalf("fixModulePath(no module) = %q", got)
	}
}
