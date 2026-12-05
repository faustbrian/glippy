package fix_test

import (
	"strings"
	"testing"

	fixengine "github.com/faustbrian/glippy/internal/fix"
	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/source"
)

func TestSelectSafeFixesChoosesOneUnambiguousSafeFixPerDiagnostic(t *testing.T) {
	t.Parallel()

	diagnostics := []rules.Diagnostic{
		{
			RuleID: "safe-rule",
			Range: source.Range{Start: 10, End: 20},
			Fixes: []rules.Fix{
				{Name: "suggest", Safety: rules.FixSuggestion},
				{Name: "rewrite", Safety: rules.FixSafe},
				{Name: "unsafe", Safety: rules.FixUnsafe},
			},
		},
		{
			RuleID: "review-only",
			Range: source.Range{Start: 30, End: 40},
			Fixes: []rules.Fix{{Name: "suggest", Safety: rules.FixSuggestion}},
		},
	}

	selections, ambiguous := fixengine.SelectSafe(diagnostics)

	if len(ambiguous) != 0 {
		t.Fatalf("SelectSafe() ambiguous = %#v", ambiguous)
	}
	if len(selections) != 1 ||
		selections[0].Diagnostic.RuleID != "safe-rule" ||
		selections[0].FixName != "rewrite" {
		t.Fatalf("SelectSafe() = %#v", selections)
	}
}

func TestSelectSafeFixesRejectsAmbiguousAutomaticChoices(t *testing.T) {
	t.Parallel()

	diagnostics := []rules.Diagnostic{
		{
			RuleID: "ambiguous-rule",
			Range: source.Range{Start: 10, End: 20},
			Fixes: []rules.Fix{
				{Name: "first", Safety: rules.FixSafe},
				{Name: "second", Safety: rules.FixSafe},
			},
		},
	}

	selections, ambiguous := fixengine.SelectSafe(diagnostics)

	assertAmbiguous(t, selections, ambiguous, "ambiguous-rule", "first", "second")
}

func TestSelectFixesChoosesOnlyExplicitlyAuthorizedSafetyClasses(t *testing.T) {
	t.Parallel()

	diagnostics := []rules.Diagnostic{
		diagnosticWithFix("safe-rule", rules.FixSafe, "safe"),
		diagnosticWithFix("suggestion-rule", rules.FixSuggestion, "suggestion"),
		diagnosticWithFix("unsafe-rule", rules.FixUnsafe, "unsafe"),
	}

	tests := []struct {
		name string
		options fixengine.SelectionOptions
		want []string
	}{
		{
			name: "safe",
			options: fixengine.SelectionOptions{AllowSafe: true},
			want: []string{"safe-rule"},
		},
		{
			name: "suggestion",
			options: fixengine.SelectionOptions{AllowSuggestion: true},
			want: []string{"suggestion-rule"},
		},
		{
			name: "unsafe",
			options: fixengine.SelectionOptions{AllowUnsafe: true},
			want: []string{"unsafe-rule"},
		},
		{
			name: "all",
			options: fixengine.SelectionOptions{
				AllowSafe: true,
				AllowSuggestion: true,
				AllowUnsafe: true,
			},
			want: []string{"safe-rule", "suggestion-rule", "unsafe-rule"},
		},
	}
	for _, test := range tests {
		t.Run(
			test.name,
			func(t *testing.T) {
				t.Parallel()

				selections, ambiguous := fixengine.Select(diagnostics, test.options)
				if len(ambiguous) != 0 {
					t.Fatalf("Select() ambiguous = %#v", ambiguous)
				}
				if len(selections) != len(test.want) {
					t.Fatalf("Select() = %#v, want %v", selections, test.want)
				}
				for index, want := range test.want {
					if selections[index].Diagnostic.RuleID != want {
						t.Fatalf(
							"Select()[%d] = %#v, want %q",
							index,
							selections[index],
							want,
						)
					}
				}
			},
		)
	}
}

func TestSelectFixesRejectsAmbiguousAuthorizedAlternatives(t *testing.T) {
	t.Parallel()

	diagnostic := diagnosticWithFix("ambiguous-rule", rules.FixSafe, "safe")
	diagnostic.Fixes = append(
		diagnostic.Fixes,
		rules.Fix{Name: "suggestion", Safety: rules.FixSuggestion},
	)

	selections, ambiguous := fixengine.Select(
		[]rules.Diagnostic{diagnostic},
		fixengine.SelectionOptions{AllowSafe: true, AllowSuggestion: true},
	)
	assertAmbiguous(t, selections, ambiguous, "ambiguous-rule", "safe", "suggestion")
}

func TestSelectFixesSkipsAmbiguousSuggestionsAndKeepsOtherDiagnostics(t *testing.T) {
	t.Parallel()

	ambiguous := rules.Diagnostic{
		RuleID: "two-suggestions",
		Range: source.Range{Start: 1, End: 2},
		Fixes: []rules.Fix{
			{Name: "second", Safety: rules.FixSuggestion},
			{Name: "first", Safety: rules.FixSuggestion},
		},
	}
	single := diagnosticWithFix("one-suggestion", rules.FixSuggestion, "only")
	selections, rejected := fixengine.Select(
		[]rules.Diagnostic{ambiguous, single},
		fixengine.SelectionOptions{AllowSuggestion: true},
	)
	if len(selections) != 1 ||
		selections[0].Diagnostic.RuleID != "one-suggestion" ||
		selections[0].FixName != "only" {
		t.Fatalf("Select() = %#v", selections)
	}
	assertAmbiguous(t, nil, rejected, "two-suggestions", "first", "second")
	if rejected[0].Range != ambiguous.Range {
		t.Fatalf("Select() ambiguous range = %#v", rejected[0].Range)
	}
}

func assertAmbiguous(
	t *testing.T,
	selections []fixengine.Selection,
	rejected []fixengine.Rejection,
	ruleID string,
	names ...string,
) {
	t.Helper()
	if len(selections) != 0 || len(rejected) != len(names) {
		t.Fatalf("Select() = %#v, rejected %#v", selections, rejected)
	}
	for index, name := range names {
		got := rejected[index]
		if got.RuleID != ruleID ||
			got.FixName != name ||
			got.Reason != fixengine.RejectionAmbiguous ||
			!strings.Contains(got.Message, strings.Join(names, ", ")) {
			t.Fatalf("Select() rejected[%d] = %#v", index, got)
		}
	}
}

func diagnosticWithFix(ruleID string, safety rules.FixSafety, name string) rules.Diagnostic {
	return rules.Diagnostic{RuleID: ruleID, Fixes: []rules.Fix{{Name: name, Safety: safety}}}
}
