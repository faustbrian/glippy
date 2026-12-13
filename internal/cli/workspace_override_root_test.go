package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	glippyreport "github.com/faustbrian/glippy/internal/report"
)

// TestWorkspaceMemberOverridePathsUsePolicyRoot covers [[lint.overrides]]
// paths for member W/a of a go.work workspace W. With the configuration at W,
// they resolve from W, as the baseline does, so "a/**" matches W/a/x.go and
// "x.go" does not. With a configuration in the member, or without go.work so
// W/a is a single module below the configuration, they resolve from W/a. Check,
// the language server, and config show agree on every case, and config show
// finds the baseline beside the same root and prints that root when it is not
// the project root. An explicit --config keeps W/a as the root.
func TestWorkspaceMemberOverridePathsUsePolicyRoot(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// layout is "workspace", "member" (configuration in W/a), "single"
		// (no go.work, configuration in W), or "explicit" (configuration in
		// W given with --config).
		layout string
		pattern string
		match bool
	}{
		{"workspace configuration matches member path", "workspace", "a/**", true},
		{"workspace configuration ignores module path", "workspace", "x.go", false},
		{"member configuration matches module path", "member", "x.go", true},
		{"member configuration ignores workspace path", "member", "a/**", false},
		{"single module matches module path", "single", "x.go", true},
		{"single module ignores parent path", "single", "a/**", false},
		{"explicit configuration matches module path", "explicit", "x.go", true},
		{"explicit configuration ignores workspace path", "explicit", "a/**", false},
	}
	for _, test := range tests {
		t.Run(
			test.name,
			func(t *testing.T) {
				t.Parallel()

				workspace, member := writeLSPWorkspace(t, false)
				policyRoot, relative := workspace, "a/x.go"
				configurationDirectory := workspace
				explicitPath := ""
				switch test.layout {
				case "member":
					policyRoot, relative = member, "x.go"
					configurationDirectory = member
				case "single":
					policyRoot, relative = member, "x.go"
					if err := os.Remove(filepath.Join(workspace, "go.work"));
						err != nil {
						t.Fatal(err)
					}
				case "explicit":
					policyRoot, relative = member, "x.go"
					explicitPath = filepath.Join(workspace, ".glippy.toml")
				}
				configurationPath := filepath.Join(
					configurationDirectory,
					".glippy.toml",
				)
				configuration := "version = 1\n[lint]\npresets = []\n\n" +
					"[[lint.overrides]]\npaths = [\"" +
					test.pattern +
					"\"]\n\n[lint.overrides.rules]\n\"self-assignment\" = \"warn\"\n"
				writeChangedCLIFile(t, configurationPath, configuration)

				path := filepath.Join(member, "x.go")
				for _, input := range []string{filepath.Join(member, "..."), path} {
					var buffer bytes.Buffer
					exitCode := runLintCheck(
						context.Background(),
						lintInvocation{
							configPath: explicitPath,
							paths: []string{input},
							reporter: glippyreport.Text,
						},
						&buffer,
						&buffer,
						newLSPWorkspaceRegistry(t),
					)
					output := buffer.String()
					found := strings.Contains(output, "self-assignment")
					if found != test.match ||
						(exitCode == ExitSuccess) == test.match {
						t.Fatalf(
							"check %s = %d, %q",
							input,
							exitCode,
							output,
						)
					}
				}

				text, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				backend := &lspBackend{
					registry: newLSPWorkspaceRegistry(t),
					invocation: lspInvocation{configPath: explicitPath},
				}
				diagnostics := analyzeLSPDocument(
					t,
					backend,
					path,
					1,
					text,
				).Diagnostics
				if (len(diagnostics) == 1) != test.match ||
					len(diagnostics) > 1 ||
					(test.match &&
						!strings.Contains(
							diagnostics[0].Code,
							"self-assignment",
						)) {
					t.Fatalf("diagnostics = %+v", diagnostics)
				}
				task, _, err := backend.task(path)
				if err != nil ||
					task.root != member ||
					task.options.analysis.PathRoot != policyRoot {
					t.Fatalf("task(%s) = %+v, %v", path, task, err)
				}

				matched := "none"
				if test.match {
					matched = "1"
				}
				writeChangedCLIFile(
					t,
					configurationPath,
					configuration + "\n[lint.baseline]\npath = \"b.json\"\n",
				)
				writeChangedCLIFile(t, filepath.Join(policyRoot, "b.json"), "{}\n")
				arguments := []string{"config", "show", path}
				if explicitPath != "" {
					arguments = []string{
						"config",
						"show",
						"--config=" + explicitPath,
						path,
					}
				}
				var stdout, stderr bytes.Buffer
				exitCode := RunContext(
					context.Background(),
					arguments,
					strings.NewReader(""),
					&stdout,
					&stderr,
				)
				for _, expected := range
					[]string{
						"path overrides: configured=1 matched=" +
							matched +
							" path=" +
							relative +
							"\n",
						"project root: " + member + "\n",
						"baseline: b.json (present;",
					} {
					if exitCode != ExitSuccess ||
						!strings.Contains(stdout.String(), expected) {
						t.Fatalf(
							"config show = %d, missing %q:\n%s%s",
							exitCode,
							expected,
							stdout.String(),
							stderr.String(),
						)
					}
				}
				// The policy root line appears only when it differs from the
				// project root.
				policyLine := "policy root: " + policyRoot + "\n"
				if strings.Contains(stdout.String(), policyLine) !=
					(policyRoot != member) ||
					(policyRoot == member &&
						strings.Contains(stdout.String(), "policy root:")) {
					t.Fatalf("config show policy root:\n%s", stdout.String())
				}
			},
		)
	}
}
