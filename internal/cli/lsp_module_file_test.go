package cli

import (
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

// lspPublishedAfter reports whether a notification for later follows the
// last notification for uri at version.
func lspPublishedAfter(publications []lspPublication, uri string, version int, later string) bool {
	last := -1
	for index, publication := range publications {
		if publication.URI == uri &&
			publication.Version != nil &&
			*publication.Version == version {
			last = index
		}
	}
	if last < 0 {
		return false
	}
	for _, publication := range publications[last + 1:] {
		if publication.URI == later {
			return true
		}
	}
	return false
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
				// The Go document's analysis of the same cycle follows.
				return found &&
					lspPublishedAfter(publications, goModURI, 2, sampleURI)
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

// TestRunLSPChecksOnlyGoModFilesThatCheckReaches opens a main module go.mod
// beside go.mod files that glippy check ./... from the editor's workspace
// folders never reaches: a testdata fixture, a nested module, a module
// without packages in a second folder, and a dependency outside every folder
// that the main module replaces with a local path. Every go.mod lacks the
// required module, but only the main module's go.mod gets the finding.
func TestRunLSPChecksOnlyGoModFilesThatCheckReaches(t *testing.T) {
	t.Parallel()

	work := t.TempDir()
	mainRoot := filepath.Join(work, "main")
	emptyRoot := filepath.Join(work, "empty")
	writeModule := func(directory, module, extra string, packageName string) string {
		t.Helper()
		if err := os.MkdirAll(directory, 0o755); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(directory, "go.mod")
		writeChangedCLIFile(t, path, "module " + module + "\n\ngo 1.26.0\n" + extra)
		if packageName != "" {
			writeChangedCLIFile(
				t,
				filepath.Join(directory, packageName + ".go"),
				"package " + packageName + "\n",
			)
		}
		return path
	}
	writeChangedCLIFile(
		t,
		filepath.Join(work, ".glippy.toml"),
		"version = 1\n[lint]\npresets = []\n\n[lint.rules]\n" +
			"\"architecture/module-require\" = \"warn\"\n\n" +
			"[[lint.policy.required-modules]]\nmodule = \"example.com/telemetry\"\n" +
			"reason = \"shared observability\"\n",
	)
	mainGoMod := writeModule(
		mainRoot,
		"example.com/editor",
		"\nrequire example.com/dependency v1.0.0\n\n" +
			"replace example.com/dependency => ../dependency\n",
		"sample",
	)
	excluded := []string{
		writeModule(
			filepath.Join(mainRoot, "testdata", "fixture"),
			"example.com/fixture",
			"",
			"fixture",
		),
		writeModule(filepath.Join(mainRoot, "nested"), "example.com/nested", "", "nested"),
		writeModule(emptyRoot, "example.com/empty", "", ""),
		writeModule(
			filepath.Join(work, "dependency"),
			"example.com/dependency",
			"",
			"dependency",
		),
	}
	uri := func(path string) string {
		return "file://" + filepath.ToSlash(path)
	}
	messages := []map[string]any{
		{
			"jsonrpc": "2.0",
			"id": 1,
			"method": "initialize",
			"params": map[string]any{
				"rootUri": uri(work),
				"workspaceFolders": []any{
					map[string]any{"uri": uri(mainRoot), "name": "main"},
					map[string]any{"uri": uri(emptyRoot), "name": "empty"},
				},
			},
		},
	}
	for _, path := range append([]string{mainGoMod}, excluded...) {
		contents, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		messages = append(
			messages,
			map[string]any{
				"jsonrpc": "2.0",
				"method": "textDocument/didOpen",
				"params": map[string]any{
					"textDocument": map[string]any{
						"uri": uri(path),
						"languageId": "go.mod",
						"version": 1,
						"text": string(contents),
					},
				},
			},
		)
	}
	published := make(map[string]lspPublication)
	stdout, stderr, exitCode := runCLILSPSteps(
		t,
		[]string{"lsp"},
		cliLSPStep{
			input: cliLSPFrames(t, messages...),
			ready: func(output string) bool {
				publications := lspPublications(t, output)
				for _, path := range append([]string{mainGoMod}, excluded...) {
					publication, found := lastLSPPublication(
						publications,
						uri(path),
						1,
					)
					if !found {
						return false
					}
					published[path] = publication
				}
				return true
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
	kept := published[mainGoMod]
	if len(kept.Diagnostics) != 1 || kept.Diagnostics[0].Code != "architecture/module-require" {
		t.Fatalf("main module go.mod diagnostics = %+v", kept.Diagnostics)
	}
	for _, path := range excluded {
		if diagnostics := published[path].Diagnostics; len(diagnostics) != 0 {
			t.Fatalf("%s diagnostics = %+v", path, diagnostics)
		}
	}
}

// TestLSPGoModDocumentCheckSelectionFailures covers the failures of deciding
// whether glippy check reaches an open go.mod: a workspace folder whose
// check plan or package graph cannot be resolved.
func TestLSPGoModDocumentCheckSelectionFailures(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		folderGoMod string
		graphErr error
		wantErr string
	}{
		{
			name: "unparsable folder go.mod",
			folderGoMod: "module example.com/folder\n\nrequire (\n",
			wantErr: "parse source language file",
		},
		{
			name: "folder without a project root",
			wantErr: "requires a module, workspace, or repository root",
		},
		{
			name: "package graph",
			folderGoMod: "module example.com/folder\n\ngo 1.26.0\n",
			graphErr: errors.New("graph unavailable"),
			wantErr: "graph unavailable",
		},
	}
	for _, test := range tests {
		t.Run(
			test.name,
			func(t *testing.T) {
				t.Parallel()

				folder := t.TempDir()
				if test.folderGoMod != "" {
					writeChangedCLIFile(
						t,
						filepath.Join(folder, "go.mod"),
						test.folderGoMod,
					)
				}
				module := filepath.Join(folder, "module")
				if err := os.MkdirAll(module, 0o755); err != nil {
					t.Fatal(err)
				}
				path := filepath.Join(module, "go.mod")
				writeChangedCLIFile(t, path, lspModuleFileGoMod)
				configurationPath := filepath.Join(module, ".glippy.toml")
				writeChangedCLIFile(
					t,
					configurationPath,
					lspModuleFileConfiguration,
				)
				registry, err := rulecatalog.NewRegistry()
				if err != nil {
					t.Fatal(err)
				}
				backend := &lspBackend{
					registry: registry,
					invocation: lspInvocation{configPath: configurationPath},
					runPackageGraphDiscovery: func(
						context.Context,
						analysis.PackageLoadOptions,
					) (analysis.PackageGraphResult, error) {
						return analysis.PackageGraphResult{}, test.graphErr
					},
				}
				backend.SetWorkspaceFolders([]string{folder})
				results, err := backend.AnalyzeWorkspace(
					context.Background(),
					[]lsp.Document{
						{
							URI: "file://" + filepath.ToSlash(path),
							Path: path,
							Version: 1,
							Text: []byte(lspModuleFileGoMod),
						},
					},
				)
				if err != nil {
					t.Fatal(err)
				}
				if got := results[0].Err;
					got == nil || !strings.Contains(got.Error(), test.wantErr) {
					t.Fatalf(
						"AnalyzeWorkspace() error = %v, want %q",
						got,
						test.wantErr,
					)
				}
			},
		)
	}
}
