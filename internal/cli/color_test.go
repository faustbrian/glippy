package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	glippyreport "github.com/faustbrian/glippy/internal/report"
	"github.com/faustbrian/glippy/internal/rules"
)

func TestParseColorFlagAcceptsEveryModeInBothForms(t *testing.T) {
	t.Parallel()

	tests := []struct {
		arguments []string
		mode colorMode
		consumed int
		matched bool
		valid bool
	}{
		{arguments: []string{"--color=auto"}, mode: colorAuto, matched: true, valid: true},
		{
			arguments: []string{"--color=always"},
			mode: colorAlways,
			matched: true,
			valid: true,
		},
		{
			arguments: []string{"--color", "never"},
			mode: colorNever,
			consumed: 1,
			matched: true,
			valid: true,
		},
		{arguments: []string{"--color=sometimes"}, matched: true},
		{arguments: []string{"--color"}},
		{arguments: []string{"--colour=always"}},
	}
	for _, test := range tests {
		mode, consumed, matched, valid := parseColorFlag(test.arguments, 0)
		if mode != test.mode ||
			consumed != test.consumed ||
			matched != test.matched ||
			valid != test.valid {
			t.Fatalf(
				"parseColorFlag(%q) = %q, %d, %v, %v",
				test.arguments,
				mode,
				consumed,
				matched,
				valid,
			)
		}
	}
}

func TestColorEnabledHonoursModeEnvironmentAndTerminal(t *testing.T) {
	t.Parallel()

	environment := func(values map[string]string) func(string) (string, bool) {
		return func(name string) (string, bool) {
			value, found := values[name]
			return value, found
		}
	}
	var pipe bytes.Buffer
	tests := []struct {
		name string
		mode colorMode
		values map[string]string
		want bool
	}{
		{
			name: "always",
			mode: colorAlways,
			values: map[string]string{"NO_COLOR": "1"},
			want: true,
		},
		{name: "never", mode: colorNever, values: map[string]string{"FORCE_COLOR": "1"}},
		{name: "pipe", mode: colorAuto},
		{
			name: "no color",
			mode: colorAuto,
			values: map[string]string{"NO_COLOR": "1", "FORCE_COLOR": "1"},
		},
		{
			name: "empty no color",
			mode: colorAuto,
			values: map[string]string{"NO_COLOR": "", "FORCE_COLOR": "1"},
			want: true,
		},
		{
			name: "clicolor force",
			mode: colorAuto,
			values: map[string]string{"CLICOLOR_FORCE": "1"},
			want: true,
		},
		{
			name: "force color",
			mode: colorAuto,
			values: map[string]string{"FORCE_COLOR": "true"},
			want: true,
		},
		{
			name: "force color zero",
			mode: colorAuto,
			values: map[string]string{"FORCE_COLOR": "0"},
		},
	}
	for _, test := range tests {
		if got := colorEnabled(test.mode, environment(test.values), &pipe);
			got != test.want {
			t.Fatalf("%s: colorEnabled() = %v, want %v", test.name, got, test.want)
		}
	}
}

func TestIsTerminalDetectsOnlyTerminals(t *testing.T) {
	t.Parallel()

	if isTerminal(&bytes.Buffer{}) {
		t.Fatal("isTerminal(buffer) = true")
	}
	file, err := os.Create(filepath.Join(t.TempDir(), "output"))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if isTerminal(file) {
		t.Fatal("isTerminal(regular file) = true")
	}
}

func TestRunLintColorFlagControlsTextOutput(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	if err := os.WriteFile(
		filepath.Join(root, "go.mod"),
		[]byte("module example.com/sample\n\ngo 1.25.0\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "sample.go")
	if err := os.WriteFile(
		path,
		[]byte("package sample\n\nfunc run(value int) {\n\tvalue = value\n}\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	for _, command := range []string{"lint", "check"} {
		for _, mode := range []string{"always", "never"} {
			var stdout, stderr bytes.Buffer
			Run(
				[]string{
					command,
					"--color=" + mode,
					"--warn",
					"self-assignment",
					path,
				},
				bytes.NewReader(nil),
				&stdout,
				&stderr,
			)
			colored := strings.Contains(stdout.String(), "\x1b[")
			if !strings.Contains(stdout.String(), "self-assignment") ||
				colored != (mode == "always") {
				t.Fatalf(
					"%s --color=%s stdout = %q, stderr = %q",
					command,
					mode,
					stdout.String(),
					stderr.String(),
				)
			}
		}
		var stdout, stderr bytes.Buffer
		Run(
			[]string{
				command,
				"--color=always",
				"--reporter=json",
				"--warn",
				"self-assignment",
				path,
			},
			bytes.NewReader(nil),
			&stdout,
			&stderr,
		)
		if strings.Contains(stdout.String(), "\x1b") ||
			!strings.Contains(stdout.String(), "self-assignment") {
			t.Fatalf(
				"%s json stdout = %q, stderr = %q",
				command,
				stdout.String(),
				stderr.String(),
			)
		}
		for _, invalid := range
			[][]string{
				{command, "--color=sometimes", path},
				{command, "--color=always", "--color=never", path},
			} {
			var stdout, stderr bytes.Buffer
			if code := Run(invalid, bytes.NewReader(nil), &stdout, &stderr);
				code != ExitInvalidInvocation {
				t.Fatalf(
					"Run(%q) = %d, stderr = %q",
					invalid,
					code,
					stderr.String(),
				)
			}
		}
	}
}

func TestRunLintFixDiffStaysPlainWithColorAlways(t *testing.T) {
	t.Parallel()

	input := []byte("package sample\nfunc run(){target()}\n")
	registry, err := rules.NewRegistry(
		newCLIFixRule("first-fix", "first", rules.FixSafe),
		newCLIFixRule("second-fix", "second", rules.FixSafe),
	)
	if err != nil {
		t.Fatal(err)
	}
	for _, diff := range []bool{true, false} {
		path := filepath.Join(t.TempDir(), "source.go")
		if err := os.WriteFile(path, input, 0o600); err != nil {
			t.Fatal(err)
		}
		var stdout bytes.Buffer
		var stderr bytes.Buffer
		exitCode := runLintFix(
			context.Background(),
			lintInvocation{
				fix: true,
				diff: diff,
				paths: []string{path},
				reporter: glippyreport.Text,
				color: colorAlways,
			},
			&stdout,
			&stderr,
			registry,
		)
		colored := strings.Contains(stdout.String(), "\x1b")
		if exitCode != ExitConflict ||
			!strings.Contains(stdout.String(), "rejected fix[") ||
			colored == diff {
			t.Fatalf(
				"runLintFix(diff %v, color always) exit = %d, stdout = %q, stderr = %q",
				diff,
				exitCode,
				stdout.String(),
				stderr.String(),
			)
		}
	}
}
