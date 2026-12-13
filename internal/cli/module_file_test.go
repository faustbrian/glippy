package cli

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/gittest"
	"github.com/faustbrian/glippy/internal/lsp"
	"github.com/faustbrian/glippy/internal/policy"
	"github.com/faustbrian/glippy/internal/policy/modulefile"
	glippyreport "github.com/faustbrian/glippy/internal/report"
	"github.com/faustbrian/glippy/internal/rules"
)

const moduleFileCLIGoMod = "module example.com/gomodcli\n\ngo 1.26.0\n"

const moduleFileCLIFinding = "architecture/module-require: example.com/gomodcli does not " +
	"require example.com/telemetry: shared observability"

// newCLIModuleFileRegistry registers the typed fix rule beside a go.mod rule
// that requires the [lint.policy] required-modules.
func newCLIModuleFileRegistry(t *testing.T) *rules.Registry {
	t.Helper()
	fixRule, _ := newCLITypesFixRegistry(t, "primary").Lookup("typed-fix")
	moduleRule, err := analysis.AdaptModuleFileRule(
		func(configured policy.Policy) (modulefile.Check, error) {
			return modulefile.NewRequire(configured.RequiredModules)
		},
		rules.Metadata{
			ID: "architecture/module-require",
			Summary: "requires modules",
			Documentation: "Every main module requires the listed modules.",
			DefaultSeverity: rules.SeverityWarn,
			Presets: []rules.Preset{rules.PresetPolicy},
			MinimumGoVersion: "1.22",
			Requirement: rules.RequireTypes,
			NodeInterests: []rules.NodeKind{rules.NodeFile},
			Categories: []rules.Category{rules.CategoryMaintainability},
			Examples: []rules.Example{
				{
					Incorrect: "module example.com/m",
					Correct: "require example.com/t v1.0.0",
				},
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := rules.NewRegistry(fixRule, moduleRule)
	if err != nil {
		t.Fatal(err)
	}
	return registry
}

func writeModuleFileCLIProject(t *testing.T, extra string) (string, string) {
	t.Helper()
	root := t.TempDir()
	writeChangedCLIFile(t, filepath.Join(root, "go.mod"), moduleFileCLIGoMod)
	writeChangedCLIFile(
		t,
		filepath.Join(root, "sample.go"),
		"package sample\n\nfunc run() { target() }\n\nfunc target() {}\n\nfunc primary() {}\n",
	)
	configurationPath := filepath.Join(root, ".glippy.toml")
	writeChangedCLIFile(
		t,
		configurationPath,
		"version = 1\n[lint]\npresets = []\n\n[lint.rules]\n" +
			"typed-fix = \"warn\"\n\"architecture/module-require\" = \"warn\"\n\n" +
			"[[lint.policy.required-modules]]\nmodule = \"example.com/telemetry\"\n" +
			"reason = \"shared observability\"\n" +
			extra,
	)
	return root, configurationPath
}

func TestCheckReportsGoModFindingsWithoutFormattingGoMod(t *testing.T) {
	t.Parallel()

	root, configurationPath := writeModuleFileCLIProject(t, "")
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	exitCode := runCombinedCheck(
		context.Background(),
		checkInvocation{
			configPath: configurationPath,
			paths: []string{filepath.Join(root, "...")},
			reporter: glippyreport.Text,
		},
		&stdout,
		&stderr,
		newCLIModuleFileRegistry(t),
	)
	if exitCode != ExitFindings ||
		!strings.Contains(stdout.String(), moduleFileCLIFinding) ||
		!strings.Contains(stdout.String(), "go.mod:1:1") ||
		strings.Contains(stdout.String(), "go.mod: format differs") ||
		stderr.Len() != 0 {
		t.Fatalf(
			"check = exit %d, stdout %q, stderr %q",
			exitCode,
			stdout.String(),
			stderr.String(),
		)
	}
}

func TestBaselineCoversGoModFindings(t *testing.T) {
	t.Parallel()

	root, configurationPath := writeModuleFileCLIProject(t, "")
	registry := newCLIModuleFileRegistry(t)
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
	generated, err := os.ReadFile(filepath.Join(root, ".glippy-baseline.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(generated), `"path": "go.mod"`) ||
		!strings.Contains(string(generated), `"rule_id": "architecture/module-require"`) {
		t.Fatalf("baseline = %s", generated)
	}
	configuration, err := os.ReadFile(configurationPath)
	if err != nil {
		t.Fatal(err)
	}
	writeChangedCLIFile(
		t,
		configurationPath,
		string(configuration) + "\n[lint.baseline]\npath = \".glippy-baseline.json\"\n",
	)
	invocation.generateBaseline = ""
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	exitCode := runLintCheck(context.Background(), invocation, &stdout, &stderr, registry)
	if exitCode != ExitSuccess ||
		strings.Contains(stdout.String(), "module-require") ||
		stderr.Len() != 0 {
		t.Fatalf(
			"baselined = exit %d, stdout %q, stderr %q",
			exitCode,
			stdout.String(),
			stderr.String(),
		)
	}
}

func TestLintFixLeavesGoModUnchanged(t *testing.T) {
	t.Parallel()

	root, configurationPath := writeModuleFileCLIProject(t, "")
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	exitCode := runLintFix(
		context.Background(),
		lintInvocation{
			configPath: configurationPath,
			fix: true,
			paths: []string{filepath.Join(root, "...")},
			reporter: glippyreport.Text,
		},
		&stdout,
		&stderr,
		newCLIModuleFileRegistry(t),
	)
	fixed, err := os.ReadFile(filepath.Join(root, "sample.go"))
	if err != nil {
		t.Fatal(err)
	}
	goMod, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	if exitCode != ExitFindings ||
		!strings.Contains(string(fixed), "\tprimary()\n") ||
		string(goMod) != moduleFileCLIGoMod ||
		!strings.Contains(stdout.String(), moduleFileCLIFinding) ||
		stderr.Len() != 0 {
		t.Fatalf(
			"fix = exit %d, stdout %q, stderr %q, sample %q",
			exitCode,
			stdout.String(),
			stderr.String(),
			fixed,
		)
	}
}

// TestLSPKeepsGoModFindingsOutOfGoDocuments covers an editor session with a
// go.mod rule enabled: the package run also returns the go.mod result, and
// the Go document still gets only its own diagnostics.
func TestLSPKeepsGoModFindingsOutOfGoDocuments(t *testing.T) {
	t.Parallel()

	root, _ := writeModuleFileCLIProject(t, "")
	path := filepath.Join(root, "sample.go")
	text, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	moduleResults := 0
	backend := &lspBackend{
		registry: newCLIModuleFileRegistry(t),
		runPackageAnalysis: func(
			ctx context.Context,
			registry *rules.Registry,
			task lintPackageTask,
			overlay map[string][]byte,
		) (analysis.PackageResult, error) {
			result, err := runPackageAnalysisWithOverlay(ctx, registry, task, overlay)
			for _, file := range result.Files {
				if file.ModuleFile {
					moduleResults++
				}
			}
			return result, err
		},
	}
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
	if results[0].Err != nil {
		t.Fatal(results[0].Err)
	}
	var messages []string
	for _, diagnostic := range results[0].Analysis.Diagnostics {
		messages = append(messages, diagnostic.Message)
	}
	if moduleResults != 1 ||
		len(messages) != 1 ||
		strings.Contains(messages[0], "module-require") {
		t.Fatalf("go.mod results %d, diagnostics %q", moduleResults, messages)
	}
}

// TestBaselineKeepsDifferentMissingModulesApart covers two findings at the
// same module line: a baseline entry for one missing module must not cover a
// second one added later.
func TestBaselineKeepsDifferentMissingModulesApart(t *testing.T) {
	t.Parallel()

	root, configurationPath := writeModuleFileCLIProject(t, "")
	registry := newCLIModuleFileRegistry(t)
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
	configuration, err := os.ReadFile(configurationPath)
	if err != nil {
		t.Fatal(err)
	}
	writeChangedCLIFile(
		t,
		configurationPath,
		string(configuration) +
			"\n[[lint.policy.required-modules]]\nmodule = \"example.com/money\"\n" +
			"reason = \"shared amounts\"\n\n" +
			"[lint.baseline]\npath = \".glippy-baseline.json\"\n",
	)
	invocation.generateBaseline = ""
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	runLintCheck(context.Background(), invocation, &stdout, &stderr, registry)
	if strings.Contains(stdout.String(), "example.com/telemetry") ||
		!strings.Contains(stdout.String(), "does not require example.com/money") ||
		stderr.Len() != 0 {
		t.Fatalf("baselined = stdout %q, stderr %q", stdout.String(), stderr.String())
	}
}

// TestNewFromReportsAMissingRequirementWhenGoModChanged covers a change that
// only deletes a required line: its finding sits on the unchanged module
// line, and any change to go.mod reports it, while an unchanged go.mod does
// not.
func TestNewFromReportsAMissingRequirementWhenGoModChanged(t *testing.T) {
	t.Parallel()

	root := initializeChangedCLIRepository(t)
	if err := os.MkdirAll(filepath.Join(root, "telemetry"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeChangedCLIFile(
		t,
		filepath.Join(root, "telemetry", "go.mod"),
		"module example.com/telemetry\n\ngo 1.26.0\n",
	)
	required := "module example.com/changed\n\ngo 1.26.0\n\n" +
		"require example.com/telemetry v1.0.0\n\n" +
		"replace example.com/telemetry => ./telemetry\n"
	writeChangedCLIFile(t, filepath.Join(root, "go.mod"), required)
	writeChangedCLIFile(t, filepath.Join(root, "source.go"), "package changed\n")
	configurationPath := filepath.Join(root, ".glippy.toml")
	writeChangedCLIFile(
		t,
		configurationPath,
		"version = 1\n[lint]\npresets = []\n\n[lint.rules]\n" +
			"\"architecture/module-require\" = \"warn\"\n\n" +
			"[[lint.policy.required-modules]]\nmodule = \"example.com/telemetry\"\n" +
			"reason = \"shared observability\"\n\n" +
			"[[lint.policy.required-modules]]\nmodule = \"example.com/money\"\n" +
			"reason = \"shared amounts\"\n",
	)
	gittest.Run(t, root, "add", ".")
	gittest.Run(t, root, "commit", "-m", "chore: add go.mod baseline")
	run := func() string {
		t.Helper()
		var stdout bytes.Buffer
		var stderr bytes.Buffer
		runLintCheck(
			context.Background(),
			lintInvocation{
				configPath: configurationPath,
				newFrom: "HEAD",
				paths: []string{filepath.Join(root, "...")},
				reporter: glippyreport.Text,
			},
			&stdout,
			&stderr,
			newCLIModuleFileRegistry(t),
		)
		if stderr.Len() != 0 {
			t.Fatalf("stderr %q", stderr.String())
		}
		return stdout.String()
	}
	if got := run(); strings.Contains(got, "module-require") {
		t.Fatalf("unchanged go.mod reported %q", got)
	}
	writeChangedCLIFile(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/changed\n\ngo 1.26.0\n\n" +
			"replace example.com/telemetry => ./telemetry\n",
	)
	got := run()
	if !strings.Contains(got, "does not require example.com/telemetry") ||
		!strings.Contains(got, "does not require example.com/money") {
		t.Fatalf("changed go.mod reported %q", got)
	}
}
