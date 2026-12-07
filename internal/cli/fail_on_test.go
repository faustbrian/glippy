package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/policy"
	glippyreport "github.com/faustbrian/glippy/internal/report"
	"github.com/faustbrian/glippy/internal/rules"
)

func writeFailOnProject(t *testing.T, lintTable string) string {
	t.Helper()
	root := t.TempDir()
	files := map[string]string{
		"go.mod": "module example.com/failon\n\ngo 1.26.0\n",
		".glippy.toml": "version = 1\n" + lintTable,
		"sample.go": `package sample

import "regexp"

func match(values []string) {
	for _, value := range values {
		regexp.MatchString("constant", value)
	}
}
`,
	}
	for name, contents := range files {
		if err := os.WriteFile(filepath.Join(root, name), []byte(contents), 0o600);
			err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func TestFailOnErrorReportsWarningsWithoutFindingsOutcome(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		lint string
		arguments []string
		wantExit int
		wantSeverity string
		wantCategory string
	}{
		{
			name: "warn diagnostics are advisory",
			lint: "[lint]\npresets = [\"performance\"]\nfail-on = \"error\"\n",
			wantExit: ExitSuccess,
			wantSeverity: "warn",
			wantCategory: "success",
		},
		{
			name: "error severity still fails",
			lint: "[lint]\npresets = []\nfail-on = \"error\"\n" +
				"[lint.rules]\nregexp-compile-in-loop = \"error\"\n",
			wantExit: ExitFindings,
			wantSeverity: "error",
			wantCategory: "findings",
		},
		{
			name: "warning escalation still fails",
			lint: "[lint]\npresets = [\"performance\"]\nfail-on = \"error\"\nwarnings-as-errors = true\n",
			wantExit: ExitFindings,
			wantSeverity: "error",
			wantCategory: "findings",
		},
		{
			name: "deny warnings on the command line still fails",
			lint: "[lint]\npresets = [\"performance\"]\nfail-on = \"error\"\n",
			arguments: []string{"-Dwarnings"},
			wantExit: ExitFindings,
			wantSeverity: "error",
			wantCategory: "findings",
		},
		{
			name: "default fail-on keeps warnings failing",
			lint: "[lint]\npresets = [\"performance\"]\n",
			wantExit: ExitFindings,
			wantSeverity: "warn",
			wantCategory: "findings",
		},
	}
	for _, test := range tests {
		test := test
		for _, command := range []string{"lint", "check"} {
			command := command
			t.Run(
				test.name + "/" + command,
				func(t *testing.T) {
					t.Parallel()
					root := writeFailOnProject(t, test.lint)
					arguments := append([]string{command}, test.arguments...)
					arguments = append(
						arguments,
						"--reporter=json",
						filepath.Join(root, "sample.go"),
					)
					var stdout bytes.Buffer
					var stderr bytes.Buffer
					exitCode := Run(
						arguments,
						strings.NewReader(""),
						&stdout,
						&stderr,
					)
					if exitCode != test.wantExit || stderr.Len() != 0 {
						t.Fatalf(
							"Run(%q) = exit %d, stdout %q, stderr %q",
							arguments,
							exitCode,
							stdout.String(),
							stderr.String(),
						)
					}
					var report struct {
						Outcome struct {
							Category string `json:"category"`
							ExitCode int `json:"exit_code"`
						} `json:"outcome"`
						Diagnostics []glippyreport.LintDiagnostic `json:"diagnostics"`
					}
					if err := json.Unmarshal(stdout.Bytes(), &report);
						err != nil {
						t.Fatalf("decode %s JSON: %v", command, err)
					}
					if report.Outcome.Category != test.wantCategory ||
						report.Outcome.ExitCode != test.wantExit ||
						len(report.Diagnostics) != 1 ||
						report.Diagnostics[0].RuleID !=
							"regexp-compile-in-loop" ||
						string(report.Diagnostics[0].Severity) !=
							test.wantSeverity {
						t.Fatalf(
							"Run(%q) report = %s",
							arguments,
							stdout.String(),
						)
					}
				},
			)
		}
	}
}

func TestFailOnErrorAppliesToSyntaxTextRuns(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	path := filepath.Join(root, "source.go")
	if err := os.WriteFile(path, []byte("package sample\nfunc run(){target()}\n"), 0o600);
		err != nil {
		t.Fatal(err)
	}
	call, found := newCLISyntaxRegistry(t).Lookup("call-rule")
	if !found {
		t.Fatal("call-rule is not registered")
	}
	metadata := call.Metadata()
	metadata.DefaultSeverity = rules.SeverityWarn
	registry, err := rules.NewRegistry(cliSyntaxRule{metadata: metadata})
	if err != nil {
		t.Fatal(err)
	}

	for _, failOn := range []string{"error", "warn"} {
		configurationPath := filepath.Join(root, failOn + ".toml")
		if err := os.WriteFile(
			configurationPath,
			[]byte("version = 1\n[lint]\nfail-on = \"" + failOn + "\"\n"),
			0o600,
		);
			err != nil {
			t.Fatal(err)
		}
		var stdout bytes.Buffer
		var stderr bytes.Buffer
		exitCode := runLintCheck(
			context.Background(),
			lintInvocation{configPath: configurationPath, paths: []string{path}},
			&stdout,
			&stderr,
			registry,
		)
		wantExit := ExitFindings
		if failOn == "error" {
			wantExit = ExitSuccess
		}
		if exitCode != wantExit ||
			stderr.Len() != 0 ||
			!strings.Contains(stdout.String(), "warn[call-rule]") {
			t.Fatalf(
				"runLintCheck(fail-on %s) = exit %d, stdout %q, stderr %q",
				failOn,
				exitCode,
				stdout.String(),
				stderr.String(),
			)
		}
	}
}

func TestConfigShowReportsFailOnThreshold(t *testing.T) {
	t.Parallel()

	root := writeFailOnProject(t, "[lint]\nfail-on = \"error\"\n")
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	exitCode := Run([]string{"config", "show", root}, strings.NewReader(""), &stdout, &stderr)
	if exitCode != ExitSuccess ||
		stderr.Len() != 0 ||
		!strings.Contains(
			stdout.String(),
			"\nwarnings-as-errors: false\nfail-on: error\n",
		) {
		t.Fatalf(
			"config show = exit %d, stdout %q, stderr %q",
			exitCode,
			stdout.String(),
			stderr.String(),
		)
	}
}

func TestFailOnErrorKeepsEveryReporterAndNonDiagnosticFindings(t *testing.T) {
	t.Parallel()

	advisory := "[lint]\npresets = [\"performance\"]\nfail-on = \"error\"\n"
	for _, reporter := range []string{"text", "short", "github", "sarif"} {
		reporter := reporter
		for _, command := range []string{"lint", "check"} {
			command := command
			t.Run(
				reporter + "/" + command,
				func(t *testing.T) {
					t.Parallel()
					root := writeFailOnProject(t, advisory)
					var stdout bytes.Buffer
					var stderr bytes.Buffer
					exitCode := Run(
						[]string{
							command,
							"--reporter=" + reporter,
							filepath.Join(root, "sample.go"),
						},
						strings.NewReader(""),
						&stdout,
						&stderr,
					)
					if exitCode != ExitSuccess ||
						stderr.Len() != 0 ||
						!strings.Contains(
							stdout.String(),
							"regexp-compile-in-loop",
						) {
						t.Fatalf(
							"Run(%s %s) = exit %d, stdout %q, stderr %q",
							command,
							reporter,
							exitCode,
							stdout.String(),
							stderr.String(),
						)
					}
				},
			)
		}
	}

	tests := []struct {
		name string
		lint string
		source string
		arguments []string
	}{
		{
			name: "unused suppression",
			lint: advisory,
			source: "package sample\n\n//glippy:ignore regexp-compile-in-loop -- reviewed\nfunc run() {}\n",
		},
		{
			name: "error beside warn",
			lint: advisory + "[lint.rules]\nredundant-bool-comparison = \"error\"\n",
			source: `package sample

import "regexp"

func match(values []string, ready bool) bool {
	for _, value := range values {
		regexp.MatchString("constant", value)
	}
	return ready == true
}
`,
		},
		{
			name: "fix preview change",
			lint: "[lint]\npresets = [\"style\"]\nfail-on = \"error\"\n",
			source: "package sample\n\nfunc ready(value bool) bool {\n\treturn value == true\n}\n",
			arguments: []string{"--fix", "--diff"},
		},
	}
	for _, test := range tests {
		test := test
		t.Run(
			test.name,
			func(t *testing.T) {
				t.Parallel()
				root := writeFailOnProject(t, test.lint)
				path := filepath.Join(root, "sample.go")
				if err := os.WriteFile(path, []byte(test.source), 0o600);
					err != nil {
					t.Fatal(err)
				}
				arguments := append([]string{"lint"}, test.arguments...)
				arguments = append(arguments, path)
				var stdout bytes.Buffer
				var stderr bytes.Buffer
				exitCode := Run(arguments, strings.NewReader(""), &stdout, &stderr)
				if exitCode != ExitFindings || stderr.Len() != 0 {
					t.Fatalf(
						"Run(%q) = exit %d, stdout %q, stderr %q",
						arguments,
						exitCode,
						stdout.String(),
						stderr.String(),
					)
				}
			},
		)
	}
}

func TestConfigShowSummarizesPolicyAndPromotions(t *testing.T) {
	t.Parallel()

	root := writeFailOnProject(t, "[lint.policy]\nentrypoints = [\"example.com/failon/cmd\"]\n")
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	exitCode := Run([]string{"config", "show", root}, strings.NewReader(""), &stdout, &stderr)
	if exitCode != ExitSuccess ||
		stderr.Len() != 0 ||
		!strings.Contains(
			stdout.String(),
			"\nfail-on: warn\nfix-formatter: glippy\nlint.policy: configured\npath overrides:",
		) {
		t.Fatalf(
			"config show = exit %d, stdout %q, stderr %q",
			exitCode,
			stdout.String(),
			stderr.String(),
		)
	}
}

func TestWritePolicySummaryListsPromotionsInRuleOrder(t *testing.T) {
	t.Parallel()

	var output bytes.Buffer
	writePolicySummary(&output, policy.Policy{})
	if output.Len() != 0 {
		t.Fatalf("unconfigured policy summary = %q", output.String())
	}
	writePolicySummary(
		&output,
		policy.Policy{
			Promotions: map[string]policy.Promotion{
				"security/sensitive-sink": {
					Version: "1.0.0",
					Evidence: "no findings",
				},
				"lifecycle/no-init": {
					Version: "1.0.0",
					Evidence: "corpus \"clean\"",
				},
			},
		},
	)
	want := "lint.policy: configured\n" +
		"promotion lifecycle/no-init: version=1.0.0 evidence=\"corpus \\\"clean\\\"\"\n" +
		"promotion security/sensitive-sink: version=1.0.0 evidence=\"no findings\"\n"
	if output.String() != want {
		t.Fatalf("policy summary = %q, want %q", output.String(), want)
	}
}
