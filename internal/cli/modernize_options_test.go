package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	glippyreport "github.com/faustbrian/glippy/internal/report"
)

// writeModernizeProject writes a module whose sample has one omitzero, one
// rangeint, and one any finding, configured with the given modernize
// options.
func writeModernizeProject(t *testing.T, options string) string {
	t.Helper()
	root := t.TempDir()
	files := map[string]string{
		"go.mod": "module example.com/modernizeoptions\n\ngo 1.26.0\n",
		".glippy.toml": "version = 1\n" +
			"[lint.rules]\n" +
			"modernize = \"warn\"\n" +
			"[lint.rule-options.modernize]\n" +
			options,
		"sample.go": "package sample\n\ntype Inner struct{ Value int }\n\ntype Outer struct {\n\tInner Inner `json:\"inner,omitempty\"`\n}\n\nfunc count(n int) (total int) {\n\tfor i := 0; i < n; i++ {\n\t\ttotal += i\n\t}\n\treturn total\n}\n\nvar value interface{} = 1\n",
	}
	for name, contents := range files {
		if err := os.WriteFile(filepath.Join(root, name), []byte(contents), 0o600);
			err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func TestLintRunsOnlyTheConfiguredModernizeAnalyzers(t *testing.T) {
	t.Parallel()

	root := writeModernizeProject(t, "analyzers = [\"omitzero\"]\n")
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	exitCode := Run(
		[]string{"lint", "--reporter=json", filepath.Join(root, "sample.go")},
		strings.NewReader(""),
		&stdout,
		&stderr,
	)
	if exitCode != ExitFindings || stderr.Len() != 0 {
		t.Fatalf(
			"lint = exit %d, stdout %q, stderr %q",
			exitCode,
			stdout.String(),
			stderr.String(),
		)
	}
	var result glippyreport.LintResult
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	keys := make([]string, 0)
	for _, diagnostic := range result.Diagnostics {
		if diagnostic.RuleID == "modernize" {
			keys = append(keys, diagnostic.MessageKey)
		}
	}
	if strings.Join(keys, ",") != "omitzero" {
		t.Fatalf("modernize message keys = %#v", keys)
	}

	stdout.Reset()
	stderr.Reset()
	exitCode = Run([]string{"config", "show", root}, strings.NewReader(""), &stdout, &stderr)
	if exitCode != ExitSuccess ||
		stderr.Len() != 0 ||
		!strings.Contains(stdout.String(), "rule modernize: warn (") ||
		!strings.Contains(
			stdout.String(),
			"\n  option analyzers=[\"omitzero\"]\n  option exclude-analyzers=[]\n",
		) {
		t.Fatalf(
			"config show = exit %d, stdout %q, stderr %q",
			exitCode,
			stdout.String(),
			stderr.String(),
		)
	}
}

func TestConfigRejectsUnknownModernizeAnalyzers(t *testing.T) {
	t.Parallel()

	root := writeModernizeProject(t, "exclude-analyzers = [\"omitzer\"]\n")
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	exitCode := Run([]string{"config", "show", root}, strings.NewReader(""), &stdout, &stderr)
	if exitCode != ExitInvalidInvocation ||
		!strings.Contains(
			stderr.String(),
			"option \"exclude-analyzers\" for lint rule \"modernize\" has unknown value \"omitzer\"; want one of any, ",
		) {
		t.Fatalf(
			"config show = exit %d, stdout %q, stderr %q",
			exitCode,
			stdout.String(),
			stderr.String(),
		)
	}
}

func TestEmptyModernizeSelectionsFailConfigCheckAndLint(t *testing.T) {
	t.Parallel()

	for _, options := range
		[]string{
			"analyzers = []\n",
			"analyzers = [\"omitzero\"]\nexclude-analyzers = [\"omitzero\"]\n",
		} {
		root := writeModernizeProject(t, options)
		for _, arguments := range
			[][]string{
				{"config", "check", root},
				{"lint", filepath.Join(root, "sample.go")},
			} {
			var stdout bytes.Buffer
			var stderr bytes.Buffer
			exitCode := Run(arguments, strings.NewReader(""), &stdout, &stderr)
			if exitCode != ExitInvalidInvocation ||
				!strings.Contains(
					stderr.String(),
					`rule "modernize" options: modernize analyzers and exclude-analyzers leave no analyzer to run`,
				) {
				t.Fatalf(
					"%v with %q = exit %d, stdout %q, stderr %q",
					arguments,
					options,
					exitCode,
					stdout.String(),
					stderr.String(),
				)
			}
		}
	}
}
