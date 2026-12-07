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

// versionedImportFixture imports a module package whose path ends in
// go-dice while it declares package dice, beside prefix, which another file
// declares and so stays unresolved in this file alone. Only the recorded
// package name shows that the fix removes the import's last use.
const versionedImportFixture = `package sample

import "example.com/versioned/go-dice"

func run() int { return prefix.Value + target(dice.Roll()) }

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
	writeChangedCLIFile(
		t,
		filepath.Join(root, "other.go"),
		"package sample\n\nvar prefix struct{ Value int }\n",
	)
	if err := os.MkdirAll(filepath.Join(root, "go-dice"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeChangedCLIFile(
		t,
		filepath.Join(root, "go-dice", "dice.go"),
		"package dice\n\nfunc Roll() int { return 4 }\n",
	)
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
		bytes.Contains(got, []byte("go-dice")) ||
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
		if bytes.Contains(action.NewText, []byte("go-dice")) ||
			!bytes.Contains(action.NewText, []byte("prefix.Value + primary()")) {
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

func TestMergeTargetFileResultsUnitesDotImportExports(t *testing.T) {
	t.Parallel()

	left := analysis.Result{
		Path: "/project/source.go",
		Digest: source.Digest{1},
		DotImportExports: map[string][]string{
			"time": {"Now", "Since"},
			"example.com/platform": {"Linux"},
		},
	}
	right := analysis.Result{
		Path: "/project/source.go",
		Digest: source.Digest{1},
		DotImportExports: map[string][]string{"time": {"Since", "Until"}},
	}
	merged, err := mergeTargetFileResults(left, right)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][]string{
		"time": {"Now", "Since", "Until"},
		"example.com/platform": {"Linux"},
	}
	if !reflect.DeepEqual(merged.DotImportExports, want) {
		t.Fatalf("merged dot import exports = %#v, want %#v", merged.DotImportExports, want)
	}
	none, err := mergeTargetFileResults(
		analysis.Result{Path: left.Path, Digest: left.Digest},
		analysis.Result{Path: left.Path, Digest: left.Digest},
	)
	if err != nil || none.DotImportExports != nil {
		t.Fatalf("merged without dot imports = %#v, error %v", none.DotImportExports, err)
	}
}

// standardImportFixture removes the last strings use through a syntax rule
// while prefix, declared in another file, stays unresolved in this one, so
// only the standard library check shows that strings binds its last path
// element.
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

func TestRunLintFixPrunesAStandardImportBesideAnUnresolvedQualifier(t *testing.T) {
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

func TestLSPFixPrunesAStandardImportBesideAnUnresolvedQualifier(t *testing.T) {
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

func TestRunLintFixRejectsASyntaxOnlyFixThatMayLeaveAnUnusedImport(t *testing.T) {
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
		newCLIFixRegistry(t, rules.FixSafe),
	)
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	// Without types nothing shows that dice is the import's name, so the
	// fix that removes dice.Roll() is rejected instead of leaving an unused
	// import behind.
	if exitCode == ExitSuccess ||
		string(got) != versionedImportFixture ||
		!bytes.Contains(
			stdout.Bytes(),
			[]byte(
				`cannot prove whether import "example.com/versioned/go-dice" is still used`,
			),
		) {
		t.Fatalf(
			"runLintFix() = exit %d, stdout %q, stderr %q, source %q",
			exitCode,
			stdout.String(),
			stderr.String(),
			got,
		)
	}
}
