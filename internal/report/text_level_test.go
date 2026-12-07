package report

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/source"
)

type levelFinding struct {
	rule string
	severity rules.Severity
	origin rules.LevelOrigin
}

func levelInput(t *testing.T, path string, findings ...levelFinding) LintTextInput {
	t.Helper()
	input := "package sample\n\nvar first = 1\n\nvar second = 2\n"
	file, err := source.Load(path, []byte(input))
	if err != nil {
		t.Fatal(err)
	}
	result := analysis.Result{Path: file.Path(), Digest: file.Digest()}
	for index, finding := range findings {
		anchor := "first"
		if index % 2 == 1 {
			anchor = "second"
		}
		start := strings.Index(input, anchor)
		result.Diagnostics = append(
			result.Diagnostics,
			rules.Diagnostic{
				RuleID: finding.rule,
				Severity: finding.severityOrWarn(),
				Message: "finding",
				Path: file.Path(),
				Digest: file.Digest(),
				Range: source.Range{Start: start, End: start + len(anchor)},
			},
		)
		result.Selection = append(
			result.Selection,
			rules.Selection{
				ID: finding.rule,
				Severity: finding.severityOrWarn(),
				Origin: finding.origin,
			},
		)
	}
	return LintTextInput{File: file, Result: result}
}

func (f levelFinding) severityOrWarn() rules.Severity {
	if f.severity == "" {
		return rules.SeverityWarn
	}
	return f.severity
}

func TestRenderLintTextSaysWhereALevelCameFromAndHowToAllowIt(t *testing.T) {
	t.Parallel()

	strict := rules.LevelOrigin{
		Kind: rules.OriginProfile,
		Detail: "strict",
		Group: "suspicious",
		File: ".glippy.toml",
	}
	levels := NewRuleLevels()
	got, err := RenderLintTextWith(
		[]LintTextInput{
			levelInput(
				t,
				"/project/a.go",
				levelFinding{rule: "call-rule", origin: strict},
				levelFinding{rule: "call-rule", origin: strict},
			),
		},
		TextOptions{Levels: levels},
	)
	if err != nil {
		t.Fatal(err)
	}
	want := "warn[call-rule]: finding\n" +
		"  --> /project/a.go:3:5\n" +
		"   |\n" +
		" 3 | var first = 1\n" +
		"   |     ^^^^^\n" +
		"   |\n" +
		"   = note: `call-rule` is set to warn by profile `strict` through group `suspicious` in `.glippy.toml`\n" +
		"   = help: to allow this finding, add `//glippy:ignore call-rule -- <reason>` on the line before it\n" +
		"   = help: to allow the rule, set `call-rule = \"off\"` under `[lint.rules]` in `.glippy.toml`\n" +
		"\n" +
		"warn[call-rule]: finding\n" +
		"  --> /project/a.go:5:5\n" +
		"   |\n" +
		" 5 | var second = 2\n" +
		"   |     ^^^^^^\n"
	if string(got) != want {
		t.Fatalf("level note =\n%q\nwant:\n%q", got, want)
	}

	short, err := RenderLintTextWith(
		[]LintTextInput{
			levelInput(
				t,
				"/project/b.go",
				levelFinding{rule: "call-rule", origin: strict},
				levelFinding{
					rule: "api/forbidden-call",
					origin: rules.LevelOrigin{
						Kind: rules.OriginCLI,
						Detail: "-D api/forbidden-call",
						Level: rules.LintDeny,
					},
				},
				levelFinding{
					rule: "forbidden-rule",
					origin: rules.LevelOrigin{
						Kind: rules.OriginCLI,
						Detail: "-F forbidden-rule",
						Level: rules.LintForbid,
					},
				},
				levelFinding{rule: "plain-rule"},
				levelFinding{
					rule: "only-rule",
					origin: rules.LevelOrigin{
						Kind: rules.OriginOnly,
						Only: true,
					},
				},
				levelFinding{
					rule: "path-rule",
					origin: rules.LevelOrigin{
						Kind: rules.OriginOverride,
						Paths: []string{"**/*_test.go"},
						File: "other.toml",
						Only: true,
					},
				},
			),
		},
		TextOptions{Short: true, Levels: levels},
	)
	if err != nil {
		t.Fatal(err)
	}
	shortWant := "/project/b.go:3:5: warn[call-rule]: finding\n" +
		"/project/b.go:3:5: warn[forbidden-rule]: finding\n" +
		"  note: `forbidden-rule` is set to warn by `-F forbidden-rule`\n" +
		"  help: to allow this finding, add `//glippy:ignore forbidden-rule -- <reason>` on the line before it\n" +
		"  help: to allow the rule, pass `--except=forbidden-rule`\n" +
		"/project/b.go:3:5: warn[only-rule]: finding\n" +
		"  note: `only-rule` is set to warn by `--only`\n" +
		"  help: to allow this finding, add `//glippy:ignore only-rule -- <reason>` on the line before it\n" +
		"  help: to allow the rule, leave it out of `--only`\n" +
		"/project/b.go:5:5: warn[api/forbidden-call]: finding\n" +
		"  note: `api/forbidden-call` is set to warn by `-D api/forbidden-call`\n" +
		"  help: to allow this finding, add `//glippy:ignore api/forbidden-call -- <reason>` on the line before it\n" +
		"  help: to allow the rule, pass `-A api/forbidden-call` after `-D api/forbidden-call`\n" +
		"/project/b.go:5:5: warn[path-rule]: finding\n" +
		"  note: `path-rule` is set to warn by `[[lint.overrides]]` for `**/*_test.go` in `other.toml`\n" +
		"  help: to allow this finding, add `//glippy:ignore path-rule -- <reason>` on the line before it\n" +
		"  help: to allow the rule for these files, set `path-rule = \"off\"` in the `[lint.overrides.rules]` of that entry in `other.toml` and leave it out of `--only`\n" +
		"/project/b.go:5:5: warn[plain-rule]: finding\n"
	if string(short) != shortWant {
		t.Fatalf("short level notes =\n%q\nwant:\n%q", short, shortWant)
	}
}

func TestRenderLintTextNamesRaisedLevelsPromotionsAndMissingFiles(t *testing.T) {
	t.Parallel()

	got, err := RenderLintTextWith(
		[]LintTextInput{
			levelInput(
				t,
				"/project/a.go",
				levelFinding{
					rule: "call-rule",
					severity: rules.SeverityError,
					origin: rules.LevelOrigin{
						Kind: rules.OriginRules,
						File: ".glippy.toml",
						Raised: true,
					},
				},
				levelFinding{
					rule: "api/forbidden-call",
					severity: rules.SeverityError,
					origin: rules.LevelOrigin{
						Kind: rules.OriginRules,
						File: ".glippy.toml",
					},
				},
				levelFinding{
					rule: "preset-rule",
					origin: rules.LevelOrigin{
						Kind: rules.OriginPresets,
						Detail: "lint.preset",
						Group: "style",
					},
				},
			),
			levelInput(
				t,
				"/project/b.go",
				levelFinding{
					rule: "call-rule",
					origin: rules.LevelOrigin{
						Kind: rules.OriginOverride,
						Paths: []string{"b.go", "c.go"},
						File: ".glippy.toml",
					},
				},
				levelFinding{
					rule: "preset-rule",
					origin: rules.LevelOrigin{
						Kind: rules.OriginPresets,
						Detail: "lint.preset",
						Group: "style",
					},
				},
				levelFinding{
					rule: "default-rule",
					origin: rules.LevelOrigin{
						Kind: rules.OriginProfile,
						Detail: "default",
						Group: "correctness",
						Implicit: true,
						File: ".glippy.toml",
					},
				},
			),
		},
		TextOptions{Short: true, Levels: NewRuleLevels()},
	)
	if err != nil {
		t.Fatal(err)
	}
	want := "/project/a.go:3:5: error[call-rule]: finding\n" +
		"  note: `call-rule` is set to warn by `[lint.rules]` in `.glippy.toml` and raised to error by `lint.warnings-as-errors`\n" +
		"  help: to allow this finding, add `//glippy:ignore call-rule -- <reason>` on the line before it\n" +
		"  help: to allow the rule, set `call-rule = \"off\"` under `[lint.rules]` in `.glippy.toml`\n" +
		"/project/a.go:3:5: warn[preset-rule]: finding\n" +
		"  note: `preset-rule` is set to warn by `lint.preset` through group `style`\n" +
		"  help: to allow this finding, add `//glippy:ignore preset-rule -- <reason>` on the line before it\n" +
		"  help: to allow the rule, create `.glippy.toml` beside go.mod (or the project root) with `version = 1` and `preset-rule = \"off\"` under `[lint.rules]`\n" +
		"/project/a.go:5:5: error[api/forbidden-call]: finding\n" +
		"  note: `api/forbidden-call` is set to error by `[lint.rules]` in `.glippy.toml`\n" +
		"  help: to allow this finding, add `//glippy:ignore api/forbidden-call -- <reason>` on the line before it\n" +
		"  help: to allow the rule, set `\"api/forbidden-call\" = \"off\"` under `[lint.rules]` in `.glippy.toml` and remove its `[lint.policy.promotions.\"api/forbidden-call\"]` record\n" +
		"/project/b.go:3:5: warn[call-rule]: finding\n" +
		"  note: `call-rule` is set to warn by `[[lint.overrides]]` for `b.go, c.go` in `.glippy.toml`\n" +
		"  help: to allow this finding, add `//glippy:ignore call-rule -- <reason>` on the line before it\n" +
		"  help: to allow the rule for these files, set `call-rule = \"off\"` in the `[lint.overrides.rules]` of that entry in `.glippy.toml`\n" +
		"/project/b.go:3:5: warn[default-rule]: finding\n" +
		"  note: `default-rule` is set to warn by profile `default` through group `correctness`\n" +
		"  help: to allow this finding, add `//glippy:ignore default-rule -- <reason>` on the line before it\n" +
		"  help: to allow the rule, set `default-rule = \"off\"` under `[lint.rules]` in `.glippy.toml`\n" +
		"/project/b.go:5:5: warn[preset-rule]: finding\n"
	if string(got) != want {
		t.Fatalf("level notes =\n%s\nwant:\n%s", got, want)
	}
}

func TestRuleLevelsQuoteConfigKeysThatNeedIt(t *testing.T) {
	t.Parallel()

	if got := allowConfigLine("api/forbidden-call");
		got != "`\"api/forbidden-call\" = \"off\"`" {
		t.Fatalf("allowConfigLine(policy rule) = %s", got)
	}
	if (*RuleLevels)(
		nil,
	).take(rules.Selection{ID: "x", Origin: rules.LevelOrigin{Kind: rules.OriginOnly}}) {
		t.Fatal("nil levels took a note")
	}
}

func TestLintJSONCarriesTheLevelSource(t *testing.T) {
	t.Parallel()

	input := levelInput(
		t,
		"/project/a.go",
		levelFinding{
			rule: "call-rule",
			origin: rules.LevelOrigin{
				Kind: rules.OriginCLI,
				Detail: "-W call-rule,style",
				Level: rules.LintWarn,
				Targets: []string{"call-rule", "style"},
				Raised: true,
			},
		},
		levelFinding{
			rule: "path-rule",
			origin: rules.LevelOrigin{
				Kind: rules.OriginOverride,
				Paths: []string{"**/*_test.go", "testdata/**"},
				File: ".glippy.toml",
			},
		},
	)
	result, err := NewLintResult(
		"check",
		"findings",
		1,
		true,
		[]analysis.Result{input.Result},
		nil,
	)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(result.Diagnostics)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range
		[]string{
			`"level_source":{"kind":"cli","detail":"-W call-rule,style","level":"warn","targets":["call-rule","style"],"raised":true}`,
			`"level_source":{"kind":"override","paths":["**/*_test.go","testdata/**"],"file":".glippy.toml"}`,
		} {
		if !strings.Contains(string(encoded), want) {
			t.Fatalf("diagnostics JSON = %s\nwant %s", encoded, want)
		}
	}
}
