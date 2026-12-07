package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	fixengine "github.com/faustbrian/glippy/internal/fix"
	glippyreport "github.com/faustbrian/glippy/internal/report"
	"github.com/faustbrian/glippy/internal/rules"
)

func TestParseLintInvocationReadsTheFixFormatter(t *testing.T) {
	t.Parallel()

	for _, test := range
		[]struct {
			arguments []string
			want fixengine.Formatter
		}{
			{
				[]string{"lint", "--fix", "--fix-formatter=gofmt"},
				fixengine.FormatterGofmt,
			},
			{
				[]string{"lint", "--fix", "--fix-formatter", "gofmt"},
				fixengine.FormatterGofmt,
			},
			{
				[]string{"lint", "--fix-unsafe", "--fix-formatter=glippy"},
				fixengine.FormatterGlippy,
			},
		} {
		invocation, valid := parseLintInvocation(test.arguments)
		if !valid ||
			invocation.fixFormatter == nil ||
			*invocation.fixFormatter != test.want {
			t.Fatalf(
				"parseLintInvocation(%q) = %#v, %t",
				test.arguments,
				invocation,
				valid,
			)
		}
	}
	invocation, valid := parseLintInvocation([]string{"lint", "--fix"})
	if !valid || invocation.fixFormatter != nil {
		t.Fatalf("parseLintInvocation(no formatter) = %#v, %t", invocation, valid)
	}
	for _, arguments := range
		[][]string{
			{"lint", "--fix", "--fix-formatter=goimports"},
			{"lint", "--fix", "--fix-formatter="},
			{"lint", "--fix", "--fix-formatter", "goimports"},
			{"lint", "--fix", "--fix-formatter"},
			{"lint", "--fix", "--fix-formatter", "--diff"},
			{"lint", "--fix", "--fix-formatter=gofmt", "--fix-formatter=gofmt"},
			{"lint", "--fix-formatter=gofmt"},
		} {
		if _, valid := parseLintInvocation(arguments); valid {
			t.Fatalf("parseLintInvocation(%q) accepted", arguments)
		}
	}
}

// gofmtCleanFixInput is gofmt output that glippy fmt would rewrite.
const gofmtCleanFixInput = `package sample

type pair struct{ left, right int }

func square(index int) int { return index*index + 1 }

func run() {
	target()
}
`

func runFormatterFix(
	t *testing.T,
	configuration string,
	invocation lintInvocation,
) (string, string, string, int) {
	t.Helper()

	root := t.TempDir()
	path := filepath.Join(root, "source.go")
	if err := os.WriteFile(path, []byte(gofmtCleanFixInput), 0o600); err != nil {
		t.Fatal(err)
	}
	if configuration != "" {
		invocation.configPath = filepath.Join(root, ".glippy.toml")
		if err := os.WriteFile(invocation.configPath, []byte(configuration), 0o600);
			err != nil {
			t.Fatal(err)
		}
	}
	invocation.paths = []string{path}
	invocation.reporter = glippyreport.Text
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	exitCode := runLintFix(
		context.Background(),
		invocation,
		&stdout,
		&stderr,
		newCLIFixRegistry(t, rules.FixSafe),
	)
	written, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(written), stdout.String(), stderr.String(), exitCode
}

const gofmtFixedOutput = `package sample

type pair struct{ left, right int }

func square(index int) int { return index*index + 1 }

func run() {
	primary()
}
`

const glippyFixedOutput = `package sample

type pair struct {
	left, right int
}

func square(index int) int {
	return index * index + 1
}

func run() {
	primary()
}
`

func TestRunLintFixSelectsTheFixFormatter(t *testing.T) {
	t.Parallel()

	gofmt := fixengine.FormatterGofmt
	glippy := fixengine.FormatterGlippy
	for name, test := range
		map[string]struct {
			configuration string
			formatter *fixengine.Formatter
			want string
		}{
			"default": {want: glippyFixedOutput},
			"configured gofmt": {
				configuration: "version = 1\n[lint]\nfix-formatter = \"gofmt\"\n",
				want: gofmtFixedOutput,
			},
			"flag gofmt": {formatter: &gofmt, want: gofmtFixedOutput},
			"flag overrides configuration": {
				configuration: "version = 1\n[lint]\nfix-formatter = \"gofmt\"\n",
				formatter: &glippy,
				want: glippyFixedOutput,
			},
		} {
		t.Run(
			name,
			func(t *testing.T) {
				t.Parallel()

				written, stdout, stderr, exitCode := runFormatterFix(
					t,
					test.configuration,
					lintInvocation{fix: true, fixFormatter: test.formatter},
				)
				if exitCode != ExitSuccess || written != test.want || stderr != "" {
					t.Fatalf(
						"runLintFix() exit = %d, written = %q, stdout = %q, stderr = %q",
						exitCode,
						written,
						stdout,
						stderr,
					)
				}
			},
		)
	}
}

func TestRunLintFixDiffPreviewsWithTheSelectedFixFormatter(t *testing.T) {
	t.Parallel()

	gofmt := fixengine.FormatterGofmt
	written, stdout, stderr, exitCode := runFormatterFix(
		t,
		"",
		lintInvocation{fix: true, diff: true, fixFormatter: &gofmt},
	)
	if exitCode != ExitFindings ||
		written != gofmtCleanFixInput ||
		stderr != "" ||
		!strings.Contains(stdout, "-\ttarget()\n+\tprimary()\n") ||
		strings.Count(stdout, "\n-") != 1 ||
		strings.Count(stdout, "\n+") != 2 {
		t.Fatalf(
			"runLintFix(diff) exit = %d, written = %q, stdout = %q, stderr = %q",
			exitCode,
			written,
			stdout,
			stderr,
		)
	}
}

func TestConfigShowReportsTheFixFormatter(t *testing.T) {
	t.Parallel()

	root := writeFailOnProject(t, "[lint]\nfix-formatter = \"gofmt\"\n")
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	exitCode := Run([]string{"config", "show", root}, strings.NewReader(""), &stdout, &stderr)
	if exitCode != ExitSuccess ||
		stderr.Len() != 0 ||
		!strings.Contains(stdout.String(), "\nfail-on: warn\nfix-formatter: gofmt\n") {
		t.Fatalf(
			"config show = exit %d, stdout %q, stderr %q",
			exitCode,
			stdout.String(),
			stderr.String(),
		)
	}
}

func TestRunLSPCodeActionsFollowTheConfiguredFixFormatter(t *testing.T) {
	t.Parallel()

	for name, test := range
		map[string]struct {
			lintTable string
			want string
		}{
			"glippy": {
				lintTable: "[lint]\npresets = [\"pedantic\"]\n",
				want: `type pair struct {\n\tleft, right int\n}`,
			},
			"gofmt": {
				lintTable: "[lint]\npresets = [\"pedantic\"]\nfix-formatter = \"gofmt\"\n",
				want: `type pair struct{ left, right int }\n\nfunc elapsed(start time.Time) time.Duration {\n\treturn time.Since(start)\n}`,
			},
		} {
		t.Run(
			name,
			func(t *testing.T) {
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
					"version = 1\n" + test.lintTable,
				)
				path := filepath.Join(root, "source.go")
				buffer := "package sample\n\nimport \"time\"\n\ntype pair struct{ left, right int }\n\nfunc elapsed(start time.Time) time.Duration {\n\treturn time.Now().Sub(start)\n}\n"
				writeChangedCLIFile(t, path, buffer)
				uri := "file://" + filepath.ToSlash(path)
				stdout, stderr, exitCode := runCLILSPPhasesWithArguments(
					t,
					[]string{"lsp", "--fix-suggestions"},
					cliLSPFrames(
						t,
						map[string]any{
							"jsonrpc": "2.0",
							"id": 1,
							"method": "initialize",
						},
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
								"textDocument": map[string]any{
									"uri": uri,
								},
								"range": map[string]any{
									"start": map[string]any{
										"line": 7,
										"character": 0,
									},
									"end": map[string]any{
										"line": 8,
										"character": 0,
									},
								},
							},
						},
					),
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
				if exitCode != ExitSuccess ||
					stderr != "" ||
					!strings.Contains(
						stdout,
						`"title":"time-since: use-time-since [suggestion]"`,
					) ||
					!strings.Contains(stdout, test.want) {
					t.Fatalf(
						"RunContext(lsp) = exit %d, stdout %q, stderr %q",
						exitCode,
						stdout,
						stderr,
					)
				}
			},
		)
	}
}
