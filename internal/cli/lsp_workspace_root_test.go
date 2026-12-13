package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/config"
	"github.com/faustbrian/glippy/internal/lsp"
	glippyreport "github.com/faustbrian/glippy/internal/report"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

const lspWorkspaceMemberGoMod = "module example.com/member\n\ngo 1.26.0\n\n" +
	"require example.com/baselined v1.0.0\n\n" +
	"replace example.com/baselined => ./baselined\n"

const lspWorkspaceMemberSource = "package member\n\n//run returns value.\n" +
	"func run(value int) int {\n\tvalue = value\n\treturn value\n}\n"

const lspWorkspaceRules = "version = 1\n[lint]\npresets = []\n\n[lint.rules]\n"

const lspWorkspaceDenied = "\"architecture/module-require-deny\" = \"warn\"\n\n" +
	"[[lint.policy.denied-modules]]\nmodule = \"example.com/baselined\"\nreason = \"retired\"\n\n" +
	"[[lint.policy.denied-modules]]\nmodule = \"example.com/denied\"\nreason = \"retired\"\n"

// writeLSPWorkspace writes a workspace W whose go.work uses member W/a, with
// a member go.mod, its local replacement, and one source file, and returns W
// and W/a. A symlinked member links W/a to a directory outside W.
func writeLSPWorkspace(t *testing.T, symlink bool) (string, string) {
	t.Helper()
	workspace := t.TempDir()
	member := filepath.Join(workspace, "a")
	target := member
	if symlink {
		target = filepath.Join(t.TempDir(), "a")
	}
	if err := os.MkdirAll(filepath.Join(target, "baselined"), 0o755); err != nil {
		t.Fatal(err)
	}
	if symlink {
		if err := os.Symlink(target, member); err != nil {
			t.Fatal(err)
		}
	}
	writeChangedCLIFile(t, filepath.Join(workspace, "go.work"), "go 1.26.0\n\nuse ./a\n")
	writeChangedCLIFile(t, filepath.Join(member, "go.mod"), lspWorkspaceMemberGoMod)
	writeChangedCLIFile(
		t,
		filepath.Join(member, "baselined", "go.mod"),
		"module example.com/baselined\n\ngo 1.26.0\n",
	)
	writeChangedCLIFile(t, filepath.Join(member, "x.go"), lspWorkspaceMemberSource)
	return workspace, member
}

// runWorkspaceLint generates a baseline at generate, or checks when generate
// is empty, and returns the exit code and combined output.
func runWorkspaceLint(t *testing.T, generate string, paths ...string) (int, string) {
	t.Helper()
	registry := newLSPWorkspaceRegistry(t)
	invocation := lintInvocation{
		generateBaseline: generate,
		paths: paths,
		reporter: glippyreport.Text,
	}
	var output bytes.Buffer
	run := runLintCheck
	if generate != "" {
		run = runLintGenerateBaseline
	}
	exitCode := run(context.Background(), invocation, &output, &output, registry)
	return exitCode, output.String()
}

// analyzeLSPDocument analyzes one document version and fails on any error.
func analyzeLSPDocument(
	t *testing.T,
	backend *lspBackend,
	path string,
	version int,
	text []byte,
) lsp.Analysis {
	t.Helper()
	document := lsp.Document{
		URI: "file://" + filepath.ToSlash(path),
		Path: path,
		Version: version,
		Text: text,
	}
	results, err := backend.AnalyzeWorkspace(context.Background(), []lsp.Document{document})
	if err != nil || len(results) != 1 || results[0].Err != nil {
		t.Fatalf("AnalyzeWorkspace(%s v%d) = %+v, %v", path, version, results, err)
	}
	return results[0].Analysis
}

// TestLSPWorkspaceMemberUsesWorkspaceRootBaseline covers a go.work
// workspace W with member module W/a and the configuration and baseline at
// W: a Go document and a go.mod document in W/a resolve the baseline path
// and keys that glippy check run from W uses, so their baselined findings
// stay hidden in the editor as they do in check, while the module root and
// its go.mod snapshot stay at W/a.
func TestLSPWorkspaceMemberUsesWorkspaceRootBaseline(t *testing.T) {
	t.Parallel()

	// input is the check input relative to W.
	tests := []struct {
		name, rules, input, document string
		symlink bool
	}{
		{"Go document", "\"comment-missing-space\" = \"warn\"\n", "...", "x.go", false},
		{"typed Go document", "\"self-assignment\" = \"warn\"\n", "a/...", "x.go", false},
		{"symlinked member", "\"self-assignment\" = \"warn\"\n", "a/...", "x.go", true},
		{"go.mod document", lspWorkspaceDenied, "a/...", "go.mod", false},
	}
	for _, test := range tests {
		t.Run(
			test.name,
			func(t *testing.T) {
				t.Parallel()

				workspace, member := writeLSPWorkspace(t, test.symlink)
				configurationPath := filepath.Join(workspace, ".glippy.toml")
				writeChangedCLIFile(
					t,
					configurationPath,
					lspWorkspaceRules + test.rules,
				)
				input := filepath.Join(workspace, filepath.FromSlash(test.input))
				if exitCode, output := runWorkspaceLint(
					t,
					".glippy-baseline.json",
					input,
				);
					exitCode != ExitSuccess {
					t.Fatalf("generate baseline = %d, %q", exitCode, output)
				}
				generated, err := os.ReadFile(
					filepath.Join(workspace, ".glippy-baseline.json"),
				)
				if err != nil {
					t.Fatal(err)
				}
				if strings.Count(string(generated), "\"path\": ") != 1 ||
					!strings.Contains(
						string(generated),
						"\"path\": \"a/" + test.document + "\"",
					) {
					t.Fatalf(
						"baseline = %s, want one a/%s entry",
						generated,
						test.document,
					)
				}
				writeChangedCLIFile(
					t,
					configurationPath,
					lspWorkspaceRules +
						test.rules +
						"\n[lint.baseline]\npath = \".glippy-baseline.json\"\n",
				)
				if exitCode, output := runWorkspaceLint(t, "", input);
					exitCode != ExitSuccess || output != "" {
					t.Fatalf("check = %d, %q", exitCode, output)
				}

				path := filepath.Join(member, test.document)
				text, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				backend := &lspBackend{registry: newLSPWorkspaceRegistry(t)}
				if analysis := analyzeLSPDocument(t, backend, path, 1, text);
					len(analysis.Diagnostics) != 0 {
					t.Fatalf("diagnostics = %+v", analysis.Diagnostics)
				}
				task, _, err := backend.task(path)
				if err != nil ||
					task.root != member ||
					task.options.baselineRoot != workspace ||
					task.options.baseline.Path != ".glippy-baseline.json" {
					t.Fatalf("task(%s) = %+v, %v", path, task, err)
				}
				switch test.name {
				case "go.mod document":
					// The open go.mod gains a denied requirement that is not
					// baselined.
					text = []byte(
						lspWorkspaceMemberGoMod +
							"\nrequire example.com/denied v1.0.0\n",
					)
					diagnostics := analyzeLSPDocument(
						t,
						backend,
						path,
						2,
						text,
					).Diagnostics
					if len(diagnostics) != 1 ||
						!strings.Contains(
							diagnostics[0].Message,
							"example.com/denied",
						) {
						t.Fatalf(
							"changed go.mod diagnostics = %+v",
							diagnostics,
						)
					}
				case "typed Go document":
					// The member's go.mod changes on disk, so the cached typed
					// package must not be reused.
					writeChangedCLIFile(
						t,
						filepath.Join(member, "go.mod"),
						lspWorkspaceMemberGoMod + "\n",
					)
					analysis := analyzeLSPDocument(t, backend, path, 2, text)
					if statistics := backend.packageSession.Statistics();
						len(analysis.Diagnostics) != 0 ||
							statistics.FullLoads != 2 {
						t.Fatalf(
							"changed analysis = %+v, %+v",
							analysis.Diagnostics,
							statistics,
						)
					}
				}
			},
		)
	}
}

func newLSPWorkspaceRegistry(t *testing.T) *rules.Registry {
	t.Helper()
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	return registry
}

// TestLintWorkspaceMemberBaselineBoundaries covers the workspace cases that
// keep or reject a shared baseline root: GOWORK=off neither breaks typed lint
// nor moves the baseline, a malformed go.work is a source error, and
// baseline generation rejects files that resolve to another baseline root.
func TestLintWorkspaceMemberBaselineBoundaries(t *testing.T) {
	configuration := lspWorkspaceRules + "\"self-assignment\" = \"warn\"\n"

	t.Run(
		"GOWORK off",
		func(t *testing.T) {
			t.Setenv("GOWORK", "off")
			workspace, member := writeLSPWorkspace(t, false)
			writeChangedCLIFile(
				t,
				filepath.Join(workspace, ".glippy.toml"),
				configuration,
			)
			inputs := []string{
				filepath.Join(member, "..."),
				filepath.Join(member, "x.go"),
			}
			if exitCode, output := runWorkspaceLint(
				t,
				".glippy-baseline.json",
				inputs...,
			);
				exitCode != ExitSuccess {
				t.Fatalf("generate baseline = %d, %q", exitCode, output)
			}
			if _, err := os.Stat(filepath.Join(workspace, ".glippy-baseline.json"));
				err != nil {
				t.Fatalf("workspace baseline: %v", err)
			}
		},
	)
	t.Run(
		"malformed nested go.work",
		func(t *testing.T) {
			workspace, _ := writeLSPWorkspace(t, false)
			writeChangedCLIFile(
				t,
				filepath.Join(workspace, ".glippy.toml"),
				lspWorkspaceRules + "\"comment-missing-space\" = \"warn\"\n",
			)
			// Module W/n/m sits below a malformed W/n/go.work.
			member := filepath.Join(workspace, "n", "m")
			if err := os.MkdirAll(member, 0o755); err != nil {
				t.Fatal(err)
			}
			writeChangedCLIFile(t, filepath.Join(workspace, "n", "go.work"), "use (\n")
			writeChangedCLIFile(
				t,
				filepath.Join(member, "go.mod"),
				"module example.com/m\n\ngo 1.26.0\n",
			)
			writeChangedCLIFile(t, filepath.Join(member, "x.go"), "package m\n")
			_, err := config.DiscoverFileContext(filepath.Join(member, "x.go"), "")
			if exitCode := configurationErrorExitCode(err);
				exitCode != ExitSourceError {
				t.Fatalf("configurationErrorExitCode(%v) = %d", err, exitCode)
			}
			// Inputs at W resolve from the valid W/go.work, so only the
			// member's files read the malformed one.
			for _, arguments := range
				[][]string{
					{"fmt", "--check", workspace},
					{"fmt", "--check", filepath.Join(member, "x.go")},
					{"wire", member},
					{"lint", filepath.Join(member, "...")},
					{
						"lint",
						"--generate-baseline=.glippy-baseline.json",
						workspace,
					},
				} {
				var stdout, stderr bytes.Buffer
				exitCode := RunContext(
					context.Background(),
					arguments,
					strings.NewReader(""),
					&stdout,
					&stderr,
				)
				if exitCode != ExitSourceError ||
					!strings.Contains(stderr.String(), "parse workspace") {
					t.Fatalf(
						"%v = %d, %q",
						arguments,
						exitCode,
						stderr.String(),
					)
				}
			}
		},
	)
	t.Run(
		"files with another baseline root",
		func(t *testing.T) {
			// Without go.work, the member is a nested module of root W.
			workspace, _ := writeLSPWorkspace(t, false)
			if err := os.Remove(filepath.Join(workspace, "go.work")); err != nil {
				t.Fatal(err)
			}
			writeChangedCLIFile(
				t,
				filepath.Join(workspace, "go.mod"),
				"module example.com/root\n\ngo 1.26.0\n",
			)
			writeChangedCLIFile(
				t,
				filepath.Join(workspace, ".glippy.toml"),
				lspWorkspaceRules + "\"comment-missing-space\" = \"warn\"\n",
			)
			if exitCode, output := runWorkspaceLint(
				t,
				".glippy-baseline.json",
				filepath.Join(workspace, "..."),
			);
				exitCode != ExitInvalidInvocation ||
					!strings.Contains(output, "resolves to baseline root") {
				t.Fatalf("generate baseline = %d, %q", exitCode, output)
			}
		},
	)
}
