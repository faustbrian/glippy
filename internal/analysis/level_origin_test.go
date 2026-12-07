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
		ConfigName: ".glippy.toml",
		Profile: config.ProfileStrict,
		ProfileRules: map[string]rules.Severity{"profile-rule": rules.SeverityWarn},
		Presets: []rules.Preset{rules.PresetCorrectness},
		Overrides: map[string]rules.Severity{"config-rule": rules.SeverityError},
		PathRoot: root,
		PathOverrides: []config.LintOverride{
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
	want := rules.LevelOrigins{
		Presets: "profile `strict`",
		Rules: map[string]string{
			"profile-rule": "profile `strict`",
			"config-rule": "`[lint.rules]` in .glippy.toml",
			"path-rule": "`[[lint.overrides]]` for `**/*_test.go` in .glippy.toml",
		},
	}
	if !reflect.DeepEqual(resolution.Origins, want) {
		t.Fatalf("origins = %#v, want %#v", resolution.Origins, want)
	}

	options.Profile = ""
	options.ConfigName = ""
	options.PathOverrides = nil
	resolution, err = options.RuleResolutionForPath(filepath.Join(root, "a.go"))
	if err != nil {
		t.Fatal(err)
	}
	if resolution.Origins.Presets != "`lint.presets`" ||
		resolution.Origins.Rules["config-rule"] != "`[lint.rules]`" {
		t.Fatalf("origins without a file = %#v", resolution.Origins)
	}
}
