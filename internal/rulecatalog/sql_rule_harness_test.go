package rulecatalog_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

// sqlRuleDiagnostics runs one SQL content rule over a module with stub pgx
// packages and the given files, and renders each diagnostic as
// "<file> <reported text>: <message>" in report order.
func sqlRuleDiagnostics(
	t *testing.T,
	ruleID string,
	files map[string]string,
) ([]string, []rules.Diagnostic) {
	t.Helper()
	return sqlRuleDiagnosticsWithOptions(t, ruleID, files, nil)
}

// sqlRuleDiagnosticsWithOptions is sqlRuleDiagnostics with rule options;
// nil options keep the rule's defaults.
func sqlRuleDiagnosticsWithOptions(
	t *testing.T,
	ruleID string,
	files map[string]string,
	options map[string]rules.OptionValue,
) ([]string, []rules.Diagnostic) {
	t.Helper()
	var ruleOptions map[string]rules.OptionSet
	if options != nil {
		ruleOptions = map[string]rules.OptionSet{ruleID: rules.NewOptionSet(options)}
	}
	root := queryInLoopModule(t, files)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	result, err := analysis.RunPackages(
		context.Background(),
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{ruleID: rules.SeverityWarn},
			RuleOptions: ruleOptions,
			SourceGoVersion: "go1.25",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"./sample/..."},
			ModuleMode: analysis.ModuleReadonly,
			Tests: true,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.LoadDiagnostics) != 0 {
		t.Fatalf("%s load diagnostics = %#v", ruleID, result.LoadDiagnostics)
	}
	var rendered []string
	var diagnostics []rules.Diagnostic
	for _, file := range result.Files {
		content, err := os.ReadFile(file.Path)
		if err != nil {
			t.Fatal(err)
		}
		for _, diagnostic := range file.Diagnostics {
			if diagnostic.RuleID != ruleID ||
				diagnostic.MessageKey != ruleID ||
				len(diagnostic.Fixes) != 0 {
				t.Fatalf("%s diagnostic = %#v", ruleID, diagnostic)
			}
			rendered = append(
				rendered,
				fmt.Sprintf(
					"%s %s: %s",
					filepath.Base(file.Path),
					content[diagnostic.Range.Start:diagnostic.Range.End],
					diagnostic.Message,
				),
			)
			diagnostics = append(diagnostics, diagnostic)
		}
	}
	return rendered, diagnostics
}
