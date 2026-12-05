package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"go/ast"
	"path/filepath"
	"testing"

	glippyreport "github.com/faustbrian/glippy/internal/report"
	"github.com/faustbrian/glippy/internal/rules"
)

type quietStaticcheckPortRule struct{}

func (quietStaticcheckPortRule) Metadata() rules.Metadata {
	return rules.Metadata{
		ID: "single-case-select",
		Summary: "stands in for the S1000 port",
		Documentation: "Stands in for the S1000 port.",
		DefaultSeverity: rules.SeverityWarn,
		Presets: []rules.Preset{rules.PresetCorrectness},
		MinimumGoVersion: "1.22",
		Requirement: rules.RequireTypes,
		NodeInterests: []rules.NodeKind{rules.NodeCallExpr},
		Categories: []rules.Category{rules.CategoryCorrectness},
		Examples: []rules.Example{{Incorrect: "select {}", Correct: "<-ch"}},
	}
}

func (quietStaticcheckPortRule) RunTypes(*rules.TypesContext, ast.Node) ([]rules.Finding, error) {
	return nil, nil
}

func TestRunLintCheckReportsUnusedStaticcheckDirectivesWhenConfigured(t *testing.T) {
	t.Parallel()

	for _, configured := range []bool{false, true} {
		root := t.TempDir()
		writeChangedCLIFile(
			t,
			filepath.Join(root, "go.mod"),
			"module example.com/staticcheckunused\n\ngo 1.26.0\n",
		)
		writeChangedCLIFile(
			t,
			filepath.Join(root, "source.go"),
			"package staticcheckunused\n\nfunc run() {\n\t//lint:ignore S1000 nothing to suppress\n\ttarget()\n}\n\nfunc target() {}\n",
		)
		configuration := "version = 1\n"
		if configured {
			configuration += "\n[lint.suppressions]\nreport-unused-staticcheck = true\n"
		}
		configurationPath := filepath.Join(root, ".glippy.toml")
		writeChangedCLIFile(t, configurationPath, configuration)
		registry, err := rules.NewRegistry(quietStaticcheckPortRule{})
		if err != nil {
			t.Fatal(err)
		}
		var stdout bytes.Buffer
		var stderr bytes.Buffer
		exitCode := runLintCheck(
			context.Background(),
			lintInvocation{
				configPath: configurationPath,
				paths: []string{filepath.Join(root, "...")},
				reporter: glippyreport.JSON,
			},
			&stdout,
			&stderr,
			registry,
		)
		var reported glippyreport.LintResult
		if err := json.Unmarshal(stdout.Bytes(), &reported); err != nil {
			t.Fatalf("decode JSON: %v; output = %q", err, stdout.String())
		}
		wantUnused := 0
		wantExit := ExitSuccess
		if configured {
			wantUnused = 1
			wantExit = ExitFindings
		}
		if exitCode != wantExit ||
			len(reported.UnusedSuppressions) != wantUnused ||
			(configured &&
				reported.UnusedSuppressions[0].RuleID != "single-case-select") {
			t.Fatalf(
				"configured %t: exit %d, unused %#v, stderr %q",
				configured,
				exitCode,
				reported.UnusedSuppressions,
				stderr.String(),
			)
		}
	}
}
