package rules_test

import (
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

func originOf(t *testing.T, selection []rules.Selection, id string) string {
	t.Helper()
	for _, selected := range selection {
		if selected.ID == id {
			return selected.Origin
		}
	}
	t.Fatalf("%s is not selected in %#v", id, selection)
	return ""
}

func TestResolveOptionsRecordsWhereEachLevelCameFrom(t *testing.T) {
	t.Parallel()

	registry, err := rules.NewDefaultRegistry()
	if err != nil {
		t.Fatal(err)
	}
	selection, err := registry.ResolveOptions(
		rules.ResolveOptions{
			Presets: []rules.Preset{rules.PresetCorrectness},
			Overrides: map[string]rules.Severity{
				"ineffective-break": rules.SeverityError,
				"context-key": rules.SeverityWarn,
			},
			Origins: rules.LevelOrigins{
				Presets: "profile `strict`",
				Rules: map[string]string{
					"ineffective-break": "`[lint.rules]` in .glippy.toml",
				},
			},
			LintLevels: []rules.LintLevelDirective{
				{Level: rules.LintDeny, Targets: []string{"suspicious"}},
			},
			WarningsAsErrors: true,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"duplicate-condition": "profile `strict` through group `correctness`, raised to error by `lint.warnings-as-errors`",
		"ineffective-break": "`[lint.rules]` in .glippy.toml",
		"context-key": "`-D suspicious`",
	}
	for id, origin := range want {
		if got := originOf(t, selection, id); got != origin {
			t.Fatalf("%s origin = %q, want %q", id, got, origin)
		}
	}

	selection, err = registry.ResolveOptions(
		rules.ResolveOptions{
			Overrides: map[string]rules.Severity{"nilness": rules.SeverityWarn},
			Only: []string{"context-key", "nilness"},
			LintLevels: []rules.LintLevelDirective{
				{Level: rules.LintAllow, Targets: []string{"warnings"}},
				{
					Level: rules.LintWarn,
					Targets: []string{"nilness", "context-key"},
				},
				{Level: rules.LintForbid, Targets: []string{"context-key"}},
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if got := originOf(t, selection, "nilness"); got != "`-W nilness,context-key`" {
		t.Fatalf("nilness origin = %q", got)
	}
	if got := originOf(t, selection, "context-key"); got != "`-F context-key`" {
		t.Fatalf("context-key origin = %q", got)
	}
	selection, err = registry.ResolveOptions(
		rules.ResolveOptions{
			Presets: []rules.Preset{rules.PresetCorrectness},
			Overrides: map[string]rules.Severity{"context-key": rules.SeverityWarn},
			Only: []string{"context-key", "ineffective-break", "nilness"},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	for id, origin := range
		map[string]string{
			"context-key": "the configuration",
			"ineffective-break": "group `correctness`",
			"nilness": "`--only`",
		} {
		if got := originOf(t, selection, id); got != origin {
			t.Fatalf("%s origin = %q, want %q", id, got, origin)
		}
	}
}
