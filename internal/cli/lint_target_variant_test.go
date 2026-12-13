package cli

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"testing"

	glippyreport "github.com/faustbrian/glippy/internal/report"
)

func TestRunLintTargetMatrixTagsFindingsFromTargetFacts(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	files := map[string]string{
		"go.mod": "module example.com/fetch\n\ngo 1.26.0\n",
		"fetch.go": "package fetch\n\nimport \"net/http\"\n\n" +
			"func Fetch(client *http.Client) error {\n" +
			"\tresponse, err := client.Get(\"https://example.com\")\n" +
			"\tif err != nil {\n\t\treturn err\n\t}\n" +
			"\tdrain(response)\n\treturn nil\n}\n",
		// Only the linux helper closes the body.
		"drain_linux.go": "package fetch\n\nimport \"net/http\"\n\n" +
			"func drain(response *http.Response) { _ = response.Body.Close() }\n",
		"drain_windows.go": "package fetch\n\nimport \"net/http\"\n\n" +
			"func drain(response *http.Response) { _ = response.StatusCode }\n",
	}
	for name, content := range files {
		writeChangedCLIFile(t, filepath.Join(root, name), content)
	}
	configurationPath := filepath.Join(root, ".glippy.toml")
	writeChangedCLIFile(
		t,
		configurationPath,
		"version = 1\n" +
			"\n[[analysis.targets]]\ngoos = \"linux\"\ngoarch = \"amd64\"\n" +
			"\n[[analysis.targets]]\ngoos = \"windows\"\ngoarch = \"amd64\"\n",
	)
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	exitCode := runLintCheck(
		context.Background(),
		lintInvocation{
			configPath: configurationPath,
			only: []string{"http-response-body-not-closed"},
			paths: []string{filepath.Join(root, "...")},
			reporter: glippyreport.Short,
		},
		&stdout,
		&stderr,
		newDeadCodeMatrixRegistry(t),
	)
	// The body stays open only on windows, and the finding says so.
	want := filepath.Join(root, "fetch.go") +
		":6:2: warn[http-response-body-not-closed][windows/amd64]"
	if exitCode != ExitFindings ||
		!strings.Contains(stdout.String(), want) ||
		strings.Count(stdout.String(), "http-response-body-not-closed][") != 1 ||
		stderr.String() != "" {
		t.Fatalf(
			"exit %d, want %q\nstdout:\n%s\nstderr %q",
			exitCode,
			want,
			stdout.String(),
			stderr.String(),
		)
	}
}
