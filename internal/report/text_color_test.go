package report

import (
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/baseline"
	fixengine "github.com/faustbrian/glippy/internal/fix"
	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/source"
	"github.com/faustbrian/glippy/internal/suppressions"
	"golang.org/x/tools/go/packages"
)

const (
	colorBold = "\x1b[1m"
	colorRed = "\x1b[1;31m"
	colorYellow = "\x1b[1;33m"
	colorBlue = "\x1b[1;34m"
	colorCyan = "\x1b[1;36m"
	colorReset = "\x1b[0m"
)

func painted(code, text string) string {
	return code + text + colorReset
}

// colorFixture returns one file with an error diagnostic, a warning, a
// suppression problem, an unused suppression and a baseline problem.
func colorFixture(t *testing.T) (*source.File, analysis.Result) {
	t.Helper()
	input := "package sample\nfunc run() {\n\ttarget()\n\tother()\n}\n//glippy:ignore call-rule -- legacy call\n"
	file, err := source.Load("/project/source.go", []byte(input))
	if err != nil {
		t.Fatal(err)
	}
	target := strings.Index(input, "target()")
	other := strings.Index(input, "other()")
	directive := strings.Index(input, "//glippy:")
	return file, analysis.Result{
		Path: file.Path(),
		Digest: file.Digest(),
		Diagnostics: []rules.Diagnostic{
			{
				RuleID: "call-rule",
				Severity: rules.SeverityError,
				MessageKey: "call",
				Message: "call requires review",
				Path: file.Path(),
				Digest: file.Digest(),
				Targets: []string{"linux/amd64"},
				Range: source.Range{Start: target, End: target + len("target()")},
				Related: []rules.Related{
					{
						Range: source.Range{Start: 15, End: 19},
						Message: "owning function",
					},
				},
				Notes: []string{"review the result"},
				Help: "replace the target",
				Fixes: []rules.Fix{{Name: "rewrite", Safety: rules.FixSafe}},
				WithheldFixes: []rules.WithheldFix{
					{
						Name: "keep-comments",
						Reason: rules.FixWithheldComments,
						Message: "it would remove comments",
					},
				},
			},
			{
				RuleID: "other-rule",
				Severity: rules.SeverityWarn,
				MessageKey: "other",
				Message: "other call",
				Path: file.Path(),
				Digest: file.Digest(),
				Range: source.Range{Start: other, End: other},
			},
		},
		SuppressionProblems: []suppressions.Problem{
			{
				Kind: suppressions.ProblemMalformed,
				Range: source.Range{Start: 0, End: len("package")},
				Message: "malformed suppression",
			},
		},
		UnusedSuppressions: []suppressions.Directive{
			{
				Scope: suppressions.ScopeNextLine,
				RuleID: "call-rule",
				Range: source.Range{Start: directive, End: len(input) - 1},
				Reason: "legacy call",
			},
		},
		BaselineProblems: []baseline.Problem{
			{
				Kind: baseline.ProblemStale,
				Entry: baseline.Entry{RuleID: "call-rule", MessageKey: "call"},
				Remaining: 1,
			},
		},
	}
}

func TestRenderLintTextWithColorPaintsLikeRustc(t *testing.T) {
	t.Parallel()

	file, result := colorFixture(t)
	inputs := []LintTextInput{{File: file, Result: result}}
	got, err := RenderLintTextWith(inputs, TextOptions{Color: true})
	if err != nil {
		t.Fatal(err)
	}
	gutter := painted(colorBlue, "   |")
	equals := "   " + painted(colorBlue, "=") + " "
	want := painted(colorRed, "error") +
		painted(colorBold, "[call-rule]") +
		"[linux/amd64]" +
		painted(colorBold, ": call requires review") +
		"\n" +
		"  " +
		painted(colorBlue, "-->") +
		" /project/source.go:3:2\n" +
		gutter +
		"\n" +
		painted(colorBlue, " 2 |") +
		" func run() {\n" +
		gutter +
		" " +
		painted(colorBlue, "----") +
		" " +
		painted(colorBlue, "owning function") +
		"\n" +
		painted(colorBlue, " 3 |") +
		"         target()\n" +
		gutter +
		"         " +
		painted(colorRed, "^^^^^^^^") +
		"\n" +
		gutter +
		"\n" +
		equals +
		painted(colorBold, "note:") +
		" review the result\n" +
		equals +
		painted(colorCyan, "help:") +
		" replace the target\n" +
		equals +
		painted(colorBold, "fix[safe]:") +
		" rewrite (apply with --fix)\n" +
		equals +
		painted(colorBold, "fix[keep-comments] withheld:") +
		" it would remove comments\n" +
		"\n" +
		painted(colorYellow, "warn") +
		painted(colorBold, "[other-rule]") +
		painted(colorBold, ": other call") +
		"\n" +
		"  " +
		painted(colorBlue, "-->") +
		" /project/source.go:4:2\n" +
		gutter +
		"\n" +
		painted(colorBlue, " 4 |") +
		"         other()\n" +
		gutter +
		"         " +
		painted(colorYellow, "^") +
		"\n" +
		"\n" +
		painted(colorYellow, "suppression[malformed]") +
		painted(colorBold, ": malformed suppression") +
		"\n" +
		"  " +
		painted(colorBlue, "-->") +
		" /project/source.go:1:1\n" +
		gutter +
		"\n" +
		painted(colorBlue, " 1 |") +
		" package sample\n" +
		gutter +
		" " +
		painted(colorYellow, "^^^^^^^") +
		"\n" +
		"\n" +
		painted(colorYellow, "unused suppression[call-rule]") +
		painted(colorBold, ": legacy call") +
		"\n" +
		"  " +
		painted(colorBlue, "-->") +
		" /project/source.go:6:1\n" +
		gutter +
		"\n" +
		painted(colorBlue, " 6 |") +
		" //glippy:ignore call-rule -- legacy call\n" +
		gutter +
		" " +
		painted(colorYellow, strings.Repeat("^", 40)) +
		"\n" +
		"\n" +
		"/project/source.go: " +
		painted(colorYellow, "baseline[stale]") +
		": call-rule/call has 1 unmatched occurrence(s)\n"
	if string(got) != want {
		t.Fatalf("RenderLintTextWith(color) =\n%q\nwant:\n%q", got, want)
	}

	plainWant := "error[call-rule][linux/amd64]: call requires review\n" +
		"  --> /project/source.go:3:2\n" +
		"   |\n" +
		" 2 | func run() {\n" +
		"   | ---- owning function\n" +
		" 3 |         target()\n" +
		"   |         ^^^^^^^^\n" +
		"   |\n" +
		"   = note: review the result\n" +
		"   = help: replace the target\n" +
		"   = fix[safe]: rewrite (apply with --fix)\n" +
		"   = fix[keep-comments] withheld: it would remove comments\n" +
		"\n" +
		"warn[other-rule]: other call\n" +
		"  --> /project/source.go:4:2\n" +
		"   |\n" +
		" 4 |         other()\n" +
		"   |         ^\n" +
		"\n" +
		"suppression[malformed]: malformed suppression\n" +
		"  --> /project/source.go:1:1\n" +
		"   |\n" +
		" 1 | package sample\n" +
		"   | ^^^^^^^\n" +
		"\n" +
		"unused suppression[call-rule]: legacy call\n" +
		"  --> /project/source.go:6:1\n" +
		"   |\n" +
		" 6 | //glippy:ignore call-rule -- legacy call\n" +
		"   | " +
		strings.Repeat("^", 40) +
		"\n" +
		"\n" +
		"/project/source.go: baseline[stale]: call-rule/call has 1 unmatched occurrence(s)\n"
	for name, render := range
		map[string]func() (
			[]byte,
			error,
		){
			"RenderLintText": func() ([]byte, error) {
				return RenderLintText(inputs)
			},
			"RenderLintTextWith": func() ([]byte, error) {
				return RenderLintTextWith(inputs, TextOptions{})
			},
		} {
		plain, err := render()
		if err != nil {
			t.Fatal(err)
		}
		if string(plain) != plainWant {
			t.Fatalf("%s() =\n%q\nwant:\n%q", name, plain, plainWant)
		}
	}
}

func TestRenderLintTextWithColorPaintsShortOutput(t *testing.T) {
	t.Parallel()

	file, result := colorFixture(t)
	result.BaselineProblems = nil
	got, err := RenderLintTextWith(
		[]LintTextInput{{File: file, Result: result}},
		TextOptions{Short: true, Color: true},
	)
	if err != nil {
		t.Fatal(err)
	}
	want := painted(colorBold, "/project/source.go:3:2:") +
		" " +
		painted(colorRed, "error") +
		painted(colorBold, "[call-rule]") +
		"[linux/amd64]" +
		painted(colorBold, ": call requires review") +
		"\n" +
		"  " +
		painted(colorBold, "related") +
		" /project/source.go:2:1: owning function\n" +
		"  " +
		painted(colorBold, "note:") +
		" review the result\n" +
		"  " +
		painted(colorCyan, "help:") +
		" replace the target\n" +
		"  " +
		painted(colorBold, "fix[safe]:") +
		" rewrite (apply with --fix)\n" +
		"  " +
		painted(colorBold, "fix[keep-comments] withheld:") +
		" it would remove comments\n" +
		painted(colorBold, "/project/source.go:4:2:") +
		" " +
		painted(colorYellow, "warn") +
		painted(colorBold, "[other-rule]") +
		painted(colorBold, ": other call") +
		"\n" +
		painted(colorBold, "/project/source.go:1:1:") +
		" " +
		painted(colorYellow, "suppression[malformed]") +
		painted(colorBold, ": malformed suppression") +
		"\n" +
		painted(colorBold, "/project/source.go:6:1:") +
		" " +
		painted(colorYellow, "unused suppression[call-rule]") +
		painted(colorBold, ": legacy call") +
		"\n"
	if string(got) != want {
		t.Fatalf("RenderLintTextWith(short, color) =\n%q\nwant:\n%q", got, want)
	}
	plain, err := RenderLintTextWith(
		[]LintTextInput{{File: file, Result: result}},
		TextOptions{Short: true},
	)
	if err != nil {
		t.Fatal(err)
	}
	unchanged, err := RenderLintShortText([]LintTextInput{{File: file, Result: result}})
	if err != nil || string(plain) != string(unchanged) {
		t.Fatalf("RenderLintTextWith(short) = %q, %v; want %q", plain, err, unchanged)
	}
}

func TestRenderPackageLintTextWithColorPaintsProblemLabels(t *testing.T) {
	t.Parallel()

	diagnostics := []analysis.PackageDiagnostic{
		{
			PackageID: "a/package",
			Position: "/project/a.go:1:1",
			Message: "expected declaration",
			Kind: packages.ParseError,
		},
	}
	problems := []analysis.PackageSourceProblem{
		{Path: "/project/a.go", Digest: source.Digest{1}, Message: "invalid source a"},
	}
	for _, short := range []bool{false, true} {
		got, err := RenderPackageLintTextWith(
			nil,
			diagnostics,
			problems,
			TextOptions{Short: short, Color: true},
		)
		if err != nil {
			t.Fatal(err)
		}
		want := "/project/a.go:1:1: " +
			painted(colorRed, "package[parse]") +
			" a/package: expected declaration\n" +
			"/project/a.go: " +
			painted(colorRed, "source") +
			": invalid source a\n"
		if string(got) != want {
			t.Fatalf(
				"RenderPackageLintTextWith(short %v) = %q, want %q",
				short,
				got,
				want,
			)
		}
		plainWant := "/project/a.go:1:1: package[parse] a/package: expected declaration\n" +
			"/project/a.go: source: invalid source a\n"
		plain, err := RenderPackageLintTextWith(
			nil,
			diagnostics,
			problems,
			TextOptions{Short: short},
		)
		if err != nil || string(plain) != plainWant {
			t.Fatalf(
				"RenderPackageLintTextWith(plain) = %q, %v; want %q",
				plain,
				err,
				plainWant,
			)
		}
		render := RenderPackageLintText
		if short {
			render = RenderPackageLintShortText
		}
		unchanged, err := render(nil, diagnostics, problems)
		if err != nil || string(unchanged) != plainWant {
			t.Fatalf(
				"plain package render = %q, %v; want %q",
				unchanged,
				err,
				plainWant,
			)
		}
	}
}

func TestRenderLintFixTextWithColorPaintsRejectedFixes(t *testing.T) {
	t.Parallel()

	input := "package sample\nfunc run(){target()}\n"
	file, err := source.Load("/project/source.go", []byte(input))
	if err != nil {
		t.Fatal(err)
	}
	start := strings.Index(input, "target")
	inputs := []LintFixTextInput{
		{
			File: file,
			Result: analysis.Result{Path: file.Path(), Digest: file.Digest()},
			Outcome: LintFixOutcome{
				Path: file.Path(),
				SourceDigest: file.Digest(),
				Status: LintFileConflict,
				Rejected: []fixengine.Rejection{
					{
						RuleID: "call-rule",
						FixName: "rewrite",
						Range: source.Range{
							Start: start,
							End: start + len("target"),
						},
						Reason: fixengine.RejectionConflict,
						Message: "conflicts with another edit",
					},
				},
			},
		},
	}
	got, err := RenderLintFixTextWith(inputs, TextOptions{Color: true})
	if err != nil {
		t.Fatal(err)
	}
	gutter := painted(colorBlue, "   |")
	want := painted(colorYellow, "rejected fix[call-rule/rewrite/conflict]") +
		painted(colorBold, ": conflicts with another edit") +
		"\n" +
		"  " +
		painted(colorBlue, "-->") +
		" /project/source.go:2:12\n" +
		gutter +
		"\n" +
		painted(colorBlue, " 2 |") +
		" func run(){target()}\n" +
		gutter +
		"            " +
		painted(colorYellow, "^^^^^^") +
		"\n"
	if string(got) != want {
		t.Fatalf("RenderLintFixTextWith(color) =\n%q\nwant:\n%q", got, want)
	}
	short, err := RenderLintFixTextWith(inputs, TextOptions{Short: true, Color: true})
	if err != nil {
		t.Fatal(err)
	}
	shortWant := painted(colorBold, "/project/source.go:2:12:") +
		" " +
		painted(colorYellow, "rejected fix[call-rule/rewrite/conflict]") +
		painted(colorBold, ": conflicts with another edit") +
		"\n"
	if string(short) != shortWant {
		t.Fatalf("RenderLintFixTextWith(short, color) = %q, want %q", short, shortWant)
	}
}

func TestRenderLintTextWithColorPaintsElidedFrameLines(t *testing.T) {
	t.Parallel()

	input := "package sample\nvar value = []int{\n1,\n2,\n3,\n4,\n5,\n6,\n7,\n8,\n}\n"
	file, err := source.Load("/project/source.go", []byte(input))
	if err != nil {
		t.Fatal(err)
	}
	start := strings.Index(input, "[]int")
	result := analysis.Result{
		Path: file.Path(),
		Digest: file.Digest(),
		Diagnostics: []rules.Diagnostic{
			{
				RuleID: "long-rule",
				Severity: rules.SeverityOff,
				Message: "long value",
				Path: file.Path(),
				Digest: file.Digest(),
				Range: source.Range{Start: start, End: len(input) - 1},
			},
		},
	}
	got, err := RenderLintTextWith(
		[]LintTextInput{{File: file, Result: result}},
		TextOptions{Color: true},
	)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(got), painted(colorBlue, "... |") + " ...\n") ||
		!strings.HasPrefix(string(got), painted(colorBold, "off")) {
		t.Fatalf("RenderLintTextWith(elided, color) =\n%q", got)
	}
}
