package report

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/source"
)

func levelInput(t *testing.T, path string, findings ...[2]string) LintTextInput {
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
				RuleID: finding[0],
				Severity: rules.SeverityWarn,
				Message: "finding",
				Path: file.Path(),
				Digest: file.Digest(),
				Range: source.Range{Start: start, End: start + len(anchor)},
			},
		)
		result.Selection = append(
			result.Selection,
			rules.Selection{
				ID: finding[0],
				Severity: rules.SeverityWarn,
				Origin: finding[1],
			},
		)
	}
	return LintTextInput{File: file, Result: result}
}

func TestRenderLintTextSaysWhereALevelCameFromAndHowToAllowIt(t *testing.T) {
	t.Parallel()

	levels := NewRuleLevels(".glippy.toml")
	got, err := RenderLintTextWith(
		[]LintTextInput{
			levelInput(
				t,
				"/project/a.go",
				[2]string{
					"call-rule",
					"profile `strict` through group `suspicious`",
				},
				[2]string{
					"call-rule",
					"profile `strict` through group `suspicious`",
				},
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
		"   = note: `call-rule` is set to warn by profile `strict` through group `suspicious`\n" +
		"   = help: to allow it here, add `//glippy:ignore call-rule -- <reason>` on the line before it, or set `call-rule = \"off\"` under `[lint.rules]` in .glippy.toml\n" +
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
				[2]string{"call-rule", "ignored: already shown"},
				[2]string{"api/forbidden-call", "`-D api/forbidden-call`"},
				[2]string{"forbidden-rule", "`-F forbidden-rule`"},
				[2]string{"plain-rule", ""},
				[2]string{"only-rule", "`--only`"},
				[2]string{
					"path-rule",
					"`[[lint.overrides]]` for `**/*_test.go` in .glippy.toml",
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
		"  help: to allow it here, add `//glippy:ignore forbidden-rule -- <reason>` on the line before it; `-F` keeps the command line from allowing it\n" +
		"/project/b.go:3:5: warn[only-rule]: finding\n" +
		"  note: `only-rule` is set to warn by `--only`\n" +
		"  help: to allow it here, add `//glippy:ignore only-rule -- <reason>` on the line before it, or leave it out of `--only`\n" +
		"/project/b.go:5:5: warn[api/forbidden-call]: finding\n" +
		"  note: `api/forbidden-call` is set to warn by `-D api/forbidden-call`\n" +
		"  help: to allow it here, add `//glippy:ignore api/forbidden-call -- <reason>` on the line before it, or pass `-A api/forbidden-call` after `-D api/forbidden-call`\n" +
		"/project/b.go:5:5: warn[path-rule]: finding\n" +
		"  note: `path-rule` is set to warn by `[[lint.overrides]]` for `**/*_test.go` in .glippy.toml\n" +
		"  help: to allow it here, add `//glippy:ignore path-rule -- <reason>` on the line before it, or set `path-rule = \"off\"` in the `[lint.overrides.rules]` of that entry\n" +
		"/project/b.go:5:5: warn[plain-rule]: finding\n"
	if string(short) != shortWant {
		t.Fatalf("short level notes =\n%q\nwant:\n%q", short, shortWant)
	}
}

func TestRuleLevelsQuoteConfigKeysThatNeedIt(t *testing.T) {
	t.Parallel()

	if got := allowConfigLine("api/forbidden-call");
		got != "`\"api/forbidden-call\" = \"off\"`" {
		t.Fatalf("allowConfigLine(policy rule) = %s", got)
	}
	if (*RuleLevels)(nil).take(rules.Selection{ID: "x", Origin: "y"}) {
		t.Fatal("nil levels took a note")
	}
}

func TestLintJSONCarriesTheLevelSource(t *testing.T) {
	t.Parallel()

	input := levelInput(
		t,
		"/project/a.go",
		[2]string{"call-rule", "`[lint.rules]` in .glippy.toml"},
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
	if !strings.Contains(
		string(encoded),
		`"level_source":"` + "`[lint.rules]` in .glippy.toml" + `"`,
	) {
		t.Fatalf("diagnostics JSON = %s", encoded)
	}
}
