package cli

import (
	"bytes"
	"context"
	"encoding/json"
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
			rootHelp +
			"\n" +
			strings.TrimSuffix(
				whyLines(t, "unreachable-from-main", false, 0) +
					onlyLevelLines(
						"unreachable-from-main",
						"warn",
						"`[lint.rules]`",
						filepath.Join(root, ".glippy.toml"),
					),
				"\n",
			),
		helper +
			":11:6: warn[unreachable-from-main]" +
			all +
			": function DeadEntry is not reachable from any main package" +
			reachHelp,
		helper +
			":19:6: warn[unused-identifier]" +
			all +
			": function deadHelper is unused" +
			unusedHelp +
			"\n" +
			strings.TrimSuffix(
				whyLines(t, "unused-identifier", false, 0) +
					onlyLevelLines(
						"unused-identifier",
						"warn",
						"`[lint.rules]`",
						filepath.Join(root, ".glippy.toml"),
					),
				"\n",
			),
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
		"stop_windows.go": "package stop\n\nfunc stop() { panic(\"windows\") }\n\nfunc Windows() {\n\thalt()\n\twork()\n}\n\nfunc halt() { panic(\"halt\") }\n",
		"stop_other.go": "//go:build !windows\n\npackage stop\n\nfunc stop() {}\n",
	}
	for name, content := range files {
		writeChangedCLIFile(t, filepath.Join(root, name), content)
	}
	windowsTarget := "\n[[analysis.targets]]\ngoos = \"windows\"\ngoarch = \"amd64\"\n"
	path := filepath.Join(root, "stop.go")
	// halt is unexported and referenced only from its own windows file, so
	// its no-return fact still reaches that caller.
	windowsPath := filepath.Join(root, "stop_windows.go")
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
	// stop is defined in a GOOS-suffixed file, so its no-return fact is
	// withheld from the shared caller in stop.go on every target, even
	// when windows is the only one configured (DEVELOP-7410). Line 5 is
	// therefore not reported; applying facts that every configured target
	// agrees on would report it again (DEVELOP-7438).
	if exitCode, stdout, stderr := lint(windowsTarget);
		exitCode != ExitFindings ||
			!strings.Contains(stdout, path + ":10:2: ") ||
			!strings.Contains(stdout, windowsPath + ":7:2: ") ||
			strings.Contains(stdout, path + ":5:2: ") ||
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
	// Line 5 stays unreported after DEVELOP-7438 too, because linux and
	// windows disagree about stop.
	if exitCode != ExitFindings ||
		!strings.HasPrefix(stdout, want) ||
		!strings.Contains(
			stdout,
			windowsPath + ":7:2: warn[unreachable-code][windows/amd64]: ",
		) ||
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

// writeWindowsMainModule writes an application whose only main package
// builds only on Windows, so a Linux target loads no main package.
func writeWindowsMainModule(t *testing.T) (string, string) {
	t.Helper()
	root := t.TempDir()
	files := map[string]string{
		"go.mod": "module example.com/app\n\ngo 1.26.0\n",
		"cmd/app/main_windows.go": "package main\n\nimport \"example.com/app/internal/helper\"\n\nfunc main() { helper.Run() }\n",
		"internal/helper/helper.go": "package helper\n\nfunc Run() {}\n\nfunc Dead() {}\n",
	}
	for name, content := range files {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		writeChangedCLIFile(t, path, content)
	}
	helper := filepath.Join(root, "internal", "helper", "helper.go")
	want := helper +
		":1:9: warn[unreachable-from-main][windows/amd64]: " +
		`configured root "example.com/app/internal/helper.Missing" matches no function in this package` +
		"\n  help: correct or remove the entry in the rule's roots option\n" +
		whyLines(t, "unreachable-from-main", false, 0) +
		onlyLevelLines(
			"unreachable-from-main",
			"warn",
			"`[lint.rules]`",
			filepath.Join(root, ".glippy.toml"),
		) +
		helper +
		":5:6: warn[unreachable-from-main][windows/amd64]: " +
		"function Dead is not reachable from any main package" +
		"\n  help: remove the unreachable function, or list it in the rule's roots option when it is reached another way\n"
	return root, want
}

const windowsMainRules = "\n[lint.rules]\nunreachable-from-main = \"warn\"\n\n" +
	"[lint.rule-options.unreachable-from-main]\n" +
	"roots = [\"example.com/app/internal/helper.Missing\"]\n"

func TestRunLintTargetMatrixIgnoresTargetsWithoutMainPackage(t *testing.T) {
	t.Parallel()

	root, want := writeWindowsMainModule(t)
	linux := "\n[[analysis.targets]]\ngoos = \"linux\"\ngoarch = \"amd64\"\n"
	windows := "\n[[analysis.targets]]\ngoos = \"windows\"\ngoarch = \"amd64\"\n"
	for _, targets := range []string{windows, linux + windows} {
		exitCode, stdout, stderr := runDeadCodeMatrixLint(
			t,
			root,
			"version = 1\n" + targets + windowsMainRules,
		)
		if exitCode != ExitFindings || stdout != want || stderr != "" {
			t.Fatalf(
				"runLintCheck(targets %q) = exit %d\nstdout:\n%q\nwant:\n%q\nstderr %q",
				targets,
				exitCode,
				stdout,
				want,
				stderr,
			)
		}
	}
}

func TestRunLintTargetMatrixKeepsAbstentionsOfFilesWithTheRuleOff(t *testing.T) {
	t.Parallel()

	root, want := writeWindowsMainModule(t)
	// This run has no --only, so the rule-level help needs no --only change.
	want = strings.ReplaceAll(want, " and leave it out of `--only`", "")
	writeChangedCLIFile(
		t,
		filepath.Join(root, "internal", "helper", "other.go"),
		"package helper\n",
	)
	configurationPath := filepath.Join(root, ".glippy.toml")
	writeChangedCLIFile(
		t,
		configurationPath,
		"version = 1\n\n[[analysis.targets]]\ngoos = \"linux\"\ngoarch = \"amd64\"\n" +
			"\n[[analysis.targets]]\ngoos = \"windows\"\ngoarch = \"amd64\"\n" +
			windowsMainRules +
			"\n[[lint.overrides]]\npaths = [\"internal/helper/other.go\"]\n" +
			"[lint.overrides.rules]\nunreachable-from-main = \"off\"\n",
	)
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	runLintCheck(
		context.Background(),
		lintInvocation{
			configPath: configurationPath,
			paths: []string{filepath.Join(root, "...")},
			reporter: glippyreport.Short,
		},
		&stdout,
		&stderr,
		newDeadCodeMatrixRegistry(t),
	)
	for _, line := range strings.SplitAfter(strings.TrimSuffix(want, "\n"), "\n") {
		if !strings.Contains(stdout.String(), strings.TrimSuffix(line, "\n")) {
			t.Errorf(
				"runLintCheck(rule off in a sibling file) lacks %q\nstdout:\n%s\nstderr %q",
				line,
				stdout.String(),
				stderr.String(),
			)
		}
	}
}

func TestRunLintTargetMatrixCachesTargetsWithoutMainPackage(t *testing.T) {
	root, want := writeWindowsMainModule(t)
	configurationPath := filepath.Join(root, ".glippy.toml")
	writeChangedCLIFile(
		t,
		configurationPath,
		"version = 1\n\n[[analysis.targets]]\ngoos = \"linux\"\ngoarch = \"amd64\"\n" +
			"\n[[analysis.targets]]\ngoos = \"windows\"\ngoarch = \"amd64\"\n" +
			"\n[cache]\nenabled = true\n" +
			windowsMainRules,
	)
	t.Setenv("GLIPPY_CACHE_DIR", filepath.Join(t.TempDir(), "analysis-cache"))
	for run := 0; run < 2; run++ {
		var stdout bytes.Buffer
		var stderr bytes.Buffer
		exitCode := runLintCheck(
			context.Background(),
			lintInvocation{
				configPath: configurationPath,
				only: []string{"unreachable-from-main"},
				paths: []string{filepath.Join(root, "...")},
				reporter: glippyreport.Short,
				statistics: lintStatisticsJSON,
			},
			&stdout,
			&stderr,
			newDeadCodeMatrixRegistry(t),
		)
		var statistics glippyreport.LintStatistics
		if err := json.Unmarshal(stderr.Bytes(), &statistics); err != nil {
			t.Fatalf(
				"decode statistics on run %d: %v; output = %q",
				run,
				err,
				stderr.String(),
			)
		}
		if exitCode != ExitFindings || stdout.String() != want {
			t.Fatalf(
				"runLintCheck(cache run %d) = exit %d\nstdout:\n%q\nwant:\n%q",
				run,
				exitCode,
				stdout.String(),
				want,
			)
		}
		if run == 1 && statistics.Cache.Hits < 2 {
			t.Fatalf("warm cache statistics = %#v", statistics.Cache)
		}
	}
}

// TestRunLintTargetMatrixTypeErrorsDoNotAbstain pins that a target whose
// load has type errors judges nothing yet still counts, so the matrix does
// not report code that target may use.
func TestRunLintTargetMatrixTypeErrorsDoNotAbstain(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	files := map[string]string{
		"go.mod": "module example.com/app\n\ngo 1.26.0\n",
		"cmd/app/main.go": "package main\n\nimport \"example.com/app/internal/helper\"\n\nfunc main() { helper.Run() }\n",
		"cmd/app/main_windows.go": "package main\n\nimport \"example.com/app/internal/helper\"\n\n" +
			"func init() {\n\thelper.WindowsOnly()\n\tvar broken int = \"x\"\n\t_ = broken\n}\n",
		"internal/helper/helper.go": "package helper\n\nfunc Run() {}\n\nfunc WindowsOnly() {}\n",
	}
	for name, content := range files {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		writeChangedCLIFile(t, path, content)
	}
	linux := "\n[[analysis.targets]]\ngoos = \"linux\"\ngoarch = \"amd64\"\n"
	windows := "\n[[analysis.targets]]\ngoos = \"windows\"\ngoarch = \"amd64\"\n"
	rulesConfiguration := "\n[lint.rules]\nunreachable-from-main = \"warn\"\n"
	finding := "function WindowsOnly is not reachable from any main package"
	_, stdout, _ := runDeadCodeMatrixLint(t, root, "version = 1\n" + linux + rulesConfiguration)
	if !strings.Contains(stdout, finding) {
		t.Fatalf("linux-only lint lacks %q\nstdout:\n%s", finding, stdout)
	}
	_, stdout, _ = runDeadCodeMatrixLint(
		t,
		root,
		"version = 1\n" + linux + windows + rulesConfiguration,
	)
	if strings.Contains(stdout, finding) {
		t.Fatalf(
			"matrix lint reports %q although windows has type errors\nstdout:\n%s",
			finding,
			stdout,
		)
	}
}
