package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/config"
	"github.com/faustbrian/glippy/internal/rules"
	glippyreport "github.com/faustbrian/glippy/internal/report"
)

const variantMatrixTargets = "version = 1\n" +
	"\n[[analysis.targets]]\ngoos = \"linux\"\ngoarch = \"amd64\"\n" +
	"\n[[analysis.targets]]\ngoos = \"windows\"\ngoarch = \"amd64\"\n"

// runVariantMatrixLint writes files into a module and lints it for
// unreachable code under configuration.
func runVariantMatrixLint(
	t *testing.T,
	files map[string]string,
	configuration string,
) (string, int, string, string) {
	t.Helper()
	root := t.TempDir()
	files["go.mod"] = "module example.com/stop\n\ngo 1.26.0\n"
	files["stop.go"] = "package stop\n\nfunc Run() {\n\tstop()\n\twork()\n}\n\nfunc work() {}\n"
	for name, content := range files {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(root, name)), 0o755); err != nil {
			t.Fatal(err)
		}
		writeChangedCLIFile(t, filepath.Join(root, name), content)
	}
	configurationPath := filepath.Join(root, ".glippy.toml")
	writeChangedCLIFile(t, configurationPath, configuration)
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
	return root, exitCode, stdout.String(), stderr.String()
}

func TestRunLintTargetMatrixKeepsAgreeingVariantFacts(t *testing.T) {
	t.Parallel()

	stops := "package stop\n\nfunc stop() { panic(\"stop\") }\n"
	root, exitCode, stdout, stderr := runVariantMatrixLint(
		t,
		map[string]string{
			"stop_linux.go": stops,
			"stop_windows.go": stops,
			// A helper only the test variant defines, on each target.
			"halt_linux_test.go": "package stop\n\nfunc halt() { panic(\"halt\") }\n",
			"halt_windows_test.go": "package stop\n\nfunc halt() { panic(\"halt\") }\n",
			"stop_test.go": "package stop\n\nimport \"testing\"\n\n" +
				"func TestRun(t *testing.T) {\n\thalt()\n\twork()\n}\n",
			// An exported helper of an imported package.
			"exit/exit_linux.go": "package exit\n\nfunc Now() { panic(\"exit\") }\n",
			"exit/exit_windows.go": "package exit\n\nfunc Now() { panic(\"exit\") }\n",
			"cross.go": "package stop\n\nimport \"example.com/stop/exit\"\n\n" +
				"func Cross() {\n\texit.Now()\n\twork()\n}\n",
		},
		variantMatrixTargets,
	)
	for _, want := range
		[]string{
			filepath.Join(root, "stop.go") +
				":5:2: warn[unreachable-code][linux/amd64,windows/amd64]",
			filepath.Join(root, "stop_test.go") +
				":7:2: warn[unreachable-code][linux/amd64,windows/amd64]",
			filepath.Join(root, "cross.go") +
				":7:2: warn[unreachable-code][linux/amd64,windows/amd64]",
		} {
		if exitCode != ExitFindings || !strings.Contains(stdout, want) || stderr != "" {
			t.Fatalf(
				"exit %d, want %q\nstdout:\n%s\nstderr %q",
				exitCode,
				want,
				stdout,
				stderr,
			)
		}
	}
}

func TestRunLintTargetMatrixDropsDisagreeingVariantFacts(t *testing.T) {
	t.Parallel()

	for name, files := range
		map[string]map[string]string{
			"differing siblings": {
				"stop_windows.go": "package stop\n\nfunc stop() { panic(\"windows\") }\n",
				"stop_other.go": "//go:build !windows\n\npackage stop\n\nfunc stop() {}\n",
			},
			// Agreeing siblings selected by a custom tag stay withheld.
			"custom tag": {
				"stop_tagged.go": "//go:build tagged\n\npackage stop\n\nfunc stop() { panic(\"tagged\") }\n",
				"stop_untagged.go": "//go:build !tagged\n\npackage stop\n\nfunc stop() { panic(\"untagged\") }\n",
			},
		} {
		configuration := variantMatrixTargets +
			"\n[[analysis.targets]]\ngoos = \"linux\"\ngoarch = \"amd64\"\ntags = [\"tagged\"]\n"
		_, exitCode, stdout, stderr := runVariantMatrixLint(t, files, configuration)
		if exitCode != ExitSuccess || stdout != "" || stderr != "" {
			t.Errorf(
				"%s: exit %d\nstdout:\n%s\nstderr %q",
				name,
				exitCode,
				stdout,
				stderr,
			)
		}
	}
}

func TestShareTargetVariantFactsLeavesFailedTargetsAlone(t *testing.T) {
	t.Parallel()

	registry := newDeadCodeMatrixRegistry(t)
	task := lintPackageTask{
		root: filepath.Join(t.TempDir(), "missing"),
		patterns: []string{"./..."},
	}
	task.options.analysis = analysis.RunOptions{
		Preset: rules.PresetCorrectness,
		Only: []string{"unreachable-code"},
	}
	tasks := []lintPackageTask{task, task}
	if err := shareTargetVariantFacts(context.Background(), registry, tasks); err != nil {
		t.Fatal(err)
	}
	if tasks[0].options.analysis.VariantFacts != nil {
		t.Error("a target that failed to load shared variant facts")
	}
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if err := shareTargetVariantFacts(canceled, registry, tasks); err == nil {
		t.Error("a canceled run collected target facts")
	}
}

func TestRunLintTargetsStopsWhenCanceledBeforeTheRuns(t *testing.T) {
	t.Parallel()

	task := lintPackageTask{root: t.TempDir(), patterns: []string{"./..."}}
	task.options.analysis = analysis.RunOptions{
		Preset: rules.PresetCorrectness,
		Only: []string{"unreachable-code"},
	}
	task.options.buildSelection.Targets = []config.AnalysisTarget{
		{GOOS: "linux", GOARCH: "amd64"},
	}
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := runLintTargets(canceled, newDeadCodeMatrixRegistry(t), task); err == nil {
		t.Error("a canceled matrix ran")
	}
}
