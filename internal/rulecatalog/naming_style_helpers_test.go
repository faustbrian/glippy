package rulecatalog_test

import (
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/source"
)

// diagnosticTexts returns, for every diagnostic of ruleID in a single-file
// result, the source text its range covers.
func diagnosticTexts(
	t *testing.T,
	input string,
	result analysis.PackageResult,
	ruleID string,
) []string {
	t.Helper()
	texts := []string{}
	for _, file := range result.Files {
		for _, diagnostic := range file.Diagnostics {
			if diagnostic.RuleID != ruleID {
				t.Fatalf("unexpected diagnostic %#v", diagnostic)
			}
			texts = append(texts, input[diagnostic.Range.Start:diagnostic.Range.End])
		}
	}
	return texts
}

// assertDiagnosticTexts fails unless the rule's diagnostics cover exactly
// want, in order.
func assertDiagnosticTexts(
	t *testing.T,
	input string,
	result analysis.PackageResult,
	ruleID string,
	want ...string,
) {
	t.Helper()
	got := diagnosticTexts(t, input, result, ruleID)
	if len(got) != len(want) {
		t.Fatalf("%s covers %q, want %q", ruleID, got, want)
	}
	for index := range got {
		if got[index] != want[index] {
			t.Fatalf("%s covers %q, want %q", ruleID, got, want)
		}
	}
}

// diagnosticsOf returns every diagnostic of a result, in file order.
func diagnosticsOf(result analysis.PackageResult) []rules.Diagnostic {
	diagnostics := []rules.Diagnostic{}
	for _, file := range result.Files {
		diagnostics = append(diagnostics, file.Diagnostics...)
	}
	return diagnostics
}

// runSyntaxFixtureWithOptions is runSyntaxFixture with rule options.
func runSyntaxFixtureWithOptions(
	t *testing.T,
	ruleID, path, input string,
	options map[string]rules.OptionValue,
) analysis.Result {
	t.Helper()
	file, err := source.Load(path, []byte(input))
	if err != nil {
		t.Fatal(err)
	}
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	result, err := runFixtureFile(
		t.Context(),
		file,
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{ruleID: rules.SeverityWarn},
			RuleOptions: map[string]rules.OptionSet{
				ruleID: rules.NewOptionSet(options),
			},
			SourceGoVersion: "go1.25",
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

// assertResultTexts fails unless a single-file result's diagnostics cover
// exactly want, in order.
func assertResultTexts(t *testing.T, input string, result analysis.Result, want ...string) {
	t.Helper()
	got := []string{}
	for _, diagnostic := range result.Diagnostics {
		got = append(got, input[diagnostic.Range.Start:diagnostic.Range.End])
	}
	if len(got) != len(want) {
		t.Fatalf("diagnostics cover %q, want %q", got, want)
	}
	for index := range got {
		if got[index] != want[index] {
			t.Fatalf("diagnostics cover %q, want %q", got, want)
		}
	}
}
