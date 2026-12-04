package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	glippyreport "github.com/faustbrian/glippy/internal/report"
	"github.com/faustbrian/glippy/internal/baseline"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

const deadCodeMatrixTargets = `
[[analysis.targets]]
goos = "linux"
goarch = "amd64"

[[analysis.targets]]
goos = "windows"
goarch = "amd64"

[[analysis.targets]]
goos = "linux"
goarch = "amd64"
tags = ["integration"]

[[analysis.targets]]
goos = "linux"
goarch = "amd64"
cgo-enabled = true
`

const deadCodeMatrixRules = `
[lint.rules]
unused-identifier = "warn"
unreachable-from-main = "warn"

[lint.rule-options.unreachable-from-main]
roots = [
	"example.com/app/internal/helper.Missing",
	"example.com/app/internal/helper.WindowsRoot",
]
`

// writeDeadCodeMatrixModule writes an application whose helpers are used only
// under Windows, the integration tag, or cgo, next to helpers no target uses.
func writeDeadCodeMatrixModule(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	files := map[string]string{
		"go.mod": "module example.com/app\n\ngo 1.26.0\n",
		"cmd/app/main.go": `package main

import "example.com/app/internal/helper"

func main() { helper.Run() }
`,
		"cmd/app/main_windows.go": `package main

import "example.com/app/internal/helper"

func init() { helper.WindowsEntry() }
`,
		"cmd/app/main_integration.go": `//go:build integration

package main

import "example.com/app/internal/helper"

func init() { helper.TagEntry() }
`,
		"cmd/app/main_cgo.go": `//go:build cgo

package main

import "example.com/app/internal/helper"

func init() { helper.CgoEntry() }
`,
		"internal/helper/helper.go": `package helper

func Run() { platform() }

func WindowsEntry() {}

func TagEntry() {}

func CgoEntry() {}

func DeadEntry() {}

func windowsHelper() {}

func tagHelper() {}

func cgoHelper() {}

func deadHelper() {}
`,
		"internal/helper/platform_windows.go": `package helper

func platform() {
	windowsHelper()
	windowsOnlyUsed()
}

func windowsOnlyUsed() {}

func windowsOnlyUnused() {}

func WindowsRoot() {}
`,
		"internal/helper/platform_other.go": `//go:build !windows

package helper

func platform() {}
`,
		"internal/helper/integration.go": `//go:build integration

package helper

func init() { tagHelper() }
`,
		"internal/helper/cgo.go": `//go:build cgo

package helper

func init() { cgoHelper() }
`,
	}
	for name, content := range files {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		writeChangedCLIFile(t, path, content)
	}
	return root
}

func newDeadCodeMatrixRegistry(t *testing.T) *rules.Registry {
	t.Helper()
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	return registry
}

func runDeadCodeMatrixLint(t *testing.T, root string, configuration string) (int, string, string) {
	t.Helper()
	configurationPath := filepath.Join(root, ".glippy.toml")
	writeChangedCLIFile(t, configurationPath, configuration)
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	exitCode := runLintCheck(
		context.Background(),
		lintInvocation{
			configPath: configurationPath,
			only: []string{"unused-identifier", "unreachable-from-main"},
			paths: []string{filepath.Join(root, "...")},
			reporter: glippyreport.Short,
		},
		&stdout,
		&stderr,
		newDeadCodeMatrixRegistry(t),
	)
	return exitCode, stdout.String(), stderr.String()
}

func TestRunLintTargetMatrixIntersectsDeadCodeFindings(t *testing.T) {
	t.Parallel()

	root := writeDeadCodeMatrixModule(t)
	exitCode, stdout, stderr := runDeadCodeMatrixLint(
		t,
		root,
		"version = 1\n" + deadCodeMatrixTargets + deadCodeMatrixRules,
	)
	all := "[linux/amd64,linux/amd64+cgo,linux/amd64+tags=integration,windows/amd64]"
	helper := filepath.Join(root, "internal", "helper", "helper.go")
	windows := filepath.Join(root, "internal", "helper", "platform_windows.go")
	rootHelp := "\n  help: correct or remove the entry in the rule's roots option"
	reachHelp := "\n  help: remove the unreachable function, or list it in the rule's roots option when it is reached another way"
	unusedHelp := "\n  help: remove the unused function or use it"
	want := []string{
		helper +
			":1:9: warn[unreachable-from-main]" +
			all +
			`: configured root "example.com/app/internal/helper.Missing" matches no function in this package` +
			rootHelp,
		helper +
			":11:6: warn[unreachable-from-main]" +
			all +
			": function DeadEntry is not reachable from any main package" +
			reachHelp,
		helper +
			":19:6: warn[unused-identifier]" +
			all +
			": function deadHelper is unused" +
			unusedHelp,
		windows +
			":10:6: warn[unused-identifier][windows/amd64]: function windowsOnlyUnused is unused" +
			unusedHelp,
	}
	if exitCode != ExitFindings || stdout != strings.Join(want, "\n") + "\n" || stderr != "" {
		t.Fatalf(
			"runLintCheck(dead-code matrix) = exit %d\nstdout:\n%q\nwant:\n%q\nstderr %q",
			exitCode,
			stdout,
			strings.Join(want, "\n"),
			stderr,
		)
	}
}

func TestRunLintSingleTargetReportsHelpersOtherTargetsUse(t *testing.T) {
	t.Parallel()

	root := writeDeadCodeMatrixModule(t)
	exitCode, stdout, stderr := runDeadCodeMatrixLint(
		t,
		root,
		"version = 1\n\n[[analysis.targets]]\ngoos = \"linux\"\ngoarch = \"amd64\"\n" +
			deadCodeMatrixRules,
	)
	for _, want := range
		[]string{
			`configured root "example.com/app/internal/helper.WindowsRoot" matches no function`,
			"function WindowsEntry is not reachable from any main package",
			"function TagEntry is not reachable from any main package",
			"function CgoEntry is not reachable from any main package",
			"function windowsHelper is unused",
			"function tagHelper is unused",
			"function cgoHelper is unused",
			"function deadHelper is unused",
		} {
		if !strings.Contains(stdout, want) {
			t.Errorf("single-target lint does not report %q", want)
		}
	}
	if exitCode != ExitFindings || stderr != "" {
		t.Fatalf(
			"runLintCheck(single target) = exit %d, stdout %q, stderr %q",
			exitCode,
			stdout,
			stderr,
		)
	}
}

func TestRunLintTargetMatrixKeepsSuppressionThatOneTargetUses(t *testing.T) {
	t.Parallel()

	root := writeDeadCodeMatrixModule(t)
	helper := filepath.Join(root, "internal", "helper", "helper.go")
	source, err := os.ReadFile(helper)
	if err != nil {
		t.Fatal(err)
	}
	suppressed := strings.
		NewReplacer(
			"func windowsHelper() {}",
			"//glippy:ignore unused-identifier -- used on Windows\nfunc windowsHelper() {}",
			"func deadHelper() {}",
			"//glippy:ignore unused-identifier -- kept for a later release\nfunc deadHelper() {}",
			"func Run() {",
			"//glippy:ignore unused-identifier -- nothing to suppress\nfunc Run() {",
		).
		Replace(string(source))
	writeChangedCLIFile(t, helper, suppressed)
	exitCode, stdout, stderr := runDeadCodeMatrixLint(
		t,
		root,
		"version = 1\n" + deadCodeMatrixTargets + deadCodeMatrixRules,
	)
	if exitCode != ExitFindings ||
		stderr != "" ||
		strings.Contains(stdout, "deadHelper") ||
		strings.Contains(stdout, "windowsHelper") ||
		strings.Count(stdout, "unused suppression") != 1 ||
		!strings.Contains(stdout, helper + ":3:1: ") {
		t.Fatalf(
			"runLintCheck(matrix suppressions) = exit %d\nstdout:\n%s\nstderr %q",
			exitCode,
			stdout,
			stderr,
		)
	}
}

func TestRunLintTargetMatrixBaselinesOnlyMergedDeadCode(t *testing.T) {
	t.Parallel()

	root := writeDeadCodeMatrixModule(t)
	configurationPath := filepath.Join(root, ".glippy.toml")
	configuration := "version = 1\n" + deadCodeMatrixTargets + deadCodeMatrixRules
	writeChangedCLIFile(t, configurationPath, configuration)
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	exitCode := runLintGenerateBaseline(
		context.Background(),
		lintInvocation{
			configPath: configurationPath,
			generateBaseline: "baseline.json",
			only: []string{"unused-identifier", "unreachable-from-main"},
			paths: []string{filepath.Join(root, "...")},
			reporter: glippyreport.Text,
		},
		&stdout,
		&stderr,
		newDeadCodeMatrixRegistry(t),
	)
	baselinePath := filepath.Join(root, "baseline.json")
	encoded, err := os.ReadFile(baselinePath)
	if err != nil {
		t.Fatal(err)
	}
	document, err := baseline.Parse(
		baselinePath,
		encoded,
		baseline.ParseOptions{
			KnownRules: []string{"unused-identifier", "unreachable-from-main"},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if exitCode != ExitSuccess || stderr.Len() != 0 || len(document.Entries) != 4 {
		t.Fatalf(
			"runLintGenerateBaseline(dead-code matrix) = exit %d, stderr %q, baseline %s",
			exitCode,
			stderr.String(),
			encoded,
		)
	}
	exitCode, lintOutput, lintError := runDeadCodeMatrixLint(
		t,
		root,
		configuration + "\n[lint.baseline]\npath = \"baseline.json\"\n",
	)
	if exitCode != ExitSuccess || lintOutput != "" || lintError != "" {
		t.Fatalf(
			"runLintCheck(dead-code matrix baseline) = exit %d, stdout %q, stderr %q",
			exitCode,
			lintOutput,
			lintError,
		)
	}
}

func TestRunLintTargetMatrixReportsBaselineEntriesTheMergeDrops(t *testing.T) {
	t.Parallel()

	root := writeDeadCodeMatrixModule(t)
	configurationPath := filepath.Join(root, ".glippy.toml")
	writeChangedCLIFile(
		t,
		configurationPath,
		"version = 1\n\n[[analysis.targets]]\ngoos = \"linux\"\ngoarch = \"amd64\"\n" +
			deadCodeMatrixRules,
	)
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	if exitCode := runLintGenerateBaseline(
		context.Background(),
		lintInvocation{
			configPath: configurationPath,
			generateBaseline: "baseline.json",
			only: []string{"unused-identifier", "unreachable-from-main"},
			paths: []string{filepath.Join(root, "...")},
			reporter: glippyreport.Text,
		},
		&stdout,
		&stderr,
		newDeadCodeMatrixRegistry(t),
	);
		exitCode != ExitSuccess || stderr.Len() != 0 {
		t.Fatalf(
			"runLintGenerateBaseline(linux) = exit %d, stderr %q",
			exitCode,
			stderr.String(),
		)
	}
	exitCode, lintOutput, lintError := runDeadCodeMatrixLint(
		t,
		root,
		"version = 1\n" +
			deadCodeMatrixTargets +
			deadCodeMatrixRules +
			"\n[lint.baseline]\npath = \"baseline.json\"\n",
	)
	if exitCode != ExitFindings ||
		lintError != "" ||
		!strings.Contains(lintOutput, "windowsOnlyUnused is unused") ||
		strings.Count(lintOutput, "baseline[stale]") != 7 {
		t.Fatalf(
			"runLintCheck(stale matrix baseline) = exit %d\nstdout:\n%s\nstderr %q",
			exitCode,
			lintOutput,
			lintError,
		)
	}
}

func TestRunLintOneTargetMatrixMatchesBaseSelection(t *testing.T) {
	t.Parallel()

	root := writeDeadCodeMatrixModule(t)
	baseExit, baseOutput, baseError := runDeadCodeMatrixLint(
		t,
		root,
		"version = 1\n\n[analysis]\ngoos = \"windows\"\ngoarch = \"amd64\"\ncgo-enabled = false\n" +
			deadCodeMatrixRules,
	)
	matrixExit, matrixOutput, matrixError := runDeadCodeMatrixLint(
		t,
		root,
		"version = 1\n\n[[analysis.targets]]\ngoos = \"windows\"\ngoarch = \"amd64\"\n" +
			deadCodeMatrixRules,
	)
	untagged := strings.ReplaceAll(matrixOutput, "[windows/amd64]", "")
	if baseExit != ExitFindings ||
		matrixExit != baseExit ||
		baseError != "" ||
		matrixError != "" ||
		untagged != baseOutput {
		t.Fatalf(
			"one-target matrix = exit %d\n%s\nbase selection = exit %d\n%s",
			matrixExit,
			matrixOutput,
			baseExit,
			baseOutput,
		)
	}
}

func TestRunLintTargetMatrixIntersectsUnreachableCode(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	files := map[string]string{
		"go.mod": "module example.com/stop\n\ngo 1.26.0\n",
		"stop.go": "package stop\n\nfunc Run() {\n\tstop()\n\twork()\n}\n\nfunc Always() {\n\tpanic(\"done\")\n\twork()\n}\n\nfunc work() {}\n",
		"stop_windows.go": "package stop\n\nfunc stop() { panic(\"windows\") }\n",
		"stop_other.go": "//go:build !windows\n\npackage stop\n\nfunc stop() {}\n",
	}
	for name, content := range files {
		writeChangedCLIFile(t, filepath.Join(root, name), content)
	}
	windowsTarget := "\n[[analysis.targets]]\ngoos = \"windows\"\ngoarch = \"amd64\"\n"
	path := filepath.Join(root, "stop.go")
	lint := func(targets string) (int, string, string) {
		configurationPath := filepath.Join(root, ".glippy.toml")
		writeChangedCLIFile(t, configurationPath, "version = 1\n" + targets)
		var stdout bytes.Buffer
		var stderr bytes.Buffer
		exitCode := runLintCheck(
			context.Background(),
			lintInvocation{
				configPath: configurationPath,
				only: []string{"unreachable-code"},
				paths: []string{filepath.Join(root, "...")},
				reporter: glippyreport.Short,
			},
			&stdout,
			&stderr,
			newDeadCodeMatrixRegistry(t),
		)
		return exitCode, stdout.String(), stderr.String()
	}
	if exitCode, stdout, stderr := lint(windowsTarget);
		exitCode != ExitFindings ||
			!strings.Contains(stdout, path + ":5:2: ") ||
			stderr != "" {
		t.Fatalf(
			"runLintCheck(windows only) = exit %d\nstdout:\n%s\nstderr %q",
			exitCode,
			stdout,
			stderr,
		)
	}
	exitCode, stdout, stderr := lint(
		"\n[[analysis.targets]]\ngoos = \"linux\"\ngoarch = \"amd64\"\n" + windowsTarget,
	)
	want := path +
		":10:2: warn[unreachable-code][linux/amd64,windows/amd64]: unreachable code\n"
	if exitCode != ExitFindings ||
		!strings.HasPrefix(stdout, want) ||
		strings.Contains(stdout, ":5:2:") ||
		stderr != "" {
		t.Fatalf(
			"runLintCheck(unreachable-code matrix) = exit %d\nstdout:\n%s\nstderr %q",
			exitCode,
			stdout,
			stderr,
		)
	}
}
