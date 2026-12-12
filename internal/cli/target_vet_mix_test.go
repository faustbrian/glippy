package cli

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/source"
)

// TestRunLintPrintsAPrintfFindingOnceWhenTargetsMixGoVetAndInProcess covers
// a target matrix where go vet answers printf-arguments for one target and
// comes back incomplete for the other, so the rule runs in process there.
// Both report the same finding, which the matrix prints once for both
// targets.
func TestRunLintPrintsAPrintfFindingOnceWhenTargetsMixGoVetAndInProcess(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeChangedCLIFile(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/vetmix\n\ngo 1.26.0\n",
	)
	const call = `fmt.Printf("%d", "x")`
	contents := "package vetmix\n\nimport \"fmt\"\n\nfunc Print() { " + call + " }\n"
	path := filepath.Join(root, "print.go")
	writeChangedCLIFile(t, path, contents)
	configurationPath := filepath.Join(root, ".glippy.toml")
	writeChangedCLIFile(
		t,
		configurationPath,
		"version = 1\n\n[lint]\npresets = []\n\n[lint.rules]\nprintf-arguments = \"warn\"\n\n" +
			"[[analysis.targets]]\ngoos = \"linux\"\ngoarch = \"amd64\"\n\n" +
			"[[analysis.targets]]\ngoos = \"darwin\"\ngoarch = \"arm64\"\n",
	)
	// printf reports a mismatched argument at its directive.
	directive := strings.Index(contents, "%d")
	runner := vetMixRunner{
		path: path,
		range_: source.Range{Start: directive, End: directive + len("%d")},
		message: `fmt.Printf format %d has arg "x" of wrong type string`,
	}
	var stdout, stderr bytes.Buffer
	exitCode := RunContext(
		analysis.WithPackageFactAnalyzerRunner(context.Background(), runner),
		[]string{
			"lint",
			"--config=" + configurationPath,
			"--reporter=short",
			filepath.Join(root, "..."),
		},
		bytes.NewReader(nil),
		&stdout,
		&stderr,
	)
	lines := 0
	for line := range strings.SplitSeq(stdout.String(), "\n") {
		if strings.Contains(line, "printf-arguments") &&
			strings.Contains(line, "wrong type") {
			lines++
			if !strings.Contains(line, "[darwin/arm64,linux/amd64]") {
				t.Errorf("finding line %q does not name both targets", line)
			}
		}
	}
	if exitCode != ExitFindings || lines != 1 || stderr.Len() != 0 {
		t.Fatalf(
			"lint over mixed targets = exit %d, %d finding lines, stdout %q, stderr %q",
			exitCode,
			lines,
			stdout.String(),
			stderr.String(),
		)
	}
}

// vetMixRunner answers printf for linux with the finding go vet reports, and
// is incomplete for every other target.
type vetMixRunner struct {
	path string
	range_ source.Range
	message string
}

func (r vetMixRunner) RunPackageFactAnalyzer(
	_ context.Context,
	request analysis.PackageFactAnalyzerRequest,
) ([]analysis.PackageFactAnalyzerDiagnostic, error) {
	if request.LoadOptions.GOOS != "linux" {
		return nil, analysis.ErrPackageFactAnalyzerIncomplete
	}
	resolved, err := filepath.EvalSymlinks(r.path)
	if err != nil {
		return nil, err
	}
	path := r.path
	if _, found := request.Sources.Lookup(resolved); found {
		path = resolved
	}
	return []analysis.PackageFactAnalyzerDiagnostic{
		{Analyzer: request.Analyzer, Path: path, Range: r.range_, Message: r.message},
	}, nil
}
