package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeDotImportModule writes a module whose only file dot-imports fmt and
// time, with the pedantic simplification rules enabled.
func writeDotImportModule(t *testing.T, source string) string {
	t.Helper()
	root := t.TempDir()
	files := map[string]string{
		"go.mod": "module example.com/dotimports\n\ngo 1.25.0\n",
		".glippy.toml": "version = 1\n[lint]\npresets = []\n[lint.rules]\n" +
			"unnecessary-format = \"warn\"\ntime-since = \"warn\"\ntime-until = \"warn\"\n",
		"sample.go": source,
	}
	for name, contents := range files {
		if err := os.WriteFile(filepath.Join(root, name), []byte(contents), 0o600);
			err != nil {
			t.Fatal(err)
		}
	}
	return filepath.Join(root, "sample.go")
}

func runDotImportFix(t *testing.T, path string) string {
	t.Helper()
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	exit := Run(
		[]string{"lint", "--fix-suggestions", path},
		strings.NewReader(""),
		&stdout,
		&stderr,
	)
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if exit != ExitSuccess || stderr.Len() != 0 || stdout.Len() != 0 {
		t.Fatalf(
			"dot import fix = exit %d, stdout %q, stderr %q, source %q",
			exit,
			stdout.String(),
			stderr.String(),
			got,
		)
	}
	return string(got)
}

func TestRunFixesThroughDotImportsAndRemovesTheUnusedOne(t *testing.T) {
	t.Parallel()

	path := writeDotImportModule(
		t,
		`package sample

import (
	. "fmt"
	. "time"
)

func run(start, deadline Time) (string, Duration, Duration) {
	return Sprintf("literal"), Now().Sub(start), deadline.Sub(Now())
}
`,
	)
	got := runDotImportFix(t, path)
	want := `package sample

import (
	. "time"
)

func run(start, deadline Time) (string, Duration, Duration) {
	return "literal", Since(start), Until(deadline)
}
`
	if got != want {
		t.Fatalf("dot import fix source = %q, want %q", got, want)
	}
}

func TestRunFixesThroughADotImportThatStaysUsed(t *testing.T) {
	t.Parallel()

	path := writeDotImportModule(
		t,
		`package sample

import . "fmt"

func run() string {
	Println("kept")
	return Sprintf("literal")
}
`,
	)
	got := runDotImportFix(t, path)
	want := `package sample

import . "fmt"

func run() string {
	Println("kept")
	return "literal"
}
`
	if got != want {
		t.Fatalf("dot import fix source = %q, want %q", got, want)
	}
}

func TestRunWithholdsATimeHelperThatALocalShadows(t *testing.T) {
	t.Parallel()

	input := `package sample

import . "time"

func run(start Time, Since int) (Duration, int) {
	return Now().Sub(start), Since
}
`
	path := writeDotImportModule(t, input)
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	exit := Run(
		[]string{"lint", "--fix-suggestions", path},
		strings.NewReader(""),
		&stdout,
		&stderr,
	)
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if exit != ExitFindings ||
		string(got) != input ||
		!strings.Contains(stdout.String(), "time-since") {
		t.Fatalf(
			"shadowed time helper = exit %d, stdout %q, stderr %q, source %q",
			exit,
			stdout.String(),
			stderr.String(),
			got,
		)
	}
}

func TestRunKeepsADotImportUsedOnlyAsAnEmbeddedField(t *testing.T) {
	t.Parallel()

	path := writeDotImportModule(
		t,
		`package sample

import . "fmt"

type wrapped struct {
	Stringer
}

func run() string {
	return Sprintf("ready")
}
`,
	)
	got := runDotImportFix(t, path)
	want := `package sample

import . "fmt"

type wrapped struct {
	Stringer
}

func run() string {
	return "ready"
}
`
	if got != want {
		t.Fatalf("dot import fix source = %q, want %q", got, want)
	}
}
