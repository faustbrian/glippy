package cli

import (
	"bufio"
	"slices"
	"time"
	"sync"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/lsp"
	glippyreport "github.com/faustbrian/glippy/internal/report"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/source"
)

const lspModuleFileRequires = "require (\n" +
	"\t//glippy:ignore architecture/module-require-deny -- kept until the migration ends\n" +
	"\texample.com/denied v1.0.0\n" +
	"\texample.com/baselined v1.0.0\n" +
	")\n\n" +
	"replace example.com/denied => ./denied\n\n" +
	"replace example.com/baselined => ./baselined\n"

const lspModuleFileGoMod = "module example.com/editor\n\ngo 1.26.0\n\n" + lspModuleFileRequires

const lspModuleFileConfiguration = "version = 1\n[lint]\npresets = []\n\n[lint.rules]\n" +
	"\"architecture/module-require\" = \"warn\"\n" +
	"\"architecture/module-require-deny\" = \"warn\"\n\n" +
	"[[lint.policy.required-modules]]\nmodule = \"example.com/telemetry\"\n" +
	"reason = \"shared observability\"\n\n" +
	"[[lint.policy.denied-modules]]\nmodule = \"example.com/denied\"\nreason = \"retired\"\n\n" +
	"[[lint.policy.denied-modules]]\nmodule = \"example.com/baselined\"\nreason = \"retired\"\n"

const lspModuleFileRequireFinding = "architecture/module-require: example.com/editor does not " +
	"require example.com/telemetry: shared observability"

const lspModuleFileDeniedFinding = "architecture/module-require-deny: go.mod requires denied " +
	"module example.com/denied: retired"

// writeLSPModuleFileProject writes a module whose go.mod has one go.mod
// finding, one suppressed finding and one finding in the configured baseline,
// and returns its root.
func writeLSPModuleFileProject(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	writeChangedCLIFile(t, filepath.Join(root, "go.mod"), lspModuleFileGoMod)
	writeChangedCLIFile(t, filepath.Join(root, "sample.go"), "package sample\n")
	for _, module := range []string{"denied", "baselined"} {
		if err := os.MkdirAll(filepath.Join(root, module), 0o755); err != nil {
			t.Fatal(err)
		}
		writeChangedCLIFile(
			t,
			filepath.Join(root, module, "go.mod"),
			"module example.com/" + module + "\n\ngo 1.26.0\n",
		)
	}
	configurationPath := filepath.Join(root, ".glippy.toml")
	writeChangedCLIFile(t, configurationPath, lspModuleFileConfiguration)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	invocation := lintInvocation{
		configPath: configurationPath,
		generateBaseline: ".glippy-baseline.json",
		paths: []string{filepath.Join(root, "...")},
		reporter: glippyreport.Text,
	}
	if exitCode := runLintGenerateBaseline(
		context.Background(),
		invocation,
		io.Discard,
		io.Discard,
		registry,
	);
		exitCode != ExitSuccess {
		t.Fatalf("runLintGenerateBaseline() exit = %d", exitCode)
	}
	// The baseline keeps only the finding for example.com/baselined.
	baselinePath := filepath.Join(root, ".glippy-baseline.json")
	generated, err := os.ReadFile(baselinePath)
	if err != nil {
		t.Fatal(err)
	}
	var document map[string]any
	if err := json.Unmarshal(generated, &document); err != nil {
		t.Fatal(err)
	}
	kept := make([]any, 0, 1)
	for _, entry := range document["entries"].([]any) {
		if strings.Contains(
			entry.(map[string]any)["message_key"].(string),
			"example.com/baselined",
		) {
			kept = append(kept, entry)
		}
	}
	if len(kept) != 1 {
		t.Fatalf("baseline = %s", generated)
	}
	document["entries"] = kept
	filtered, err := json.Marshal(document)
	if err != nil {
		t.Fatal(err)
	}
	writeChangedCLIFile(t, baselinePath, string(filtered))
	writeChangedCLIFile(
		t,
		configurationPath,
		lspModuleFileConfiguration +
			"\n[lint.baseline]\npath = \".glippy-baseline.json\"\n",
	)
	invocation.generateBaseline = ""
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	runLintCheck(context.Background(), invocation, &stdout, &stderr, registry)
	if !strings.Contains(stdout.String(), lspModuleFileRequireFinding) ||
		strings.Contains(stdout.String(), "module-require-deny") ||
		stderr.Len() != 0 {
		t.Fatalf("check = stdout %q, stderr %q", stdout.String(), stderr.String())
	}
	return root
}

// lspPublication is one textDocument/publishDiagnostics notification.
type lspPublication struct {
	URI string `json:"uri"`
	Version *int `json:"version"`
	Diagnostics []struct {
		Code string `json:"code"`
		Message string `json:"message"`
		Range struct {
			Start struct {
				Line int `json:"line"`
			} `json:"start"`
		} `json:"range"`
	} `json:"diagnostics"`
}

// lspPublications decodes the diagnostics notifications in LSP output.
func lspPublications(t *testing.T, output string) []lspPublication {
	t.Helper()
	var publications []lspPublication
	for output != "" {
		header, rest, found := strings.Cut(output, "\r\n\r\n")
		if !found {
			break
		}
		length, err := strconv.Atoi(strings.TrimPrefix(header, "Content-Length: "))
		if err != nil {
			t.Fatalf("frame header %q: %v", header, err)
		}
		if len(rest) < length {
			break
		}
		var message struct {
			Method string `json:"method"`
			Params lspPublication `json:"params"`
		}
		if err := json.Unmarshal([]byte(rest[:length]), &message); err != nil {
			t.Fatal(err)
		}
		if message.Method == "textDocument/publishDiagnostics" {
			publications = append(publications, message.Params)
		}
		output = rest[length:]
	}
	return publications
}

// lastLSPPublication returns the last notification for uri at version, where
// a negative version selects one without a version.
func lastLSPPublication(
	publications []lspPublication,
	uri string,
	version int,
) (lspPublication, bool) {
	for index := len(publications) - 1; index >= 0; index-- {
		publication := publications[index]
		if publication.URI != uri {
			continue
		}
		if (version < 0 && publication.Version == nil) ||
			(publication.Version != nil && *publication.Version == version) {
			return publication, true
		}
	}
	return lspPublication{}, false
}

// TestRunLSPPublishesGoModDiagnosticsLikeCheck covers an open go.mod beside
// an open Go document: the go.mod buffer gets the finding that glippy check
// reports, without the suppressed or baselined one, editing it refreshes the
// findings, and closing it clears them, while the Go document keeps its own
// clean analysis throughout.
func TestRunLSPPublishesGoModDiagnosticsLikeCheck(t *testing.T) {
	t.Parallel()

	root := writeLSPModuleFileProject(t)
	goModPath := filepath.Join(root, "go.mod")
	goModURI := "file://" + filepath.ToSlash(goModPath)
	samplePath := filepath.Join(root, "sample.go")
	sampleURI := "file://" + filepath.ToSlash(samplePath)
	// The edit requires the telemetry module and drops the suppression.
	edited := "module example.com/editor\n\ngo 1.26.0\n\n" +
		"require (\n\texample.com/telemetry v1.0.0\n" +
		"\texample.com/denied v1.0.0\n\texample.com/baselined v1.0.0\n)\n"
	cleanSample := func(publications []lspPublication) bool {
		publication, found := lastLSPPublication(publications, sampleURI, 1)
		return found && len(publication.Diagnostics) == 0
	}
	open := func(uri, languageID, text string) map[string]any {
		return map[string]any{
			"jsonrpc": "2.0",
			"method": "textDocument/didOpen",
			"params": map[string]any{
				"textDocument": map[string]any{
					"uri": uri,
					"languageId": languageID,
					"version": 1,
					"text": text,
				},
			},
		}
	}
	var opened, changed, closed lspPublication
	stdout, stderr, exitCode := runCLILSPSteps(
		t,
		[]string{"lsp"},
		cliLSPStep{
			input: cliLSPFrames(
				t,
				map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize"},
				open(sampleURI, "go", "package sample\n"),
				open(goModURI, "go.mod", lspModuleFileGoMod),
			),
			ready: func(output string) bool {
				publications := lspPublications(t, output)
				var found bool
				opened, found = lastLSPPublication(publications, goModURI, 1)
				return found && cleanSample(publications)
			},
		},
		cliLSPStep{
			input: cliLSPFrames(
				t,
				map[string]any{
					"jsonrpc": "2.0",
					"method": "textDocument/didChange",
					"params": map[string]any{
						"textDocument": map[string]any{
							"uri": goModURI,
							"version": 2,
						},
						"contentChanges": []any{
							map[string]any{"text": edited},
						},
					},
				},
			),
			ready: func(output string) bool {
				publications := lspPublications(t, output)
				var found bool
				changed, found = lastLSPPublication(publications, goModURI, 2)
				// The Go document's analysis of the same cycle publishes
				// too, in whichever order the two parts finish.
				samples := 0
				for _, publication := range publications {
					if publication.URI == sampleURI {
						samples++
					}
				}
				return found && samples >= 2
			},
		},
		cliLSPStep{
			input: cliLSPFrames(
				t,
				map[string]any{
					"jsonrpc": "2.0",
					"method": "textDocument/didClose",
					"params": map[string]any{
						"textDocument": map[string]any{"uri": goModURI},
					},
				},
			),
			ready: func(output string) bool {
				publications := lspPublications(t, output)
				var found bool
				closed, found = lastLSPPublication(publications, goModURI, -1)
				return found
			},
		},
		cliLSPStep{
			input: cliLSPFrames(
				t,
				map[string]any{"jsonrpc": "2.0", "id": 2, "method": "shutdown"},
				map[string]any{"jsonrpc": "2.0", "method": "exit"},
			),
		},
	)
	if exitCode != ExitSuccess || stderr != "" {
		t.Fatalf(
			"RunContext(lsp) = exit %d, stdout %q, stderr %q",
			exitCode,
			stdout,
			stderr,
		)
	}
	for _, publication := range lspPublications(t, stdout) {
		if publication.URI == sampleURI && len(publication.Diagnostics) != 0 {
			t.Fatalf("Go document diagnostics = %+v", publication.Diagnostics)
		}
	}
	if len(opened.Diagnostics) != 1 ||
		opened.Diagnostics[0].Code != "architecture/module-require" ||
		opened.Diagnostics[0].Message != lspModuleFileRequireFinding ||
		opened.Diagnostics[0].Range.Start.Line != 0 {
		t.Fatalf("opened go.mod diagnostics = %+v", opened.Diagnostics)
	}
	if len(changed.Diagnostics) != 1 ||
		changed.Diagnostics[0].Code != "architecture/module-require-deny" ||
		changed.Diagnostics[0].Message != lspModuleFileDeniedFinding ||
		changed.Diagnostics[0].Range.Start.Line != 6 {
		t.Fatalf("edited go.mod diagnostics = %+v", changed.Diagnostics)
	}
	if len(closed.Diagnostics) != 0 {
		t.Fatalf("closed go.mod diagnostics = %+v", closed.Diagnostics)
	}
	disk, err := os.ReadFile(goModPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(disk) != lspModuleFileGoMod {
		t.Fatalf("LSP mutated go.mod: %q", disk)
	}
}

// TestLSPGoModDocumentAnalysis covers the go.mod document outcomes besides
// findings: no selected go.mod rule, and the failures each step can report.
func TestLSPGoModDocumentAnalysis(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		configuration string
		configPath string
		disk string
		text []byte
		wantErr string
	}{
		{
			name: "no go.mod rule",
			configuration: "version = 1\n[lint]\npresets = []\n",
			text: []byte(lspModuleFileGoMod),
		},
		{
			name: "invalid configuration",
			configuration: "version = 1\n[lint\n",
			text: []byte(lspModuleFileGoMod),
			wantErr: ".glippy.toml",
		},
		{
			name: "missing configuration",
			configuration: lspModuleFileConfiguration,
			configPath: "missing.toml",
			text: []byte(lspModuleFileGoMod),
			wantErr: "missing.toml",
		},
		{
			name: "unparsable go.mod on disk",
			configuration: lspModuleFileConfiguration,
			disk: "module example.com/editor\n\nrequire (\n",
			text: []byte(lspModuleFileGoMod),
			wantErr: "parse source language file",
		},
		{
			name: "unparsable buffer",
			configuration: lspModuleFileConfiguration,
			text: []byte("module example.com/editor\n\nrequire (\n"),
			wantErr: "parse go.mod",
		},
		{
			name: "missing baseline",
			configuration: lspModuleFileConfiguration +
				"\n[lint.baseline]\npath = \".glippy-baseline.json\"\n",
			text: []byte(lspModuleFileGoMod),
			wantErr: ".glippy-baseline.json",
		},
		{
			name: "oversized buffer",
			configuration: "version = 1\n[lint]\npresets = []\n",
			text: make([]byte, source.MaxFileSize + 1),
			wantErr: "exceeds",
		},
	}
	for _, test := range tests {
		t.Run(
			test.name,
			func(t *testing.T) {
				t.Parallel()

				root := t.TempDir()
				path := filepath.Join(root, "go.mod")
				disk := lspModuleFileGoMod
				if test.disk != "" {
					disk = test.disk
				}
				writeChangedCLIFile(t, path, disk)
				// glippy check reaches only the go.mod of a module with a
				// package.
				writeChangedCLIFile(
					t,
					filepath.Join(root, "sample.go"),
					"package sample\n",
				)
				writeChangedCLIFile(
					t,
					filepath.Join(root, ".glippy.toml"),
					test.configuration,
				)
				invocation := lspInvocation{}
				if test.configPath != "" {
					invocation.configPath = filepath.Join(root, test.configPath)
				}
				registry, err := rulecatalog.NewRegistry()
				if err != nil {
					t.Fatal(err)
				}
				document := lsp.Document{
					URI: "file://" + filepath.ToSlash(path),
					Path: path,
					Version: 1,
					Text: test.text,
				}
				backend := &lspBackend{registry: registry, invocation: invocation}
				results, err := backend.AnalyzeWorkspace(
					context.Background(),
					[]lsp.Document{document},
				)
				if err != nil {
					t.Fatal(err)
				}
				got := results[0]
				if test.wantErr != "" {
					if got.Err == nil ||
						!strings.Contains(got.Err.Error(), test.wantErr) {
						t.Fatalf(
							"AnalyzeWorkspace() error = %v, want %q",
							got.Err,
							test.wantErr,
						)
					}
					return
				}
				if got.Err != nil ||
					got.Analysis.File == nil ||
					got.Analysis.File.Path() != path ||
					!bytes.Equal(got.Analysis.File.Bytes(), test.text) ||
					len(got.Analysis.Diagnostics) != 0 {
					t.Fatalf(
						"AnalyzeWorkspace() = %+v, %v",
						got.Analysis,
						got.Err,
					)
				}
				actions, err := backend.CodeActions(
					context.Background(),
					document,
					got.Analysis,
					source.Range{},
				)
				if err != nil || len(actions) != 0 {
					t.Fatalf("CodeActions() = %v, %v", actions, err)
				}
				formatted, err := backend.Format(context.Background(), document)
				if err != nil || !bytes.Equal(formatted, test.text) {
					t.Fatalf("Format() = %q, %v", formatted, err)
				}
			},
		)
	}
}

// lspModuleFileSelectionConfiguration requires a module that no fixture
// go.mod requires, so each go.mod that is analyzed has one finding.
const lspModuleFileSelectionConfiguration = "version = 1\n[lint]\npresets = []\n\n" +
	"[lint.rules]\n\"architecture/module-require\" = \"warn\"\n\n" +
	"[[lint.policy.required-modules]]\nmodule = \"example.com/telemetry\"\n" +
	"reason = \"shared observability\"\n"

// lspModuleFileLayout is a repository of modules for the workspace folder
// cases. Each go.mod lacks the required module, so each one analyzed has one
// finding.
var lspModuleFileLayout = map[string]string{
	".git/HEAD": "ref: refs/heads/main\n",
	".glippy.toml": lspModuleFileSelectionConfiguration,
	"main/go.mod": "module example.com/main\n\ngo 1.26.0\n\n" +
		"require example.com/dependency v1.0.0\n\nreplace example.com/dependency => ../dependency\n",
	"main/main.go": "package main\n",
	"main/cmd/tool/tool.go": "package main\n",
	"main/testdata/fixture/go.mod": "module example.com/fixture\n\ngo 1.26.0\n",
	"main/testdata/fixture/fixture.go": "package fixture\n",
	"main/nested/go.mod": "module example.com/nested\n\ngo 1.26.0\n",
	"main/nested/nested.go": "package nested\n",
	"empty/go.mod": "module example.com/empty\n\ngo 1.26.0\n",
	"dependency/go.mod": "module example.com/dependency\n\ngo 1.26.0\n",
	"dependency/dependency.go": "package dependency\n",
	"work/go.work": "go 1.26.0\n\nuse (\n\t.\n\t./member\n)\n",
	"work/go.mod": "module example.com/work\n\ngo 1.26.0\n",
	"work/work.go": "package work\n",
	"work/member/go.mod": "module example.com/member\n\ngo 1.26.0\n",
	"work/member/member.go": "package member\n",
	"work/outsider/go.mod": "module example.com/outsider\n\ngo 1.26.0\n",
	"work/outsider/outsider.go": "package outsider\n",
	"multi/a/go.mod": "module example.com/a\n\ngo 1.26.0\n",
	"multi/a/a.go": "package a\n",
	"multi/b/go.mod": "module example.com/b\n\ngo 1.26.0\n",
	"multi/b/b.go": "package b\n",
}

// TestLSPGoModDocumentFollowsWorkspaceFolderChecks covers which go.mod
// files glippy check ./... from the workspace folders reaches, and the
// go.mod's own directory standing in when no folder is named or a folder's
// check cannot run.
func TestLSPGoModDocumentFollowsWorkspaceFolderChecks(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		folders []string
		open string
		discoverErr error
		want int
	}{
		{name: "main module", folders: []string{"main"}, open: "main/go.mod", want: 1},
		{
			name: "testdata fixture",
			folders: []string{"main"},
			open: "main/testdata/fixture/go.mod",
		},
		{name: "nested module", folders: []string{"main"}, open: "main/nested/go.mod"},
		{
			name: "nested folders",
			folders: []string{"main", "main/nested"},
			open: "main/nested/go.mod",
			want: 1,
		},
		{
			name: "folder inside the module",
			folders: []string{"main/cmd/tool"},
			open: "main/go.mod",
			want: 1,
		},
		{name: "module without packages", folders: []string{"empty"}, open: "empty/go.mod"},
		{
			name: "replaced dependency outside every folder",
			folders: []string{"main"},
			open: "dependency/go.mod",
		},
		{
			name: "go.work root module",
			folders: []string{"work"},
			open: "work/go.mod",
			want: 1,
		},
		// Like go list, check ./... stops at a member module's boundary.
		{name: "go.work member", folders: []string{"work"}, open: "work/member/go.mod"},
		{
			name: "go.work non-member",
			folders: []string{"work"},
			open: "work/outsider/go.mod",
		},
		{
			name: "parent folder without go.work",
			folders: []string{"multi"},
			open: "multi/a/go.mod",
			want: 1,
		},
		{name: "no workspace folder", open: "main/nested/go.mod", want: 1},
		{
			name: "no check can run",
			folders: []string{"multi"},
			open: "multi/a/go.mod",
			discoverErr: errors.New("listing failed"),
		},
	}
	for _, test := range tests {
		t.Run(
			test.name,
			func(t *testing.T) {
				t.Parallel()

				root := t.TempDir()
				for name, contents := range lspModuleFileLayout {
					path := filepath.Join(root, filepath.FromSlash(name))
					if err := os.MkdirAll(filepath.Dir(path), 0o755);
						err != nil {
						t.Fatal(err)
					}
					writeChangedCLIFile(t, path, contents)
				}
				registry, err := rulecatalog.NewRegistry()
				if err != nil {
					t.Fatal(err)
				}
				backend := &lspBackend{registry: registry}
				if test.discoverErr != nil {
					backend.runMainModuleDiscovery = func(
						context.Context,
						analysis.PackageLoadOptions,
					) ([]string, error) {
						return nil, test.discoverErr
					}
				}
				folders := make([]string, len(test.folders))
				for index, folder := range test.folders {
					folders[index] = filepath.Join(
						root,
						filepath.FromSlash(folder),
					)
				}
				backend.SetWorkspaceFolders(folders)
				path := filepath.Join(root, filepath.FromSlash(test.open))
				results, err := backend.AnalyzeWorkspace(
					context.Background(),
					[]lsp.Document{
						{
							URI: "file://" + filepath.ToSlash(path),
							Path: path,
							Version: 1,
							Text: []byte(
								lspModuleFileLayout[test.open],
							),
						},
					},
				)
				if err != nil ||
					results[0].Err != nil ||
					len(results[0].Analysis.Diagnostics) != test.want {
					t.Fatalf(
						"AnalyzeWorkspace() = %+v, %+v, %v",
						results[0].Analysis.Diagnostics,
						results[0].Err,
						err,
					)
				}
			},
		)
	}
}

// TestLSPGoModDocumentKeepsCheckedModuleFiles covers the kept go.mod set of a
// check run: reused while its go.mod files hold, listed again after a go.mod
// changes on disk or the editor reports a file change, and dropped by a
// canceled analysis.
func TestLSPGoModDocumentKeepsCheckedModuleFiles(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	goModPath := filepath.Join(root, "go.mod")
	goMod := "module example.com/kept\n\ngo 1.26.0\n"
	writeChangedCLIFile(t, goModPath, goMod)
	writeChangedCLIFile(t, filepath.Join(root, "kept.go"), "package kept\n")
	writeChangedCLIFile(
		t,
		filepath.Join(root, ".glippy.toml"),
		lspModuleFileSelectionConfiguration,
	)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	listings := 0
	backend := &lspBackend{
		registry: registry,
		runMainModuleDiscovery: func(
			ctx context.Context,
			options analysis.PackageLoadOptions,
		) ([]string, error) {
			listings++
			return analysis.DiscoverMainModuleFiles(ctx, options)
		},
	}
	analyze := func(ctx context.Context, wantListings int) {
		t.Helper()
		_, checked, err := backend.checkedModuleFile(ctx, goModPath)
		if !checked || err != nil || listings != wantListings {
			t.Fatalf(
				"checkedModuleFile() = %v, %v after %d listings",
				checked,
				err,
				listings,
			)
		}
	}
	analyze(context.Background(), 1)
	analyze(context.Background(), 1)
	writeChangedCLIFile(t, goModPath, goMod + "\n")
	analyze(context.Background(), 2)
	analyze(context.Background(), 2)
	if err := backend.WorkspaceFilesChanged(
		context.Background(),
		lsp.WorkspaceFileChanges{InvalidateAll: true},
	);
		err != nil {
		t.Fatal(err)
	}
	analyze(context.Background(), 3)
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := backend.analyzeModuleFileDocument(
		canceled,
		lsp.Document{Path: goModPath, Text: []byte(goMod)},
	);
		!errors.Is(err, context.Canceled) {
		t.Fatalf("canceled analyzeModuleFileDocument() error = %v", err)
	}
}

// TestLSPSnapshotFilesReportsUnreadableFile covers a control file path that
// exists but cannot be read as a file.
func TestLSPSnapshotFilesReportsUnreadableFile(t *testing.T) {
	t.Parallel()

	directory := t.TempDir()
	files := make(map[string]lspWorkspaceFileSnapshot)
	if err := lspSnapshotFiles(files, []string{directory}); err == nil {
		t.Fatalf("lspSnapshotFiles() = %v, want an error", files)
	}
}

// TestLSPGoModListingDoesNotHoldTheWorkspaceLock blocks the listing that
// decides whether check reaches an open go.mod. While it is blocked, an
// analysis of a Go document, which takes the workspace lock, still
// completes; a canceled analysis waiting on the listing returns.
func TestLSPGoModListingDoesNotHoldTheWorkspaceLock(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	goModPath := filepath.Join(root, "go.mod")
	goMod := "module example.com/blocked\n\ngo 1.26.0\n"
	writeChangedCLIFile(t, goModPath, goMod)
	goPath := filepath.Join(root, "blocked.go")
	goSource := "package blocked\n"
	writeChangedCLIFile(t, goPath, goSource)
	writeChangedCLIFile(
		t,
		filepath.Join(root, ".glippy.toml"),
		lspModuleFileSelectionConfiguration,
	)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	listing := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	backend := &lspBackend{
		registry: registry,
		runMainModuleDiscovery: func(
			ctx context.Context,
			options analysis.PackageLoadOptions,
		) ([]string, error) {
			once.Do(
				func() {
					close(listing)
				},
			)
			select {
			case <-release:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			return analysis.DiscoverMainModuleFiles(ctx, options)
		},
	}
	goModDocument := lsp.Document{
		URI: "file://" + filepath.ToSlash(goModPath),
		Path: goModPath,
		Version: 1,
		Text: []byte(goMod),
	}
	goDocument := lsp.Document{
		URI: "file://" + filepath.ToSlash(goPath),
		Path: goPath,
		Version: 1,
		Text: []byte(goSource),
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		results, err := backend.AnalyzeWorkspace(
			ctx,
			[]lsp.Document{goModDocument, goDocument},
		)
		if err == nil {
			err = results[0].Err
		}
		done <- err
	}()
	<-listing
	goDone := make(chan error, 1)
	go func() {
		results, err := backend.AnalyzeWorkspace(
			context.Background(),
			[]lsp.Document{goDocument},
		)
		if err == nil {
			err = results[0].Err
		}
		goDone <- err
	}()
	select {
	case err := <-goDone:
		if err != nil {
			t.Fatalf("Go document analysis during a blocked listing: %v", err)
		}
	case <-time.After(30 * time.Second):
		cancel()
		t.Fatal("Go document analysis waited for the go.mod listing")
	}
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("canceled workspace analysis reported no error")
		}
	case <-time.After(30 * time.Second):
		t.Fatal("canceled workspace analysis did not return")
	}
	close(release)
}

// TestLSPGoModListingCacheFollowsTheTree covers the kept listing of a folder:
// a failed listing is not kept, and a new Go file or a nested go.mod lists
// again without a watched-file event.
func TestLSPGoModListingCacheFollowsTheTree(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	goModPath := filepath.Join(root, "go.mod")
	writeChangedCLIFile(t, goModPath, "module example.com/tree\n\ngo 1.26.0\n")
	writeChangedCLIFile(t, filepath.Join(root, "tree.go"), "package tree\n")
	writeChangedCLIFile(
		t,
		filepath.Join(root, ".glippy.toml"),
		lspModuleFileSelectionConfiguration,
	)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	listings := 0
	failing := true
	backend := &lspBackend{
		registry: registry,
		runMainModuleDiscovery: func(
			ctx context.Context,
			options analysis.PackageLoadOptions,
		) ([]string, error) {
			listings++
			if failing {
				return nil, errors.New("listing failed")
			}
			return analysis.DiscoverMainModuleFiles(ctx, options)
		},
	}
	list := func(wantListings int, wantErr bool) {
		t.Helper()
		_, _, err := backend.checkedModuleFiles(context.Background(), root)
		if (err != nil) != wantErr || listings != wantListings {
			t.Fatalf(
				"checkedModuleFiles() error %v after %d listings, want %d",
				err,
				listings,
				wantListings,
			)
		}
	}
	// A failed listing is not kept, so the next cycle lists again.
	list(1, true)
	list(2, true)
	failing = false
	writeChangedCLIFile(t, filepath.Join(root, "other.go"), "package tree\n")
	list(3, false)
	list(3, false)
	if err := os.MkdirAll(filepath.Join(root, "nested"), 0o755); err != nil {
		t.Fatal(err)
	}
	list(4, false)
	writeChangedCLIFile(
		t,
		filepath.Join(root, "nested", "go.mod"),
		"module example.com/nested\n\ngo 1.26.0\n",
	)
	list(5, false)
	list(5, false)
	// A changed nested go.mod, such as a fixed module path, lists again.
	writeChangedCLIFile(
		t,
		filepath.Join(root, "nested", "go.mod"),
		"module example.com/fixed\n\ngo 1.26.0\n",
	)
	list(6, false)
	// A canceled listing is not kept.
	ctx, cancel := context.WithCancel(context.Background())
	writeChangedCLIFile(t, filepath.Join(root, "third.go"), "package tree\n")
	backend.runMainModuleDiscovery = func(
		ctx context.Context,
		_ analysis.PackageLoadOptions,
	) ([]string, error) {
		listings++
		cancel()
		return nil, ctx.Err()
	}
	if _, _, err := backend.checkedModuleFiles(ctx, root); err == nil {
		t.Fatal("a canceled listing succeeded")
	}
	backend.runMainModuleDiscovery = func(
		ctx context.Context,
		options analysis.PackageLoadOptions,
	) ([]string, error) {
		listings++
		return analysis.DiscoverMainModuleFiles(ctx, options)
	}
	list(8, false)
}

// TestLSPGoModFixtureIsCheckedFromItsOwnDirectory opens a go.mod in a
// fixture below a folder whose check fails. go list ./... from a directory
// above never reaches a nested go.mod, so only the fixture's own directory
// is listed.
func TestLSPGoModFixtureIsCheckedFromItsOwnDirectory(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeChangedCLIFile(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/outer\n\ngo 1.26.0\n",
	)
	project := filepath.Join(root, "project")
	fixture := filepath.Join(project, "testdata", "fixture")
	if err := os.MkdirAll(filepath.Join(project, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(fixture, 0o755); err != nil {
		t.Fatal(err)
	}
	goModPath := filepath.Join(fixture, "go.mod")
	writeChangedCLIFile(t, goModPath, "module example.com/fixture\n\ngo 1.26.0\n")
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	var asked []string
	backend := &lspBackend{
		registry: registry,
		runMainModuleDiscovery: func(
			_ context.Context,
			options analysis.PackageLoadOptions,
		) ([]string, error) {
			asked = append(asked, options.Dir)
			if options.Dir == fixture {
				return []string{goModPath}, nil
			}
			return nil, errors.New("listing failed")
		},
	}
	backend.SetWorkspaceFolders([]string{root})
	_, checked, err := backend.checkedModuleFile(context.Background(), goModPath)
	if err != nil || !checked {
		t.Fatalf("checkedModuleFile() = %v, %v after listing %q", checked, err, asked)
	}
	if slices.Contains(asked, project) || !slices.Contains(asked, fixture) {
		t.Fatalf(
			"listed %q, want the fixture %q and not the project root %q",
			asked,
			fixture,
			project,
		)
	}
}

// TestLSPGoModAtAFolderRootStaysInTheFolder opens the go.mod at a workspace
// folder's root whose check fails; the fallback never lists from a project
// root above the folder.
func TestLSPGoModAtAFolderRootStaysInTheFolder(t *testing.T) {
	t.Parallel()

	outer := t.TempDir()
	if err := os.MkdirAll(filepath.Join(outer, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	folder := filepath.Join(outer, "service")
	if err := os.MkdirAll(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	goModPath := filepath.Join(folder, "go.mod")
	writeChangedCLIFile(t, goModPath, "module example.com/service\n\ngo 1.26.0\n")
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	var asked []string
	backend := &lspBackend{
		registry: registry,
		runMainModuleDiscovery: func(
			_ context.Context,
			options analysis.PackageLoadOptions,
		) ([]string, error) {
			asked = append(asked, options.Dir)
			return nil, errors.New("listing failed")
		},
	}
	backend.SetWorkspaceFolders([]string{folder})
	if _, checked, _ := backend.checkedModuleFile(context.Background(), goModPath); checked {
		t.Fatal("a go.mod whose check fails is checked")
	}
	if slices.Contains(asked, outer) {
		t.Fatalf("listed %q, which reaches above the folder %q", asked, folder)
	}
}

// TestLSPPackageGroupKeyFollowsTheBaselineRoot adds a .git marker to a
// go.work member without changing go.work; the member's package result is
// keyed on the member's own baseline root afterwards, not reused.
func TestLSPPackageGroupKeyFollowsTheBaselineRoot(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	member := filepath.Join(root, "member")
	if err := os.MkdirAll(member, 0o755); err != nil {
		t.Fatal(err)
	}
	writeChangedCLIFile(t, filepath.Join(root, "go.work"), "go 1.26.0\n\nuse ./member\n")
	writeChangedCLIFile(
		t,
		filepath.Join(member, "go.mod"),
		"module example.com/member\n\ngo 1.26.0\n",
	)
	sourcePath := filepath.Join(member, "member.go")
	sourceText := "package member\n\nfunc Value() int { return 1 }\n"
	writeChangedCLIFile(t, sourcePath, sourceText)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	backend := &lspBackend{registry: registry}
	document := lsp.Document{
		URI: "file://" + filepath.ToSlash(sourcePath),
		Path: sourcePath,
		Version: 1,
		Text: []byte(sourceText),
	}
	baselineRoots := func() []string {
		t.Helper()
		results, err := backend.AnalyzeWorkspace(
			context.Background(),
			[]lsp.Document{document},
		)
		if err != nil || results[0].Err != nil {
			t.Fatalf("AnalyzeWorkspace() = %+v, %v", results, err)
		}
		var roots []string
		for key := range backend.workspace.entries {
			roots = append(roots, key.baselineRoot)
		}
		slices.Sort(roots)
		return roots
	}
	before := baselineRoots()
	if err := os.MkdirAll(filepath.Join(member, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	after := baselineRoots()
	if slices.Equal(before, after) || !slices.Contains(after, member) {
		t.Fatalf(
			"baseline roots %q then %q, want the member %q after its marker",
			before,
			after,
			member,
		)
	}
}

// TestLSPGoModListingOfAWorkspaceSkipsMembers pins what go list ./...
// lists from a go.work's root: only the root module, not a member, whether
// it sits in testdata, a "_" or "." directory or an ordinary one. The kept
// listing therefore does not follow files inside members.
func TestLSPGoModListingOfAWorkspaceSkipsMembers(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	members := []string{"testdata/a", "_b", ".c", "d"}
	for _, member := range members {
		directory := filepath.Join(root, filepath.FromSlash(member))
		if err := os.MkdirAll(directory, 0o755); err != nil {
			t.Fatal(err)
		}
		name := strings.NewReplacer("/", "", "_", "", ".", "").Replace(member)
		writeChangedCLIFile(
			t,
			filepath.Join(directory, "go.mod"),
			"module example.com/" + name + "\n\ngo 1.26.0\n",
		)
		writeChangedCLIFile(
			t,
			filepath.Join(directory, name + ".go"),
			"package " + name + "\n",
		)
	}
	writeChangedCLIFile(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/work\n\ngo 1.26.0\n",
	)
	writeChangedCLIFile(
		t,
		filepath.Join(root, "go.work"),
		"go 1.26.0\n\nuse (\n\t.\n\t./testdata/a\n\t./_b\n\t./.c\n\t./d\n)\n",
	)
	writeChangedCLIFile(t, filepath.Join(root, "work.go"), "package work\n")
	writeChangedCLIFile(
		t,
		filepath.Join(root, ".glippy.toml"),
		lspModuleFileSelectionConfiguration,
	)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	listings := 0
	backend := &lspBackend{
		registry: registry,
		runMainModuleDiscovery: func(
			ctx context.Context,
			options analysis.PackageLoadOptions,
		) ([]string, error) {
			listings++
			return analysis.DiscoverMainModuleFiles(ctx, options)
		},
	}
	moduleFiles, _, err := backend.checkedModuleFiles(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{filepath.Join(root, "go.mod")}; !slices.Equal(moduleFiles, want) {
		t.Fatalf("listed %q, want only the root module %q", moduleFiles, want)
	}
	writeChangedCLIFile(t, filepath.Join(root, "d", "more.go"), "package d\n")
	if _, _, err := backend.checkedModuleFiles(context.Background(), root);
		err != nil || listings != 1 {
		t.Fatalf("a member's new file relisted: error %v after %d listings", err, listings)
	}
}

// TestLSPGoModListingCacheFollowsBuildConstraints flips the only Go file of
// a package out of the build: the kept listing lists again, while an edit
// that keeps the constraint does not.
func TestLSPGoModListingCacheFollowsBuildConstraints(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeChangedCLIFile(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/flip\n\ngo 1.26.0\n",
	)
	path := filepath.Join(root, "flip.go")
	writeChangedCLIFile(t, path, "package flip\n")
	writeChangedCLIFile(
		t,
		filepath.Join(root, ".glippy.toml"),
		lspModuleFileSelectionConfiguration,
	)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	listings := 0
	backend := &lspBackend{
		registry: registry,
		runMainModuleDiscovery: func(
			ctx context.Context,
			options analysis.PackageLoadOptions,
		) ([]string, error) {
			listings++
			return analysis.DiscoverMainModuleFiles(ctx, options)
		},
	}
	goMod := filepath.Join(root, "go.mod")
	list := func(want int, listed bool) {
		t.Helper()
		moduleFiles, _, err := backend.checkedModuleFiles(context.Background(), root)
		if err != nil || listings != want || slices.Contains(moduleFiles, goMod) != listed {
			t.Fatalf(
				"checkedModuleFiles() = %q, %v after %d listings, want %d listings and go.mod listed %t",
				moduleFiles,
				err,
				listings,
				want,
				listed,
			)
		}
	}
	list(1, true)
	writeChangedCLIFile(t, path, "package flip\n\nfunc F() {}\n")
	list(1, true)
	writeChangedCLIFile(t, path, "//go:build ignore\n\npackage flip\n\nfunc F() {}\n")
	list(2, false)
	writeChangedCLIFile(t, path, "package flip\n\nfunc F() {}\n")
	list(3, true)
}

// TestLSPGoHeaderSelection covers what the kept listing reads of a Go
// file: its constraint lines before the package clause, after a byte order
// mark too, and whether it imports "C"; nothing after the first
// declaration.
func TestLSPGoHeaderSelection(t *testing.T) {
	t.Parallel()

	for _, test := range
		[]struct {
			source string
			want string
		}{
			{"package p\n", ""},
			{"//go:build linux\n\npackage p\n", "//go:build linux"},
			{"\uFEFF//go:build ignore\npackage p\n", "//go:build ignore"},
			{"// +build tools\r\n\r\npackage p\r\n", "// +build tools"},
			{"/* doc */\n//go:build a\npackage p\n", "//go:build a"},
			{"package p\n\nimport \"C\"\n", "|cgo"},
			{"package p\n\nimport (\n\t\"C\"\n\t\"os\"\n)\n", "|cgo"},
			{"package p\n\nfunc f() {}\n\n// import \"C\"\nimport \"C\"\n", ""},
			{"package p\n\n/*\nconst int x = 1;\n*/\nimport \"C\"\n", "|cgo"},
			{"package p\n\n// const in a comment\nimport \"C\"\n", "|cgo"},
		} {
		got, err := lspGoHeaderSelection(bufio.NewScanner(strings.NewReader(test.source)))
		if err != nil || got != test.want {
			t.Errorf(
				"lspGoHeaderSelection(%q) = %q, want %q",
				test.source,
				got,
				test.want,
			)
		}
	}
}
