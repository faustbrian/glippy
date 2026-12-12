package rulecatalog_test

import (
	"context"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	fixengine "github.com/faustbrian/glippy/internal/fix"
	glippyformat "github.com/faustbrian/glippy/internal/format"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

// applyAllSafeFixes applies the offered fix of every diagnostic in a
// single-file result and returns the fixed source. It fails when the result
// has more than one file or when the coordinator rejects a selected fix.
func applyAllSafeFixes(t *testing.T, result analysis.PackageResult) string {
	t.Helper()
	return applyFixesWithPolicy(t, result, false)
}

// applyAllSuggestedFixes is applyAllSafeFixes with suggestion fixes allowed.
func applyAllSuggestedFixes(t *testing.T, result analysis.PackageResult) string {
	t.Helper()
	return applyFixesWithPolicy(t, result, true)
}

func applyFixesWithPolicy(
	t *testing.T,
	result analysis.PackageResult,
	allowSuggestion bool,
) string {
	t.Helper()
	if len(result.Files) != 1 {
		t.Fatalf("fix result has %d files", len(result.Files))
	}
	file, found := result.Sources.Lookup(result.Files[0].Path)
	if !found {
		t.Fatal("fix source is missing")
	}
	selections := make([]fixengine.Selection, 0, len(result.Files[0].Diagnostics))
	for _, diagnostic := range result.Files[0].Diagnostics {
		if len(diagnostic.Fixes) == 0 {
			continue
		}
		selections = append(
			selections,
			fixengine.Selection{
				Diagnostic: diagnostic,
				FixName: diagnostic.Fixes[0].Name,
			},
		)
	}
	applied, err := fixengine.Coordinate(
		file,
		selections,
		fixengine.Options{
			AllowSuggestion: allowSuggestion,
			Format: glippyformat.Options{Width: 100, TabWidth: 8, FitBudget: 10_000},
			// As lint passes them, so the coordinator can prune a dot
			// import that fixes leave unused.
			PackageNames: result.Files[0].ImportNames,
			DotImportExports: result.Files[0].DotImportExports,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(applied.Rejected) != 0 || len(applied.Applied) != len(selections) {
		t.Fatalf("fix result = %#v", applied)
	}
	return string(applied.Bytes)
}

// runRulesInDirectory runs the named rules, and only those, over the
// package in root.
func runRulesInDirectory(t *testing.T, root string, ruleIDs ...string) analysis.PackageResult {
	t.Helper()
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	overrides := make(map[string]rules.Severity, len(ruleIDs))
	for _, ruleID := range ruleIDs {
		overrides[ruleID] = rules.SeverityWarn
	}
	result, err := runFixturePackages(
		context.Background(),
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: overrides,
			SourceGoVersion: "go1.25",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"./..."},
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	return result
}
