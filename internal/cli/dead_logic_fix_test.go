package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunLintAppliesDeadLogicSuggestionFixes(t *testing.T) {
	t.Parallel()

	tests := []struct {
		ruleID string
		input string
		want string
	}{
		{
			ruleID: "double-negation",
			input: "package sample\n\nfunc ready(ok bool) bool {\n\treturn !!ok\n}\n",
			want: "package sample\n\nfunc ready(ok bool) bool {\n\treturn !ok\n}\n",
		},
		{
			ruleID: "partially-typed-const-group",
			input: "package sample\n\ntype Color int\n\nconst (\n\tRed Color = 1\n\tGreen     = 2 // kept\n)\n",
			want: "package sample\n\ntype Color int\n\nconst (\n\tRed Color = 1\n\tGreen Color = 2 // kept\n)\n",
		},
	}
	for _, test := range tests {
		test := test
		t.Run(
			test.ruleID,
			func(t *testing.T) {
				t.Parallel()
				root := t.TempDir()
				path := filepath.Join(root, "sample.go")
				writeCLIFixture(
					t,
					filepath.Join(root, "go.mod"),
					"module example.com/deadlogicfix\n\ngo 1.25.0\n",
				)
				writeCLIFixture(t, path, test.input)
				writeCLIFixture(
					t,
					filepath.Join(root, ".glippy.toml"),
					"version = 1\n[lint]\npresets = []\n[lint.rules]\n" +
						test.ruleID +
						" = \"warn\"\n",
				)
				var stdout bytes.Buffer
				var stderr bytes.Buffer
				exitCode := Run(
					[]string{"lint", "--fix-suggestions", path},
					strings.NewReader(""),
					&stdout,
					&stderr,
				)
				fixed, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				if exitCode != ExitSuccess ||
					stdout.Len() != 0 ||
					stderr.Len() != 0 ||
					string(fixed) != test.want {
					t.Fatalf(
						"Run(fix %s) = exit %d, stdout %q, stderr %q, source %q",
						test.ruleID,
						exitCode,
						stdout.String(),
						stderr.String(),
						fixed,
					)
				}
			},
		)
	}
}
