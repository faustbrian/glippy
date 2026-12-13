package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/lsp"
	glippyreport "github.com/faustbrian/glippy/internal/report"
	"github.com/faustbrian/glippy/internal/rulecatalog"
)

const lspWorkspaceMemberGoMod = "module example.com/member\n\ngo 1.26.0\n\n" +
	"require example.com/baselined v1.0.0\n\n" +
	"replace example.com/baselined => ./baselined\n"

const lspWorkspaceMemberSource = "package member\n\n//run returns value.\n" +
	"func run(value int) int {\n\tvalue = value\n\treturn value\n}\n"

// TestLSPWorkspaceMemberUsesWorkspaceRootBaseline covers a go.work
// workspace W with member module W/a and the configuration and baseline at
// W: a Go document and a go.mod document in W/a resolve the root, baseline
// path and baseline keys that glippy check run from W uses, so their
// baselined findings stay hidden in the editor as they do in check.
func TestLSPWorkspaceMemberUsesWorkspaceRootBaseline(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		rules string
		// input is the check input relative to W.
		input string
		document string
		wantPath string
	}{
		{
			name: "Go document",
			rules: "\"comment-missing-space\" = \"warn\"\n",
			input: "...",
			document: "x.go",
			wantPath: "a/x.go",
		},
		{
			name: "typed Go document",
			rules: "\"self-assignment\" = \"warn\"\n",
			input: filepath.Join("a", "..."),
			document: "x.go",
			wantPath: "a/x.go",
		},
		{
			name: "go.mod document",
			rules: "\"architecture/module-require-deny\" = \"warn\"\n\n" +
				"[[lint.policy.denied-modules]]\n" +
				"module = \"example.com/baselined\"\nreason = \"retired\"\n",
			input: filepath.Join("a", "..."),
			document: "go.mod",
			wantPath: "a/go.mod",
		},
	}
	for _, test := range tests {
		t.Run(
			test.name,
			func(t *testing.T) {
				t.Parallel()

				workspace := t.TempDir()
				member := filepath.Join(workspace, "a")
				if err := os.MkdirAll(filepath.Join(member, "baselined"), 0o755);
					err != nil {
					t.Fatal(err)
				}
				writeChangedCLIFile(
					t,
					filepath.Join(workspace, "go.work"),
					"go 1.26.0\n\nuse ./a\n",
				)
				writeChangedCLIFile(
					t,
					filepath.Join(member, "go.mod"),
					lspWorkspaceMemberGoMod,
				)
				writeChangedCLIFile(
					t,
					filepath.Join(member, "baselined", "go.mod"),
					"module example.com/baselined\n\ngo 1.26.0\n",
				)
				writeChangedCLIFile(
					t,
					filepath.Join(member, "x.go"),
					lspWorkspaceMemberSource,
				)
				configurationPath := filepath.Join(workspace, ".glippy.toml")
				configuration := "version = 1\n[lint]\npresets = []\n\n[lint.rules]\n" +
					test.rules
				writeChangedCLIFile(t, configurationPath, configuration)
				registry, err := rulecatalog.NewRegistry()
				if err != nil {
					t.Fatal(err)
				}
				invocation := lintInvocation{
					generateBaseline: ".glippy-baseline.json",
					paths: []string{filepath.Join(workspace, test.input)},
					reporter: glippyreport.Text,
				}
				var stderr bytes.Buffer
				if exitCode := runLintGenerateBaseline(
					context.Background(),
					invocation,
					io.Discard,
					&stderr,
					registry,
				);
					exitCode != ExitSuccess {
					t.Fatalf(
						"runLintGenerateBaseline() exit = %d, stderr %q",
						exitCode,
						stderr.String(),
					)
				}
				generated, err := os.ReadFile(
					filepath.Join(workspace, ".glippy-baseline.json"),
				)
				if err != nil {
					t.Fatal(err)
				}
				var baseline struct {
					Entries []struct {
						Path string `json:"path"`
					} `json:"entries"`
				}
				if err := json.Unmarshal(generated, &baseline); err != nil {
					t.Fatal(err)
				}
				if len(baseline.Entries) != 1 ||
					baseline.Entries[0].Path != test.wantPath {
					t.Fatalf(
						"baseline = %s, want one %s entry",
						generated,
						test.wantPath,
					)
				}
				writeChangedCLIFile(
					t,
					configurationPath,
					configuration +
						"\n[lint.baseline]\npath = \".glippy-baseline.json\"\n",
				)
				invocation.generateBaseline = ""
				var stdout bytes.Buffer
				stderr.Reset()
				if exitCode := runLintCheck(
					context.Background(),
					invocation,
					&stdout,
					&stderr,
					registry,
				);
					exitCode != ExitSuccess || stderr.Len() != 0 {
					t.Fatalf(
						"check = exit %d, stdout %q, stderr %q",
						exitCode,
						stdout.String(),
						stderr.String(),
					)
				}

				path := filepath.Join(member, test.document)
				text, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				backend := &lspBackend{registry: registry}
				results, err := backend.AnalyzeWorkspace(
					context.Background(),
					[]lsp.Document{
						{
							URI: "file://" + filepath.ToSlash(path),
							Path: path,
							Version: 1,
							Text: text,
						},
					},
				)
				if err != nil {
					t.Fatal(err)
				}
				if len(results) != 1 ||
					results[0].Err != nil ||
					len(results[0].Analysis.Diagnostics) != 0 {
					t.Fatalf("AnalyzeWorkspace(%s) = %+v", path, results)
				}
				task, _, err := backend.task(path)
				if err != nil {
					t.Fatal(err)
				}
				if task.root != workspace ||
					!strings.HasSuffix(
						task.options.baseline.Path,
						".glippy-baseline.json",
					) {
					t.Fatalf(
						"task(%s) = root %q, baseline %q",
						path,
						task.root,
						task.options.baseline.Path,
					)
				}
			},
		)
	}
}
