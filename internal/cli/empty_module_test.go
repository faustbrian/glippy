package cli

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
)

type failingFactAnalyzerRunner struct{}

func (failingFactAnalyzerRunner) RunPackageFactAnalyzer(
	context.Context,
	analysis.PackageFactAnalyzerRequest,
) ([]analysis.PackageFactAnalyzerDiagnostic, error) {
	return nil, errors.New("no packages to vet")
}

// TestRunLintSucceedsInModuleWithoutPackages runs the default configuration,
// whose printf-arguments rule uses go vet, in a module with only go.mod. go
// vet fails there with "no packages to vet", so it must not run.
func TestRunLintSucceedsInModuleWithoutPackages(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeChangedCLIFile(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/empty\n\ngo 1.26.0\n",
	)
	ctx := analysis.WithPackageFactAnalyzerRunner(
		context.Background(),
		failingFactAnalyzerRunner{},
	)
	for _, command := range []string{"lint", "check"} {
		var stdout bytes.Buffer
		var stderr bytes.Buffer
		exitCode := RunContext(
			ctx,
			[]string{command, filepath.Join(root, "...")},
			bytes.NewReader(nil),
			&stdout,
			&stderr,
		)
		if exitCode != ExitSuccess || stderr.Len() != 0 {
			t.Fatalf(
				"%s in an empty module = exit %d, stdout %q, stderr %q",
				command,
				exitCode,
				stdout.String(),
				stderr.String(),
			)
		}
	}
}
