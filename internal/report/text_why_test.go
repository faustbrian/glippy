package report

import (
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/source"
)

// whyRegistry returns the default registry with why lines for two rules.
func whyRegistry(t *testing.T) *rules.Registry {
	t.Helper()
	registry, err := rules.NewDefaultRegistry()
	if err != nil {
		t.Fatal(err)
	}
	registry, err = registry.WithWhy(
		map[string]string{
			"context-key": "a built-in key type can collide with keys of other packages",
			"nilness": "dereferencing a nil value panics at run time",
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	return registry
}

func whyInput(t *testing.T, path string, ruleIDs ...string) LintTextInput {
	t.Helper()
	input := "package sample\n\nvar first = 1\n\nvar second = 2\n"
	file, err := source.Load(path, []byte(input))
	if err != nil {
		t.Fatal(err)
	}
	result := analysis.Result{Path: file.Path(), Digest: file.Digest()}
	for index, ruleID := range ruleIDs {
		anchor := "first"
		if index % 2 == 1 {
			anchor = "second"
		}
		start := strings.Index(input, anchor)
		result.Diagnostics = append(
			result.Diagnostics,
			rules.Diagnostic{
				RuleID: ruleID,
				Severity: rules.SeverityWarn,
				Message: "finding",
				Path: file.Path(),
				Digest: file.Digest(),
				Range: source.Range{Start: start, End: start + len(anchor)},
				Help: "https://example.test/" + ruleID,
			},
		)
	}
	return LintTextInput{File: file, Result: result}
}

func TestRenderLintTextSaysWhyOncePerRulePerRun(t *testing.T) {
	t.Parallel()

	notes := NewRuleNotes(whyRegistry(t))
	first, err := RenderLintTextWith(
		[]LintTextInput{whyInput(t, "/project/a.go", "context-key", "context-key")},
		TextOptions{Notes: notes},
	)
	if err != nil {
		t.Fatal(err)
	}
	want := "warn[context-key]: finding\n" +
		"  --> /project/a.go:3:5\n" +
		"   |\n" +
		" 3 | var first = 1\n" +
		"   |     ^^^^^\n" +
		"   |\n" +
		"   = help: for further information visit https://example.test/context-key\n" +
		"   = note: a built-in key type can collide with keys of other packages\n" +
		"   = help: for details run `glippy explain context-key`\n" +
		"\n" +
		"warn[context-key]: finding\n" +
		"  --> /project/a.go:5:5\n" +
		"   |\n" +
		" 5 | var second = 2\n" +
		"   |     ^^^^^^\n" +
		"   |\n" +
		"   = help: for further information visit https://example.test/context-key\n"
	if string(first) != want {
		t.Fatalf("first run =\n%q\nwant:\n%q", first, want)
	}
	// A later rendering in the same run says why only for new rules.
	second, err := RenderLintTextWith(
		[]LintTextInput{
			whyInput(t, "/project/b.go", "context-key", "nilness", "unknown-rule"),
		},
		TextOptions{Short: true, Notes: notes},
	)
	if err != nil {
		t.Fatal(err)
	}
	shortWant := "/project/b.go:3:5: warn[context-key]: finding\n" +
		"  help: for further information visit https://example.test/context-key\n" +
		"/project/b.go:3:5: warn[unknown-rule]: finding\n" +
		"  help: for further information visit https://example.test/unknown-rule\n" +
		"/project/b.go:5:5: warn[nilness]: finding\n" +
		"  help: for further information visit https://example.test/nilness\n" +
		"  note: dereferencing a nil value panics at run time\n" +
		"  help: for details run `glippy explain nilness`\n"
	if string(second) != shortWant {
		t.Fatalf("second run =\n%q\nwant:\n%q", second, shortWant)
	}
}

func TestRenderLintTextKeepsGuidanceHelpAndNeedsNoNotes(t *testing.T) {
	t.Parallel()

	input := whyInput(t, "/project/a.go", "context-key")
	input.Result.Diagnostics[0].Help = "use a private key type"
	got, err := RenderLintText([]LintTextInput{input})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(string(got), "   = help: use a private key type\n") {
		t.Fatalf("guidance help =\n%q", got)
	}
	if (*RuleNotes)(nil).take("context-key") != "" {
		t.Fatal("nil notes said why")
	}
}

func TestRenderLintTextSkipsASecondExplainPointer(t *testing.T) {
	t.Parallel()

	input := whyInput(t, "/project/a.go", "nilness")
	input.Result.Diagnostics[0].Help = "run `glippy explain nilness` for the rule contract"
	got, err := RenderLintTextWith(
		[]LintTextInput{input},
		TextOptions{Short: true, Notes: NewRuleNotes(whyRegistry(t))},
	)
	if err != nil {
		t.Fatal(err)
	}
	want := "/project/a.go:3:5: warn[nilness]: finding\n" +
		"  help: run `glippy explain nilness` for the rule contract\n" +
		"  note: dereferencing a nil value panics at run time\n"
	if string(got) != want {
		t.Fatalf("explain pointer =\n%q\nwant:\n%q", got, want)
	}
}
