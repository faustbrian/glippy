package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunCheckNamesTheLintCommandThatAppliesFixes(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	if err := os.WriteFile(
		filepath.Join(root, "go.mod"),
		[]byte("module example.com/sample\n\ngo 1.25.0\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "sample.go")
	if err := os.WriteFile(
		path,
		[]byte("package sample\n\nfunc run(value int) {\n\tvalue = value\n}\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	for command, want := range
		map[string]string{
			"lint": "(apply with --fix-suggestions)",
			"check": "(apply with glippy lint --fix-suggestions)",
		} {
		for _, reporter := range []string{"text", "short"} {
			var stdout, stderr bytes.Buffer
			Run(
				[]string{
					command,
					"--reporter=" + reporter,
					"--warn",
					"self-assignment",
					path,
				},
				bytes.NewReader(nil),
				&stdout,
				&stderr,
			)
			if !strings.Contains(stdout.String(), "remove-self-assignment " + want) {
				t.Fatalf(
					"%s --reporter=%s stdout = %q, stderr = %q",
					command,
					reporter,
					stdout.String(),
					stderr.String(),
				)
			}
		}
	}
}
