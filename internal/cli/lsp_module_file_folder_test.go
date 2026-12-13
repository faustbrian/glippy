package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/faustbrian/glippy/internal/lsp"
	glippyreport "github.com/faustbrian/glippy/internal/report"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

// lspFolderGoModOutcome is what glippy check ./... from a folder, or the
// editor with that workspace folder, reports for one go.mod: its findings or
// the error that stops the run.
type lspFolderGoModOutcome struct {
	findings []string
	err string
}

// writeLSPFolderLayout writes files, keyed by slash paths, below root.
func writeLSPFolderLayout(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, contents := range files {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		writeChangedCLIFile(t, path, contents)
	}
}

// checkFolderGoMod runs glippy check ./... from folder and returns its
// outcome for the go.mod at path and the number of baselined findings.
func checkFolderGoMod(
	t *testing.T,
	registry *rules.Registry,
	folder string,
	path string,
) (lspFolderGoModOutcome, int) {
	t.Helper()
	var stdout bytes.Buffer
	runLintCheck(
		context.Background(),
		lintInvocation{
			paths: []string{filepath.Join(folder, "...")},
			reporter: glippyreport.JSON,
		},
		&stdout,
		io.Discard,
		registry,
	)
	var report struct {
		Summary struct {
			Baselined int `json:"baselined"`
		} `json:"summary"`
		Diagnostics []struct {
			Path string `json:"path"`
			Message string `json:"message"`
		} `json:"diagnostics"`
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &report); err != nil {
		t.Fatalf("check report %q: %v", stdout.String(), err)
	}
	outcome := lspFolderGoModOutcome{findings: []string{}}
	for _, diagnostic := range report.Diagnostics {
		if diagnostic.Path == path {
			outcome.findings = append(outcome.findings, diagnostic.Message)
		}
	}
	if len(report.Errors) > 1 {
		t.Fatalf("check errors = %+v", report.Errors)
	}
	if len(report.Errors) == 1 {
		outcome.err = report.Errors[0].Message
	}
	return outcome, report.Summary.Baselined
}

// editorFolderGoMod analyzes the go.mod at path, open with its disk text, in
// an editor with the workspace folders in their order.
func editorFolderGoMod(
	t *testing.T,
	registry *rules.Registry,
	folders []string,
	path string,
) lspFolderGoModOutcome {
	t.Helper()
	text, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	backend := &lspBackend{registry: registry}
	backend.SetWorkspaceFolders(folders)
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
	outcome := lspFolderGoModOutcome{findings: []string{}}
	if results[0].Err != nil {
		outcome.err = results[0].Err.Error()
		return outcome
	}
	for _, diagnostic := range results[0].Analysis.Diagnostics {
		outcome.findings = append(outcome.findings, diagnostic.Message)
	}
	return outcome
}

// assertLSPFolderGoModMatchesCheck compares the editor's outcome for a go.mod
// with check ./... from the workspace folder, which must equal want.
func assertLSPFolderGoModMatchesCheck(
	t *testing.T,
	registry *rules.Registry,
	folder string,
	path string,
	want lspFolderGoModOutcome,
	wantBaselined int,
) {
	t.Helper()
	checked, baselined := checkFolderGoMod(t, registry, folder, path)
	if !slices.Equal(checked.findings, want.findings) ||
		checked.err != want.err ||
		baselined != wantBaselined {
		t.Fatalf(
			"check = %+v with %d baselined, want %+v with %d",
			checked,
			baselined,
			want,
			wantBaselined,
		)
	}
	edited := editorFolderGoMod(t, registry, []string{folder}, path)
	// An editor analysis that fails publishes the error alone, while check
	// also lists the findings it reached before the error.
	if edited.err != checked.err ||
		checked.err == "" && !slices.Equal(edited.findings, checked.findings) ||
		checked.err != "" && len(edited.findings) != 0 {
		t.Fatalf("editor = %+v, check = %+v", edited, checked)
	}
}

// lspModuleFileDenyConfiguration keeps a go.mod rule selected, so check
// still reaches the go.mod, and turns the required module off.
const lspModuleFileDenyConfiguration = "version = 1\n[lint]\npresets = []\n\n" +
	"[lint.rules]\n\"architecture/module-require\" = \"off\"\n" +
	"\"architecture/module-require-deny\" = \"warn\"\n\n" +
	"[[lint.policy.denied-modules]]\nmodule = \"example.com/denied\"\n" +
	"reason = \"retired\"\n"

// TestLSPGoModDocumentUsesFolderConfiguration covers a workspace folder
// whose check selects a configuration nested below the go.mod's own: a
// submodule checkout inside the module that turns the go.mod rule off. The
// editor applies the folder's configuration, as check from the folder does,
// whether it turns a go.mod rule off or on, and the module folder keeps the
// module's configuration.
func TestLSPGoModDocumentUsesFolderConfiguration(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeLSPFolderLayout(
		t,
		root,
		map[string]string{
			".git/HEAD": "ref: refs/heads/main\n",
			".glippy.toml": lspModuleFileSelectionConfiguration,
			"main/go.mod": "module example.com/main\n\ngo 1.26.0\n",
			"main/main.go": "package main\n",
			"main/sub/.git": "gitdir: ../../.git/modules/sub\n",
			"main/sub/sub.go": "package sub\n",
			"main/sub/.glippy.toml": lspModuleFileDenyConfiguration,
			// A module whose own configuration turns the required module off,
			// and a checkout inside it whose configuration turns it on.
			"plain/go.mod": "module example.com/plain\n\ngo 1.26.0\n",
			"plain/plain.go": "package plain\n",
			"plain/.glippy.toml": lspModuleFileDenyConfiguration,
			"plain/sub/.git": "gitdir: ../../.git/modules/plain\n",
			"plain/sub/sub.go": "package sub\n",
			"plain/sub/.glippy.toml": lspModuleFileSelectionConfiguration,
		},
	)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name string
		folder string
		module string
		want []string
	}{
		{
			name: "module folder",
			folder: "main",
			module: "main",
			want: []string{
				"architecture/module-require: example.com/main does not require " +
					"example.com/telemetry: shared observability",
			},
		},
		{
			name: "nested configuration turns a rule off",
			folder: "main/sub",
			module: "main",
			want: []string{},
		},
		{
			name: "module folder without the required module",
			folder: "plain",
			module: "plain",
			want: []string{},
		},
		{
			name: "nested configuration turns a rule on",
			folder: "plain/sub",
			module: "plain",
			want: []string{
				"architecture/module-require: example.com/plain does not require " +
					"example.com/telemetry: shared observability",
			},
		},
	}
	for _, test := range tests {
		t.Run(
			test.name,
			func(t *testing.T) {
				t.Parallel()

				assertLSPFolderGoModMatchesCheck(
					t,
					registry,
					filepath.Join(root, filepath.FromSlash(test.folder)),
					filepath.Join(root, test.module, "go.mod"),
					lspFolderGoModOutcome{findings: test.want},
					0,
				)
			},
		)
	}
}

// TestLSPGoModDocumentPrefersTheInnermostFolder covers two workspace folders
// whose checks both reach a go.mod with different configurations: the
// module and a checkout inside it that turns the go.mod rule off. In either
// order the innermost folder's check supplies the go.mod's task.
func TestLSPGoModDocumentPrefersTheInnermostFolder(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeLSPFolderLayout(
		t,
		root,
		map[string]string{
			".git/HEAD": "ref: refs/heads/main\n",
			".glippy.toml": lspModuleFileSelectionConfiguration,
			"main/go.mod": "module example.com/main\n\ngo 1.26.0\n",
			"main/main.go": "package main\n",
			"main/sub/.git": "gitdir: ../../.git/modules/sub\n",
			"main/sub/sub.go": "package sub\n",
			"main/sub/.glippy.toml": lspModuleFileDenyConfiguration,
		},
	)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	module := filepath.Join(root, "main")
	inner := filepath.Join(module, "sub")
	path := filepath.Join(module, "go.mod")
	checked, _ := checkFolderGoMod(t, registry, inner, path)
	if len(checked.findings) != 0 || checked.err != "" {
		t.Fatalf("check from the inner folder = %+v", checked)
	}
	for _, folders := range [][]string{{module, inner}, {inner, module}} {
		edited := editorFolderGoMod(t, registry, folders, path)
		if len(edited.findings) != 0 || edited.err != "" {
			t.Fatalf("editor with folders %q = %+v", folders, edited)
		}
	}
}

// TestLSPGoModDocumentFallsBackToTheModuleCheck covers a workspace folder
// whose check cannot run: a checkout inside the module with a configuration
// that does not load. The check from the go.mod's directory then supplies
// the go.mod's task and findings.
func TestLSPGoModDocumentFallsBackToTheModuleCheck(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeLSPFolderLayout(
		t,
		root,
		map[string]string{
			".git/HEAD": "ref: refs/heads/main\n",
			".glippy.toml": lspModuleFileSelectionConfiguration,
			"main/go.mod": "module example.com/main\n\ngo 1.26.0\n",
			"main/main.go": "package main\n",
			"main/broken/.git": "gitdir: ../../.git/modules/broken\n",
			"main/broken/broken.go": "package broken\n",
			"main/broken/.glippy.toml": "version = 1\n[lint\n",
		},
	)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	module := filepath.Join(root, "main")
	path := filepath.Join(module, "go.mod")
	broken, _ := checkFolderGoMod(t, registry, filepath.Join(module, "broken"), path)
	if broken.err == "" {
		t.Fatalf("check from the broken folder = %+v, want an error", broken)
	}
	checked, _ := checkFolderGoMod(t, registry, module, path)
	want := []string{
		"architecture/module-require: example.com/main does not require " +
			"example.com/telemetry: shared observability",
	}
	if !slices.Equal(checked.findings, want) || checked.err != "" {
		t.Fatalf("check from the module = %+v", checked)
	}
	edited := editorFolderGoMod(t, registry, []string{filepath.Join(module, "broken")}, path)
	if !slices.Equal(edited.findings, checked.findings) || edited.err != "" {
		t.Fatalf("editor = %+v, check from the module = %+v", edited, checked)
	}
}

// TestLSPGoModDocumentUsesFolderBaseline covers a go.work member whose
// go.mod finding is in the workspace baseline. From the member folder the
// editor and check both apply the workspace baseline through the member's
// baseline root. From a submodule checkout inside the member, check's
// baseline is the checkout's, which cannot hold the member's go.mod, and the
// editor reports the same error instead of the workspace baseline.
func TestLSPGoModDocumentUsesFolderBaseline(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	configuration := lspModuleFileSelectionConfiguration
	writeLSPFolderLayout(
		t,
		root,
		map[string]string{
			".git/HEAD": "ref: refs/heads/main\n",
			"work/go.work": "go 1.26.0\n\nuse ./member\n",
			"work/.glippy.toml": configuration,
			"work/member/go.mod": "module example.com/member\n\ngo 1.26.0\n",
			"work/member/member.go": "package member\n",
			"work/member/sub/.git": "gitdir: ../../../.git/modules/sub\n",
			"work/member/sub/sub.go": "package sub\n",
		},
	)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	member := filepath.Join(root, "work", "member")
	if exitCode := runLintGenerateBaseline(
		context.Background(),
		lintInvocation{
			generateBaseline: ".glippy-baseline.json",
			paths: []string{filepath.Join(member, "...")},
			reporter: glippyreport.Text,
		},
		io.Discard,
		io.Discard,
		registry,
	);
		exitCode != ExitSuccess {
		t.Fatalf("runLintGenerateBaseline() exit = %d", exitCode)
	}
	baseline, err := os.ReadFile(filepath.Join(root, "work", ".glippy-baseline.json"))
	if err != nil {
		t.Fatal(err)
	}
	// The submodule checkout carries its own copy of the workspace baseline.
	writeLSPFolderLayout(
		t,
		root,
		map[string]string{
			"work/.glippy.toml": configuration +
				"\n[lint.baseline]\npath = \".glippy-baseline.json\"\n",
			"work/member/sub/.glippy-baseline.json": string(baseline),
		},
	)
	path := filepath.Join(member, "go.mod")
	tests := []struct {
		name string
		folder string
		want lspFolderGoModOutcome
		wantBaselined int
	}{
		{
			name: "member folder",
			folder: "work/member",
			want: lspFolderGoModOutcome{findings: []string{}},
			wantBaselined: 1,
		},
		{
			name: "submodule checkout in the member",
			folder: "work/member/sub",
			want: lspFolderGoModOutcome{
				findings: []string{
					"architecture/module-require: example.com/member does not " +
						"require example.com/telemetry: shared observability",
				},
				err: "baseline source path \"" +
					path +
					"\" is outside root \"" +
					filepath.Join(member, "sub") +
					"\"",
			},
		},
	}
	for _, test := range tests {
		t.Run(
			test.name,
			func(t *testing.T) {
				t.Parallel()

				assertLSPFolderGoModMatchesCheck(
					t,
					registry,
					filepath.Join(root, filepath.FromSlash(test.folder)),
					path,
					test.want,
					test.wantBaselined,
				)
			},
		)
	}
}

// TestLSPSelectedRulesReportsAnInvalidPolicy covers task options whose rule
// policy cannot resolve.
func TestLSPSelectedRulesReportsAnInvalidPolicy(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	backend := &lspBackend{registry: registry}
	var options lintTaskOptions
	options.analysis.Preset = rules.PresetCorrectness
	options.analysis.Presets = []rules.Preset{rules.PresetCorrectness}
	if selected, err := backend.selectedRules(options); err == nil {
		t.Fatalf("selectedRules() = %v, want an error", selected)
	}
}
