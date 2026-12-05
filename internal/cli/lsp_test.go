package cli

import (
	"github.com/faustbrian/glippy/internal/policy/analyzers/packagelayout"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/cache"
	"github.com/faustbrian/glippy/internal/lsp"
	"github.com/faustbrian/glippy/internal/policy"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

func TestRunLSPPublishesTypedDiagnosticsAndValidatedSafeAction(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeChangedCLIFile(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/editor\n\ngo 1.26.0\n",
	)
	writeChangedCLIFile(
		t,
		filepath.Join(root, ".glippy.toml"),
		"version = 1\n[lint]\npresets = [\"style\"]\n",
	)
	path := filepath.Join(root, "source.go")
	disk := "package sample\n\nfunc ready() bool { return true }\n"
	writeChangedCLIFile(t, path, disk)
	buffer := "package sample\n\nfunc run(ready, enabled bool) {\n\tif ready == true {\n\t\tprintln(\"ready\")\n\t}\n\tif enabled == true {\n\t\tprintln(\"enabled\")\n\t}\n}\n"
	uri := "file://" + filepath.ToSlash(path)
	input := cliLSPFrames(
		t,
		map[string]any{
			"jsonrpc": "2.0",
			"id": 1,
			"method": "initialize",
			"params": map[string]any{},
		},
		map[string]any{
			"jsonrpc": "2.0",
			"method": "textDocument/didOpen",
			"params": map[string]any{
				"textDocument": map[string]any{
					"uri": uri,
					"languageId": "go",
					"version": 9,
					"text": buffer,
				},
			},
		},
		map[string]any{
			"jsonrpc": "2.0",
			"id": 2,
			"method": "textDocument/codeAction",
			"params": map[string]any{
				"textDocument": map[string]any{"uri": uri},
				"range": map[string]any{
					"start": map[string]any{"line": 3, "character": 0},
					"end": map[string]any{"line": 4, "character": 0},
				},
				"context": map[string]any{"diagnostics": []any{}},
			},
		},
	)
	wantedAction := `"title":"redundant-bool-comparison: simplify-comparison [safe]"`
	output, stderr, exitCode := runCLILSPPhases(
		t,
		input,
		func(output string) bool {
			return strings.Contains(output, wantedAction)
		},
		cliLSPFrames(
			t,
			map[string]any{"jsonrpc": "2.0", "id": 3, "method": "shutdown"},
			map[string]any{"jsonrpc": "2.0", "method": "exit"},
		),
	)
	if exitCode != ExitSuccess || stderr != "" {
		t.Fatalf(
			"RunContext(lsp) = exit %d, stdout %q, stderr %q",
			exitCode,
			output,
			stderr,
		)
	}
	if !strings.Contains(output, `"method":"textDocument/publishDiagnostics"`) ||
		!strings.Contains(output, `"code":"redundant-bool-comparison"`) ||
		!strings.Contains(
			output,
			`"codeDescription":{"href":"https://github.com/faustbrian/glippy/blob/main/docs/lint-rules.md#redundant-bool-comparison"}`,
		) ||
		!strings.Contains(output, `"version":9`) ||
		!strings.Contains(
			output,
			`"title":"redundant-bool-comparison: simplify-comparison [safe]"`,
		) ||
		!strings.Contains(output, `"title":"Fix all safe Glippy findings"`) ||
		!strings.Contains(output, `"kind":"source.fixAll.glippy"`) ||
		!strings.Contains(
			output,
			`"newText":"package sample\n\nfunc run(ready, enabled bool) {\n\tif ready {`,
		) ||
		!strings.Contains(output, `\n\tif enabled {`) {
		t.Fatalf("LSP output = %q", output)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != disk {
		t.Fatalf("LSP mutated disk source: %q", got)
	}
}

func TestRunLSPUsesBaseBuildSelectionInsteadOfCITargetMatrix(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeChangedCLIFile(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/editor\n\ngo 1.26.0\n",
	)
	writeChangedCLIFile(
		t,
		filepath.Join(root, ".glippy.toml"),
		`version = 1

[analysis]
build-tags = ["selected"]
goos = "linux"
goarch = "amd64"

[[analysis.targets]]
goos = "darwin"
goarch = "arm64"

[lint]
presets = []

[lint.rules]
nil-context = "warn"
`,
	)
	path := filepath.Join(root, "source.go")
	buffer := "//go:build selected && linux\n\npackage sample\n\nimport \"context\"\n\nfunc run() {\n\t_, cancel := context.WithCancel(nil)\n\tcancel()\n}\n"
	writeChangedCLIFile(t, path, buffer)
	uri := "file://" + filepath.ToSlash(path)
	input := cliLSPFrames(
		t,
		map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize"},
		map[string]any{
			"jsonrpc": "2.0",
			"method": "textDocument/didOpen",
			"params": map[string]any{
				"textDocument": map[string]any{
					"uri": uri,
					"languageId": "go",
					"version": 1,
					"text": buffer,
				},
			},
		},
	)
	stdout, stderr, exitCode := runCLILSPPhases(
		t,
		input,
		func(output string) bool {
			return strings.Contains(output, `"code":"nil-context"`)
		},
		cliLSPFrames(
			t,
			map[string]any{"jsonrpc": "2.0", "id": 2, "method": "shutdown"},
			map[string]any{"jsonrpc": "2.0", "method": "exit"},
		),
	)
	if exitCode != ExitSuccess ||
		stderr != "" ||
		!strings.Contains(stdout, `"code":"nil-context"`) {
		t.Fatalf(
			"RunContext(lsp target policy) = exit %d, stdout %q, stderr %q",
			exitCode,
			stdout,
			stderr,
		)
	}
}

func TestRunLSPUsesProjectContractsWithOpenBufferOverlay(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeChangedCLIFile(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/editor\n\ngo 1.26.0\n",
	)
	writeChangedCLIFile(
		t,
		filepath.Join(root, ".glippy-contracts.toml"),
		"version = 1\n[[functions]]\nsymbol = \"example.com/editor.stop\"\nnoreturn = true\n",
	)
	writeChangedCLIFile(
		t,
		filepath.Join(root, ".glippy.toml"),
		"version = 1\n[analysis]\ncontract-files = [\".glippy-contracts.toml\"]\n[lint]\npresets = []\n[lint.rules]\nunreachable-code = \"warn\"\n",
	)
	path := filepath.Join(root, "source.go")
	disk := "package editor\n\nfunc stop() {}\n"
	buffer := "package editor\n\nfunc stop() {}\nfunc run() {\n\tstop()\n\tprintln(\"unreachable overlay\")\n}\n"
	writeChangedCLIFile(t, path, disk)
	uri := "file://" + filepath.ToSlash(path)
	input := cliLSPFrames(
		t,
		map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize"},
		map[string]any{
			"jsonrpc": "2.0",
			"method": "textDocument/didOpen",
			"params": map[string]any{
				"textDocument": map[string]any{
					"uri": uri,
					"languageId": "go",
					"version": 4,
					"text": buffer,
				},
			},
		},
	)
	stdout, stderr, exitCode := runCLILSPPhases(
		t,
		input,
		func(output string) bool {
			return strings.Contains(output, `"code":"unreachable-code"`)
		},
		cliLSPFrames(
			t,
			map[string]any{"jsonrpc": "2.0", "id": 2, "method": "shutdown"},
			map[string]any{"jsonrpc": "2.0", "method": "exit"},
		),
	)
	if exitCode != ExitSuccess ||
		stderr != "" ||
		!strings.Contains(stdout, `"code":"unreachable-code"`) ||
		!strings.Contains(stdout, `"version":4`) {
		t.Fatalf(
			"RunContext(lsp contracts) = exit %d, stdout %q, stderr %q",
			exitCode,
			stdout,
			stderr,
		)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != disk {
		t.Fatalf("LSP contract analysis mutated disk source: %q", got)
	}
}

func TestParseLSPInvocationControlsExplicitFixClasses(t *testing.T) {
	t.Parallel()

	invocation, valid := parseLSPInvocation(
		[]string{"lsp", "--fix-suggestions", "--fix-unsafe", "--config=glippy.toml"},
	)
	if !valid ||
		!invocation.fixSuggestions ||
		!invocation.fixUnsafe ||
		invocation.configPath != "glippy.toml" {
		t.Fatalf("parseLSPInvocation() = %#v, %t", invocation, valid)
	}
	for _, arguments := range
		[][]string{
			{"lsp", "--fix"},
			{"lsp", "--fix-suggestions", "--fix-suggestions"},
			{"lsp", "source.go"},
		} {
		if _, valid := parseLSPInvocation(arguments); valid {
			t.Fatalf("parseLSPInvocation(%q) accepted invalid invocation", arguments)
		}
	}
}

func TestRunLSPHidesSuggestionActionsUnlessExplicitlyEnabled(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeChangedCLIFile(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/editor\n\ngo 1.26.0\n",
	)
	writeChangedCLIFile(
		t,
		filepath.Join(root, ".glippy.toml"),
		"version = 1\n[lint]\npresets = [\"pedantic\"]\n",
	)
	path := filepath.Join(root, "source.go")
	buffer := "package sample\n\nimport \"time\"\n\nfunc elapsed(start time.Time) time.Duration {\n\treturn time.Now().Sub(start)\n}\n"
	writeChangedCLIFile(t, path, buffer)
	uri := "file://" + filepath.ToSlash(path)
	conversation := func() []byte {
		return cliLSPFrames(
			t,
			map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize"},
			map[string]any{
				"jsonrpc": "2.0",
				"method": "textDocument/didOpen",
				"params": map[string]any{
					"textDocument": map[string]any{
						"uri": uri,
						"languageId": "go",
						"version": 3,
						"text": buffer,
					},
				},
			},
			map[string]any{
				"jsonrpc": "2.0",
				"id": 2,
				"method": "textDocument/codeAction",
				"params": map[string]any{
					"textDocument": map[string]any{"uri": uri},
					"range": map[string]any{
						"start": map[string]any{"line": 5, "character": 0},
						"end": map[string]any{"line": 6, "character": 0},
					},
				},
			},
		)
	}
	for _, test := range
		[]struct {
			name string
			arguments []string
			wantAction bool
		}{
			{name: "default", arguments: []string{"lsp"}},
			{
				name: "suggestions enabled",
				arguments: []string{"lsp", "--fix-suggestions"},
				wantAction: true,
			},
		} {
		test := test
		t.Run(
			test.name,
			func(t *testing.T) {
				stdout, stderr, exitCode := runCLILSPPhasesWithArguments(
					t,
					test.arguments,
					conversation(),
					func(output string) bool {
						return strings.Contains(output, `"id":2`)
					},
					cliLSPFrames(
						t,
						map[string]any{
							"jsonrpc": "2.0",
							"id": 3,
							"method": "shutdown",
						},
						map[string]any{"jsonrpc": "2.0", "method": "exit"},
					),
				)
				if exitCode != ExitSuccess || stderr != "" {
					t.Fatalf(
						"RunContext(lsp) = exit %d, stderr %q",
						exitCode,
						stderr,
					)
				}
				hasAction := strings.Contains(
					stdout,
					`"title":"time-since: use-time-since [suggestion]"`,
				)
				if hasAction != test.wantAction {
					t.Fatalf(
						"suggestion action present = %t, output %q",
						hasAction,
						stdout,
					)
				}
			},
		)
	}
}

func TestRunLSPPublishesRuleLevelWithheldFixReasons(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeChangedCLIFile(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/editorwithheld\n\ngo 1.26.0\n",
	)
	writeChangedCLIFile(
		t,
		filepath.Join(root, ".glippy.toml"),
		"version = 1\n[lint]\npresets = [\"style\"]\n",
	)
	path := filepath.Join(root, "source.go")
	buffer := "package sample\n\nfunc run(ready bool) {\n\t_ = ready /* keep */ == true\n}\n"
	writeChangedCLIFile(t, path, buffer)
	uri := "file://" + filepath.ToSlash(path)
	input := cliLSPFrames(
		t,
		map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize"},
		map[string]any{
			"jsonrpc": "2.0",
			"method": "textDocument/didOpen",
			"params": map[string]any{
				"textDocument": map[string]any{
					"uri": uri,
					"languageId": "go",
					"version": 4,
					"text": buffer,
				},
			},
		},
	)
	wanted := `"withheld_fixes":[{"name":"simplify-comparison","reason":"comments","message":"simplifying this comparison would remove comments"}]`
	output, stderr, exitCode := runCLILSPPhases(
		t,
		input,
		func(output string) bool {
			return strings.Contains(output, wanted)
		},
		cliLSPFrames(
			t,
			map[string]any{"jsonrpc": "2.0", "id": 2, "method": "shutdown"},
			map[string]any{"jsonrpc": "2.0", "method": "exit"},
		),
	)
	if exitCode != ExitSuccess || stderr != "" {
		t.Fatalf(
			"RunContext(lsp) = exit %d, stdout %q, stderr %q",
			exitCode,
			output,
			stderr,
		)
	}
	if !strings.Contains(output, wanted) {
		t.Fatalf("LSP output omitted withheld fix reason: %q", output)
	}
}

func TestRunLSPUsesConfiguredPersistentCacheForTypedOverlays(t *testing.T) {
	root := t.TempDir()
	cacheRoot := t.TempDir()
	t.Setenv(cacheDirectoryEnvironment, cacheRoot)
	writeChangedCLIFile(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/editor\n\ngo 1.26.0\n",
	)
	writeChangedCLIFile(
		t,
		filepath.Join(root, ".glippy.toml"),
		"version = 1\n[lint]\npresets = [\"style\"]\n[cache]\nenabled = true\nmax-entries = 64\nmax-bytes = 10485760\n",
	)
	path := filepath.Join(root, "source.go")
	disk := "package sample\n"
	buffer := "package sample\n\nfunc run(ready bool) {\n\tif ready == true {\n\t}\n}\n"
	writeChangedCLIFile(t, path, disk)
	uri := "file://" + filepath.ToSlash(path)
	input := cliLSPFrames(
		t,
		map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize"},
		map[string]any{
			"jsonrpc": "2.0",
			"method": "textDocument/didOpen",
			"params": map[string]any{
				"textDocument": map[string]any{
					"uri": uri,
					"languageId": "go",
					"version": 1,
					"text": buffer,
				},
			},
		},
	)
	_, stderr, exitCode := runCLILSPPhases(
		t,
		input,
		func(output string) bool {
			return strings.Contains(output, `"code":"redundant-bool-comparison"`)
		},
		cliLSPFrames(
			t,
			map[string]any{"jsonrpc": "2.0", "id": 2, "method": "shutdown"},
			map[string]any{"jsonrpc": "2.0", "method": "exit"},
		),
	)
	if exitCode != ExitSuccess || stderr != "" {
		t.Fatalf("RunContext(lsp) = exit %d, stderr %q", exitCode, stderr)
	}
	entries := 0
	err := filepath.WalkDir(
		cacheRoot,
		func(path string, entry os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if !entry.IsDir() {
				entries++
			}
			return nil
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if entries == 0 {
		t.Fatal("LSP typed analysis did not populate the configured persistent cache")
	}
}

func TestRunLSPAnalyzesEachDocumentAgainstAllOpenWorkspaceOverlays(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeChangedCLIFile(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/editor\n\ngo 1.26.0\n",
	)
	definitionPath := filepath.Join(root, "definition.go")
	consumerPath := filepath.Join(root, "consumer.go")
	writeChangedCLIFile(t, definitionPath, "package sample\n\nfunc value() int { return 1 }\n")
	writeChangedCLIFile(t, consumerPath, "package sample\n\nvar _ int = value()\n")
	definitionURI := "file://" + filepath.ToSlash(definitionPath)
	consumerURI := "file://" + filepath.ToSlash(consumerPath)
	input := cliLSPFrames(
		t,
		map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize"},
		map[string]any{
			"jsonrpc": "2.0",
			"method": "textDocument/didOpen",
			"params": map[string]any{
				"textDocument": map[string]any{
					"uri": definitionURI,
					"languageId": "go",
					"version": 1,
					"text": "package sample\n\nfunc value() int { return 1 }\n",
				},
			},
		},
		map[string]any{
			"jsonrpc": "2.0",
			"method": "textDocument/didOpen",
			"params": map[string]any{
				"textDocument": map[string]any{
					"uri": consumerURI,
					"languageId": "go",
					"version": 1,
					"text": "package sample\n\nvar _ int = value()\n",
				},
			},
		},
		map[string]any{
			"jsonrpc": "2.0",
			"method": "textDocument/didChange",
			"params": map[string]any{
				"textDocument": map[string]any{"uri": definitionURI, "version": 2},
				"contentChanges": []any{
					map[string]any{
						"text": "package sample\n\nfunc value() string { return \"text\" }\n",
					},
				},
			},
		},
	)
	stdout, stderr, exitCode := runCLILSPPhases(
		t,
		input,
		func(output string) bool {
			return strings.Count(output, `"code":"glippy"`) == 2
		},
		cliLSPFrames(
			t,
			map[string]any{"jsonrpc": "2.0", "id": 2, "method": "shutdown"},
			map[string]any{"jsonrpc": "2.0", "method": "exit"},
		),
	)
	if exitCode != ExitSuccess || stderr != "" {
		t.Fatalf("RunContext(lsp) = exit %d, stderr %q", exitCode, stderr)
	}
	if got := strings.Count(stdout, `"code":"glippy"`); got != 2 {
		t.Fatalf("typed workspace diagnostics = %d, want 2; output = %q", got, stdout)
	}
}

func TestLSPWorkspaceBatchesCompatibleTypedDocumentsIntoOnePackageLoad(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeChangedCLIFile(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/editor\n\ngo 1.26.0\n",
	)
	firstPath := filepath.Join(root, "first.go")
	secondPath := filepath.Join(root, "second.go")
	first := "package sample\n\nfunc first() int { return second() }\n"
	second := "package sample\n\nfunc second() int { return 2 }\n"
	writeChangedCLIFile(t, firstPath, first)
	writeChangedCLIFile(t, secondPath, second)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	runs := 0
	backend := &lspBackend{
		registry: registry,
		runPackageAnalysis: func(
			ctx context.Context,
			registry *rules.Registry,
			task lintPackageTask,
			overlay map[string][]byte,
		) (analysis.PackageResult, error) {
			runs++
			return runPackageAnalysisWithOverlay(ctx, registry, task, overlay)
		},
	}
	documents := []lsp.Document{
		{
			URI: "file://" + filepath.ToSlash(firstPath),
			Path: firstPath,
			Version: 1,
			Text: []byte(first),
		},
		{
			URI: "file://" + filepath.ToSlash(secondPath),
			Path: secondPath,
			Version: 1,
			Text: []byte(second),
		},
	}
	results, err := backend.AnalyzeWorkspace(context.Background(), documents)
	if err != nil {
		t.Fatal(err)
	}
	if runs != 1 {
		t.Fatalf("typed workspace package loads = %d, want 1", runs)
	}
	if len(results) != len(documents) {
		t.Fatalf("workspace results = %d, want %d", len(results), len(documents))
	}
	for index, result := range results {
		if result.Err != nil ||
			result.Analysis.File == nil ||
			result.Analysis.File.Path() != documents[index].Path {
			t.Fatalf("workspace result %d = %#v", index, result)
		}
	}
}

func TestLSPWorkspaceRetypechecksSamePackageWithoutFullReload(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeChangedCLIFile(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/editor\n\ngo 1.26.0\n",
	)
	writeChangedCLIFile(
		t,
		filepath.Join(root, ".glippy.toml"),
		"version = 1\n[lint]\npresets = []\n[lint.rules]\nself-assignment = \"warn\"\n",
	)
	path := filepath.Join(root, "source.go")
	helperPath := filepath.Join(root, "helper.go")
	original := "package sample\n\nfunc run() {\n\tvalue := seed()\n\t_ = value\n}\n"
	changed := "package sample\n\nfunc run() {\n\tvalue := seed()\n\tvalue = value\n}\n"
	writeChangedCLIFile(t, path, original)
	writeChangedCLIFile(t, helperPath, "package sample\n\nfunc seed() int { return 1 }\n")
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	backend := &lspBackend{registry: registry}
	document := lsp.Document{
		URI: "file://" + filepath.ToSlash(path),
		Path: path,
		Version: 1,
		Text: []byte(original),
	}
	first, err := backend.AnalyzeWorkspace(context.Background(), []lsp.Document{document})
	if err != nil {
		t.Fatal(err)
	}
	if len(first) != 1 || first[0].Err != nil || len(first[0].Analysis.Diagnostics) != 0 {
		t.Fatalf("initial workspace analysis = %#v", first)
	}
	document.Version = 2
	document.Text = []byte(changed)
	second, err := backend.AnalyzeWorkspace(context.Background(), []lsp.Document{document})
	if err != nil {
		t.Fatal(err)
	}
	if len(second) != 1 || second[0].Err != nil {
		t.Fatalf("changed workspace analysis = %#v", second)
	}
	if diagnostics := second[0].Analysis.Diagnostics;
		len(diagnostics) != 1 || diagnostics[0].Code != "self-assignment" {
		t.Fatalf("changed workspace diagnostics = %#v", diagnostics)
	}
	statistics := backend.packageSession.Statistics()
	if statistics.FullLoads != 1 || statistics.IncrementalLoads != 1 {
		t.Fatalf(
			"typed package session statistics = %#v, want one full and one incremental load",
			statistics,
		)
	}

	clean := &lspBackend{registry: registry}
	cleanResult, err := clean.AnalyzeWorkspace(context.Background(), []lsp.Document{document})
	if err != nil {
		t.Fatal(err)
	}
	if len(cleanResult) != 1 || cleanResult[0].Err != nil {
		t.Fatalf("clean workspace analysis = %#v", cleanResult)
	}
	cleanDiagnostics := cleanResult[0].Analysis.Diagnostics
	changedDiagnostics := second[0].Analysis.Diagnostics
	if len(cleanDiagnostics) != len(changedDiagnostics) ||
		cleanDiagnostics[0].Code != changedDiagnostics[0].Code ||
		cleanDiagnostics[0].Range != changedDiagnostics[0].Range ||
		cleanDiagnostics[0].Message != changedDiagnostics[0].Message {
		t.Fatalf(
			"incremental diagnostics = %#v, clean diagnostics = %#v",
			changedDiagnostics,
			cleanDiagnostics,
		)
	}
}

func TestLSPWorkspaceRetypechecksNestedPackageWithoutFullReload(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeChangedCLIFile(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/editor\n\ngo 1.26.0\n",
	)
	writeChangedCLIFile(
		t,
		filepath.Join(root, ".glippy.toml"),
		"version = 1\n[lint]\npresets = []\n[lint.rules]\nself-assignment = \"warn\"\n",
	)
	packageDirectory := filepath.Join(root, "nested")
	if err := os.MkdirAll(packageDirectory, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(packageDirectory, "source.go")
	original := "package nested\n\nfunc run() {\n\tvalue := 1\n\t_ = value\n}\n"
	changed := "package nested\n\nfunc run() {\n\tvalue := 1\n\tvalue = value\n}\n"
	writeChangedCLIFile(t, path, original)
	writeChangedCLIFile(
		t,
		filepath.Join(packageDirectory, "ignored.go"),
		"//go:build glippy_never\n\npackage nested\n",
	)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	backend := &lspBackend{registry: registry}
	document := lsp.Document{
		URI: "file://" + filepath.ToSlash(path),
		Path: path,
		Version: 1,
		Text: []byte(original),
	}
	if _, err := backend.AnalyzeWorkspace(context.Background(), []lsp.Document{document});
		err != nil {
		t.Fatal(err)
	}
	document.Version = 2
	document.Text = []byte(changed)
	result, err := backend.AnalyzeWorkspace(context.Background(), []lsp.Document{document})
	if err != nil {
		t.Fatal(err)
	}
	if len(result) != 1 || result[0].Err != nil {
		t.Fatalf("changed workspace analysis = %#v", result)
	}
	if diagnostics := result[0].Analysis.Diagnostics;
		len(diagnostics) != 1 || diagnostics[0].Code != "self-assignment" {
		t.Fatalf("changed workspace diagnostics = %#v", diagnostics)
	}
	statistics := backend.packageSession.Statistics()
	if statistics.FullLoads != 1 || statistics.IncrementalLoads != 1 {
		t.Fatalf(
			"typed package session statistics = %#v, want nested incremental load",
			statistics,
		)
	}
}

func TestLSPWorkspaceLoadsNewImportWithoutFullRootReload(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeChangedCLIFile(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/editor\n\ngo 1.26.0\n",
	)
	writeChangedCLIFile(
		t,
		filepath.Join(root, ".glippy.toml"),
		"version = 1\n[lint]\npresets = []\n[lint.rules]\nself-assignment = \"warn\"\n",
	)
	path := filepath.Join(root, "source.go")
	original := "package sample\n\nfunc run() int { return 1 }\n"
	changed := "package sample\n\nimport \"strings\"\n\nfunc run() string {\n\tvalue := strings.TrimSpace(\" value \")\n\tvalue = value\n\treturn value\n}\n"
	writeChangedCLIFile(t, path, original)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	backend := &lspBackend{registry: registry}
	document := lsp.Document{
		URI: "file://" + filepath.ToSlash(path),
		Path: path,
		Version: 1,
		Text: []byte(original),
	}
	if _, err := backend.AnalyzeWorkspace(context.Background(), []lsp.Document{document});
		err != nil {
		t.Fatal(err)
	}
	document.Version = 2
	document.Text = []byte(changed)
	result, err := backend.AnalyzeWorkspace(context.Background(), []lsp.Document{document})
	if err != nil {
		t.Fatal(err)
	}
	if len(result) != 1 || result[0].Err != nil {
		t.Fatalf("changed workspace analysis = %#v", result)
	}
	if diagnostics := result[0].Analysis.Diagnostics;
		len(diagnostics) != 1 || diagnostics[0].Code != "self-assignment" {
		t.Fatalf("changed workspace diagnostics = %#v", diagnostics)
	}
	statistics := backend.packageSession.Statistics()
	if statistics.FullLoads != 1 ||
		statistics.IncrementalLoads != 1 ||
		statistics.ImportLoads != 1 {
		t.Fatalf(
			"typed package session statistics = %#v, want incremental import load",
			statistics,
		)
	}
	clean := &lspBackend{registry: registry}
	cleanResult, err := clean.AnalyzeWorkspace(context.Background(), []lsp.Document{document})
	if err != nil {
		t.Fatal(err)
	}
	if len(cleanResult) != 1 || cleanResult[0].Err != nil {
		t.Fatalf("clean workspace analysis = %#v", cleanResult)
	}
	cleanDiagnostics := cleanResult[0].Analysis.Diagnostics
	incrementalDiagnostics := result[0].Analysis.Diagnostics
	if len(cleanDiagnostics) != len(incrementalDiagnostics) ||
		cleanDiagnostics[0].Code != incrementalDiagnostics[0].Code ||
		cleanDiagnostics[0].Range != incrementalDiagnostics[0].Range ||
		cleanDiagnostics[0].Message != incrementalDiagnostics[0].Message {
		t.Fatalf(
			"incremental diagnostics = %#v, clean diagnostics = %#v",
			incrementalDiagnostics,
			cleanDiagnostics,
		)
	}
}

func TestLSPWorkspaceRetainsNewLocalImportAcrossEdits(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeChangedCLIFile(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/editor\n\ngo 1.26.0\n",
	)
	writeChangedCLIFile(
		t,
		filepath.Join(root, ".glippy.toml"),
		"version = 1\n[lint]\npresets = []\n[lint.rules]\nself-assignment = \"warn\"\n",
	)
	helperDirectory := filepath.Join(root, "helper")
	if err := os.MkdirAll(helperDirectory, 0o755); err != nil {
		t.Fatal(err)
	}
	writeChangedCLIFile(
		t,
		filepath.Join(helperDirectory, "helper.go"),
		"package helper\n\nfunc Value() int { return 1 }\n",
	)
	path := filepath.Join(root, "source.go")
	original := "package sample\n\nfunc run() int { return 1 }\n"
	changed := "package sample\n\nimport \"example.com/editor/helper\"\n\nfunc run() int {\n\tvalue := helper.Value()\n\tvalue = value\n\treturn value\n}\n"
	changedAgain := strings.Replace(
		changed,
		"\tvalue := helper.Value()",
		"\t// Latest editor version.\n\tvalue := helper.Value()",
		1,
	)
	writeChangedCLIFile(t, path, original)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	backend := &lspBackend{registry: registry}
	document := lsp.Document{
		URI: "file://" + filepath.ToSlash(path),
		Path: path,
		Version: 1,
		Text: []byte(original),
	}
	if _, err := backend.AnalyzeWorkspace(context.Background(), []lsp.Document{document});
		err != nil {
		t.Fatal(err)
	}
	document.Version = 2
	document.Text = []byte(changed)
	result, err := backend.AnalyzeWorkspace(context.Background(), []lsp.Document{document})
	if err != nil {
		t.Fatal(err)
	}
	if len(result) != 1 || result[0].Err != nil {
		t.Fatalf("changed workspace analysis = %#v", result)
	}
	document.Version = 3
	document.Text = []byte(changedAgain)
	result, err = backend.AnalyzeWorkspace(context.Background(), []lsp.Document{document})
	if err != nil {
		t.Fatal(err)
	}
	if len(result) != 1 || result[0].Err != nil {
		t.Fatalf("latest workspace analysis = %#v", result)
	}
	if diagnostics := result[0].Analysis.Diagnostics;
		len(diagnostics) != 1 || diagnostics[0].Code != "self-assignment" {
		t.Fatalf("latest workspace diagnostics = %#v", diagnostics)
	}
	statistics := backend.packageSession.Statistics()
	if statistics.FullLoads != 1 ||
		statistics.IncrementalLoads != 2 ||
		statistics.ImportLoads != 1 {
		t.Fatalf(
			"typed package session statistics = %#v, want retained local import",
			statistics,
		)
	}
}

func TestLSPWorkspaceAdmitsRetainedTransitiveImportWithoutFullReload(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeChangedCLIFile(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/editor\n\ngo 1.26.0\n",
	)
	writeChangedCLIFile(
		t,
		filepath.Join(root, ".glippy.toml"),
		"version = 1\n[lint]\npresets = []\n[lint.rules]\nself-assignment = \"warn\"\n",
	)
	leafDirectory := filepath.Join(root, "leaf")
	middleDirectory := filepath.Join(root, "middle")
	if err := os.MkdirAll(leafDirectory, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(middleDirectory, 0o755); err != nil {
		t.Fatal(err)
	}
	writeChangedCLIFile(
		t,
		filepath.Join(leafDirectory, "leaf.go"),
		"package leaf\n\nfunc Value() int { return 1 }\n",
	)
	writeChangedCLIFile(
		t,
		filepath.Join(middleDirectory, "middle.go"),
		"package middle\n\nimport \"example.com/editor/leaf\"\n\nfunc Value() int { return leaf.Value() }\n",
	)
	path := filepath.Join(root, "source.go")
	original := "package editor\n\nimport \"example.com/editor/middle\"\n\nfunc run() int { return middle.Value() }\n"
	changed := "package editor\n\nimport (\n\t\"example.com/editor/leaf\"\n\t\"example.com/editor/middle\"\n)\n\nfunc run() int {\n\t_ = middle.Value()\n\tvalue := leaf.Value()\n\tvalue = value\n\treturn value\n}\n"
	writeChangedCLIFile(t, path, original)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	backend := &lspBackend{registry: registry}
	document := lsp.Document{
		URI: "file://" + filepath.ToSlash(path),
		Path: path,
		Version: 1,
		Text: []byte(original),
	}
	if _, err := backend.AnalyzeWorkspace(context.Background(), []lsp.Document{document});
		err != nil {
		t.Fatal(err)
	}
	document.Version = 2
	document.Text = []byte(changed)
	result, err := backend.AnalyzeWorkspace(context.Background(), []lsp.Document{document})
	if err != nil {
		t.Fatal(err)
	}
	if len(result) != 1 || result[0].Err != nil {
		t.Fatalf("changed workspace analysis = %#v", result)
	}
	if diagnostics := result[0].Analysis.Diagnostics;
		len(diagnostics) != 1 || diagnostics[0].Code != "self-assignment" {
		t.Fatalf("changed workspace diagnostics = %#v", diagnostics)
	}
	statistics := backend.packageSession.Statistics()
	if statistics.FullLoads != 1 || statistics.IncrementalLoads != 1 {
		t.Fatalf(
			"typed package session statistics = %#v, want retained-import recheck",
			statistics,
		)
	}
	clean := &lspBackend{registry: registry}
	cleanResult, err := clean.AnalyzeWorkspace(context.Background(), []lsp.Document{document})
	if err != nil {
		t.Fatal(err)
	}
	if len(cleanResult) != 1 || cleanResult[0].Err != nil {
		t.Fatalf("clean workspace analysis = %#v", cleanResult)
	}
	cleanDiagnostics := cleanResult[0].Analysis.Diagnostics
	incrementalDiagnostics := result[0].Analysis.Diagnostics
	if len(cleanDiagnostics) != len(incrementalDiagnostics) ||
		cleanDiagnostics[0].Code != incrementalDiagnostics[0].Code ||
		cleanDiagnostics[0].Range != incrementalDiagnostics[0].Range ||
		cleanDiagnostics[0].Message != incrementalDiagnostics[0].Message {
		t.Fatalf(
			"incremental diagnostics = %#v, clean diagnostics = %#v",
			incrementalDiagnostics,
			cleanDiagnostics,
		)
	}
}

func TestLSPWorkspaceFallsBackWhenBuildConstraintChanges(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeChangedCLIFile(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/editor\n\ngo 1.26.0\n",
	)
	writeChangedCLIFile(
		t,
		filepath.Join(root, ".glippy.toml"),
		"version = 1\n[lint]\npresets = []\n[lint.rules]\nself-assignment = \"warn\"\n",
	)
	path := filepath.Join(root, "source.go")
	original := "package sample\n\nfunc run() int { return 1 }\n"
	changed := "//go:build !glippy_never\n\npackage sample\n\nfunc run() int { return 1 }\n"
	writeChangedCLIFile(t, path, original)
	writeChangedCLIFile(t, filepath.Join(root, "helper.go"), "package sample\n")
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	backend := &lspBackend{registry: registry}
	document := lsp.Document{
		URI: "file://" + filepath.ToSlash(path),
		Path: path,
		Version: 1,
		Text: []byte(original),
	}
	if _, err := backend.AnalyzeWorkspace(context.Background(), []lsp.Document{document});
		err != nil {
		t.Fatal(err)
	}
	document.Version = 2
	document.Text = []byte(changed)
	result, err := backend.AnalyzeWorkspace(context.Background(), []lsp.Document{document})
	if err != nil {
		t.Fatal(err)
	}
	if len(result) != 1 || result[0].Err != nil {
		t.Fatalf("changed workspace analysis = %#v", result)
	}
	statistics := backend.packageSession.Statistics()
	if statistics.FullLoads != 2 || statistics.IncrementalLoads != 0 {
		t.Fatalf(
			"typed package session statistics = %#v, want build-selection fallback",
			statistics,
		)
	}
}

func TestLSPWorkspaceFallsBackWhenIgnoredRootSelectionChanges(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeChangedCLIFile(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/editor\n\ngo 1.26.0\n",
	)
	writeChangedCLIFile(
		t,
		filepath.Join(root, ".glippy.toml"),
		"version = 1\n[lint]\npresets = []\n[lint.rules]\nself-assignment = \"warn\"\n",
	)
	path := filepath.Join(root, "source.go")
	ignoredPath := filepath.Join(root, "ignored.go")
	original := "package sample\n\nfunc run() int { return 1 }\n"
	changed := "package sample\n\nfunc run() int {\n\tvalue := 1\n\tvalue = value\n\treturn value\n}\n"
	writeChangedCLIFile(t, path, original)
	writeChangedCLIFile(
		t,
		ignoredPath,
		"//go:build glippy_never\n\npackage sample\n\nfunc helper() int { return 1 }\n",
	)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	backend := &lspBackend{registry: registry}
	document := lsp.Document{
		URI: "file://" + filepath.ToSlash(path),
		Path: path,
		Version: 1,
		Text: []byte(original),
	}
	if _, err := backend.AnalyzeWorkspace(context.Background(), []lsp.Document{document});
		err != nil {
		t.Fatal(err)
	}
	writeChangedCLIFile(
		t,
		ignoredPath,
		"//go:build !glippy_never\n\npackage sample\n\nfunc helper() int { return 1 }\n",
	)
	document.Version = 2
	document.Text = []byte(changed)
	result, err := backend.AnalyzeWorkspace(context.Background(), []lsp.Document{document})
	if err != nil {
		t.Fatal(err)
	}
	if len(result) != 1 || result[0].Err != nil {
		t.Fatalf("changed workspace analysis = %#v", result)
	}
	if diagnostics := result[0].Analysis.Diagnostics;
		len(diagnostics) != 1 || diagnostics[0].Code != "self-assignment" {
		t.Fatalf("changed workspace diagnostics = %#v", diagnostics)
	}
	statistics := backend.packageSession.Statistics()
	if statistics.FullLoads != 2 || statistics.IncrementalLoads != 0 {
		t.Fatalf(
			"typed package session statistics = %#v, want ignored-root fallback",
			statistics,
		)
	}
}

func TestLSPWorkspaceRetypechecksInternalTestVariantWithoutFullReload(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeChangedCLIFile(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/editor\n\ngo 1.26.0\n",
	)
	writeChangedCLIFile(
		t,
		filepath.Join(root, ".glippy.toml"),
		"version = 1\n[lint]\npresets = []\n[lint.rules]\nself-assignment = \"warn\"\n",
	)
	path := filepath.Join(root, "source.go")
	original := "package sample\n\nfunc value() int { return 1 }\n"
	changed := "package sample\n\nfunc value() int {\n\tresult := 1\n\tresult = result\n\treturn result\n}\n"
	writeChangedCLIFile(t, path, original)
	writeChangedCLIFile(
		t,
		filepath.Join(root, "source_test.go"),
		"package sample\n\nimport \"testing\"\n\nfunc TestValue(t *testing.T) {\n\tif value() != 1 {\n\t\tt.Fatal(\"unexpected value\")\n\t}\n}\n",
	)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	backend := &lspBackend{registry: registry}
	document := lsp.Document{
		URI: "file://" + filepath.ToSlash(path),
		Path: path,
		Version: 1,
		Text: []byte(original),
	}
	if _, err := backend.AnalyzeWorkspace(context.Background(), []lsp.Document{document});
		err != nil {
		t.Fatal(err)
	}
	document.Version = 2
	document.Text = []byte(changed)
	result, err := backend.AnalyzeWorkspace(context.Background(), []lsp.Document{document})
	if err != nil {
		t.Fatal(err)
	}
	if len(result) != 1 || result[0].Err != nil {
		t.Fatalf("changed workspace analysis = %#v", result)
	}
	if diagnostics := result[0].Analysis.Diagnostics;
		len(diagnostics) != 1 || diagnostics[0].Code != "self-assignment" {
		t.Fatalf("changed workspace diagnostics = %#v", diagnostics)
	}
	statistics := backend.packageSession.Statistics()
	if statistics.FullLoads != 1 || statistics.IncrementalLoads != 1 {
		t.Fatalf(
			"typed package session statistics = %#v, want incremental test variant",
			statistics,
		)
	}
	clean := &lspBackend{registry: registry}
	cleanResult, err := clean.AnalyzeWorkspace(context.Background(), []lsp.Document{document})
	if err != nil {
		t.Fatal(err)
	}
	if len(cleanResult) != 1 || cleanResult[0].Err != nil {
		t.Fatalf("clean workspace analysis = %#v", cleanResult)
	}
	cleanDiagnostics := cleanResult[0].Analysis.Diagnostics
	incrementalDiagnostics := result[0].Analysis.Diagnostics
	if len(cleanDiagnostics) != len(incrementalDiagnostics) ||
		cleanDiagnostics[0].Code != incrementalDiagnostics[0].Code ||
		cleanDiagnostics[0].Range != incrementalDiagnostics[0].Range ||
		cleanDiagnostics[0].Message != incrementalDiagnostics[0].Message {
		t.Fatalf(
			"incremental diagnostics = %#v, clean diagnostics = %#v",
			incrementalDiagnostics,
			cleanDiagnostics,
		)
	}
}

func TestLSPWorkspaceRetypechecksChangedInternalTestBufferWithoutFullReload(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeChangedCLIFile(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/editor\n\ngo 1.26.0\n",
	)
	writeChangedCLIFile(
		t,
		filepath.Join(root, ".glippy.toml"),
		"version = 1\n[lint]\npresets = []\n[lint.rules]\nself-assignment = \"warn\"\n",
	)
	writeChangedCLIFile(
		t,
		filepath.Join(root, "source.go"),
		"package sample\n\nfunc value() int { return 1 }\n",
	)
	path := filepath.Join(root, "source_test.go")
	original := `package sample

import "testing"

func TestValue(t *testing.T) {
	if value() != 1 {
		t.Fatal("unexpected value")
	}
}
`
	changed := `package sample

import "testing"

func TestValue(t *testing.T) {
	result := value()
	result = result
	if result != 1 {
		t.Fatal("unexpected value")
	}
}
`
	writeChangedCLIFile(t, path, original)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	backend := &lspBackend{registry: registry}
	document := lsp.Document{
		URI: "file://" + filepath.ToSlash(path),
		Path: path,
		Version: 1,
		Text: []byte(original),
	}
	if _, err := backend.AnalyzeWorkspace(context.Background(), []lsp.Document{document});
		err != nil {
		t.Fatal(err)
	}
	document.Version = 2
	document.Text = []byte(changed)
	result, err := backend.AnalyzeWorkspace(context.Background(), []lsp.Document{document})
	if err != nil {
		t.Fatal(err)
	}
	if len(result) != 1 || result[0].Err != nil {
		t.Fatalf("changed internal-test analysis = %#v", result)
	}
	if diagnostics := result[0].Analysis.Diagnostics;
		len(diagnostics) != 1 || diagnostics[0].Code != "self-assignment" {
		t.Fatalf("changed internal-test diagnostics = %#v", diagnostics)
	}
	statistics := backend.packageSession.Statistics()
	if statistics.FullLoads != 1 || statistics.IncrementalLoads != 1 {
		t.Fatalf(
			"typed package session statistics = %#v, want changed-test recheck",
			statistics,
		)
	}
}

func TestLSPWorkspaceRetypechecksChangedExternalTestBufferWithoutFullReload(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeChangedCLIFile(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/editor\n\ngo 1.26.0\n",
	)
	writeChangedCLIFile(
		t,
		filepath.Join(root, ".glippy.toml"),
		"version = 1\n[lint]\npresets = []\n[lint.rules]\nself-assignment = \"warn\"\n",
	)
	writeChangedCLIFile(
		t,
		filepath.Join(root, "source.go"),
		"package sample\n\nfunc Value() int { return 1 }\n",
	)
	path := filepath.Join(root, "external_test.go")
	original := `package sample_test

import (
	"testing"

	sample "example.com/editor"
)

func TestValue(t *testing.T) {
	if sample.Value() != 1 {
		t.Fatal("unexpected value")
	}
}
`
	changed := `package sample_test

import (
	"testing"

	sample "example.com/editor"
)

func TestValue(t *testing.T) {
	result := sample.Value()
	result = result
	if result != 1 {
		t.Fatal("unexpected value")
	}
}
`
	changedAgain := strings.Replace(
		changed,
		"\tresult := sample.Value()",
		"\t// Latest editor version.\n\tresult := sample.Value()",
		1,
	)
	writeChangedCLIFile(t, path, original)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	backend := &lspBackend{registry: registry}
	document := lsp.Document{
		URI: "file://" + filepath.ToSlash(path),
		Path: path,
		Version: 1,
		Text: []byte(original),
	}
	if _, err := backend.AnalyzeWorkspace(context.Background(), []lsp.Document{document});
		err != nil {
		t.Fatal(err)
	}
	document.Version = 2
	document.Text = []byte(changed)
	result, err := backend.AnalyzeWorkspace(context.Background(), []lsp.Document{document})
	if err != nil {
		t.Fatal(err)
	}
	if len(result) != 1 || result[0].Err != nil {
		t.Fatalf("changed external-test analysis = %#v", result)
	}
	if diagnostics := result[0].Analysis.Diagnostics;
		len(diagnostics) != 1 || diagnostics[0].Code != "self-assignment" {
		t.Fatalf("changed external-test diagnostics = %#v", diagnostics)
	}
	document.Version = 3
	document.Text = []byte(changedAgain)
	result, err = backend.AnalyzeWorkspace(context.Background(), []lsp.Document{document})
	if err != nil {
		t.Fatal(err)
	}
	if len(result) != 1 || result[0].Err != nil {
		t.Fatalf("latest external-test analysis = %#v", result)
	}
	if diagnostics := result[0].Analysis.Diagnostics;
		len(diagnostics) != 1 || diagnostics[0].Code != "self-assignment" {
		t.Fatalf("latest external-test diagnostics = %#v", diagnostics)
	}
	statistics := backend.packageSession.Statistics()
	if statistics.FullLoads != 1 || statistics.IncrementalLoads != 2 {
		t.Fatalf(
			"typed package session statistics = %#v, want external-test recheck",
			statistics,
		)
	}
}

func TestLSPWorkspaceFallsBackWhenInternalTestBuildConstraintChanges(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeChangedCLIFile(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/editor\n\ngo 1.26.0\n",
	)
	writeChangedCLIFile(
		t,
		filepath.Join(root, ".glippy.toml"),
		"version = 1\n[lint]\npresets = []\n[lint.rules]\nself-assignment = \"warn\"\n",
	)
	writeChangedCLIFile(
		t,
		filepath.Join(root, "source.go"),
		"package sample\n\nfunc value() int { return 1 }\n",
	)
	path := filepath.Join(root, "source_test.go")
	original := "package sample\n\nfunc TestValue() { _ = value() }\n"
	changed := "//go:build !glippy_never\n\npackage sample\n\nfunc TestValue() { _ = value() }\n"
	writeChangedCLIFile(t, path, original)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	backend := &lspBackend{registry: registry}
	document := lsp.Document{
		URI: "file://" + filepath.ToSlash(path),
		Path: path,
		Version: 1,
		Text: []byte(original),
	}
	if _, err := backend.AnalyzeWorkspace(context.Background(), []lsp.Document{document});
		err != nil {
		t.Fatal(err)
	}
	document.Version = 2
	document.Text = []byte(changed)
	result, err := backend.AnalyzeWorkspace(context.Background(), []lsp.Document{document})
	if err != nil {
		t.Fatal(err)
	}
	if len(result) != 1 || result[0].Err != nil {
		t.Fatalf("changed internal-test analysis = %#v", result)
	}
	statistics := backend.packageSession.Statistics()
	if statistics.FullLoads != 2 || statistics.IncrementalLoads != 0 {
		t.Fatalf(
			"typed package session statistics = %#v, want test-selection fallback",
			statistics,
		)
	}
}

func TestLSPWorkspaceRetypechecksChangedLocalDependencyWithoutFullReload(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeChangedCLIFile(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/editor\n\ngo 1.26.0\n",
	)
	writeChangedCLIFile(
		t,
		filepath.Join(root, ".glippy.toml"),
		"version = 1\n[lint]\npresets = []\n[lint.rules]\nself-assignment = \"warn\"\n",
	)
	dependencyPath := filepath.Join(root, "dependency", "dependency.go")
	consumerPath := filepath.Join(root, "consumer", "consumer.go")
	if err := os.MkdirAll(filepath.Dir(dependencyPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(consumerPath), 0o755); err != nil {
		t.Fatal(err)
	}
	writeChangedCLIFile(
		t,
		dependencyPath,
		"package dependency\n\nfunc Value() int { return 1 }\n",
	)
	original := "package consumer\n\nimport \"example.com/editor/dependency\"\n\nfunc run() {\n\tvalue := dependency.Value()\n\t_ = value\n}\n"
	changed := "package consumer\n\nimport \"example.com/editor/dependency\"\n\nfunc run() {\n\tvalue := dependency.Value()\n\tvar _ string = value\n\tvalue = value\n}\n"
	writeChangedCLIFile(t, consumerPath, original)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	backend := &lspBackend{registry: registry}
	document := lsp.Document{
		URI: "file://" + filepath.ToSlash(consumerPath),
		Path: consumerPath,
		Version: 1,
		Text: []byte(original),
	}
	if _, err := backend.AnalyzeWorkspace(context.Background(), []lsp.Document{document});
		err != nil {
		t.Fatal(err)
	}
	writeChangedCLIFile(
		t,
		dependencyPath,
		"package dependency\n\nfunc Value() string { return \"value\" }\n",
	)
	document.Version = 2
	document.Text = []byte(changed)
	result, err := backend.AnalyzeWorkspace(context.Background(), []lsp.Document{document})
	if err != nil {
		t.Fatal(err)
	}
	if len(result) != 1 || result[0].Err != nil {
		t.Fatalf("changed workspace analysis = %#v", result)
	}
	if diagnostics := result[0].Analysis.Diagnostics;
		len(diagnostics) != 1 || diagnostics[0].Code != "self-assignment" {
		t.Fatalf("changed workspace diagnostics = %#v", diagnostics)
	}
	statistics := backend.packageSession.Statistics()
	if statistics.FullLoads != 1 || statistics.IncrementalLoads != 1 {
		t.Fatalf(
			"typed package session statistics = %#v, want dependency recheck",
			statistics,
		)
	}
	clean := &lspBackend{registry: registry}
	cleanResult, err := clean.AnalyzeWorkspace(context.Background(), []lsp.Document{document})
	if err != nil {
		t.Fatal(err)
	}
	if len(cleanResult) != 1 || cleanResult[0].Err != nil {
		t.Fatalf("clean workspace analysis = %#v", cleanResult)
	}
	cleanDiagnostics := cleanResult[0].Analysis.Diagnostics
	incrementalDiagnostics := result[0].Analysis.Diagnostics
	if len(cleanDiagnostics) != len(incrementalDiagnostics) ||
		cleanDiagnostics[0].Code != incrementalDiagnostics[0].Code ||
		cleanDiagnostics[0].Range != incrementalDiagnostics[0].Range ||
		cleanDiagnostics[0].Message != incrementalDiagnostics[0].Message {
		t.Fatalf(
			"incremental diagnostics = %#v, clean diagnostics = %#v",
			incrementalDiagnostics,
			cleanDiagnostics,
		)
	}
}

func TestLSPWorkspaceDiscoversNewImportInChangedLocalDependency(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeChangedCLIFile(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/editor\n\ngo 1.26.0\n",
	)
	writeChangedCLIFile(
		t,
		filepath.Join(root, ".glippy.toml"),
		"version = 1\n[lint]\npresets = []\n[lint.rules]\nself-assignment = \"warn\"\n",
	)
	dependencyPath := filepath.Join(root, "dependency", "dependency.go")
	consumerPath := filepath.Join(root, "consumer", "consumer.go")
	if err := os.MkdirAll(filepath.Dir(dependencyPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(consumerPath), 0o755); err != nil {
		t.Fatal(err)
	}
	writeChangedCLIFile(
		t,
		dependencyPath,
		"package dependency\n\nfunc Value() int { return 1 }\n",
	)
	original := "package consumer\n\nimport \"example.com/editor/dependency\"\n\nfunc run() {\n\tvalue := dependency.Value()\n\tvar _ int = value\n}\n"
	changed := "package consumer\n\nimport \"example.com/editor/dependency\"\n\nfunc run() {\n\tvalue := dependency.Value()\n\tvar _ string = value\n\tvalue = value\n}\n"
	writeChangedCLIFile(t, consumerPath, original)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	backend := &lspBackend{registry: registry}
	document := lsp.Document{
		URI: "file://" + filepath.ToSlash(consumerPath),
		Path: consumerPath,
		Version: 1,
		Text: []byte(original),
	}
	if _, err := backend.AnalyzeWorkspace(context.Background(), []lsp.Document{document});
		err != nil {
		t.Fatal(err)
	}
	writeChangedCLIFile(
		t,
		dependencyPath,
		"package dependency\n\nimport \"strings\"\n\nfunc Value() string { return strings.TrimSpace(\" value \") }\n",
	)
	document.Version = 2
	document.Text = []byte(changed)
	result, err := backend.AnalyzeWorkspace(context.Background(), []lsp.Document{document})
	if err != nil {
		t.Fatal(err)
	}
	if len(result) != 1 || result[0].Err != nil {
		t.Fatalf("changed workspace analysis = %#v", result)
	}
	if diagnostics := result[0].Analysis.Diagnostics;
		len(diagnostics) != 1 || diagnostics[0].Code != "self-assignment" {
		t.Fatalf("changed workspace diagnostics = %#v", diagnostics)
	}
	statistics := backend.packageSession.Statistics()
	if statistics.FullLoads != 1 ||
		statistics.IncrementalLoads != 1 ||
		statistics.ImportLoads != 1 {
		t.Fatalf(
			"typed package session statistics = %#v, want dependency import discovery",
			statistics,
		)
	}
}

func TestLSPWorkspaceAdmitsRetainedImportInChangedLocalDependency(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeChangedCLIFile(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/editor\n\ngo 1.26.0\n",
	)
	writeChangedCLIFile(
		t,
		filepath.Join(root, ".glippy.toml"),
		"version = 1\n[lint]\npresets = []\n[lint.rules]\nself-assignment = \"warn\"\n",
	)
	leafPath := filepath.Join(root, "leaf", "leaf.go")
	leftPath := filepath.Join(root, "left", "left.go")
	dependencyPath := filepath.Join(root, "dependency", "dependency.go")
	consumerPath := filepath.Join(root, "consumer", "consumer.go")
	for _, path := range []string{leafPath, leftPath, dependencyPath, consumerPath} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeChangedCLIFile(t, leafPath, "package leaf\n\ntype Value struct{}\n")
	writeChangedCLIFile(
		t,
		leftPath,
		"package left\n\nimport \"example.com/editor/leaf\"\n\nfunc Value() leaf.Value { return leaf.Value{} }\n",
	)
	writeChangedCLIFile(t, dependencyPath, "package dependency\n\nfunc Use(value any) {}\n")
	original := `package consumer

import (
	"example.com/editor/dependency"
	"example.com/editor/left"
)

func run() {
	value := left.Value()
	dependency.Use(value)
}
`
	changed := strings.Replace(
		original,
		"\tdependency.Use(value)",
		"\tdependency.Use(value)\n\tvalue = value",
		1,
	)
	writeChangedCLIFile(t, consumerPath, original)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	backend := &lspBackend{registry: registry}
	document := lsp.Document{
		URI: "file://" + filepath.ToSlash(consumerPath),
		Path: consumerPath,
		Version: 1,
		Text: []byte(original),
	}
	if _, err := backend.AnalyzeWorkspace(context.Background(), []lsp.Document{document});
		err != nil {
		t.Fatal(err)
	}
	writeChangedCLIFile(
		t,
		dependencyPath,
		"package dependency\n\nimport \"example.com/editor/leaf\"\n\nfunc Use(value leaf.Value) {}\n",
	)
	document.Version = 2
	document.Text = []byte(changed)
	result, err := backend.AnalyzeWorkspace(context.Background(), []lsp.Document{document})
	if err != nil {
		t.Fatal(err)
	}
	if len(result) != 1 || result[0].Err != nil {
		t.Fatalf("changed workspace analysis = %#v", result)
	}
	if diagnostics := result[0].Analysis.Diagnostics;
		len(diagnostics) != 1 || diagnostics[0].Code != "self-assignment" {
		t.Fatalf("changed workspace diagnostics = %#v", diagnostics)
	}
	statistics := backend.packageSession.Statistics()
	if statistics.FullLoads != 1 ||
		statistics.IncrementalLoads != 1 ||
		statistics.ImportLoads != 0 {
		t.Fatalf(
			"typed package session statistics = %#v, want retained dependency import",
			statistics,
		)
	}
}

func TestLSPWorkspacePreservesRetainedTypesAcrossDiscoveredDependencyImport(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeChangedCLIFile(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/editor\n\ngo 1.26.0\n",
	)
	writeChangedCLIFile(
		t,
		filepath.Join(root, ".glippy.toml"),
		"version = 1\n[lint]\npresets = []\n[lint.rules]\nself-assignment = \"warn\"\n",
	)
	leafPath := filepath.Join(root, "leaf", "leaf.go")
	leftPath := filepath.Join(root, "left", "left.go")
	helperPath := filepath.Join(root, "helper", "helper.go")
	dependencyPath := filepath.Join(root, "dependency", "dependency.go")
	consumerPath := filepath.Join(root, "consumer", "consumer.go")
	for _, path := range
		[]string{leafPath, leftPath, helperPath, dependencyPath, consumerPath} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeChangedCLIFile(t, leafPath, "package leaf\n\ntype Value struct{}\n")
	writeChangedCLIFile(
		t,
		leftPath,
		"package left\n\nimport \"example.com/editor/leaf\"\n\nfunc Value() leaf.Value { return leaf.Value{} }\n",
	)
	writeChangedCLIFile(
		t,
		helperPath,
		"package helper\n\nimport \"example.com/editor/leaf\"\n\nfunc Use(value leaf.Value) {}\n",
	)
	writeChangedCLIFile(
		t,
		dependencyPath,
		"package dependency\n\nimport \"example.com/editor/left\"\n\nfunc Run() { _ = left.Value() }\n",
	)
	original := `package consumer

import "example.com/editor/dependency"

func run() {
	dependency.Run()
}
`
	changed := strings.Replace(
		original,
		"\tdependency.Run()",
		"\tdependency.Run()\n\tvalue := 1\n\tvalue = value",
		1,
	)
	writeChangedCLIFile(t, consumerPath, original)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	backend := &lspBackend{registry: registry}
	document := lsp.Document{
		URI: "file://" + filepath.ToSlash(consumerPath),
		Path: consumerPath,
		Version: 1,
		Text: []byte(original),
	}
	if _, err := backend.AnalyzeWorkspace(context.Background(), []lsp.Document{document});
		err != nil {
		t.Fatal(err)
	}
	writeChangedCLIFile(
		t,
		dependencyPath,
		"package dependency\n\nimport (\n\t\"example.com/editor/helper\"\n\t\"example.com/editor/left\"\n)\n\nfunc Run() { helper.Use(left.Value()) }\n",
	)
	document.Version = 2
	document.Text = []byte(changed)
	result, err := backend.AnalyzeWorkspace(context.Background(), []lsp.Document{document})
	if err != nil {
		t.Fatal(err)
	}
	if len(result) != 1 || result[0].Err != nil {
		t.Fatalf("changed workspace analysis = %#v", result)
	}
	if diagnostics := result[0].Analysis.Diagnostics;
		len(diagnostics) != 1 || diagnostics[0].Code != "self-assignment" {
		t.Fatalf("changed workspace diagnostics = %#v", diagnostics)
	}
	statistics := backend.packageSession.Statistics()
	if statistics.FullLoads != 1 ||
		statistics.IncrementalLoads != 1 ||
		statistics.ImportLoads != 1 {
		t.Fatalf(
			"typed package session statistics = %#v, want reconciled dependency types",
			statistics,
		)
	}
}

func TestLSPWorkspaceRefreshesEffectsFromNewLocalDependencyImport(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeChangedCLIFile(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/editor\n\ngo 1.26.0\n",
	)
	writeChangedCLIFile(
		t,
		filepath.Join(root, ".glippy.toml"),
		"version = 1\n[lint]\npresets = []\n[lint.rules]\nresource-not-closed = \"warn\"\n",
	)
	finalizerPath := filepath.Join(root, "finalizer", "finalizer.go")
	helperPath := filepath.Join(root, "helper", "helper.go")
	dependencyPath := filepath.Join(root, "dependency", "dependency.go")
	consumerPath := filepath.Join(root, "consumer", "consumer.go")
	for _, directory := range
		[]string{
			filepath.Dir(finalizerPath),
			filepath.Dir(helperPath),
			filepath.Dir(dependencyPath),
			filepath.Dir(consumerPath),
		} {
		if err := os.MkdirAll(directory, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeChangedCLIFile(
		t,
		finalizerPath,
		"package finalizer\n\nimport \"os\"\n\nfunc Finalize(file *os.File) { _ = file.Close() }\n",
	)
	writeChangedCLIFile(
		t,
		helperPath,
		"package helper\n\nimport (\n\t\"os\"\n\n\t\"example.com/editor/finalizer\"\n)\n\nfunc Finalize(file *os.File) { finalizer.Finalize(file) }\n",
	)
	writeChangedCLIFile(
		t,
		dependencyPath,
		"package dependency\n\nimport \"os\"\n\nfunc Finalize(file *os.File) { _ = file.Close() }\n",
	)
	original := `package consumer

import (
	"os"

	"example.com/editor/dependency"
)

func run() error {
	file, err := os.Open("input")
	if err != nil { return err }
	dependency.Finalize(file)
	return nil
}
`
	changed := strings.Replace(original, "func run()", "// refreshed\nfunc run()", 1)
	reused := strings.Replace(original, "func run()", "// reused\nfunc run()", 1)
	writeChangedCLIFile(t, consumerPath, original)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	backend := &lspBackend{registry: registry}
	document := lsp.Document{
		URI: "file://" + filepath.ToSlash(consumerPath),
		Path: consumerPath,
		Version: 1,
		Text: []byte(original),
	}
	initial, err := backend.AnalyzeWorkspace(context.Background(), []lsp.Document{document})
	if err != nil {
		t.Fatal(err)
	}
	if len(initial) != 1 || initial[0].Err != nil || len(initial[0].Analysis.Diagnostics) != 0 {
		t.Fatalf("initial workspace analysis = %#v", initial)
	}
	writeChangedCLIFile(
		t,
		dependencyPath,
		"package dependency\n\nimport (\n\t\"os\"\n\n\t\"example.com/editor/helper\"\n)\n\nfunc Finalize(file *os.File) { helper.Finalize(file) }\n",
	)
	document.Version = 2
	document.Text = []byte(changed)
	result, err := backend.AnalyzeWorkspace(context.Background(), []lsp.Document{document})
	if err != nil {
		t.Fatal(err)
	}
	if len(result) != 1 || result[0].Err != nil || len(result[0].Analysis.Diagnostics) != 0 {
		t.Fatalf("changed workspace analysis = %#v", result)
	}
	document.Version = 3
	document.Text = []byte(reused)
	result, err = backend.AnalyzeWorkspace(context.Background(), []lsp.Document{document})
	if err != nil {
		t.Fatal(err)
	}
	if len(result) != 1 || result[0].Err != nil || len(result[0].Analysis.Diagnostics) != 0 {
		t.Fatalf("reused workspace analysis = %#v", result)
	}
	writeChangedCLIFile(
		t,
		finalizerPath,
		"package finalizer\n\nimport \"os\"\n\nfunc Finalize(file *os.File) { _ = file.Name() }\n",
	)
	document.Version = 4
	document.Text = []byte(changed)
	result, err = backend.AnalyzeWorkspace(context.Background(), []lsp.Document{document})
	if err != nil {
		t.Fatal(err)
	}
	if len(result) != 1 || result[0].Err != nil {
		t.Fatalf("new dependency changed workspace analysis = %#v", result)
	}
	if diagnostics := result[0].Analysis.Diagnostics;
		len(diagnostics) != 1 || diagnostics[0].Code != "resource-not-closed" {
		t.Fatalf("new dependency changed workspace diagnostics = %#v", diagnostics)
	}
	statistics := backend.packageSession.Statistics()
	if statistics.FullLoads != 1 ||
		statistics.IncrementalLoads != 3 ||
		statistics.ImportLoads != 1 {
		t.Fatalf(
			"typed package session statistics = %#v, want retained local import effects",
			statistics,
		)
	}
}

func TestLSPWorkspaceRefreshesEffectsFromChangedLocalDependency(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeChangedCLIFile(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/editor\n\ngo 1.26.0\n",
	)
	writeChangedCLIFile(
		t,
		filepath.Join(root, ".glippy.toml"),
		"version = 1\n[lint]\npresets = []\n[lint.rules]\nresource-not-closed = \"warn\"\n",
	)
	dependencyPath := filepath.Join(root, "helper", "helper.go")
	consumerPath := filepath.Join(root, "consumer", "consumer.go")
	if err := os.MkdirAll(filepath.Dir(dependencyPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(consumerPath), 0o755); err != nil {
		t.Fatal(err)
	}
	writeChangedCLIFile(
		t,
		dependencyPath,
		"package helper\n\nimport \"os\"\n\nfunc Finalize(file *os.File) { _ = file.Close() }\n",
	)
	original := `package consumer

import (
	"os"

	"example.com/editor/helper"
)

func run() error {
	file, err := os.Open("input")
	if err != nil { return err }
	helper.Finalize(file)
	return nil
}
`
	changed := strings.Replace(original, "func run()", "// refreshed\nfunc run()", 1)
	writeChangedCLIFile(t, consumerPath, original)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	backend := &lspBackend{registry: registry}
	document := lsp.Document{
		URI: "file://" + filepath.ToSlash(consumerPath),
		Path: consumerPath,
		Version: 1,
		Text: []byte(original),
	}
	initial, err := backend.AnalyzeWorkspace(context.Background(), []lsp.Document{document})
	if err != nil {
		t.Fatal(err)
	}
	if len(initial) != 1 || initial[0].Err != nil || len(initial[0].Analysis.Diagnostics) != 0 {
		t.Fatalf("initial workspace analysis = %#v", initial)
	}
	writeChangedCLIFile(
		t,
		dependencyPath,
		"package helper\n\nimport \"os\"\n\nfunc Finalize(file *os.File) { _ = file.Name() }\n",
	)
	document.Version = 2
	document.Text = []byte(changed)
	result, err := backend.AnalyzeWorkspace(context.Background(), []lsp.Document{document})
	if err != nil {
		t.Fatal(err)
	}
	if len(result) != 1 || result[0].Err != nil {
		t.Fatalf("changed workspace analysis = %#v", result)
	}
	if diagnostics := result[0].Analysis.Diagnostics;
		len(diagnostics) != 1 || diagnostics[0].Code != "resource-not-closed" {
		t.Fatalf("changed workspace diagnostics = %#v", diagnostics)
	}
	statistics := backend.packageSession.Statistics()
	if statistics.FullLoads != 1 || statistics.IncrementalLoads != 1 {
		t.Fatalf("typed package session statistics = %#v, want effect refresh", statistics)
	}
	clean := &lspBackend{registry: registry}
	cleanResult, err := clean.AnalyzeWorkspace(context.Background(), []lsp.Document{document})
	if err != nil {
		t.Fatal(err)
	}
	if len(cleanResult) != 1 || cleanResult[0].Err != nil {
		t.Fatalf("clean workspace analysis = %#v", cleanResult)
	}
	cleanDiagnostics := cleanResult[0].Analysis.Diagnostics
	incrementalDiagnostics := result[0].Analysis.Diagnostics
	if len(cleanDiagnostics) != len(incrementalDiagnostics) ||
		cleanDiagnostics[0].Code != incrementalDiagnostics[0].Code ||
		cleanDiagnostics[0].Range != incrementalDiagnostics[0].Range ||
		cleanDiagnostics[0].Message != incrementalDiagnostics[0].Message {
		t.Fatalf(
			"incremental diagnostics = %#v, clean diagnostics = %#v",
			incrementalDiagnostics,
			cleanDiagnostics,
		)
	}
}

func TestLSPWorkspaceFallsBackWhenIgnoredDependencySelectionChanges(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeChangedCLIFile(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/editor\n\ngo 1.26.0\n",
	)
	writeChangedCLIFile(
		t,
		filepath.Join(root, ".glippy.toml"),
		"version = 1\n[lint]\npresets = []\n[lint.rules]\nself-assignment = \"warn\"\n",
	)
	dependencyDirectory := filepath.Join(root, "dependency")
	if err := os.MkdirAll(dependencyDirectory, 0o755); err != nil {
		t.Fatal(err)
	}
	writeChangedCLIFile(
		t,
		filepath.Join(dependencyDirectory, "dependency.go"),
		"package dependency\n\nfunc Value() int { return 1 }\n",
	)
	ignoredPath := filepath.Join(dependencyDirectory, "ignored.go")
	writeChangedCLIFile(
		t,
		ignoredPath,
		"//go:build glippy_never\n\npackage dependency\n\nfunc Extra() int { return 2 }\n",
	)
	path := filepath.Join(root, "source.go")
	original := "package editor\n\nimport \"example.com/editor/dependency\"\n\nfunc run() {\n\tvalue := dependency.Value()\n\t_ = value\n}\n"
	changed := "package editor\n\nimport \"example.com/editor/dependency\"\n\nfunc run() {\n\tvalue := dependency.Value()\n\tvalue = value\n}\n"
	writeChangedCLIFile(t, path, original)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	backend := &lspBackend{registry: registry}
	document := lsp.Document{
		URI: "file://" + filepath.ToSlash(path),
		Path: path,
		Version: 1,
		Text: []byte(original),
	}
	if _, err := backend.AnalyzeWorkspace(context.Background(), []lsp.Document{document});
		err != nil {
		t.Fatal(err)
	}
	writeChangedCLIFile(
		t,
		ignoredPath,
		"//go:build !glippy_never\n\npackage dependency\n\nfunc Extra() int { return 2 }\n",
	)
	document.Version = 2
	document.Text = []byte(changed)
	result, err := backend.AnalyzeWorkspace(context.Background(), []lsp.Document{document})
	if err != nil {
		t.Fatal(err)
	}
	if len(result) != 1 || result[0].Err != nil {
		t.Fatalf("changed workspace analysis = %#v", result)
	}
	if diagnostics := result[0].Analysis.Diagnostics;
		len(diagnostics) != 1 || diagnostics[0].Code != "self-assignment" {
		t.Fatalf("changed workspace diagnostics = %#v", diagnostics)
	}
	statistics := backend.packageSession.Statistics()
	if statistics.FullLoads != 2 || statistics.IncrementalLoads != 0 {
		t.Fatalf(
			"typed package session statistics = %#v, want ignored-dependency fallback",
			statistics,
		)
	}
}

func TestLSPWorkspaceRetypechecksChangedLocalReplacementWithoutFullReload(t *testing.T) {
	t.Parallel()

	parent := t.TempDir()
	root := filepath.Join(parent, "editor")
	dependencyRoot := filepath.Join(parent, "dependency")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dependencyRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	writeChangedCLIFile(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/editor\n\ngo 1.26.0\n\nrequire example.com/dependency v0.0.0\n\nreplace example.com/dependency => ../dependency\n",
	)
	writeChangedCLIFile(
		t,
		filepath.Join(root, ".glippy.toml"),
		"version = 1\n[lint]\npresets = []\n[lint.rules]\nself-assignment = \"warn\"\n",
	)
	dependencyPath := filepath.Join(dependencyRoot, "dependency.go")
	writeChangedCLIFile(
		t,
		filepath.Join(dependencyRoot, "go.mod"),
		"module example.com/dependency\n\ngo 1.26.0\n",
	)
	writeChangedCLIFile(
		t,
		dependencyPath,
		"package dependency\n\nfunc Value() int { return 1 }\n",
	)
	path := filepath.Join(root, "source.go")
	original := "package editor\n\nimport \"example.com/dependency\"\n\nfunc run() {\n\tvalue := dependency.Value()\n\t_ = value\n}\n"
	changed := "package editor\n\nimport \"example.com/dependency\"\n\nfunc run() {\n\tvalue := dependency.Value()\n\tvar _ string = value\n\tvalue = value\n}\n"
	writeChangedCLIFile(t, path, original)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	backend := &lspBackend{registry: registry}
	document := lsp.Document{
		URI: "file://" + filepath.ToSlash(path),
		Path: path,
		Version: 1,
		Text: []byte(original),
	}
	if _, err := backend.AnalyzeWorkspace(context.Background(), []lsp.Document{document});
		err != nil {
		t.Fatal(err)
	}
	writeChangedCLIFile(
		t,
		dependencyPath,
		"package dependency\n\nfunc Value() string { return \"value\" }\n",
	)
	document.Version = 2
	document.Text = []byte(changed)
	result, err := backend.AnalyzeWorkspace(context.Background(), []lsp.Document{document})
	if err != nil {
		t.Fatal(err)
	}
	if len(result) != 1 || result[0].Err != nil {
		t.Fatalf("changed workspace analysis = %#v", result)
	}
	if diagnostics := result[0].Analysis.Diagnostics;
		len(diagnostics) != 1 || diagnostics[0].Code != "self-assignment" {
		t.Fatalf("changed workspace diagnostics = %#v", diagnostics)
	}
	statistics := backend.packageSession.Statistics()
	if statistics.FullLoads != 1 || statistics.IncrementalLoads != 1 {
		t.Fatalf(
			"typed package session statistics = %#v, want local replacement recheck",
			statistics,
		)
	}
	writeChangedCLIFile(
		t,
		filepath.Join(dependencyRoot, "go.mod"),
		"module example.com/dependency\n\ngo 1.26.0\n\n// refreshed\n",
	)
	document.Version = 3
	document.Text = []byte(original)
	result, err = backend.AnalyzeWorkspace(context.Background(), []lsp.Document{document})
	if err != nil {
		t.Fatal(err)
	}
	if len(result) != 1 || result[0].Err != nil {
		t.Fatalf("module-changed workspace analysis = %#v", result)
	}
	statistics = backend.packageSession.Statistics()
	if statistics.FullLoads != 2 || statistics.IncrementalLoads != 1 {
		t.Fatalf(
			"typed package session statistics = %#v, want external module fallback",
			statistics,
		)
	}
	writeChangedCLIFile(
		t,
		filepath.Join(dependencyRoot, "go.sum"),
		"example.com/transitive v0.0.0 h1:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=\n",
	)
	document.Version = 4
	document.Text = []byte(changed)
	result, err = backend.AnalyzeWorkspace(context.Background(), []lsp.Document{document})
	if err != nil {
		t.Fatal(err)
	}
	if len(result) != 1 || result[0].Err != nil {
		t.Fatalf("sum-changed workspace analysis = %#v", result)
	}
	statistics = backend.packageSession.Statistics()
	if statistics.FullLoads != 3 || statistics.IncrementalLoads != 1 {
		t.Fatalf(
			"typed package session statistics = %#v, want external sum fallback",
			statistics,
		)
	}
	writeChangedCLIFile(
		t,
		filepath.Join(dependencyRoot, "added.go"),
		"package dependency\n\nfunc Added() {}\n",
	)
	result, err = backend.AnalyzeWorkspace(context.Background(), []lsp.Document{document})
	if err != nil || len(result) != 1 || result[0].Err != nil {
		t.Fatalf("added replacement file analysis = %#v, error = %v", result, err)
	}
	afterAdded := backend.packageSession.Statistics()
	if afterAdded.FullLoads + afterAdded.IncrementalLoads <=
		statistics.FullLoads + statistics.IncrementalLoads {
		t.Fatalf(
			"typed package session statistics = %#v, want unchanged-document recheck after replacement membership changed",
			afterAdded,
		)
	}
	writeChangedCLIFile(
		t,
		filepath.Join(dependencyRoot, "go.mod"),
		"module example.com/dependency\n\ngo 1.26.0\n\n// changed without an editor edit\n",
	)
	result, err = backend.AnalyzeWorkspace(context.Background(), []lsp.Document{document})
	if err != nil || len(result) != 1 || result[0].Err != nil {
		t.Fatalf("replacement control-file analysis = %#v, error = %v", result, err)
	}
	afterControl := backend.packageSession.Statistics()
	if afterControl.FullLoads + afterControl.IncrementalLoads <=
		afterAdded.FullLoads + afterAdded.IncrementalLoads {
		t.Fatalf(
			"typed package session statistics = %#v, want unchanged-document recheck after replacement control file changed",
			afterControl,
		)
	}
}

func TestLSPWorkspaceRetypechecksChangedWorkspaceModuleWithoutFullReload(t *testing.T) {
	t.Parallel()

	workspace := t.TempDir()
	root := filepath.Join(workspace, "editor")
	dependencyRoot := filepath.Join(workspace, "dependency")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dependencyRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	writeChangedCLIFile(
		t,
		filepath.Join(workspace, "go.work"),
		"go 1.26.0\n\nuse (\n\t./editor\n\t./dependency\n)\n",
	)
	writeChangedCLIFile(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/editor\n\ngo 1.26.0\n\nrequire example.com/dependency v0.0.0\n",
	)
	writeChangedCLIFile(
		t,
		filepath.Join(root, ".glippy.toml"),
		"version = 1\n[lint]\npresets = []\n[lint.rules]\nself-assignment = \"warn\"\n",
	)
	writeChangedCLIFile(
		t,
		filepath.Join(dependencyRoot, "go.mod"),
		"module example.com/dependency\n\ngo 1.26.0\n",
	)
	dependencyPath := filepath.Join(dependencyRoot, "dependency.go")
	writeChangedCLIFile(
		t,
		dependencyPath,
		"package dependency\n\nfunc Value() int { return 1 }\n",
	)
	path := filepath.Join(root, "source.go")
	original := "package editor\n\nimport \"example.com/dependency\"\n\nfunc run() {\n\tvalue := dependency.Value()\n\t_ = value\n}\n"
	changed := "package editor\n\nimport \"example.com/dependency\"\n\nfunc run() {\n\tvalue := dependency.Value()\n\tvar _ string = value\n\tvalue = value\n}\n"
	writeChangedCLIFile(t, path, original)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	backend := &lspBackend{registry: registry}
	document := lsp.Document{
		URI: "file://" + filepath.ToSlash(path),
		Path: path,
		Version: 1,
		Text: []byte(original),
	}
	if _, err := backend.AnalyzeWorkspace(context.Background(), []lsp.Document{document});
		err != nil {
		t.Fatal(err)
	}
	writeChangedCLIFile(
		t,
		dependencyPath,
		"package dependency\n\nfunc Value() string { return \"value\" }\n",
	)
	document.Version = 2
	document.Text = []byte(changed)
	result, err := backend.AnalyzeWorkspace(context.Background(), []lsp.Document{document})
	if err != nil {
		t.Fatal(err)
	}
	if len(result) != 1 || result[0].Err != nil {
		t.Fatalf("changed workspace analysis = %#v", result)
	}
	if diagnostics := result[0].Analysis.Diagnostics;
		len(diagnostics) != 1 || diagnostics[0].Code != "self-assignment" {
		t.Fatalf("changed workspace diagnostics = %#v", diagnostics)
	}
	statistics := backend.packageSession.Statistics()
	if statistics.FullLoads != 1 || statistics.IncrementalLoads != 1 {
		t.Fatalf(
			"typed package session statistics = %#v, want workspace-module recheck",
			statistics,
		)
	}
}

func TestLSPWorkspaceInvalidatesParentActiveWorkspaceFile(t *testing.T) {
	t.Parallel()

	workspace := t.TempDir()
	root := filepath.Join(workspace, "editor")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	workspacePath := filepath.Join(workspace, "go.work")
	writeChangedCLIFile(t, workspacePath, "go 1.26.0\n\nuse ./editor\n")
	writeChangedCLIFile(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/editor\n\ngo 1.26.0\n",
	)
	writeChangedCLIFile(
		t,
		filepath.Join(root, ".glippy.toml"),
		"version = 1\n[lint]\npresets = []\n[lint.rules]\nnil-context = \"warn\"\n",
	)
	path := filepath.Join(root, "source.go")
	text := "package editor\n\nfunc run() {}\n"
	writeChangedCLIFile(t, path, text)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	runs := 0
	backend := &lspBackend{
		registry: registry,
		runPackageAnalysis: func(
			ctx context.Context,
			registry *rules.Registry,
			task lintPackageTask,
			overlay map[string][]byte,
		) (analysis.PackageResult, error) {
			runs++
			return runPackageAnalysisWithOverlay(ctx, registry, task, overlay)
		},
	}
	document := lsp.Document{
		URI: "file://" + filepath.ToSlash(path),
		Path: path,
		Version: 1,
		Text: []byte(text),
	}
	if _, err := backend.AnalyzeWorkspace(context.Background(), []lsp.Document{document});
		err != nil {
		t.Fatal(err)
	}
	writeChangedCLIFile(t, workspacePath, "go 1.26.0\n\nuse ./editor\n\n// changed\n")
	if _, err := backend.AnalyzeWorkspace(context.Background(), []lsp.Document{document});
		err != nil {
		t.Fatal(err)
	}
	if runs != 2 {
		t.Fatalf("package runs = %d, want parent active workspace invalidation", runs)
	}
}

func TestLSPWorkspaceRebuildsControlFlowFromIncrementalTypes(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeChangedCLIFile(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/editor\n\ngo 1.26.0\n",
	)
	writeChangedCLIFile(
		t,
		filepath.Join(root, ".glippy.toml"),
		"version = 1\n[lint]\npresets = []\n[lint.rules]\nunreachable-code = \"warn\"\n",
	)
	path := filepath.Join(root, "source.go")
	original := "package sample\n\nfunc stop() { panic(\"stop\") }\n\nfunc run() { stop() }\n"
	changed := "package sample\n\nfunc stop() { panic(\"stop\") }\n\nfunc run() {\n\tstop()\n\tprintln(\"unreachable\")\n}\n"
	writeChangedCLIFile(t, path, original)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	backend := &lspBackend{registry: registry}
	document := lsp.Document{
		URI: "file://" + filepath.ToSlash(path),
		Path: path,
		Version: 1,
		Text: []byte(original),
	}
	if _, err := backend.AnalyzeWorkspace(context.Background(), []lsp.Document{document});
		err != nil {
		t.Fatal(err)
	}
	document.Version = 2
	document.Text = []byte(changed)
	result, err := backend.AnalyzeWorkspace(context.Background(), []lsp.Document{document})
	if err != nil {
		t.Fatal(err)
	}
	if len(result) != 1 || result[0].Err != nil {
		t.Fatalf("changed workspace analysis = %#v", result)
	}
	if diagnostics := result[0].Analysis.Diagnostics;
		len(diagnostics) != 1 || diagnostics[0].Code != "unreachable-code" {
		t.Fatalf("changed workspace diagnostics = %#v", diagnostics)
	}
	statistics := backend.packageSession.Statistics()
	if statistics.FullLoads != 1 || statistics.IncrementalLoads != 1 {
		t.Fatalf(
			"typed package session statistics = %#v, want incremental CFG rebuild",
			statistics,
		)
	}
}

func TestLSPWorkspaceRebuildsSSAFromIncrementalTypes(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeChangedCLIFile(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/editor\n\ngo 1.26.0\n",
	)
	writeChangedCLIFile(
		t,
		filepath.Join(root, ".glippy.toml"),
		"version = 1\n[lint]\npresets = []\n[lint.rules]\nnilness = \"warn\"\n",
	)
	path := filepath.Join(root, "source.go")
	original := "package sample\n\nfunc run() {\n\tvar value *int\n\t_ = value\n}\n"
	changed := "package sample\n\nfunc run() {\n\tvar value *int\n\t_ = *value\n}\n"
	writeChangedCLIFile(t, path, original)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	backend := &lspBackend{registry: registry}
	document := lsp.Document{
		URI: "file://" + filepath.ToSlash(path),
		Path: path,
		Version: 1,
		Text: []byte(original),
	}
	if _, err := backend.AnalyzeWorkspace(context.Background(), []lsp.Document{document});
		err != nil {
		t.Fatal(err)
	}
	document.Version = 2
	document.Text = []byte(changed)
	result, err := backend.AnalyzeWorkspace(context.Background(), []lsp.Document{document})
	if err != nil {
		t.Fatal(err)
	}
	if len(result) != 1 || result[0].Err != nil {
		t.Fatalf("changed workspace analysis = %#v", result)
	}
	if diagnostics := result[0].Analysis.Diagnostics;
		len(diagnostics) != 1 || diagnostics[0].Code != "nilness" {
		t.Fatalf("changed workspace diagnostics = %#v", diagnostics)
	}
	statistics := backend.packageSession.Statistics()
	if statistics.FullLoads != 1 || statistics.IncrementalLoads != 1 {
		t.Fatalf(
			"typed package session statistics = %#v, want incremental SSA rebuild",
			statistics,
		)
	}
}

func TestLSPWorkspaceReusesUnaffectedPackageAcrossDocumentSnapshots(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeChangedCLIFile(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/editor\n\ngo 1.26.0\n",
	)
	leftPath := filepath.Join(root, "left", "left.go")
	rightPath := filepath.Join(root, "right", "right.go")
	if err := os.MkdirAll(filepath.Dir(leftPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(rightPath), 0o755); err != nil {
		t.Fatal(err)
	}
	left := "package left\n\nfunc Value() int { return 1 }\n"
	right := "package right\n\nfunc Value() int { return 1 }\n"
	writeChangedCLIFile(t, leftPath, left)
	writeChangedCLIFile(t, rightPath, right)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	runs := make(map[string]int)
	backend := &lspBackend{
		registry: registry,
		runPackageAnalysis: func(
			ctx context.Context,
			registry *rules.Registry,
			task lintPackageTask,
			overlay map[string][]byte,
		) (analysis.PackageResult, error) {
			if len(task.patterns) != 1 {
				t.Fatalf(
					"package patterns = %q, want one file pattern",
					task.patterns,
				)
			}
			runs[task.patterns[0]]++
			return runPackageAnalysisWithOverlay(ctx, registry, task, overlay)
		},
	}
	documents := []lsp.Document{
		{
			URI: "file://" + filepath.ToSlash(leftPath),
			Path: leftPath,
			Version: 1,
			Text: []byte(left),
		},
		{
			URI: "file://" + filepath.ToSlash(rightPath),
			Path: rightPath,
			Version: 1,
			Text: []byte(right),
		},
	}
	if _, err := backend.AnalyzeWorkspace(context.Background(), documents); err != nil {
		t.Fatal(err)
	}
	changedLeft := "package left\n\nfunc Value() int { return 2 }\n"
	documents[0].Version = 2
	documents[0].Text = []byte(changedLeft)
	results, err := backend.AnalyzeWorkspace(context.Background(), documents)
	if err != nil {
		t.Fatal(err)
	}
	leftPattern := "file=" + leftPath
	rightPattern := "file=" + rightPath
	if runs[leftPattern] != 2 || runs[rightPattern] != 1 {
		t.Fatalf(
			"package runs = %#v, want changed left twice and unaffected right once",
			runs,
		)
	}
	state, ok := results[1].Analysis.State.(*lspAnalysisState)
	if !ok || state == nil || !bytes.Equal(state.overlay[leftPath], []byte(changedLeft)) {
		t.Fatalf("reused analysis does not retain the current workspace overlay")
	}
}

func TestLSPWorkspaceOpeningUnrelatedPackageReusesKnownEntry(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeChangedCLIFile(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/editor\n\ngo 1.26.0\n",
	)
	leftPath := filepath.Join(root, "left", "left.go")
	rightPath := filepath.Join(root, "right", "right.go")
	if err := os.MkdirAll(filepath.Dir(leftPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(rightPath), 0o755); err != nil {
		t.Fatal(err)
	}
	left := "package left\n\nfunc Value() int { return 1 }\n"
	right := "package right\n\nfunc Value() int { return 2 }\n"
	writeChangedCLIFile(t, leftPath, left)
	writeChangedCLIFile(t, rightPath, right)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	runs := make(map[string]int)
	backend := &lspBackend{
		registry: registry,
		runPackageAnalysis: func(
			ctx context.Context,
			registry *rules.Registry,
			task lintPackageTask,
			overlay map[string][]byte,
		) (analysis.PackageResult, error) {
			runs[task.patterns[0]]++
			return runPackageAnalysisWithOverlay(ctx, registry, task, overlay)
		},
	}
	leftDocument := lsp.Document{
		URI: "file://" + filepath.ToSlash(leftPath),
		Path: leftPath,
		Version: 1,
		Text: []byte(left),
	}
	if _, err := backend.AnalyzeWorkspace(context.Background(), []lsp.Document{leftDocument});
		err != nil {
		t.Fatal(err)
	}
	rightDocument := lsp.Document{
		URI: "file://" + filepath.ToSlash(rightPath),
		Path: rightPath,
		Version: 1,
		Text: []byte(right),
	}
	if _, err := backend.AnalyzeWorkspace(
		context.Background(),
		[]lsp.Document{leftDocument, rightDocument},
	);
		err != nil {
		t.Fatal(err)
	}
	leftPattern := "file=" + leftPath
	rightPattern := "file=" + rightPath
	if runs[leftPattern] != 1 || runs[rightPattern] != 1 {
		t.Fatalf(
			"package runs = %#v, want known left reused and new right loaded once",
			runs,
		)
	}
}

func TestLSPWorkspaceOpeningDependencyInvalidatesKnownReverseDependant(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeChangedCLIFile(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/editor\n\ngo 1.26.0\n",
	)
	dependencyPath := filepath.Join(root, "dependency", "dependency.go")
	consumerPath := filepath.Join(root, "consumer", "consumer.go")
	if err := os.MkdirAll(filepath.Dir(dependencyPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(consumerPath), 0o755); err != nil {
		t.Fatal(err)
	}
	dependency := "package dependency\n\nfunc Value() int { return 1 }\n"
	consumer := "package consumer\n\nimport \"example.com/editor/dependency\"\n\nfunc Value() int { return dependency.Value() }\n"
	writeChangedCLIFile(t, dependencyPath, dependency)
	writeChangedCLIFile(t, consumerPath, consumer)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	runs := make(map[string]int)
	backend := &lspBackend{
		registry: registry,
		runPackageAnalysis: func(
			ctx context.Context,
			registry *rules.Registry,
			task lintPackageTask,
			overlay map[string][]byte,
		) (analysis.PackageResult, error) {
			runs[task.patterns[0]]++
			return runPackageAnalysisWithOverlay(ctx, registry, task, overlay)
		},
	}
	consumerDocument := lsp.Document{
		URI: "file://" + filepath.ToSlash(consumerPath),
		Path: consumerPath,
		Version: 1,
		Text: []byte(consumer),
	}
	if _, err := backend.AnalyzeWorkspace(
		context.Background(),
		[]lsp.Document{consumerDocument},
	);
		err != nil {
		t.Fatal(err)
	}
	dependencyDocument := lsp.Document{
		URI: "file://" + filepath.ToSlash(dependencyPath),
		Path: dependencyPath,
		Version: 1,
		Text: []byte(dependency),
	}
	if _, err := backend.AnalyzeWorkspace(
		context.Background(),
		[]lsp.Document{consumerDocument, dependencyDocument},
	);
		err != nil {
		t.Fatal(err)
	}
	consumerPattern := "file=" + consumerPath
	dependencyPattern := "file=" + dependencyPath
	if runs[consumerPattern] != 2 || runs[dependencyPattern] != 1 {
		t.Fatalf(
			"package runs = %#v, want new dependency to invalidate known consumer",
			runs,
		)
	}
}

func TestLSPWorkspaceMetadataDiscoveryScopesFailedNewPackage(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeChangedCLIFile(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/editor\n\ngo 1.26.0\n",
	)
	dependencyPath := filepath.Join(root, "dependency", "dependency.go")
	consumerPath := filepath.Join(root, "consumer", "consumer.go")
	unrelatedPath := filepath.Join(root, "unrelated", "unrelated.go")
	for _, path := range []string{dependencyPath, consumerPath, unrelatedPath} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	dependency := "package dependency\n\nfunc Value() int { return 1 }\n"
	consumer := "package consumer\n\nimport \"example.com/editor/dependency\"\n\nfunc Value() int { return dependency.Value() }\n"
	unrelated := "package unrelated\n\nfunc Value() int { return 2 }\n"
	writeChangedCLIFile(t, dependencyPath, dependency)
	writeChangedCLIFile(t, consumerPath, consumer)
	writeChangedCLIFile(t, unrelatedPath, unrelated)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	runs := make(map[string]int)
	discoveries := 0
	backend := &lspBackend{
		registry: registry,
		runPackageAnalysis: func(
			ctx context.Context,
			registry *rules.Registry,
			task lintPackageTask,
			overlay map[string][]byte,
		) (analysis.PackageResult, error) {
			pattern := task.patterns[0]
			runs[pattern]++
			if pattern == "file=" + dependencyPath {
				return analysis.PackageResult{}, errors.New(
					"typed load failed before graph identity",
				)
			}
			return runPackageAnalysisWithOverlay(ctx, registry, task, overlay)
		},
		runPackageGraphDiscovery: func(
			ctx context.Context,
			options analysis.PackageLoadOptions,
		) (analysis.PackageGraphResult, error) {
			discoveries++
			return analysis.DiscoverPackageGraph(ctx, options)
		},
	}
	consumerDocument := lsp.Document{
		URI: "file://" + filepath.ToSlash(consumerPath),
		Path: consumerPath,
		Version: 1,
		Text: []byte(consumer),
	}
	unrelatedDocument := lsp.Document{
		URI: "file://" + filepath.ToSlash(unrelatedPath),
		Path: unrelatedPath,
		Version: 1,
		Text: []byte(unrelated),
	}
	if _, err := backend.AnalyzeWorkspace(
		context.Background(),
		[]lsp.Document{consumerDocument, unrelatedDocument},
	);
		err != nil {
		t.Fatal(err)
	}
	dependencyDocument := lsp.Document{
		URI: "file://" + filepath.ToSlash(dependencyPath),
		Path: dependencyPath,
		Version: 1,
		Text: []byte(dependency),
	}
	results, err := backend.AnalyzeWorkspace(
		context.Background(),
		[]lsp.Document{consumerDocument, dependencyDocument, unrelatedDocument},
	)
	if err != nil {
		t.Fatal(err)
	}
	if results[1].Err == nil {
		t.Fatal("failed new package analysis did not retain its error")
	}
	if discoveries != 1 {
		t.Fatalf("metadata discoveries = %d, want 1", discoveries)
	}
	consumerPattern := "file=" + consumerPath
	dependencyPattern := "file=" + dependencyPath
	unrelatedPattern := "file=" + unrelatedPath
	if runs[consumerPattern] != 2 ||
		runs[dependencyPattern] != 1 ||
		runs[unrelatedPattern] != 1 {
		t.Fatalf(
			"package runs = %#v, want reverse dependant rerun and unrelated package reused",
			runs,
		)
	}
}

func TestLSPWorkspaceMetadataDiscoveryPreservesCancellation(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeChangedCLIFile(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/editor\n\ngo 1.26.0\n",
	)
	path := filepath.Join(root, "sample", "sample.go")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	input := "package sample\n\nfunc Value() int { return 1 }\n"
	writeChangedCLIFile(t, path, input)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	backend := &lspBackend{
		registry: registry,
		runPackageAnalysis: func(
			context.Context,
			*rules.Registry,
			lintPackageTask,
			map[string][]byte,
		) (analysis.PackageResult, error) {
			return analysis.PackageResult{}, errors.New(
				"typed load failed before graph identity",
			)
		},
		runPackageGraphDiscovery: func(
			context.Context,
			analysis.PackageLoadOptions,
		) (analysis.PackageGraphResult, error) {
			return analysis.PackageGraphResult{}, context.Canceled
		},
	}
	document := lsp.Document{
		URI: "file://" + filepath.ToSlash(path),
		Path: path,
		Version: 1,
		Text: []byte(input),
	}
	if _, err := backend.AnalyzeWorkspace(context.Background(), []lsp.Document{document});
		!errors.Is(err, context.Canceled) {
		t.Fatalf("AnalyzeWorkspace() error = %v, want context cancellation", err)
	}
}

func TestLSPWorkspaceMetadataDiscoveryFailureInvalidatesRoot(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeChangedCLIFile(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/editor\n\ngo 1.26.0\n",
	)
	knownPath := filepath.Join(root, "known", "known.go")
	newPath := filepath.Join(root, "newpkg", "new.go")
	for _, path := range []string{knownPath, newPath} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	known := "package known\n\nfunc Value() int { return 1 }\n"
	newSource := "package newpkg\n\nfunc Value() int { return 2 }\n"
	writeChangedCLIFile(t, knownPath, known)
	writeChangedCLIFile(t, newPath, newSource)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	runs := make(map[string]int)
	backend := &lspBackend{
		registry: registry,
		runPackageAnalysis: func(
			ctx context.Context,
			registry *rules.Registry,
			task lintPackageTask,
			overlay map[string][]byte,
		) (analysis.PackageResult, error) {
			pattern := task.patterns[0]
			runs[pattern]++
			if pattern == "file=" + newPath {
				return analysis.PackageResult{}, errors.New(
					"typed load failed before graph identity",
				)
			}
			return runPackageAnalysisWithOverlay(ctx, registry, task, overlay)
		},
		runPackageGraphDiscovery: func(
			context.Context,
			analysis.PackageLoadOptions,
		) (analysis.PackageGraphResult, error) {
			return analysis.PackageGraphResult{}, errors.New("metadata unavailable")
		},
	}
	knownDocument := lsp.Document{
		URI: "file://" + filepath.ToSlash(knownPath),
		Path: knownPath,
		Version: 1,
		Text: []byte(known),
	}
	if _, err := backend.AnalyzeWorkspace(context.Background(), []lsp.Document{knownDocument});
		err != nil {
		t.Fatal(err)
	}
	newDocument := lsp.Document{
		URI: "file://" + filepath.ToSlash(newPath),
		Path: newPath,
		Version: 1,
		Text: []byte(newSource),
	}
	results, err := backend.AnalyzeWorkspace(
		context.Background(),
		[]lsp.Document{knownDocument, newDocument},
	)
	if err != nil {
		t.Fatal(err)
	}
	if results[1].Err == nil {
		t.Fatal("failed new package analysis did not retain its error")
	}
	knownPattern := "file=" + knownPath
	newPattern := "file=" + newPath
	if runs[knownPattern] != 2 || runs[newPattern] != 1 {
		t.Fatalf("package runs = %#v, want conservative root-wide invalidation", runs)
	}
}

func TestLSPWorkspaceMetadataDiscoveryRequiresExactOverlay(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeChangedCLIFile(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/editor\n\ngo 1.26.0\n",
	)
	path := filepath.Join(root, "sample", "sample.go")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	writeChangedCLIFile(t, path, "package sample\n")
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	discoveries := 0
	backend := &lspBackend{
		registry: registry,
		runPackageGraphDiscovery: func(
			context.Context,
			analysis.PackageLoadOptions,
		) (analysis.PackageGraphResult, error) {
			discoveries++
			return analysis.PackageGraphResult{
				RootPackagePaths: []string{"example.com/editor/sample"},
			}, nil
		},
	}
	documents := []lsp.Document{
		{
			URI: "file://" + filepath.ToSlash(path),
			Path: path,
			Version: 1,
			Text: []byte("package sample\n\nconst Value = 1\n"),
		},
		{
			URI: "file://" + filepath.ToSlash(path),
			Path: path,
			Version: 2,
			Text: []byte("package sample\n\nconst Value = 2\n"),
		},
	}
	results, err := backend.AnalyzeWorkspace(context.Background(), documents)
	if err != nil {
		t.Fatal(err)
	}
	if results[0].Err == nil || results[1].Err == nil {
		t.Fatalf("incompatible overlay results = %#v", results)
	}
	if discoveries != 0 {
		t.Fatalf(
			"metadata discoveries = %d, want none without an exact overlay",
			discoveries,
		)
	}
}

func TestLSPPackageSnapshotRetainsGraphOnAnalysisFailure(t *testing.T) {
	t.Parallel()

	want := analysis.PackageResult{RootPackagePaths: []string{"example.com/editor/sample"}}
	sentinel := errors.New("typed package validation failed")
	backend := &lspBackend{
		runPackageAnalysis: func(
			context.Context,
			*rules.Registry,
			lintPackageTask,
			map[string][]byte,
		) (analysis.PackageResult, error) {
			return want, sentinel
		},
	}
	result, err := backend.analyzePackageSnapshot(context.Background(), lintPackageTask{}, nil)
	if !errors.Is(err, sentinel) {
		t.Fatalf("analyzePackageSnapshot() error = %v", err)
	}
	if !slices.Equal(result.RootPackagePaths, want.RootPackagePaths) {
		t.Fatalf("retained root package paths = %q", result.RootPackagePaths)
	}
}

func TestLSPWorkspaceInvalidatesReverseDependentPackage(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeChangedCLIFile(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/editor\n\ngo 1.26.0\n",
	)
	writeChangedCLIFile(
		t,
		filepath.Join(root, ".glippy.toml"),
		"version = 1\n[lint]\npresets = [\"style\"]\n",
	)
	dependencyPath := filepath.Join(root, "dependency", "dependency.go")
	consumerPath := filepath.Join(root, "consumer", "consumer.go")
	if err := os.MkdirAll(filepath.Dir(dependencyPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(consumerPath), 0o755); err != nil {
		t.Fatal(err)
	}
	dependency := "package dependency\n\nfunc Value() int { return 1 }\n"
	consumer := "package consumer\n\nimport \"example.com/editor/dependency\"\n\nfunc Value() int { return dependency.Value() }\n"
	writeChangedCLIFile(t, dependencyPath, dependency)
	writeChangedCLIFile(t, consumerPath, consumer)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	runs := make(map[string]int)
	backend := &lspBackend{
		registry: registry,
		runPackageAnalysis: func(
			ctx context.Context,
			registry *rules.Registry,
			task lintPackageTask,
			overlay map[string][]byte,
		) (analysis.PackageResult, error) {
			runs[task.patterns[0]]++
			return runPackageAnalysisWithOverlay(ctx, registry, task, overlay)
		},
	}
	documents := []lsp.Document{
		{
			URI: "file://" + filepath.ToSlash(dependencyPath),
			Path: dependencyPath,
			Version: 1,
			Text: []byte(dependency),
		},
		{
			URI: "file://" + filepath.ToSlash(consumerPath),
			Path: consumerPath,
			Version: 1,
			Text: []byte(consumer),
		},
	}
	if _, err := backend.AnalyzeWorkspace(context.Background(), documents); err != nil {
		t.Fatal(err)
	}
	documents[0].Version = 2
	documents[0].Text = []byte("package dependency\n\nfunc Value() int { return 2 }\n")
	if _, err := backend.AnalyzeWorkspace(context.Background(), documents); err != nil {
		t.Fatal(err)
	}
	dependencyPattern := "file=" + dependencyPath
	consumerPattern := "file=" + consumerPath
	if runs[dependencyPattern] != 2 || runs[consumerPattern] != 2 {
		t.Fatalf(
			"package runs = %#v, want dependency and reverse dependant invalidated",
			runs,
		)
	}
}

func TestLSPWorkspaceInvalidatesReverseDependentAfterDiskSourceChange(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeChangedCLIFile(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/editor\n\ngo 1.26.0\n",
	)
	writeChangedCLIFile(
		t,
		filepath.Join(root, ".glippy.toml"),
		"version = 1\n[lint]\npresets = [\"style\"]\n",
	)
	dependencyPath := filepath.Join(root, "dependency", "dependency.go")
	helperPath := filepath.Join(root, "dependency", "helper.go")
	consumerPath := filepath.Join(root, "consumer", "consumer.go")
	if err := os.MkdirAll(filepath.Dir(dependencyPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(consumerPath), 0o755); err != nil {
		t.Fatal(err)
	}
	dependency := "package dependency\n\nfunc Value() int { return helper() }\n"
	consumer := "package consumer\n\nimport \"example.com/editor/dependency\"\n\nfunc Value() int { return dependency.Value() }\n"
	writeChangedCLIFile(t, dependencyPath, dependency)
	writeChangedCLIFile(t, helperPath, "package dependency\n\nfunc helper() int { return 1 }\n")
	writeChangedCLIFile(t, consumerPath, consumer)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	runs := make(map[string]int)
	backend := &lspBackend{
		registry: registry,
		runPackageAnalysis: func(
			ctx context.Context,
			registry *rules.Registry,
			task lintPackageTask,
			overlay map[string][]byte,
		) (analysis.PackageResult, error) {
			runs[task.patterns[0]]++
			return runPackageAnalysisWithOverlay(ctx, registry, task, overlay)
		},
	}
	documents := []lsp.Document{
		{
			URI: "file://" + filepath.ToSlash(dependencyPath),
			Path: dependencyPath,
			Version: 1,
			Text: []byte(dependency),
		},
		{
			URI: "file://" + filepath.ToSlash(consumerPath),
			Path: consumerPath,
			Version: 1,
			Text: []byte(consumer),
		},
	}
	if _, err := backend.AnalyzeWorkspace(context.Background(), documents); err != nil {
		t.Fatal(err)
	}
	writeChangedCLIFile(t, helperPath, "package dependency\n\nfunc helper() int { return 2 }\n")
	if _, err := backend.AnalyzeWorkspace(context.Background(), documents); err != nil {
		t.Fatal(err)
	}
	dependencyPattern := "file=" + dependencyPath
	consumerPattern := "file=" + consumerPath
	if runs[dependencyPattern] != 2 || runs[consumerPattern] != 2 {
		t.Fatalf(
			"package runs = %#v, want disk-changed dependency and reverse dependant invalidated",
			runs,
		)
	}
}

func TestLSPWorkspaceWatchInvalidatesPackageAndReverseDependent(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeChangedCLIFile(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/editor\n\ngo 1.26.0\n",
	)
	writeChangedCLIFile(
		t,
		filepath.Join(root, ".glippy.toml"),
		"version = 1\n[lint]\npresets = [\"style\"]\n",
	)
	dependencyPath := filepath.Join(root, "dependency", "dependency.go")
	helperPath := filepath.Join(root, "dependency", "helper.go")
	consumerPath := filepath.Join(root, "consumer", "consumer.go")
	unrelatedPath := filepath.Join(root, "unrelated", "unrelated.go")
	if err := os.MkdirAll(filepath.Dir(dependencyPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(consumerPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(unrelatedPath), 0o755); err != nil {
		t.Fatal(err)
	}
	dependency := "package dependency\n\nfunc Value() int { return helper() }\n"
	consumer := "package consumer\n\nimport \"example.com/editor/dependency\"\n\nfunc Value() int { return dependency.Value() }\n"
	writeChangedCLIFile(t, dependencyPath, dependency)
	writeChangedCLIFile(t, helperPath, "package dependency\n\nfunc helper() int { return 1 }\n")
	writeChangedCLIFile(t, consumerPath, consumer)
	writeChangedCLIFile(t, unrelatedPath, "package unrelated\n\nconst Value = 1\n")
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	runs := make(map[string]int)
	backend := &lspBackend{
		registry: registry,
		runPackageAnalysis: func(
			ctx context.Context,
			registry *rules.Registry,
			task lintPackageTask,
			overlay map[string][]byte,
		) (analysis.PackageResult, error) {
			runs[task.patterns[0]]++
			return runPackageAnalysisWithOverlay(ctx, registry, task, overlay)
		},
	}
	documents := []lsp.Document{
		{
			URI: "file://" + filepath.ToSlash(dependencyPath),
			Path: dependencyPath,
			Version: 1,
			Text: []byte(dependency),
		},
		{
			URI: "file://" + filepath.ToSlash(consumerPath),
			Path: consumerPath,
			Version: 1,
			Text: []byte(consumer),
		},
		{
			URI: "file://" + filepath.ToSlash(unrelatedPath),
			Path: unrelatedPath,
			Version: 1,
			Text: []byte("package unrelated\n\nconst Value = 1\n"),
		},
	}
	if _, err := backend.AnalyzeWorkspace(context.Background(), documents); err != nil {
		t.Fatal(err)
	}
	if err := backend.WorkspaceFilesChanged(
		context.Background(),
		lsp.WorkspaceFileChanges{Paths: []string{helperPath}},
	);
		err != nil {
		t.Fatal(err)
	}
	if _, err := backend.AnalyzeWorkspace(context.Background(), documents); err != nil {
		t.Fatal(err)
	}
	dependencyPattern := "file=" + dependencyPath
	consumerPattern := "file=" + consumerPath
	unrelatedPattern := "file=" + unrelatedPath
	if runs[dependencyPattern] != 2 ||
		runs[consumerPattern] != 2 ||
		runs[unrelatedPattern] != 1 {
		t.Fatalf(
			"package runs = %#v, want watched dependency and reverse dependant invalidated",
			runs,
		)
	}
}

func TestLSPWorkspaceWatchOverflowInvalidatesAllPackages(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeChangedCLIFile(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/editor\n\ngo 1.26.0\n",
	)
	writeChangedCLIFile(
		t,
		filepath.Join(root, ".glippy.toml"),
		"version = 1\n[lint]\npresets = [\"style\"]\n",
	)
	firstPath := filepath.Join(root, "first", "first.go")
	secondPath := filepath.Join(root, "second", "second.go")
	if err := os.MkdirAll(filepath.Dir(firstPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(secondPath), 0o755); err != nil {
		t.Fatal(err)
	}
	first := "package first\n\nconst Value = 1\n"
	second := "package second\n\nconst Value = 2\n"
	writeChangedCLIFile(t, firstPath, first)
	writeChangedCLIFile(t, secondPath, second)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	runs := 0
	backend := &lspBackend{
		registry: registry,
		runPackageAnalysis: func(
			ctx context.Context,
			registry *rules.Registry,
			task lintPackageTask,
			overlay map[string][]byte,
		) (analysis.PackageResult, error) {
			runs++
			return runPackageAnalysisWithOverlay(ctx, registry, task, overlay)
		},
	}
	documents := []lsp.Document{
		{
			URI: "file://" + filepath.ToSlash(firstPath),
			Path: firstPath,
			Version: 1,
			Text: []byte(first),
		},
		{
			URI: "file://" + filepath.ToSlash(secondPath),
			Path: secondPath,
			Version: 1,
			Text: []byte(second),
		},
	}
	if _, err := backend.AnalyzeWorkspace(context.Background(), documents); err != nil {
		t.Fatal(err)
	}
	if err := backend.WorkspaceFilesChanged(
		context.Background(),
		lsp.WorkspaceFileChanges{InvalidateAll: true},
	);
		err != nil {
		t.Fatal(err)
	}
	if _, err := backend.AnalyzeWorkspace(context.Background(), documents); err != nil {
		t.Fatal(err)
	}
	if runs != 4 {
		t.Fatalf("package runs = %d, want every package explicitly invalidated", runs)
	}
	changes := make([]string, maximumLSPWorkspaceChangedFiles + 1)
	for index := range changes {
		changes[index] = filepath.Join(root, "changes", fmt.Sprintf("%d.go", index))
	}
	if err := backend.WorkspaceFilesChanged(
		context.Background(),
		lsp.WorkspaceFileChanges{Paths: changes},
	);
		err != nil {
		t.Fatal(err)
	}
	if _, err := backend.AnalyzeWorkspace(context.Background(), documents); err != nil {
		t.Fatal(err)
	}
	if runs != 6 {
		t.Fatalf("package runs = %d, want every package invalidated after overflow", runs)
	}
}

func TestLSPWorkspaceWatchRetainsChangesAfterCanceledAnalysis(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeChangedCLIFile(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/editor\n\ngo 1.26.0\n",
	)
	writeChangedCLIFile(
		t,
		filepath.Join(root, ".glippy.toml"),
		"version = 1\n[lint]\npresets = [\"style\"]\n",
	)
	path := filepath.Join(root, "source.go")
	helperPath := filepath.Join(root, "helper.go")
	text := "package editor\n\nfunc Value() int { return helper() }\n"
	writeChangedCLIFile(t, path, text)
	writeChangedCLIFile(t, helperPath, "package editor\n\nfunc helper() int { return 1 }\n")
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	runs := 0
	backend := &lspBackend{
		registry: registry,
		runPackageAnalysis: func(
			ctx context.Context,
			registry *rules.Registry,
			task lintPackageTask,
			overlay map[string][]byte,
		) (analysis.PackageResult, error) {
			runs++
			return runPackageAnalysisWithOverlay(ctx, registry, task, overlay)
		},
	}
	documents := []lsp.Document{
		{
			URI: "file://" + filepath.ToSlash(path),
			Path: path,
			Version: 1,
			Text: []byte(text),
		},
	}
	if _, err := backend.AnalyzeWorkspace(context.Background(), documents); err != nil {
		t.Fatal(err)
	}
	if err := backend.WorkspaceFilesChanged(
		context.Background(),
		lsp.WorkspaceFileChanges{Paths: []string{helperPath}},
	);
		err != nil {
		t.Fatal(err)
	}
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := backend.AnalyzeWorkspace(canceled, documents);
		!errors.Is(err, context.Canceled) {
		t.Fatalf("canceled workspace analysis error = %v", err)
	}
	if _, err := backend.AnalyzeWorkspace(context.Background(), documents); err != nil {
		t.Fatal(err)
	}
	if runs != 2 {
		t.Fatalf("package runs = %d, want watched change retained after cancellation", runs)
	}
}

func TestLSPWorkspaceWatchDoesNotWaitForCanceledAnalysis(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeChangedCLIFile(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/editor\n\ngo 1.26.0\n",
	)
	writeChangedCLIFile(
		t,
		filepath.Join(root, ".glippy.toml"),
		"version = 1\n[lint]\npresets = [\"style\"]\n",
	)
	path := filepath.Join(root, "source.go")
	text := "package editor\n\nvar Ready = true\n"
	writeChangedCLIFile(t, path, text)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	started := make(chan struct{})
	backend := &lspBackend{
		registry: registry,
		runPackageAnalysis: func(
			ctx context.Context,
			_ *rules.Registry,
			_ lintPackageTask,
			_ map[string][]byte,
		) (analysis.PackageResult, error) {
			close(started)
			<-ctx.Done()
			return analysis.PackageResult{}, ctx.Err()
		},
	}
	ctx, cancel := context.WithCancel(context.Background())
	analysisDone := make(chan error, 1)
	go func() {
		results, analysisErr := backend.AnalyzeWorkspace(
			ctx,
			[]lsp.Document{
				{
					URI: "file://" + filepath.ToSlash(path),
					Path: path,
					Version: 1,
					Text: []byte(text),
				},
			},
		)
		if analysisErr == nil && len(results) == 1 {
			analysisErr = results[0].Err
		}
		analysisDone <- analysisErr
	}()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		cancel()
		t.Fatal("timed out waiting for package analysis")
	}
	changedDone := make(chan error, 1)
	go func() {
		changedDone <-
			backend.WorkspaceFilesChanged(
				context.Background(),
				lsp.WorkspaceFileChanges{Paths: []string{path}},
			)
	}()
	var changedErr error
	returnedPromptly := false
	select {
	case changedErr = <-changedDone:
		returnedPromptly = true
	case <-time.After(200 * time.Millisecond):
	}
	cancel()
	if analysisErr := <-analysisDone; !errors.Is(analysisErr, context.Canceled) {
		t.Fatalf("workspace analysis error = %v", analysisErr)
	}
	if !returnedPromptly {
		changedErr = <-changedDone
	}
	if changedErr != nil {
		t.Fatal(changedErr)
	}
	if !returnedPromptly {
		t.Fatal("watched-file invalidation waited for package analysis")
	}
}

func TestLSPWorkspaceInvalidatesChangedDiskPackageSource(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeChangedCLIFile(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/editor\n\ngo 1.26.0\n",
	)
	path := filepath.Join(root, "source.go")
	helperPath := filepath.Join(root, "helper.go")
	sourceText := "package editor\n\nfunc Value() int { return helper() }\n"
	writeChangedCLIFile(t, path, sourceText)
	writeChangedCLIFile(t, helperPath, "package editor\n\nfunc helper() int { return 1 }\n")
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	runs := 0
	backend := &lspBackend{
		registry: registry,
		runPackageAnalysis: func(
			ctx context.Context,
			registry *rules.Registry,
			task lintPackageTask,
			overlay map[string][]byte,
		) (analysis.PackageResult, error) {
			runs++
			return runPackageAnalysisWithOverlay(ctx, registry, task, overlay)
		},
	}
	documents := []lsp.Document{
		{
			URI: "file://" + filepath.ToSlash(path),
			Path: path,
			Version: 1,
			Text: []byte(sourceText),
		},
	}
	if _, err := backend.AnalyzeWorkspace(context.Background(), documents); err != nil {
		t.Fatal(err)
	}
	writeChangedCLIFile(t, helperPath, "package editor\n\nfunc helper() int { return 2 }\n")
	if _, err := backend.AnalyzeWorkspace(context.Background(), documents); err != nil {
		t.Fatal(err)
	}
	writeChangedCLIFile(
		t,
		filepath.Join(root, "added.go"),
		"package editor\n\nconst Added = true\n",
	)
	if _, err := backend.AnalyzeWorkspace(context.Background(), documents); err != nil {
		t.Fatal(err)
	}
	writeChangedCLIFile(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/editor\n\ngo 1.26.0\n\n// refreshed\n",
	)
	if _, err := backend.AnalyzeWorkspace(context.Background(), documents); err != nil {
		t.Fatal(err)
	}
	writeChangedCLIFile(t, filepath.Join(root, "go.work"), "go 1.26.0\n\nuse .\n")
	if _, err := backend.AnalyzeWorkspace(context.Background(), documents); err != nil {
		t.Fatal(err)
	}
	if runs != 5 {
		t.Fatalf(
			"package runs = %d, want reload after source, directory, and module/workspace changes",
			runs,
		)
	}
	statistics := backend.packageSession.Statistics()
	if statistics.FullLoads != 4 || statistics.IncrementalLoads != 1 {
		t.Fatalf(
			"typed package session statistics = %#v, want sibling recheck and structural fallbacks",
			statistics,
		)
	}
}

// TestLSPWorkspaceInvalidatesPackageWhenSubdirectoriesChange covers the
// directory listing that architecture/package-layout reads for required
// subpackages: a new subdirectory reruns the cached package, and a new
// non-Go file does not.
func TestLSPWorkspaceInvalidatesPackageWhenSubdirectoriesChange(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeChangedCLIFile(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/editor\n\ngo 1.26.0\n",
	)
	path := filepath.Join(root, "source.go")
	sourceText := "package editor\n\nconst Value = 1\n"
	writeChangedCLIFile(t, path, sourceText)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	runs := 0
	backend := &lspBackend{
		registry: registry,
		runPackageAnalysis: func(
			ctx context.Context,
			registry *rules.Registry,
			task lintPackageTask,
			overlay map[string][]byte,
		) (analysis.PackageResult, error) {
			runs++
			return runPackageAnalysisWithOverlay(ctx, registry, task, overlay)
		},
	}
	documents := []lsp.Document{
		{
			URI: "file://" + filepath.ToSlash(path),
			Path: path,
			Version: 1,
			Text: []byte(sourceText),
		},
	}
	analyze := func() {
		t.Helper()
		if _, err := backend.AnalyzeWorkspace(context.Background(), documents); err != nil {
			t.Fatal(err)
		}
	}
	analyze()
	writeChangedCLIFile(t, filepath.Join(root, "notes.txt"), "not Go\n")
	analyze()
	if runs != 1 {
		t.Fatalf("package runs after a non-Go file = %d, want the cached result", runs)
	}
	if err := os.Mkdir(filepath.Join(root, "model"), 0o755); err != nil {
		t.Fatal(err)
	}
	analyze()
	if err := os.Remove(filepath.Join(root, "model")); err != nil {
		t.Fatal(err)
	}
	analyze()
	if runs != 3 {
		t.Fatalf("package runs = %d, want a rerun after each subdirectory change", runs)
	}
}

// TestLSPWorkspaceDoesNotCacheResultWhenDirectoryChangesDuringAnalysis
// covers a subdirectory created after the analysis listed the package
// directory but before the cache captured it: the result is not cached, so
// the next batch reruns the package.
func TestLSPWorkspaceDoesNotCacheResultWhenDirectoryChangesDuringAnalysis(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeChangedCLIFile(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/editor\n\ngo 1.26.0\n",
	)
	path := filepath.Join(root, "source.go")
	sourceText := "package editor\n\nconst Value = 1\n"
	writeChangedCLIFile(t, path, sourceText)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	runs := 0
	backend := &lspBackend{
		registry: registry,
		runPackageAnalysis: func(
			ctx context.Context,
			registry *rules.Registry,
			task lintPackageTask,
			overlay map[string][]byte,
		) (analysis.PackageResult, error) {
			runs++
			result, err := runPackageAnalysisWithOverlay(ctx, registry, task, overlay)
			if runs == 1 {
				if mkdirErr := os.Mkdir(filepath.Join(root, "model"), 0o755);
					mkdirErr != nil {
					t.Error(mkdirErr)
				}
			}
			return result, err
		},
	}
	documents := []lsp.Document{
		{
			URI: "file://" + filepath.ToSlash(path),
			Path: path,
			Version: 1,
			Text: []byte(sourceText),
		},
	}
	for range 3 {
		if _, err := backend.AnalyzeWorkspace(context.Background(), documents); err != nil {
			t.Fatal(err)
		}
	}
	if runs != 2 {
		t.Fatalf("package runs = %d, want a rerun after the mid-analysis change only", runs)
	}
}

func TestLSPGoDirectoryDigestReturnsListingErrors(t *testing.T) {
	t.Parallel()

	_, err := lspGoDirectoryDigest(filepath.Join(t.TempDir(), "missing"))
	if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("lspGoDirectoryDigest() error = %v", err)
	}
}

func TestLSPWorkspacePackageCacheRetainsMostRecentBoundedEntries(t *testing.T) {
	t.Parallel()

	entries := make(map[lspPackageGroupKey]lspWorkspacePackageEntry)
	for index := 0; index < maximumLSPWorkspacePackageEntries + 2; index++ {
		key := lspPackageGroupKey{
			root: "/workspace",
			packageDirectory: fmt.Sprintf("/workspace/package-%02d", index),
		}
		entries[key] = lspWorkspacePackageEntry{used: uint64(index + 1)}
	}
	bounded := boundLSPWorkspaceEntries(entries)
	if len(bounded) != maximumLSPWorkspacePackageEntries {
		t.Fatalf(
			"bounded entries = %d, want %d",
			len(bounded),
			maximumLSPWorkspacePackageEntries,
		)
	}
	for index := 0; index < 2; index++ {
		key := lspPackageGroupKey{
			root: "/workspace",
			packageDirectory: fmt.Sprintf("/workspace/package-%02d", index),
		}
		if _, found := bounded[key]; found {
			t.Fatalf("least-recently-used entry %q was retained", key.packageDirectory)
		}
	}
}

func TestLSPWorkspacePackageCacheEvictsToRetainedByteBudget(t *testing.T) {
	t.Parallel()

	olderKey := lspPackageGroupKey{root: "/workspace", packageDirectory: "/workspace/older"}
	newerKey := lspPackageGroupKey{root: "/workspace", packageDirectory: "/workspace/newer"}
	entries := map[lspPackageGroupKey]lspWorkspacePackageEntry{
		olderKey: {accountedBytes: maximumLSPWorkspaceAccountedBytes * 3 / 4, used: 1},
		newerKey: {accountedBytes: maximumLSPWorkspaceAccountedBytes * 3 / 4, used: 2},
	}

	bounded := boundLSPWorkspaceEntries(entries)
	if len(bounded) != 1 {
		t.Fatalf("bounded entries = %d, want 1 within retained-byte budget", len(bounded))
	}
	if _, found := bounded[newerKey]; !found {
		t.Fatal("most-recently-used entry was evicted before an older entry")
	}

	entries[newerKey] = lspWorkspacePackageEntry{
		accountedBytes: maximumLSPWorkspaceAccountedBytes + 1,
		used: 2,
	}
	bounded = boundLSPWorkspaceEntries(entries)
	if len(bounded) != 1 {
		t.Fatalf("oversized bounded entries = %d, want newest entry alone", len(bounded))
	}
	if _, found := bounded[newerKey]; !found {
		t.Fatal("newest oversized entry was not retained alone")
	}
}

func TestLSPWorkspacePackageCacheAccountsIndexedSourceWeight(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeChangedCLIFile(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/editor\n\ngo 1.26.0\n",
	)
	writeChangedCLIFile(
		t,
		filepath.Join(root, ".glippy.toml"),
		"version = 1\n[lint]\npresets = [\"style\"]\n",
	)
	path := filepath.Join(root, "source.go")
	text := "package editor\n\nconst Value = 1\n"
	writeChangedCLIFile(t, path, text)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	backend := &lspBackend{registry: registry}
	if _, err := backend.AnalyzeWorkspace(
		context.Background(),
		[]lsp.Document{
			{
				URI: "file://" + filepath.ToSlash(path),
				Path: path,
				Version: 1,
				Text: []byte(text),
			},
		},
	);
		err != nil {
		t.Fatal(err)
	}
	if len(backend.workspace.entries) != 1 {
		t.Fatalf("workspace entries = %d, want 1", len(backend.workspace.entries))
	}
	for _, entry := range backend.workspace.entries {
		if entry.accountedBytes <= int64(len(text)) {
			t.Fatalf(
				"accounted bytes = %d, want indexed source weight above %d",
				entry.accountedBytes,
				len(text),
			)
		}
	}
}

func BenchmarkLSPWorkspaceSamePackageIncremental(b *testing.B) {
	root := b.TempDir()
	writeChangedCLIFile(
		b,
		filepath.Join(root, "go.mod"),
		"module example.com/editor\n\ngo 1.26.0\n",
	)
	writeChangedCLIFile(
		b,
		filepath.Join(root, ".glippy.toml"),
		"version = 1\n[lint]\npresets = []\n[lint.rules]\nself-assignment = \"warn\"\n",
	)
	path := filepath.Join(root, "source.go")
	sources := []string{
		"package sample\n\nfunc value() int { return 1 }\n",
		"package sample\n\nfunc value() int { return 2 }\n",
	}
	writeChangedCLIFile(b, path, sources[0])
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		b.Fatal(err)
	}
	backend := &lspBackend{registry: registry}
	document := lsp.Document{
		URI: "file://" + filepath.ToSlash(path),
		Path: path,
		Version: 1,
		Text: []byte(sources[0]),
	}
	if _, err := backend.AnalyzeWorkspace(context.Background(), []lsp.Document{document});
		err != nil {
		b.Fatal(err)
	}
	before := backend.packageSession.Statistics()
	b.ResetTimer()
	for index := 0; index < b.N; index++ {
		document.Version++
		document.Text = []byte(sources[(index + 1) % len(sources)])
		if _, err := backend.AnalyzeWorkspace(
			context.Background(),
			[]lsp.Document{document},
		);
			err != nil {
			b.Fatal(err)
		}
	}
	b.StopTimer()
	after := backend.packageSession.Statistics()
	fullLoads := after.FullLoads - before.FullLoads
	incrementalLoads := after.IncrementalLoads - before.IncrementalLoads
	if fullLoads != 0 || incrementalLoads != uint64(b.N) {
		b.Fatalf(
			"package session loads = full %d, incremental %d; want full 0, incremental %d",
			fullLoads,
			incrementalLoads,
			b.N,
		)
	}
	b.ReportMetric(float64(fullLoads) / float64(b.N), "full-package-loads/op")
	b.ReportMetric(float64(incrementalLoads) / float64(b.N), "incremental-loads/op")
}

func BenchmarkLSPWorkspaceChangedDependencyIncremental(b *testing.B) {
	root := b.TempDir()
	writeChangedCLIFile(
		b,
		filepath.Join(root, "go.mod"),
		"module example.com/editor\n\ngo 1.26.0\n",
	)
	writeChangedCLIFile(
		b,
		filepath.Join(root, ".glippy.toml"),
		"version = 1\n[lint]\npresets = []\n[lint.rules]\nself-assignment = \"warn\"\n",
	)
	dependencyPath := filepath.Join(root, "dependency", "dependency.go")
	consumerPath := filepath.Join(root, "consumer", "consumer.go")
	if err := os.MkdirAll(filepath.Dir(dependencyPath), 0o755); err != nil {
		b.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(consumerPath), 0o755); err != nil {
		b.Fatal(err)
	}
	dependencies := []string{
		"package dependency\n\nfunc Value() int { return 1 }\n",
		"package dependency\n\nfunc Value() string { return \"value\" }\n",
	}
	consumers := []string{
		"package consumer\n\nimport \"example.com/editor/dependency\"\n\nfunc run() { value := dependency.Value(); var _ int = value; value = value }\n",
		"package consumer\n\nimport \"example.com/editor/dependency\"\n\nfunc run() { value := dependency.Value(); var _ string = value; value = value }\n",
	}
	writeChangedCLIFile(b, dependencyPath, dependencies[0])
	writeChangedCLIFile(b, consumerPath, consumers[0])
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		b.Fatal(err)
	}
	backend := &lspBackend{registry: registry}
	document := lsp.Document{
		URI: "file://" + filepath.ToSlash(consumerPath),
		Path: consumerPath,
		Version: 1,
		Text: []byte(consumers[0]),
	}
	if _, err := backend.AnalyzeWorkspace(context.Background(), []lsp.Document{document});
		err != nil {
		b.Fatal(err)
	}
	before := backend.packageSession.Statistics()
	b.ResetTimer()
	for index := 0; index < b.N; index++ {
		selected := (index + 1) % len(dependencies)
		writeChangedCLIFile(b, dependencyPath, dependencies[selected])
		document.Version++
		document.Text = []byte(consumers[selected])
		if _, err := backend.AnalyzeWorkspace(
			context.Background(),
			[]lsp.Document{document},
		);
			err != nil {
			b.Fatal(err)
		}
	}
	b.StopTimer()
	after := backend.packageSession.Statistics()
	fullLoads := after.FullLoads - before.FullLoads
	incrementalLoads := after.IncrementalLoads - before.IncrementalLoads
	if fullLoads != 0 || incrementalLoads != uint64(b.N) {
		b.Fatalf(
			"package session loads = full %d, incremental %d; want full 0, incremental %d",
			fullLoads,
			incrementalLoads,
			b.N,
		)
	}
	b.ReportMetric(float64(fullLoads) / float64(b.N), "full-package-loads/op")
	b.ReportMetric(float64(incrementalLoads) / float64(b.N), "incremental-loads/op")
}

func BenchmarkLSPWorkspaceChangedDependencyImportDiscovery(b *testing.B) {
	root := b.TempDir()
	writeChangedCLIFile(
		b,
		filepath.Join(root, "go.mod"),
		"module example.com/editor\n\ngo 1.26.0\n",
	)
	writeChangedCLIFile(
		b,
		filepath.Join(root, ".glippy.toml"),
		"version = 1\n[lint]\npresets = []\n[lint.rules]\nself-assignment = \"warn\"\n",
	)
	dependencyPath := filepath.Join(root, "dependency", "dependency.go")
	consumerPath := filepath.Join(root, "consumer", "consumer.go")
	if err := os.MkdirAll(filepath.Dir(dependencyPath), 0o755); err != nil {
		b.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(consumerPath), 0o755); err != nil {
		b.Fatal(err)
	}
	dependencies := []string{
		"package dependency\n\nfunc Value() int { return 1 }\n",
		"package dependency\n\nimport \"strings\"\n\nfunc Value() string { return strings.TrimSpace(\" value \") }\n",
	}
	consumers := []string{
		"package consumer\n\nimport \"example.com/editor/dependency\"\n\nfunc run() { value := dependency.Value(); var _ int = value; value = value }\n",
		"package consumer\n\nimport \"example.com/editor/dependency\"\n\nfunc run() { value := dependency.Value(); var _ string = value; value = value }\n",
	}
	writeChangedCLIFile(b, dependencyPath, dependencies[0])
	writeChangedCLIFile(b, consumerPath, consumers[0])
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		b.Fatal(err)
	}
	backend := &lspBackend{registry: registry}
	document := lsp.Document{
		URI: "file://" + filepath.ToSlash(consumerPath),
		Path: consumerPath,
		Version: 1,
		Text: []byte(consumers[0]),
	}
	if _, err := backend.AnalyzeWorkspace(context.Background(), []lsp.Document{document});
		err != nil {
		b.Fatal(err)
	}
	before := backend.packageSession.Statistics()
	b.ResetTimer()
	for index := 0; index < b.N; index++ {
		selected := (index + 1) % len(dependencies)
		writeChangedCLIFile(b, dependencyPath, dependencies[selected])
		document.Version++
		document.Text = []byte(consumers[selected])
		if _, err := backend.AnalyzeWorkspace(
			context.Background(),
			[]lsp.Document{document},
		);
			err != nil {
			b.Fatal(err)
		}
	}
	b.StopTimer()
	after := backend.packageSession.Statistics()
	fullLoads := after.FullLoads - before.FullLoads
	incrementalLoads := after.IncrementalLoads - before.IncrementalLoads
	importLoads := after.ImportLoads - before.ImportLoads
	wantImportLoads := uint64((b.N + 1) / len(dependencies))
	if fullLoads != 0 || incrementalLoads != uint64(b.N) || importLoads != wantImportLoads {
		b.Fatalf(
			"package session loads = full %d, incremental %d, import %d; want full 0, incremental %d, import %d",
			fullLoads,
			incrementalLoads,
			importLoads,
			b.N,
			wantImportLoads,
		)
	}
	b.ReportMetric(float64(fullLoads) / float64(b.N), "full-package-loads/op")
	b.ReportMetric(float64(importLoads) / float64(b.N), "import-loads/op")
	b.ReportMetric(float64(incrementalLoads) / float64(b.N), "incremental-loads/op")
}

func BenchmarkLSPWorkspaceUnrelatedDocumentChange(b *testing.B) {
	root := b.TempDir()
	writeChangedCLIFile(
		b,
		filepath.Join(root, "go.mod"),
		"module example.com/editor\n\ngo 1.26.0\n",
	)
	leftPath := filepath.Join(root, "left", "left.go")
	rightPath := filepath.Join(root, "right", "right.go")
	if err := os.MkdirAll(filepath.Dir(leftPath), 0o755); err != nil {
		b.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(rightPath), 0o755); err != nil {
		b.Fatal(err)
	}
	leftSources := [2]string{
		"package left\n\nfunc Value() int { return 1 }\n",
		"package left\n\nfunc Value() int { return 2 }\n",
	}
	right := "package right\n\nfunc Value() int { return 1 }\n"
	writeChangedCLIFile(b, leftPath, leftSources[0])
	writeChangedCLIFile(b, rightPath, right)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		b.Fatal(err)
	}
	packageRuns := 0
	backend := &lspBackend{
		registry: registry,
		runPackageAnalysis: func(
			ctx context.Context,
			registry *rules.Registry,
			task lintPackageTask,
			overlay map[string][]byte,
		) (analysis.PackageResult, error) {
			packageRuns++
			return runPackageAnalysisWithOverlay(ctx, registry, task, overlay)
		},
	}
	documents := []lsp.Document{
		{
			URI: "file://" + filepath.ToSlash(leftPath),
			Path: leftPath,
			Version: 1,
			Text: []byte(leftSources[0]),
		},
		{
			URI: "file://" + filepath.ToSlash(rightPath),
			Path: rightPath,
			Version: 1,
			Text: []byte(right),
		},
	}
	if _, err := backend.AnalyzeWorkspace(context.Background(), documents); err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for index := 0; index < b.N; index++ {
		documents[0].Version++
		documents[0].Text = []byte(leftSources[(index + 1) % len(leftSources)])
		if _, err := backend.AnalyzeWorkspace(context.Background(), documents); err != nil {
			b.Fatal(err)
		}
	}
	b.StopTimer()
	measuredRuns := packageRuns - 2
	if measuredRuns != b.N {
		b.Fatalf("measured package runs = %d, want %d", measuredRuns, b.N)
	}
	b.ReportMetric(float64(measuredRuns) / float64(b.N), "package-loads/op")
}

func TestLSPWorkspaceIsolatesUnrelatedPackageFailures(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeChangedCLIFile(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/editor\n\ngo 1.26.0\n",
	)
	badPath := filepath.Join(root, "bad", "bad.go")
	goodPath := filepath.Join(root, "good", "good.go")
	if err := os.MkdirAll(filepath.Dir(badPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(goodPath), 0o755); err != nil {
		t.Fatal(err)
	}
	bad := "package bad\n\nvar _ int = \"bad\"\n"
	good := "package good\n\nfunc Value() int { return 1 }\n"
	writeChangedCLIFile(t, badPath, bad)
	writeChangedCLIFile(t, goodPath, good)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	backend := &lspBackend{registry: registry}
	documents := []lsp.Document{
		{
			URI: "file://" + filepath.ToSlash(badPath),
			Path: badPath,
			Version: 1,
			Text: []byte(bad),
		},
		{
			URI: "file://" + filepath.ToSlash(goodPath),
			Path: goodPath,
			Version: 1,
			Text: []byte(good),
		},
	}
	results, err := backend.AnalyzeWorkspace(context.Background(), documents)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 2 || results[0].Err == nil {
		t.Fatalf("bad package result = %#v", results)
	}
	if results[1].Err != nil || results[1].Analysis.File == nil {
		t.Fatalf("good package inherited unrelated failure: %#v", results[1])
	}
}

func TestLSPWorkspaceIsolatesExternalTestPackageFailures(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeChangedCLIFile(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/editor\n\ngo 1.26.0\n",
	)
	packagePath := filepath.Join(root, "value.go")
	testPath := filepath.Join(root, "value_test.go")
	packageSource := "package sample\n\nfunc Value() int { return 1 }\n"
	testSource := "package sample_test\n\nvar _ int = \"bad\"\n"
	writeChangedCLIFile(t, packagePath, packageSource)
	writeChangedCLIFile(t, testPath, testSource)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	backend := &lspBackend{registry: registry}
	documents := []lsp.Document{
		{
			URI: "file://" + filepath.ToSlash(packagePath),
			Path: packagePath,
			Version: 1,
			Text: []byte(packageSource),
		},
		{
			URI: "file://" + filepath.ToSlash(testPath),
			Path: testPath,
			Version: 1,
			Text: []byte(testSource),
		},
	}
	results, err := backend.AnalyzeWorkspace(context.Background(), documents)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 2 || results[0].Err != nil || results[0].Analysis.File == nil {
		t.Fatalf("ordinary package inherited external-test failure: %#v", results)
	}
	if results[1].Err == nil {
		t.Fatalf("external test package result = %#v", results[1])
	}
}

func TestRunLSPClosingOverlayRefreshesRemainingWorkspaceDiagnostics(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeChangedCLIFile(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/editor\n\ngo 1.26.0\n",
	)
	definitionPath := filepath.Join(root, "definition.go")
	consumerPath := filepath.Join(root, "consumer.go")
	writeChangedCLIFile(t, definitionPath, "package sample\n\nfunc value() int { return 1 }\n")
	writeChangedCLIFile(t, consumerPath, "package sample\n\nvar _ int = value()\n")
	definitionURI := "file://" + filepath.ToSlash(definitionPath)
	consumerURI := "file://" + filepath.ToSlash(consumerPath)
	input := cliLSPFrames(
		t,
		map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize"},
		map[string]any{
			"jsonrpc": "2.0",
			"method": "textDocument/didOpen",
			"params": map[string]any{
				"textDocument": map[string]any{
					"uri": definitionURI,
					"languageId": "go",
					"version": 1,
					"text": "package sample\n\nfunc value() string { return \"text\" }\n",
				},
			},
		},
		map[string]any{
			"jsonrpc": "2.0",
			"method": "textDocument/didOpen",
			"params": map[string]any{
				"textDocument": map[string]any{
					"uri": consumerURI,
					"languageId": "go",
					"version": 1,
					"text": "package sample\n\nvar _ int = value()\n",
				},
			},
		},
		map[string]any{
			"jsonrpc": "2.0",
			"method": "textDocument/didClose",
			"params": map[string]any{
				"textDocument": map[string]any{"uri": definitionURI},
			},
		},
	)
	stdout, stderr, exitCode := runCLILSPPhases(
		t,
		input,
		func(output string) bool {
			return strings.Count(output, `"diagnostics":[]`) == 2
		},
		cliLSPFrames(
			t,
			map[string]any{"jsonrpc": "2.0", "id": 2, "method": "shutdown"},
			map[string]any{"jsonrpc": "2.0", "method": "exit"},
		),
	)
	if exitCode != ExitSuccess || stderr != "" {
		t.Fatalf("RunContext(lsp) = exit %d, stderr %q", exitCode, stderr)
	}
	if got := strings.Count(stdout, `"diagnostics":[]`); got != 2 {
		t.Fatalf("workspace diagnostic clears = %d, want 2; output = %q", got, stdout)
	}
}

func TestRunLSPValidatesTypedActionsAgainstTheWorkspaceSnapshot(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeChangedCLIFile(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/editor\n\ngo 1.26.0\n",
	)
	writeChangedCLIFile(
		t,
		filepath.Join(root, ".glippy.toml"),
		"version = 1\n[lint]\npresets = [\"style\"]\n",
	)
	definitionPath := filepath.Join(root, "definition.go")
	consumerPath := filepath.Join(root, "consumer.go")
	writeChangedCLIFile(t, definitionPath, "package sample\n")
	consumer := "package sample\n\nfunc run() {\n\tif ready() == true {\n\t}\n}\n"
	writeChangedCLIFile(t, consumerPath, consumer)
	definitionURI := "file://" + filepath.ToSlash(definitionPath)
	consumerURI := "file://" + filepath.ToSlash(consumerPath)
	input := cliLSPFrames(
		t,
		map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize"},
		map[string]any{
			"jsonrpc": "2.0",
			"method": "textDocument/didOpen",
			"params": map[string]any{
				"textDocument": map[string]any{
					"uri": definitionURI,
					"languageId": "go",
					"version": 1,
					"text": "package sample\n\nfunc ready() bool { return true }\n",
				},
			},
		},
		map[string]any{
			"jsonrpc": "2.0",
			"method": "textDocument/didOpen",
			"params": map[string]any{
				"textDocument": map[string]any{
					"uri": consumerURI,
					"languageId": "go",
					"version": 1,
					"text": consumer,
				},
			},
		},
		map[string]any{
			"jsonrpc": "2.0",
			"id": 2,
			"method": "textDocument/codeAction",
			"params": map[string]any{
				"textDocument": map[string]any{"uri": consumerURI},
				"range": map[string]any{
					"start": map[string]any{"line": 3, "character": 0},
					"end": map[string]any{"line": 4, "character": 0},
				},
			},
		},
	)
	wantedAction := `"title":"redundant-bool-comparison: simplify-comparison [safe]"`
	stdout, stderr, exitCode := runCLILSPPhases(
		t,
		input,
		func(output string) bool {
			return strings.Contains(output, wantedAction)
		},
		cliLSPFrames(
			t,
			map[string]any{"jsonrpc": "2.0", "id": 3, "method": "shutdown"},
			map[string]any{"jsonrpc": "2.0", "method": "exit"},
		),
	)
	if exitCode != ExitSuccess || stderr != "" {
		t.Fatalf("RunContext(lsp) = exit %d, stderr %q", exitCode, stderr)
	}
	if !strings.Contains(stdout, wantedAction) {
		t.Fatalf("workspace-backed code action missing: %q", stdout)
	}
}

func TestRunLSPFormatsTheExactBufferWithoutMutatingDisk(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeChangedCLIFile(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/editor\n\ngo 1.26.0\n",
	)
	path := filepath.Join(root, "source.go")
	disk := "package sample\n"
	buffer := "package sample\nfunc run(){println(\"buffer\")}\n"
	writeChangedCLIFile(t, path, disk)
	uri := "file://" + filepath.ToSlash(path)
	input := cliLSPFrames(
		t,
		map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize"},
		map[string]any{
			"jsonrpc": "2.0",
			"method": "textDocument/didOpen",
			"params": map[string]any{
				"textDocument": map[string]any{
					"uri": uri,
					"languageId": "go",
					"version": 2,
					"text": buffer,
				},
			},
		},
		map[string]any{
			"jsonrpc": "2.0",
			"id": 2,
			"method": "textDocument/formatting",
			"params": map[string]any{
				"textDocument": map[string]any{"uri": uri},
				"options": map[string]any{"tabSize": 8, "insertSpaces": false},
			},
		},
		map[string]any{"jsonrpc": "2.0", "id": 3, "method": "shutdown"},
		map[string]any{"jsonrpc": "2.0", "method": "exit"},
	)
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	if exitCode := RunContext(
		context.Background(),
		[]string{"lsp"},
		bytes.NewReader(input),
		&stdout,
		&stderr,
	);
		exitCode != ExitSuccess || stderr.Len() != 0 {
		t.Fatalf("RunContext(lsp) = exit %d, stderr %q", exitCode, stderr.String())
	}
	if !strings.Contains(
		stdout.String(),
		`"newText":"package sample\n\nfunc run() {\n\tprintln(\"buffer\")\n}\n"`,
	) {
		t.Fatalf("formatting response = %q", stdout.String())
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != disk {
		t.Fatalf("LSP formatting mutated disk source: %q", got)
	}
}

func cliLSPFrames(t *testing.T, messages ...map[string]any) []byte {
	t.Helper()
	var result bytes.Buffer
	for _, message := range messages {
		encoded, err := json.Marshal(message)
		if err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(&result, "Content-Length: %d\r\n\r\n", len(encoded))
		result.Write(encoded)
	}
	return result.Bytes()
}

type cliLSPOutput struct {
	mu sync.Mutex
	bytes.Buffer
}

func (output *cliLSPOutput) Write(data []byte) (int, error) {
	output.mu.Lock()
	defer output.mu.Unlock()
	return output.Buffer.Write(data)
}

func (output *cliLSPOutput) String() string {
	output.mu.Lock()
	defer output.mu.Unlock()
	return output.Buffer.String()
}

func runCLILSPPhases(
	t *testing.T,
	before []byte,
	ready func(string) bool,
	after []byte,
) (string, string, int) {
	t.Helper()
	return runCLILSPPhasesWithArguments(t, []string{"lsp"}, before, ready, after)
}

func runCLILSPPhasesWithArguments(
	t *testing.T,
	arguments []string,
	before []byte,
	ready func(string) bool,
	after []byte,
) (string, string, int) {
	t.Helper()
	reader, writer := io.Pipe()
	defer reader.Close()
	output := &cliLSPOutput{}
	var stderr bytes.Buffer
	done := make(chan int, 1)
	ctx, cancel := context.WithTimeout(context.Background(), 30 * time.Second)
	defer cancel()
	go func() {
		done <- RunContext(ctx, arguments, reader, output, &stderr)
	}()
	if _, err := writer.Write(before); err != nil {
		t.Fatal(err)
	}
	for !ready(output.String()) {
		select {
		case exitCode := <-done:
			t.Fatalf(
				"RunContext(lsp) exited before analysis completed: exit %d, stdout %q, stderr %q",
				exitCode,
				output.String(),
				stderr.String(),
			)
		case <-ctx.Done():
			t.Fatalf("timed out waiting for LSP analysis: %s", output.String())
		case <-time.After(time.Millisecond):
		}
	}
	if _, err := writer.Write(after); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	exitCode := <-done
	return output.String(), stderr.String(), exitCode
}

// TestLSPWorkspaceRerunsTransitiveDenyAfterClosedDependencyChange covers a
// closed workspace dependency that starts importing a denied module: the
// cached result of the open consumer must not hide the transitive finding.
func TestLSPWorkspaceRerunsTransitiveDenyAfterClosedDependencyChange(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeChangedCLIFile(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/editor\n\ngo 1.26.0\n",
	)
	writeChangedCLIFile(
		t,
		filepath.Join(root, ".glippy.toml"),
		"version = 1\n[lint]\npresets = []\n\n[lint.rules]\n" +
			"\"architecture/module-dependency-deny\" = \"warn\"\n\n" +
			"[[lint.policy.denied-modules]]\nmodule = \"example.com/editor/legacy\"\n" +
			"reason = \"retired\"\ntransitive = true\n",
	)
	legacyPath := filepath.Join(root, "legacy", "legacy.go")
	dependencyPath := filepath.Join(root, "dependency", "dependency.go")
	consumerPath := filepath.Join(root, "consumer", "consumer.go")
	consumer := "package consumer\n\nimport \"example.com/editor/dependency\"\n\nfunc Value() int { return dependency.Value() }\n"
	for _, path := range []string{legacyPath, dependencyPath, consumerPath} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeChangedCLIFile(t, legacyPath, "package legacy\n\nfunc Value() int { return 1 }\n")
	writeChangedCLIFile(
		t,
		dependencyPath,
		"package dependency\n\nfunc Value() int { return 1 }\n",
	)
	writeChangedCLIFile(t, consumerPath, consumer)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	runs := 0
	backend := &lspBackend{
		registry: registry,
		runPackageAnalysis: func(
			ctx context.Context,
			registry *rules.Registry,
			task lintPackageTask,
			overlay map[string][]byte,
		) (analysis.PackageResult, error) {
			runs++
			return runPackageAnalysisWithOverlay(ctx, registry, task, overlay)
		},
	}
	documents := []lsp.Document{
		{
			URI: "file://" + filepath.ToSlash(consumerPath),
			Path: consumerPath,
			Version: 1,
			Text: []byte(consumer),
		},
	}
	messages := func() []string {
		t.Helper()
		results, err := backend.AnalyzeWorkspace(context.Background(), documents)
		if err != nil {
			t.Fatal(err)
		}
		if results[0].Err != nil {
			t.Fatal(results[0].Err)
		}
		var found []string
		for _, diagnostic := range results[0].Analysis.Diagnostics {
			found = append(found, diagnostic.Message)
		}
		return found
	}
	if got := messages(); len(got) != 0 {
		t.Fatalf("initial diagnostics = %q", got)
	}
	writeChangedCLIFile(
		t,
		dependencyPath,
		"package dependency\n\nimport \"example.com/editor/legacy\"\n\n" +
			"//go:noinline\nfunc Value() int { return legacy.Value() }\n",
	)
	if err := backend.WorkspaceFilesChanged(
		context.Background(),
		lsp.WorkspaceFileChanges{Paths: []string{dependencyPath}},
	);
		err != nil {
		t.Fatal(err)
	}
	got := messages()
	if len(got) != 1 ||
		!strings.Contains(got[0], "brings in denied module example.com/editor/legacy") {
		t.Fatalf("diagnostics after the dependency change = %q", got)
	}
	if runs != 2 {
		t.Fatalf("package runs = %d, want a rerun after the dependency change", runs)
	}
}

// TestLSPWorkspaceRerunsPackageWhenAncestorDirectoryChanges covers the
// package that reports for a matching directory without Go files: the
// cached result reruns when that directory gains a required subpackage, and
// when an earlier subdirectory moves the report to another package.
func TestLSPWorkspaceRerunsPackageWhenAncestorDirectoryChanges(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeChangedCLIFile(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/editor\n\ngo 1.26.0\n",
	)
	writeChangedCLIFile(
		t,
		filepath.Join(root, ".glippy.toml"),
		"version = 1\n[lint]\npresets = []\n\n[lint.rules]\n" +
			"\"architecture/package-layout\" = \"warn\"\n\n" +
			"[[lint.policy.package-layouts]]\npattern = \"example.com/editor/{package}\"\n" +
			"required-subpackages = [\"domain\"]\n",
	)
	path := filepath.Join(root, "orders", "adapter", "adapter.go")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	sourceText := "package adapter\n\nconst Value = 1\n"
	writeChangedCLIFile(t, path, sourceText)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	runs := 0
	backend := &lspBackend{
		registry: registry,
		runPackageAnalysis: func(
			ctx context.Context,
			registry *rules.Registry,
			task lintPackageTask,
			overlay map[string][]byte,
		) (analysis.PackageResult, error) {
			runs++
			return runPackageAnalysisWithOverlay(ctx, registry, task, overlay)
		},
	}
	documents := []lsp.Document{
		{
			URI: "file://" + filepath.ToSlash(path),
			Path: path,
			Version: 1,
			Text: []byte(sourceText),
		},
	}
	findings := func() int {
		t.Helper()
		results, err := backend.AnalyzeWorkspace(context.Background(), documents)
		if err != nil {
			t.Fatal(err)
		}
		if results[0].Err != nil {
			t.Fatal(results[0].Err)
		}
		return len(results[0].Analysis.Diagnostics)
	}
	if got := findings(); got != 1 || runs != 1 {
		t.Fatalf("initial findings = %d, runs = %d", got, runs)
	}
	if got := findings(); got != 1 || runs != 1 {
		t.Fatalf("unchanged findings = %d, runs = %d, want the cached result", got, runs)
	}
	if err := os.Mkdir(filepath.Join(root, "orders", "aaa"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeChangedCLIFile(t, filepath.Join(root, "orders", "aaa", "aaa.go"), "package aaa\n")
	if got := findings(); got != 0 || runs != 2 {
		t.Fatalf("findings after an earlier subdirectory = %d, runs = %d", got, runs)
	}
	if err := os.RemoveAll(filepath.Join(root, "orders", "aaa")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, "orders", "domain"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := findings(); got != 0 || runs != 3 {
		t.Fatalf("findings after adding domain = %d, runs = %d", got, runs)
	}
}

// TestLSPWorkspaceRerunsPackageWhenAnEarlierSiblingGainsAPackage covers an
// earlier sibling of the reporting package that leads to no package: when a
// Go file appears in it the report moves there, so the cached result reruns,
// and it reruns again when the file goes.
func TestLSPWorkspaceRerunsPackageWhenAnEarlierSiblingGainsAPackage(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeChangedCLIFile(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/editor\n\ngo 1.26.0\n",
	)
	writeChangedCLIFile(
		t,
		filepath.Join(root, ".glippy.toml"),
		"version = 1\n[lint]\npresets = []\n\n[lint.rules]\n" +
			"\"architecture/package-layout\" = \"warn\"\n\n" +
			"[[lint.policy.package-layouts]]\npattern = \"example.com/editor/{package}\"\n" +
			"required-subpackages = [\"domain\"]\n",
	)
	path := filepath.Join(root, "orders", "adapter", "adapter.go")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	sourceText := "package adapter\n\nconst Value = 1\n"
	writeChangedCLIFile(t, path, sourceText)
	// A later sibling that cannot be listed is never read by the descent,
	// so it must not keep the cached result current or fail the digest.
	later := filepath.Join(root, "orders", "zzz")
	if err := os.Mkdir(later, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(later, 0o755) })
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	runs := 0
	backend := &lspBackend{
		registry: registry,
		runPackageAnalysis: func(
			ctx context.Context,
			registry *rules.Registry,
			task lintPackageTask,
			overlay map[string][]byte,
		) (analysis.PackageResult, error) {
			runs++
			return runPackageAnalysisWithOverlay(ctx, registry, task, overlay)
		},
	}
	documents := []lsp.Document{
		{
			URI: "file://" + filepath.ToSlash(path),
			Path: path,
			Version: 1,
			Text: []byte(sourceText),
		},
	}
	findings := func() int {
		t.Helper()
		results, err := backend.AnalyzeWorkspace(context.Background(), documents)
		if err != nil {
			t.Fatal(err)
		}
		if results[0].Err != nil {
			t.Fatal(results[0].Err)
		}
		return len(results[0].Analysis.Diagnostics)
	}
	if got := findings(); got != 1 || runs != 1 {
		t.Fatalf("initial findings = %d, runs = %d", got, runs)
	}
	if got := findings(); got != 1 || runs != 1 {
		t.Fatalf("unchanged findings = %d, runs = %d, want the cached result", got, runs)
	}
	if err := os.Mkdir(filepath.Join(root, "orders", "aaa"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeChangedCLIFile(t, filepath.Join(root, "orders", "aaa", "aaa_test.go"), "package aaa\n")
	if got := findings(); got != 1 || runs != 2 {
		t.Fatalf(
			"findings after a test-only earlier subdirectory = %d, runs = %d",
			got,
			runs,
		)
	}
	document := filepath.Join(root, "orders", "aaa", "doc.go")
	writeChangedCLIFile(t, document, "package aaa\n")
	if got := findings(); got != 0 || runs != 3 {
		t.Fatalf(
			"findings after the earlier subdirectory gains a package = %d, runs = %d",
			got,
			runs,
		)
	}
	if err := os.Remove(document); err != nil {
		t.Fatal(err)
	}
	if got := findings(); got != 1 || runs != 4 {
		t.Fatalf(
			"findings after the earlier subdirectory loses its package = %d, runs = %d",
			got,
			runs,
		)
	}
}

func TestLSPAncestorDirectoriesStopAtTheModuleRoot(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeChangedCLIFile(t, filepath.Join(root, "go.mod"), "module example.com/m\n")
	nested := filepath.Join(root, "a", "b")
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatal(err)
	}
	var options lintTaskOptions
	if got := lspAncestorDirectories(options, nested, &packagelayout.PackageDescent{});
		len(got) != 0 {
		t.Fatalf("ancestors without required subpackages = %v", got)
	}
	options.analysis.Policy.PackageLayouts = []policy.PackageLayoutPolicy{
		{Pattern: "example.com/m", Closed: true},
		{Pattern: "example.com/m/{package}", RequiredSubpackages: []string{"domain"}},
	}
	ancestors := lspAncestorDirectories(options, nested, &packagelayout.PackageDescent{})
	_, hasRoot := ancestors[root]
	_, hasParent := ancestors[filepath.Join(root, "a")]
	if len(ancestors) != 2 || !hasRoot || !hasParent {
		t.Fatalf("ancestors = %v", ancestors)
	}
	if got := lspAncestorDirectories(options, root, &packagelayout.PackageDescent{});
		len(got) != 0 {
		t.Fatalf("module root ancestors = %v", got)
	}
	if got := lspAncestorDirectories(
		options,
		filepath.Join(t.TempDir(), "free"),
		&packagelayout.PackageDescent{},
	);
		len(got) != 0 {
		t.Fatalf("ancestors without a module = %v", got)
	}
}

// TestLSPLayoutDirectoryDigestIgnoresWhatTheRuleIgnores covers the entries
// the go command ignores, which must not rerun a cached package, and the
// ones the rule reads, which must.
func TestLSPLayoutDirectoryDigestIgnoresWhatTheRuleIgnores(t *testing.T) {
	t.Parallel()

	directory := t.TempDir()
	digest := func(directory string) cache.Digest {
		t.Helper()
		value, err := lspLayoutDirectoryDigest(
			directory,
			"",
			&packagelayout.PackageDescent{},
		)
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	base := digest(directory)
	for _, name := range
		[]string{
			".idea/",
			"_old/",
			"testdata/",
			"a_test.go",
			"_gen.go",
			".x.go",
			"notes.txt",
		} {
		path := filepath.Join(directory, name)
		if strings.HasSuffix(name, "/") {
			if err := os.Mkdir(path, 0o755); err != nil {
				t.Fatal(err)
			}
		} else {
			writeChangedCLIFile(t, path, "package a\n")
		}
	}
	if got := digest(directory); got != base {
		t.Fatal("ignored entries changed the digest")
	}
	writeChangedCLIFile(t, filepath.Join(directory, "a.go"), "package a\n")
	withGo := digest(directory)
	if withGo == base {
		t.Fatal("a Go file did not change the digest")
	}
	if err := os.Mkdir(filepath.Join(directory, "model"), 0o755); err != nil {
		t.Fatal(err)
	}
	if digest(directory) == withGo {
		t.Fatal("a subdirectory did not change the digest")
	}
	if _, err := lspLayoutDirectoryDigest(
		filepath.Join(directory, "missing"),
		"",
		&packagelayout.PackageDescent{},
	);
		err == nil {
		t.Fatal("an unlistable directory did not return an error")
	}
}

// TestLSPLayoutDirectoryDigestWalksOnlyEarlierSiblings covers the subset of
// siblings the descent reads: a change below a later sibling, or a later
// sibling that cannot be listed, leaves the digest alone, while the same
// change below an earlier sibling changes it.
func TestLSPLayoutDirectoryDigestWalksOnlyEarlierSiblings(t *testing.T) {
	t.Parallel()

	directory := t.TempDir()
	for _, name := range []string{"aaa", "bbb", "zzz"} {
		if err := os.Mkdir(filepath.Join(directory, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	digest := func() cache.Digest {
		t.Helper()
		value, err := lspLayoutDirectoryDigest(
			directory,
			"bbb",
			&packagelayout.PackageDescent{},
		)
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	base := digest()
	writeChangedCLIFile(t, filepath.Join(directory, "zzz", "zzz.go"), "package zzz\n")
	if digest() != base {
		t.Fatal("a later sibling's package changed the digest")
	}
	unreadable := filepath.Join(directory, "zzz", "deep")
	if err := os.Mkdir(unreadable, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(
		func() {
			_ = os.Chmod(unreadable, 0o755)
		},
	)
	if digest() != base {
		t.Fatal("an unreadable later sibling changed the digest")
	}
	writeChangedCLIFile(t, filepath.Join(directory, "aaa", "aaa.go"), "package aaa\n")
	if digest() == base {
		t.Fatal("an earlier sibling's package did not change the digest")
	}
}

// TestLSPWorkspaceFilesystemIsNotCurrentAfterAStoredZeroAncestor covers an
// ancestor whose listing failed when the package was cached: the entry
// stays stale while the listing fails, and once it succeeds no listing
// matches the stored zero digest, so a sibling change reruns the package.
func TestLSPWorkspaceFilesystemIsNotCurrentAfterAStoredZeroAncestor(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	packageDirectory := filepath.Join(root, "orders", "bbb")
	if err := os.MkdirAll(packageDirectory, 0o755); err != nil {
		t.Fatal(err)
	}
	orders := filepath.Join(root, "orders")
	entry := lspWorkspacePackageEntry{ancestorDirectories: map[string]cache.Digest{orders: {}}}
	earlier := filepath.Join(orders, "aaa")
	if err := os.Mkdir(earlier, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(
		func() {
			_ = os.Chmod(earlier, 0o755)
		},
	)
	if lspWorkspaceFilesystemCurrent(entry, packageDirectory, &packagelayout.PackageDescent{}) {
		t.Fatal("an ancestor that still cannot be listed counted as current")
	}
	if err := os.Chmod(earlier, 0o755); err != nil {
		t.Fatal(err)
	}
	writeChangedCLIFile(t, filepath.Join(earlier, "aaa.go"), "package aaa\n")
	if lspWorkspaceFilesystemCurrent(entry, packageDirectory, &packagelayout.PackageDescent{}) {
		t.Fatal("a stored zero digest matched a sibling change")
	}
}
