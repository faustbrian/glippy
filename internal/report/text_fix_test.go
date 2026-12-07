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
	want := "   = fix[suggestion]: remove-self-assignment (apply with --fix-suggestions; needs import \"net\")\n" +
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
	if got != want {
		t.Fatalf("fix =\n%q\nwant:\n%q", got, want)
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
			{
				Name: "split-and-close",
				Safety: rules.FixSafe,
				Edits: []rules.Edit{
					replace(input, "value = value", "value = value\n\tvalue++"),
					replace(input, "}\n", "} // end\n"),
				},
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
		original := strings.Split(input, "\n")
		written := strings.Split(string(applied.Bytes), "\n")
		lines := fixSnippet(newTextSource(file), fix)
		if len(lines) == 0 {
			t.Fatalf("%s: empty snippet", fix.Name)
		}
		removed, added := 0, 0
		for _, line := range lines {
			switch line.sign {
			case fixSignRemoved:
				removed++
				if line.raw != original[line.number - 1] {
					t.Fatalf(
						"%s: removed line %d = %q, source has %q",
						fix.Name,
						line.number,
						line.raw,
						original[line.number - 1],
					)
				}
			case fixSignAdded:
				added++
				if line.raw != written[line.number - 1] {
					t.Fatalf(
						"%s: added line %d = %q, --fix writes %q",
						fix.Name,
						line.number,
						line.raw,
						written[line.number - 1],
					)
				}
			}
		}
		if len(written) - len(original) != added - removed {
			t.Fatalf(
				"%s: snippet changes %d lines, --fix changes %d",
				fix.Name,
				added - removed,
				len(written) - len(original),
			)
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

// fixOnly renders the fix lines of one fix with the given edits on input.
func fixOnly(t *testing.T, input, anchor string, options TextOptions, edits ...rules.Edit) string {
	t.Helper()
	return fixLines(
		t,
		renderFixFinding(
			t,
			input,
			anchor,
			options,
			[]rules.Fix{{Name: "edit", Safety: rules.FixSafe, Edits: edits}},
			nil,
		),
	)
}

func insertAt(offset int, text string) rules.Edit {
	return rules.Edit{Range: source.Range{Start: offset, End: offset}, NewText: text}
}

func TestRenderLintTextShowsSeparateHunksWithoutUnchangedLines(t *testing.T) {
	t.Parallel()

	input := "package sample\n\nfunc run() {\n\tfirst()\n\tkeep()\n\tsecond()\n\tkeep()\n\tthird()\n}\n"
	got := fixOnly(
		t,
		input,
		"first",
		TextOptions{},
		replace(input, "third()", "last()"),
		replace(input, "first()", "one()\n\textra()"),
		replace(input, "second()", "two()"),
	)
	want := "   = fix[safe]: edit (apply with --fix)\n" +
		"   |\n" +
		" 4 -         first()\n" +
		" 4 +         one()\n" +
		" 5 +         extra()\n" +
		"   | ...\n" +
		" 6 -         second()\n" +
		" 7 +         two()\n" +
		"   | ...\n" +
		" 8 -         third()\n" +
		"   | ... 1 more line\n" +
		"   |\n"
	if got != want {
		t.Fatalf("fix =\n%q\nwant:\n%q", got, want)
	}
	if strings.Contains(got, "keep") {
		t.Fatalf("fix shows an unchanged line:\n%s", got)
	}
}

func TestRenderLintTextKeepsTheChangeOfALongLineInView(t *testing.T) {
	t.Parallel()

	input := "package sample\n\nvar text = \"" + strings.Repeat("a", 200) + "old\"\n"
	got := fixOnly(t, input, "text", TextOptions{}, replace(input, "old", "new"))
	lines := strings.Split(got, "\n")
	if len(lines) < 4 ||
		!strings.HasPrefix(lines[2], " 3 - ...") ||
		!strings.HasSuffix(lines[2], "aaold\"") ||
		!strings.HasPrefix(lines[3], " 3 + ...") ||
		!strings.HasSuffix(lines[3], "aanew\"") {
		t.Fatalf("long line fix =\n%s", got)
	}
}

func TestRenderLintTextEscapesControlCharactersInFixText(t *testing.T) {
	t.Parallel()

	got := fixOnly(
		t,
		fixInput,
		"println",
		TextOptions{},
		replace(fixInput, "println", "print\x1b[2J"),
	)
	if strings.Contains(got, "\x1b") || !strings.Contains(got, "print\\x1b[2J(value)") {
		t.Fatalf("escaped fix =\n%q", got)
	}
}

func TestRenderLintTextStripsCarriageReturnsFromFixLines(t *testing.T) {
	t.Parallel()

	input := "package sample\r\n\r\nvar value = 1\r\n"
	got := fixOnly(t, input, "value", TextOptions{}, replace(input, "1", "2"))
	want := "   = fix[safe]: edit (apply with --fix)\n" +
		"   |\n" +
		" 3 - var value = 1\n" +
		" 3 + var value = 2\n" +
		"   |\n"
	if got != want {
		t.Fatalf("CRLF fix =\n%q\nwant:\n%q", got, want)
	}
}

func TestRenderLintTextShowsInsertionsAtTheEndOfTheFile(t *testing.T) {
	t.Parallel()

	withNewline := "package sample\n\nvar value = 1\n"
	got := fixOnly(
		t,
		withNewline,
		"value",
		TextOptions{},
		insertAt(len(withNewline), "var other = 2\n"),
	)
	want := "   = fix[safe]: edit (apply with --fix)\n" +
		"   |\n" +
		" 4 + var other = 2\n" +
		"   |\n"
	if got != want {
		t.Fatalf("insertion after final newline =\n%q\nwant:\n%q", got, want)
	}
	withoutNewline := "package sample\n\nvar value = 1"
	got = fixOnly(
		t,
		withoutNewline,
		"value",
		TextOptions{},
		insertAt(len(withoutNewline), "\nvar other = 2"),
	)
	if got != want {
		t.Fatalf("insertion without final newline =\n%q\nwant:\n%q", got, want)
	}
	got = fixOnly(t, withoutNewline, "value", TextOptions{}, insertAt(len(withoutNewline), "0"))
	want = "   = fix[safe]: edit (apply with --fix)\n" +
		"   |\n" +
		" 3 | var value = 10\n" +
		"   |              ~\n" +
		"   |\n"
	if got != want {
		t.Fatalf("insertion inside the last line =\n%q\nwant:\n%q", got, want)
	}
}

func TestRenderLintTextAlignsInsertionMarkersAfterWideText(t *testing.T) {
	t.Parallel()

	input := "package sample\n\nvar value = f(\"日本\", x)\n"
	start := strings.Index(input, "x)")
	got := fixOnly(t, input, "value", TextOptions{}, insertAt(start, "y, "))
	want := "   = fix[safe]: edit (apply with --fix)\n" +
		"   |\n" +
		" 3 | var value = f(\"日本\", y, x)\n" +
		"   |" +
		strings.Repeat(" ", 23) +
		"~~~\n" +
		"   |\n"
	if got != want {
		t.Fatalf("wide insertion =\n%q\nwant:\n%q", got, want)
	}
}

func TestRenderLintTextOrdersEditsAtOneOffsetAndRejectsDoubleInsertions(t *testing.T) {
	t.Parallel()

	start := strings.Index(fixInput, "println")
	got := fixOnly(
		t,
		fixInput,
		"println",
		TextOptions{},
		replace(fixInput, "println", "print"),
		insertAt(start, "_ = "),
	)
	if !strings.Contains(got, " 5 +         _ = print(value)\n") {
		t.Fatalf("insertion before a replacement =\n%s", got)
	}
	got = fixOnly(
		t,
		fixInput,
		"println",
		TextOptions{},
		insertAt(start, "a"),
		insertAt(start, "b"),
	)
	if got != "   = fix[safe]: edit (apply with --fix)\n" {
		t.Fatalf("double insertion =\n%q", got)
	}
}

func TestRenderLintTextNamesTheLintCommandForOtherCommands(t *testing.T) {
	t.Parallel()

	got := fixOnly(t, fixInput, "println", TextOptions{FixCommand: "glippy lint"})
	if got != "   = fix[safe]: edit (apply with glippy lint --fix)\n" {
		t.Fatalf("check fix heading = %q", got)
	}
}

func TestRenderLintTextSkipsHunksAFixLeavesUnchanged(t *testing.T) {
	t.Parallel()

	got := fixOnly(
		t,
		fixInput,
		"println",
		TextOptions{},
		replace(fixInput, "func run", "func run"),
		replace(fixInput, "println", "print"),
	)
	want := "   = fix[safe]: edit (apply with --fix)\n" +
		"   |\n" +
		" 5 -         println(value)\n" +
		" 5 +         print(value)\n" +
		"   |\n"
	if got != want {
		t.Fatalf("fix =\n%q\nwant:\n%q", got, want)
	}
}

func TestRenderLintTextNumbersLinesAfterABlankedHunk(t *testing.T) {
	t.Parallel()

	got := fixOnly(
		t,
		fixInput,
		"println",
		TextOptions{},
		replace(fixInput, "value = value", ""),
		replace(fixInput, "}\n", "} // end\n"),
	)
	want := "   = fix[safe]: edit (apply with --fix)\n" +
		"   |\n" +
		" 4 -         value = value\n" +
		"   | ...\n" +
		" 6 - }\n" +
		" 6 + } // end\n" +
		"   |\n"
	if got != want {
		t.Fatalf("fix =\n%q\nwant:\n%q", got, want)
	}
}
