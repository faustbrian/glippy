package report

import (
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	fixengine "github.com/faustbrian/glippy/internal/fix"
	glippyformat "github.com/faustbrian/glippy/internal/format"
	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/source"
)

// renderFixFinding renders one warning at the start of anchor with the given
// fixes and withheld fixes.
func renderFixFinding(
	t *testing.T,
	input string,
	anchor string,
	options TextOptions,
	fixes []rules.Fix,
	withheld []rules.WithheldFix,
) string {
	t.Helper()
	file, err := source.Load("/project/source.go", []byte(input))
	if err != nil {
		t.Fatal(err)
	}
	start := strings.Index(input, anchor)
	if start < 0 {
		t.Fatalf("input has no %q", anchor)
	}
	result := analysis.Result{
		Path: file.Path(),
		Digest: file.Digest(),
		Diagnostics: []rules.Diagnostic{
			{
				RuleID: "fix-rule",
				Severity: rules.SeverityWarn,
				Message: "fixable",
				Path: file.Path(),
				Digest: file.Digest(),
				Range: source.Range{Start: start, End: start + len(anchor)},
				Fixes: fixes,
				WithheldFixes: withheld,
			},
		},
	}
	got, err := RenderLintTextWith([]LintTextInput{{File: file, Result: result}}, options)
	if err != nil {
		t.Fatal(err)
	}
	return string(got)
}

// replace returns an edit replacing the first old in input.
func replace(input, old, new string) rules.Edit {
	start := strings.Index(input, old)
	return rules.Edit{Range: source.Range{Start: start, End: start + len(old)}, NewText: new}
}

// fixLines returns the lines after the fix heading line of a rendering.
func fixLines(t *testing.T, rendered string) string {
	t.Helper()
	index := strings.Index(rendered, "fix[")
	if index < 0 {
		t.Fatalf("rendering has no fix:\n%s", rendered)
	}
	return rendered[strings.LastIndex(rendered[:index], "\n") + 1:]
}

const fixInput = "package sample\n\nfunc run(value int) {\n\tvalue = value\n\tprintln(value)\n}\n"

func TestRenderLintTextShowsSingleLineReplacement(t *testing.T) {
	t.Parallel()

	got := fixLines(
		t,
		renderFixFinding(
			t,
			fixInput,
			"println",
			TextOptions{},
			[]rules.Fix{
				{
					Name: "use-print",
					Safety: rules.FixSafe,
					Edits: []rules.Edit{replace(fixInput, "println", "print")},
				},
			},
			nil,
		),
	)
	want := "   = fix[safe]: use-print (apply with --fix)\n" +
		"   |\n" +
		" 5 -         println(value)\n" +
		" 5 +         print(value)\n" +
		"   |\n"
	if got != want {
		t.Fatalf("fix =\n%q\nwant:\n%q", got, want)
	}
}

func TestRenderLintTextShowsDeletionWithItsFlagAndImports(t *testing.T) {
	t.Parallel()

	got := fixLines(
		t,
		renderFixFinding(
			t,
			fixInput,
			"value = value",
			TextOptions{},
			[]rules.Fix{
				{
					Name: "remove-self-assignment",
					Safety: rules.FixSuggestion,
					Edits: []rules.Edit{
						replace(fixInput, "\tvalue = value\n", ""),
					},
					RequiredImports: []rules.ImportRequirement{
						{Path: "net", Name: "net"},
					},
				},
			},
			nil,
		),
	)
	want := "   = fix[suggestion]: remove-self-assignment (apply with --fix-suggestions; adds import \"net\")\n" +
		"   |\n" +
		" 4 -         value = value\n" +
		"   |\n"
	if got != want {
		t.Fatalf("fix =\n%q\nwant:\n%q", got, want)
	}
}

func TestRenderLintTextShowsMultiLineInsertion(t *testing.T) {
	t.Parallel()

	start := strings.Index(fixInput, "\tprintln")
	got := fixLines(
		t,
		renderFixFinding(
			t,
			fixInput,
			"println",
			TextOptions{},
			[]rules.Fix{
				{
					Name: "trace",
					Safety: rules.FixUnsafe,
					Edits: []rules.Edit{
						{
							Range: source.Range{
								Start: start,
								End: start,
							},
							NewText: "\ttrace(1)\n\ttrace(2)\n",
						},
					},
				},
			},
			nil,
		),
	)
	want := "   = fix[unsafe]: trace (apply with --fix-unsafe)\n" +
		"   |\n" +
		" 5 +         trace(1)\n" +
		" 6 +         trace(2)\n" +
		"   |\n"
	if got != want {
		t.Fatalf("fix =\n%q\nwant:\n%q", got, want)
	}
}

func TestRenderLintTextShowsEditsOnTwoLines(t *testing.T) {
	t.Parallel()

	got := fixLines(
		t,
		renderFixFinding(
			t,
			fixInput,
			"value = value",
			TextOptions{},
			[]rules.Fix{
				{
					Name: "rename",
					Safety: rules.FixSafe,
					Edits: []rules.Edit{
						replace(
							fixInput,
							"println(value)",
							"println(count)",
						),
						replace(
							fixInput,
							"value = value",
							"count := value",
						),
					},
				},
			},
			nil,
		),
	)
	want := "   = fix[safe]: rename (apply with --fix)\n" +
		"   |\n" +
		" 4 -         value = value\n" +
		" 5 -         println(value)\n" +
		" 4 +         count := value\n" +
		" 5 +         println(count)\n" +
		"   |\n"
	if got != want {
		t.Fatalf("fix =\n%q\nwant:\n%q", got, want)
	}
}

func TestRenderLintTextMarksInsertionInsideALine(t *testing.T) {
	t.Parallel()

	start := strings.Index(fixInput, "(value)\n}")
	got := fixLines(
		t,
		renderFixFinding(
			t,
			fixInput,
			"println",
			TextOptions{Color: true},
			[]rules.Fix{
				{
					Name: "add-argument",
					Safety: rules.FixSafe,
					Edits: []rules.Edit{
						{
							Range: source.Range{
								Start: start + 1,
								End: start + 1,
							},
							NewText: "1, ",
						},
					},
				},
			},
			nil,
		),
	)
	want := "   " +
		painted(colorBlue, "=") +
		" " +
		painted(colorBold, "fix[safe]:") +
		" add-argument (apply with --fix)\n" +
		painted(colorBlue, "   |") +
		"\n" +
		painted(colorBlue, " 5 |") +
		"         println(1, value)\n" +
		painted(colorBlue, "   |") +
		"                 " +
		painted("\x1b[1;32m", "~~~") +
		"\n" +
		painted(colorBlue, "   |") +
		"\n"
	if got != want {
		t.Fatalf("fix =\n%q\nwant:\n%q", got, want)
	}
}

func TestRenderLintTextPaintsAndCapsLongFixes(t *testing.T) {
	t.Parallel()

	input := "package sample\n\nvar values = []int{\n1,\n2,\n3,\n4,\n5,\n6,\n7,\n8,\n}\n"
	start := strings.Index(input, "1,")
	end := strings.Index(input, "}\n")
	got := fixLines(
		t,
		renderFixFinding(
			t,
			input,
			"values",
			TextOptions{Color: true},
			[]rules.Fix{
				{
					Name: "clear",
					Safety: rules.FixSafe,
					Edits: []rules.Edit{
						{
							Range: source.Range{Start: start, End: end},
							NewText: "0,\n",
						},
					},
				},
			},
			nil,
		),
	)
	red := painted(colorRed, "-")
	want := "   " +
		painted(colorBlue, "=") +
		" " +
		painted(colorBold, "fix[safe]:") +
		" clear (apply with --fix)\n" +
		painted(colorBlue, "   |") +
		"\n" +
		painted(colorBlue, " 4") +
		" " +
		red +
		" 1,\n" +
		painted(colorBlue, " 5") +
		" " +
		red +
		" 2,\n" +
		painted(colorBlue, " 6") +
		" " +
		red +
		" 3,\n" +
		painted(colorBlue, " 7") +
		" " +
		red +
		" 4,\n" +
		painted(colorBlue, " 8") +
		" " +
		red +
		" 5,\n" +
		painted(colorBlue, " 9") +
		" " +
		red +
		" 6,\n" +
		painted(colorBlue, "   |") +
		" ... 3 more lines\n" +
		painted(colorBlue, "   |") +
		"\n"
	if !strings.HasPrefix(got, want) {
		t.Fatalf("fix =\n%q\nwant prefix:\n%q", got, want)
	}
}

func TestRenderLintTextShowsWithheldFixReasonAndShortHeadings(t *testing.T) {
	t.Parallel()

	fixes := []rules.Fix{
		{Name: "empty", Safety: rules.FixSafe},
		{
			Name: "overlap",
			Safety: rules.FixSafe,
			Edits: []rules.Edit{
				replace(fixInput, "value = value", "a"),
				replace(fixInput, "value = ", "b"),
			},
		},
	}
	withheld := []rules.WithheldFix{
		{
			Name: "rewrite",
			Reason: rules.FixWithheldComments,
			Message: "rewriting this call would remove comments",
		},
	}
	got := fixLines(t, renderFixFinding(t, fixInput, "println", TextOptions{}, fixes, withheld))
	want := "   = fix[safe]: empty (apply with --fix)\n" +
		"   = fix[safe]: overlap (apply with --fix)\n" +
		"   = fix[rewrite] withheld: rewriting this call would remove comments\n"
	if got != want {
		t.Fatalf("fix =\n%q\nwant:\n%q", got, want)
	}
	short := renderFixFinding(t, fixInput, "println", TextOptions{Short: true}, fixes, withheld)
	shortWant := "/project/source.go:5:2: warn[fix-rule]: fixable\n" +
		"  fix[safe]: empty (apply with --fix)\n" +
		"  fix[safe]: overlap (apply with --fix)\n" +
		"  fix[rewrite] withheld: rewriting this call would remove comments\n"
	if short != shortWant {
		t.Fatalf("short =\n%q\nwant:\n%q", short, shortWant)
	}
}

// TestRenderLintTextFixMatchesAppliedFixBytes checks that each added line
// of a snippet is the line --fix writes.
func TestRenderLintTextFixMatchesAppliedFixBytes(t *testing.T) {
	t.Parallel()

	input := "package sample\n\nfunc run(value int) {\n\tvalue = value\n\tprintln(value)\n}\n"
	file, err := source.Load("/project/source.go", []byte(input))
	if err != nil {
		t.Fatal(err)
	}
	for _, fix := range
		[]rules.Fix{
			{
				Name: "rename",
				Safety: rules.FixSafe,
				Edits: []rules.Edit{
					replace(input, "value = value", "count := value"),
					replace(input, "println(value)", "println(count)"),
				},
			},
			{
				Name: "remove",
				Safety: rules.FixSafe,
				Edits: []rules.Edit{replace(input, "\tvalue = value\n", "")},
			},
		} {
		applied, err := fixengine.Coordinate(
			file,
			[]fixengine.Selection{
				{
					Diagnostic: rules.Diagnostic{
						RuleID: "fix-rule",
						Path: file.Path(),
						Digest: file.Digest(),
						Range: fix.Edits[0].Range,
						Fixes: []rules.Fix{fix},
					},
					FixName: fix.Name,
				},
			},
			fixengine.Options{
				Format: glippyformat.Options{
					Width: 100,
					TabWidth: 8,
					FitBudget: 1_000,
				},
			},
		)
		if err != nil {
			t.Fatal(err)
		}
		written := strings.Split(string(applied.Bytes), "\n")
		lines := fixSnippet(newTextSource(file), fix)
		for _, line := range lines {
			if line.sign != '+' {
				continue
			}
			want, _ := renderFrameLine([]byte(written[line.number - 1]), 0, 0)
			if line.text != want {
				t.Fatalf(
					"%s: snippet line %d = %q, --fix writes %q",
					fix.Name,
					line.number,
					line.text,
					want,
				)
			}
		}
		if fix.Name == "remove" &&
			strings.Contains(string(applied.Bytes), "value = value") {
			t.Fatalf("--fix kept the removed line: %q", applied.Bytes)
		}
	}
}

func TestRenderLintTextOmitsLinesAFixLeavesUnchanged(t *testing.T) {
	t.Parallel()

	got := fixLines(
		t,
		renderFixFinding(
			t,
			fixInput,
			"println",
			TextOptions{},
			[]rules.Fix{
				{
					Name: "use-print",
					Safety: rules.FixSafe,
					Edits: []rules.Edit{
						replace(
							fixInput,
							"value\n\tprintln(value)",
							"value\n\tprint(value)",
						),
					},
				},
			},
			nil,
		),
	)
	want := "   = fix[safe]: use-print (apply with --fix)\n" +
		"   |\n" +
		" 5 -         println(value)\n" +
		" 5 +         print(value)\n" +
		"   |\n"
	if got != want {
		t.Fatalf("fix =\n%q\nwant:\n%q", got, want)
	}
}
