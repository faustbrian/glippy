package rules_test

import (
	"reflect"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

func originOf(t *testing.T, selection []rules.Selection, id string) rules.LevelOrigin {
	t.Helper()
	for _, selected := range selection {
		if selected.ID == id {
			return selected.Origin
		}
	}
	t.Fatalf("%s is not selected in %#v", id, selection)
	return rules.LevelOrigin{}
}

func expectOrigins(t *testing.T, selection []rules.Selection, want map[string]rules.LevelOrigin) {
	t.Helper()
	for id, origin := range want {
		if got := originOf(t, selection, id); !reflect.DeepEqual(got, origin) {
			t.Fatalf("%s origin = %#v, want %#v", id, got, origin)
		}
	}
}

func TestResolveOptionsRecordsWhereEachLevelCameFrom(t *testing.T) {
	t.Parallel()

	registry, err := rules.NewDefaultRegistry()
	if err != nil {
		t.Fatal(err)
	}
	profile := rules.LevelOrigin{
		Kind: rules.OriginProfile,
		Detail: "strict",
		File: ".glippy.toml",
	}
	configured := rules.LevelOrigin{Kind: rules.OriginRules, File: ".glippy.toml"}
	selection, err := registry.ResolveOptions(
		rules.ResolveOptions{
			Presets: []rules.Preset{rules.PresetCorrectness},
			Overrides: map[string]rules.Severity{
				"ineffective-break": rules.SeverityError,
				"context-key": rules.SeverityWarn,
			},
			Origins: rules.LevelOrigins{
				Presets: profile,
				Rules: map[string]rules.LevelOrigin{
					"ineffective-break": configured,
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
	raised := profile
	raised.Group = "correctness"
	raised.Raised = true
	expectOrigins(
		t,
		selection,
		map[string]rules.LevelOrigin{
			"duplicate-condition": raised,
			"ineffective-break": configured,
			"context-key": {
				Kind: rules.OriginCLI,
				Detail: "-D suspicious",
				Level: rules.LintDeny,
				Targets: []string{"suspicious"},
			},
		},
	)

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
	expectOrigins(
		t,
		selection,
		map[string]rules.LevelOrigin{
			"nilness": {
				Kind: rules.OriginCLI,
				Detail: "-W nilness,context-key",
				Level: rules.LintWarn,
				Targets: []string{"nilness", "context-key"},
				Only: true,
			},
			"context-key": {
				Kind: rules.OriginCLI,
				Detail: "-F context-key",
				Level: rules.LintForbid,
				Targets: []string{"context-key"},
				Only: true,
			},
		},
	)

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
	expectOrigins(
		t,
		selection,
		map[string]rules.LevelOrigin{
			"context-key": {Kind: rules.OriginRules, Only: true},
			"ineffective-break": {
				Kind: rules.OriginPresets,
				Detail: "lint.presets",
				Group: "correctness",
				Only: true,
			},
			"nilness": {Kind: rules.OriginOnly, Only: true},
		},
	)
}
