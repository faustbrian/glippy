package analysis_test

import (
	"path/filepath"
	"reflect"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/config"
	"github.com/faustbrian/glippy/internal/rules"
)

func TestRuleResolutionNamesWhereLevelsCameFrom(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	options := analysis.RunOptions{
		ConfigPath: "sub/.glippy.toml",
		ProfileKey: "lint.profile",
		Profile: config.ProfileStrict,
		ProfileRules: map[string]rules.Severity{"profile-rule": rules.SeverityWarn},
		Presets: []rules.Preset{rules.PresetCorrectness},
		Overrides: map[string]rules.Severity{"config-rule": rules.SeverityError},
		PathRoot: root,
		PathOverrides: []config.LintOverride{
			{
				Paths: []string{"**/*.go"},
				Rules: map[string]rules.Severity{"path-rule": rules.SeverityWarn},
			},
			{
				Paths: []string{"**/*_test.go"},
				Rules: map[string]rules.Severity{"path-rule": rules.SeverityOff},
			},
		},
	}
	resolution, err := options.RuleResolutionForPath(filepath.Join(root, "pkg", "a_test.go"))
	if err != nil {
		t.Fatal(err)
	}
	profile := rules.LevelOrigin{
		Kind: rules.OriginProfile,
		Detail: "strict",
		File: "sub/.glippy.toml",
	}
	want := rules.LevelOrigins{
		Presets: profile,
		Rules: map[string]rules.LevelOrigin{
			"profile-rule": profile,
			"config-rule": {Kind: rules.OriginRules, File: "sub/.glippy.toml"},
			"path-rule": {
				Kind: rules.OriginOverride,
				Paths: []string{"**/*_test.go"},
				File: "sub/.glippy.toml",
			},
		},
	}
	if !reflect.DeepEqual(resolution.Origins, want) {
		t.Fatalf("origins = %#v, want %#v", resolution.Origins, want)
	}

	options.Profile = ""
	options.ConfigPath = ""
	options.PresetKey = "lint.preset"
	options.PathOverrides = nil
	resolution, err = options.RuleResolutionForPath(filepath.Join(root, "a.go"))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(
		resolution.Origins.Presets,
		rules.LevelOrigin{Kind: rules.OriginPresets, Detail: "lint.preset"},
	) ||
		!reflect.DeepEqual(
			resolution.Origins.Rules["config-rule"],
			rules.LevelOrigin{Kind: rules.OriginRules},
		) {
		t.Fatalf("origins without a file = %#v", resolution.Origins)
	}

	options.Profile = config.ProfileDefault
	options.ProfileKey = ""
	options.ConfigPath = ".glippy.toml"
	resolution, err = options.RuleResolutionForPath(filepath.Join(root, "a.go"))
	if err != nil {
		t.Fatal(err)
	}
	if want := (rules.LevelOrigin{
		Kind: rules.OriginProfile,
		Detail: "default",
		Implicit: true,
		File: ".glippy.toml",
	});
		!reflect.DeepEqual(resolution.Origins.Presets, want) {
		t.Fatalf(
			"implicit profile origin = %#v, want %#v",
			resolution.Origins.Presets,
			want,
		)
	}
}

var correctnessPreset = rules.LevelOrigin{
	Kind: rules.OriginPresets,
	Detail: "lint.presets",
	Group: "correctness",
}
