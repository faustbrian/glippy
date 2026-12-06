package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	fixengine "github.com/faustbrian/glippy/internal/fix"
	glippyreport "github.com/faustbrian/glippy/internal/report"
	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/source"
)

func ambiguousFixRegistry(t *testing.T, extra ...rules.Rule) *rules.Registry {
	t.Helper()

	secondRule := cliAlternativeFixRule{
		cliFixRule: newCLIFixRuleFor(
			"second-fix",
			"secondTarget",
			"secondary",
			rules.FixSafe,
		),
		secondSafety: rules.FixSuggestion,
	}
	secondRule.metadata.Fixes = append(
		secondRule.metadata.Fixes,
		rules.FixMetadata{
			Name: "alternative",
			Description: "replace the target call with an alternative",
			Safety: rules.FixSuggestion,
		},
	)
	registry, err := rules.NewRegistry(append(extra, secondRule)...)
	if err != nil {
		t.Fatal(err)
	}
	return registry
}

func runAmbiguousFixWithReporter(t *testing.T, reporter glippyreport.Format) (string, string, int) {
	t.Helper()

	path := filepath.Join(t.TempDir(), "z.go")
	if err := os.WriteFile(
		path,
		[]byte("package sample\nfunc second(){secondTarget()}\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	exitCode := runLintFix(
		context.Background(),
		lintInvocation{
			fix: true,
			fixSuggestions: true,
			paths: []string{path},
			reporter: reporter,
		},
		&stdout,
		&stderr,
		ambiguousFixRegistry(t),
	)
	return stdout.String(), stderr.String(), exitCode
}

func TestRunLintFixGitHubReportsAmbiguousRejectedFixes(t *testing.T) {
	t.Parallel()

	stdout, stderr, exitCode := runAmbiguousFixWithReporter(t, glippyreport.GitHub)
	for _, want := range
		[]string{
			"title=second-fix::",
			"title=fix%3Aambiguous::rejected second-fix/alternative fix:",
			"title=fix%3Aambiguous::rejected second-fix/rewrite fix:",
		} {
		if !strings.Contains(stdout, want) {
			t.Errorf("runLintFix(github) lacks %q in\n%s", want, stdout)
		}
	}
	if exitCode != ExitFindings || stderr != "" {
		t.Fatalf("runLintFix(github) exit = %d, stderr = %q", exitCode, stderr)
	}
}

func TestRunLintFixSARIFReportsAmbiguousRejectedFixes(t *testing.T) {
	t.Parallel()

	stdout, stderr, exitCode := runAmbiguousFixWithReporter(t, glippyreport.SARIF)
	var decoded struct {
		Runs []struct {
			Results []struct {
				RuleID string `json:"ruleId"`
			} `json:"results"`
		} `json:"runs"`
	}
	if err := json.Unmarshal([]byte(stdout), &decoded); err != nil {
		t.Fatal(err)
	}
	counts := map[string]int{}
	for _, run := range decoded.Runs {
		for _, result := range run.Results {
			counts[result.RuleID]++
		}
	}
	if counts["second-fix"] != 1 || counts["fix:ambiguous"] != 2 {
		t.Fatalf("runLintFix(sarif) results = %v\n%s", counts, stdout)
	}
	if exitCode != ExitFindings || stderr != "" {
		t.Fatalf("runLintFix(sarif) exit = %d, stderr = %q", exitCode, stderr)
	}
}

func TestReportLintFixFailureKeepsRejectedFixesInIntegrationReports(t *testing.T) {
	t.Parallel()

	input := "package sample\nfunc run(){target()}\n"
	file, err := source.Load("/project/source.go", []byte(input))
	if err != nil {
		t.Fatal(err)
	}
	start := strings.Index(input, "target")
	executions := []lintFixExecution{
		{
			file: file,
			outcome: glippyreport.LintFixOutcome{
				Path: file.Path(),
				SourceDigest: file.Digest(),
				Status: glippyreport.LintFileConflict,
				Rejected: []fixengine.Rejection{
					{
						RuleID: "call-rule",
						FixName: "rewrite",
						Range: source.Range{
							Start: start,
							End: start + len("target"),
						},
						Reason: fixengine.RejectionStaleSource,
						Message: "source changed before atomic replacement",
					},
				},
			},
		},
		{file: file},
	}
	var stdout bytes.Buffer
	var stderr bytes.Buffer

	exitCode := reportLintFixFailure(
		lintInvocation{fix: true, reporter: glippyreport.GitHub},
		&stdout,
		&stderr,
		ExitFilesystemError,
		executions,
		errors.New("write failed"),
	)

	want := "::warning file=/project/source.go,line=2,col=12,endLine=2,endColumn=18,title=fix%3Astale-source::rejected call-rule/rewrite fix: source changed before atomic replacement\n" +
		"::error title=glippy::write failed\n"
	if stdout.String() != want || exitCode != ExitFilesystemError || stderr.Len() != 0 {
		t.Fatalf(
			"reportLintFixFailure() exit = %d, stdout =\n%s\nwant:\n%s\nstderr = %q",
			exitCode,
			stdout.String(),
			want,
			stderr.String(),
		)
	}
}

func TestRunLintFixGitHubKeepsRejectedFixAtOriginalPositionWhenOtherFixMovesCode(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "sample.go")
	if err := os.WriteFile(
		path,
		[]byte("package sample\nfunc run(){target(); secondTarget()}\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	exitCode := runLintFix(
		context.Background(),
		lintInvocation{
			fix: true,
			fixSuggestions: true,
			paths: []string{path},
			reporter: glippyreport.GitHub,
		},
		&stdout,
		&stderr,
		ambiguousFixRegistry(
			t,
			newCLIFixRuleFor("first-fix", "target", "primary", rules.FixSafe),
		),
	)

	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	wantSource := "package sample\n\nfunc run() {\n\tprimary()\n\tsecondTarget()\n}\n"
	if string(got) != wantSource {
		t.Fatalf("runLintFix(mixed) source = %q, want %q", got, wantSource)
	}
	lines := strings.Split(strings.TrimSuffix(stdout.String(), "\n"), "\n")
	want := []string{
		"::warning file=" +
			path +
			",line=5,col=2,endLine=5,endColumn=16,title=second-fix::",
		"::warning file=" +
			path +
			",line=2,col=22,endLine=2,endColumn=36,title=fix%3Aambiguous::rejected second-fix/alternative fix:",
		"::warning file=" +
			path +
			",line=2,col=22,endLine=2,endColumn=36,title=fix%3Aambiguous::rejected second-fix/rewrite fix:",
	}
	if len(lines) != len(want) {
		t.Fatalf("runLintFix(mixed) stdout =\n%s", stdout.String())
	}
	for index, prefix := range want {
		if !strings.HasPrefix(lines[index], prefix) {
			t.Errorf(
				"runLintFix(mixed) line %d = %q, want prefix %q",
				index,
				lines[index],
				prefix,
			)
		}
	}
	if exitCode != ExitFindings || stderr.Len() != 0 {
		t.Fatalf("runLintFix(mixed) exit = %d, stderr = %q", exitCode, stderr.String())
	}
}
