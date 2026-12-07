package report

import (
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/source"
)

const relatedInput = "package sample\n\nfunc run() error {\n" +
	"\tvalue, err := load()\n" +
	"\tif err != nil {\n" +
	"\t\treturn err\n" +
	"\t}\n" +
	"\tuse(value)\n" +
	"\tuse(value)\n" +
	"\tuse(value)\n" +
	"\tuse(value)\n" +
	"\treturn nil\n" +
	"}\n"

func TestRenderLintTextDrawsRelatedSpanOnTheSameLine(t *testing.T) {
	t.Parallel()

	got := renderLabelled(
		t,
		relatedInput,
		"err :=",
		"",
		TextOptions{},
		relatedAt(relatedInput, "load()", "", "loader"),
	)
	want := "error[label-rule]: labelled\n" +
		"  --> /project/source.go:4:9\n" +
		"   |\n" +
		" 4 |         value, err := load()\n" +
		"   |                ^^^^^^ ------ loader\n"
	if got != want {
		t.Fatalf("same line =\n%q\nwant:\n%q", got, want)
	}
}

func TestRenderLintTextDrawsNearbyRelatedSpansInTheFrame(t *testing.T) {
	t.Parallel()

	got := renderLabelled(
		t,
		relatedInput,
		"return err",
		"returned here",
		TextOptions{},
		relatedAt(relatedInput, "err :=", "assigned here", "assignment"),
		relatedAt(relatedInput, "use(value)", "", "first use"),
	)
	want := "error[label-rule]: labelled\n" +
		"  --> /project/source.go:6:3\n" +
		"   |\n" +
		" 4 |         value, err := load()\n" +
		"   |                ------ assigned here\n" +
		" 5 |         if err != nil {\n" +
		" 6 |                 return err\n" +
		"   |                 ^^^^^^^^^^ returned here\n" +
		" 7 |         }\n" +
		" 8 |         use(value)\n" +
		"   |         ---------- first use\n"
	if got != want {
		t.Fatalf("nearby =\n%q\nwant:\n%q", got, want)
	}
}

func TestRenderLintTextElidesLongerGapsToNearbySpans(t *testing.T) {
	t.Parallel()

	got := renderLabelled(
		t,
		relatedInput,
		"value, err",
		"",
		TextOptions{},
		relatedAt(relatedInput, "}", "", "block end"),
	)
	want := "error[label-rule]: labelled\n" +
		"  --> /project/source.go:4:2\n" +
		"   |\n" +
		" 4 |         value, err := load()\n" +
		"   |         ^^^^^^^^^^\n" +
		"... | ...\n" +
		" 7 |         }\n" +
		"   |         - block end\n"
	if got != want {
		t.Fatalf("elided =\n%q\nwant:\n%q", got, want)
	}
}

func TestRenderLintTextFramesDistantAndMultiLineRelatedSpansApart(t *testing.T) {
	t.Parallel()

	got := renderLabelled(
		t,
		relatedInput,
		"err :=",
		"",
		TextOptions{},
		relatedAt(relatedInput, "return nil", "", "last return"),
		relatedAt(
			relatedInput,
			"if err != nil {\n\t\treturn err\n\t}",
			"checked here",
			"check",
		),
	)
	want := "error[label-rule]: labelled\n" +
		"  --> /project/source.go:4:9\n" +
		"    |\n" +
		"  4 |         value, err := load()\n" +
		"    |                ^^^^^^\n" +
		"    |\n" +
		"  ::: /project/source.go:5:2\n" +
		"    |\n" +
		"  5 |         if err != nil {\n" +
		"    |         ---------------\n" +
		"  6 |                 return err\n" +
		"    | --------------------------\n" +
		"  7 |         }\n" +
		"    | --------- checked here\n" +
		"    |\n" +
		"  ::: /project/source.go:12:2\n" +
		"    |\n" +
		" 12 |         return nil\n" +
		"    |         ---------- last return\n"
	if got != want {
		t.Fatalf("distant =\n%q\nwant:\n%q", got, want)
	}
}

func TestRenderLintTextPaintsRelatedFramesBlue(t *testing.T) {
	t.Parallel()

	got := renderLabelled(
		t,
		relatedInput,
		"err :=",
		"",
		TextOptions{Color: true},
		relatedAt(relatedInput, "return nil", "", "last return"),
	)
	want := "  " +
		painted(colorBlue, ":::") +
		" /project/source.go:12:2\n" +
		painted(colorBlue, "    |") +
		"\n" +
		painted(colorBlue, " 12 |") +
		"         return nil\n" +
		painted(colorBlue, "    |") +
		"         " +
		painted(colorBlue, "----------") +
		" " +
		painted(colorBlue, "last return") +
		"\n"
	if !strings.HasSuffix(got, want) {
		t.Fatalf("coloured related frame =\n%q\nwant suffix:\n%q", got, want)
	}
}

func TestRenderLintTextRejectsAnInvalidRelatedRange(t *testing.T) {
	t.Parallel()

	file, err := source.Load("/project/source.go", []byte(relatedInput))
	if err != nil {
		t.Fatal(err)
	}
	result := analysis.Result{
		Path: file.Path(),
		Digest: file.Digest(),
		Diagnostics: []rules.Diagnostic{
			{
				RuleID: "label-rule",
				Severity: rules.SeverityError,
				Message: "labelled",
				Path: file.Path(),
				Digest: file.Digest(),
				Range: source.Range{Start: 0, End: 1},
				Related: []rules.Related{
					{
						Range: source.Range{
							Start: 0,
							End: len(relatedInput) + 1,
						},
						Message: "bad",
					},
				},
			},
		},
	}
	for _, options := range []TextOptions{{}, {Short: true}} {
		_, err := RenderLintTextWith([]LintTextInput{{File: file, Result: result}}, options)
		if err == nil ||
			!strings.Contains(
				err.Error(),
				"related diagnostic has invalid physical range",
			) {
			t.Fatalf("RenderLintTextWith(%#v) error = %v", options, err)
		}
	}
}

// relatedOn returns a related span of text on the given one-based line.
func relatedOn(t *testing.T, input string, line int, text, label, message string) rules.Related {
	t.Helper()
	lines := strings.SplitAfter(input, "\n")
	offset := 0
	for _, previous := range lines[:line - 1] {
		offset += len(previous)
	}
	column := strings.Index(lines[line - 1], text)
	if column < 0 {
		t.Fatalf("line %d has no %q", line, text)
	}
	start := offset + column
	return rules.Related{
		Range: source.Range{Start: start, End: start + len(text)},
		Label: label,
		Message: message,
	}
}

func TestRenderLintTextGroupsDistantRelatedSpansByLine(t *testing.T) {
	t.Parallel()

	got := renderLabelled(
		t,
		relatedInput,
		"value, err",
		"",
		TextOptions{},
		relatedOn(t, relatedInput, 12, "return nil", "", "returned"),
		relatedOn(t, relatedInput, 10, "use", "", "used later"),
	)
	want := "    |\n" +
		"  ::: /project/source.go:10:2\n" +
		"    |\n" +
		" 10 |         use(value)\n" +
		"    |         --- used later\n" +
		" 11 |         use(value)\n" +
		" 12 |         return nil\n" +
		"    |         ---------- returned\n"
	if !strings.HasSuffix(got, want) {
		t.Fatalf("grouped =\n%q\nwant suffix:\n%q", got, want)
	}
	if strings.Count(got, ":::") != 1 {
		t.Fatalf("grouped frames = %d, want 1:\n%s", strings.Count(got, ":::"), got)
	}
}

func TestRenderLintTextFramesSpansJustOutsideTheWindowApart(t *testing.T) {
	t.Parallel()

	got := renderLabelled(
		t,
		relatedInput,
		"use",
		"",
		TextOptions{},
		relatedOn(t, relatedInput, 4, "load", "", "four above"),
		relatedOn(t, relatedInput, 12, "return", "", "four below"),
		relatedOn(t, relatedInput, 5, "err", "", "three above"),
	)
	// The primary span is on line 8: line 5 is in its frame, lines 4 and
	// 12 are one line too far.
	if !strings.Contains(got, " 5 |         if err != nil {\n") ||
		strings.Count(got, "  ::: /project/source.go:") != 2 ||
		!strings.Contains(got, "  ::: /project/source.go:4:16\n") ||
		!strings.Contains(got, "  ::: /project/source.go:12:2\n") {
		t.Fatalf("window edge =\n%s", got)
	}
}

func TestRenderLintTextUsesOneGutterWidthAcrossFramesAndNotes(t *testing.T) {
	t.Parallel()

	file, err := source.Load("/project/source.go", []byte(relatedInput))
	if err != nil {
		t.Fatal(err)
	}
	start := strings.Index(relatedInput, "err :=")
	result := analysis.Result{
		Path: file.Path(),
		Digest: file.Digest(),
		Diagnostics: []rules.Diagnostic{
			{
				RuleID: "label-rule",
				Severity: rules.SeverityError,
				Message: "labelled",
				Path: file.Path(),
				Digest: file.Digest(),
				Range: source.Range{Start: start, End: start + len("err")},
				Related: []rules.Related{
					relatedOn(
						t,
						relatedInput,
						12,
						"return nil",
						"returned here",
						"the final return statement",
					),
				},
				Help: "check it",
			},
		},
	}
	got, err := RenderLintText([]LintTextInput{{File: file, Result: result}})
	if err != nil {
		t.Fatal(err)
	}
	want := "error[label-rule]: labelled\n" +
		"  --> /project/source.go:4:9\n" +
		"    |\n" +
		"  4 |         value, err := load()\n" +
		"    |                ^^^\n" +
		"    |\n" +
		"  ::: /project/source.go:12:2\n" +
		"    |\n" +
		" 12 |         return nil\n" +
		"    |         ---------- returned here\n" +
		"    |\n" +
		"    = help: check it\n"
	if string(got) != want {
		t.Fatalf("shared width =\n%q\nwant:\n%q", got, want)
	}
	if strings.Contains(string(got), "the final return statement") {
		t.Fatalf("a labelled related span repeated its message:\n%s", got)
	}
}

func TestRenderLintTextWidensTheGutterForNearbyLines(t *testing.T) {
	t.Parallel()

	got := renderLabelled(
		t,
		relatedInput,
		"use(value)\n\tuse(value)\n\tuse(value)\n\tuse(value)",
		"",
		TextOptions{},
	)
	_ = got
	primary := relatedOn(t, relatedInput, 9, "use", "", "")
	file, err := source.Load("/project/source.go", []byte(relatedInput))
	if err != nil {
		t.Fatal(err)
	}
	result := analysis.Result{
		Path: file.Path(),
		Digest: file.Digest(),
		Diagnostics: []rules.Diagnostic{
			{
				RuleID: "label-rule",
				Severity: rules.SeverityError,
				Message: "labelled",
				Path: file.Path(),
				Digest: file.Digest(),
				Range: primary.Range,
				Related: []rules.Related{
					relatedOn(t, relatedInput, 11, "use", "", "later"),
				},
			},
		},
	}
	rendered, err := RenderLintText([]LintTextInput{{File: file, Result: result}})
	if err != nil {
		t.Fatal(err)
	}
	want := "error[label-rule]: labelled\n" +
		"  --> /project/source.go:9:2\n" +
		"    |\n" +
		"  9 |         use(value)\n" +
		"    |         ^^^\n" +
		" 10 |         use(value)\n" +
		" 11 |         use(value)\n" +
		"    |         --- later\n"
	if string(rendered) != want {
		t.Fatalf("width 2 =\n%q\nwant:\n%q", rendered, want)
	}
}

func TestRenderLintTextElidesASkippedLineInsideALongPrimarySpan(t *testing.T) {
	t.Parallel()

	start := strings.Index(relatedInput, "value, err")
	end := relatedOn(t, relatedInput, 11, "\tuse", "", "").Range.Start - 1
	file, err := source.Load("/project/source.go", []byte(relatedInput))
	if err != nil {
		t.Fatal(err)
	}
	result := analysis.Result{
		Path: file.Path(),
		Digest: file.Digest(),
		Diagnostics: []rules.Diagnostic{
			{
				RuleID: "label-rule",
				Severity: rules.SeverityError,
				Message: "labelled",
				Path: file.Path(),
				Digest: file.Digest(),
				Range: source.Range{Start: start, End: end},
			},
		},
	}
	got, err := RenderLintText([]LintTextInput{{File: file, Result: result}})
	if err != nil {
		t.Fatal(err)
	}
	want := "  6 |                 return err\n" +
		"    | ^^^^^^^^^^^^^^^^^^^^^^^^^^\n" +
		"... | ...\n" +
		"  8 |         use(value)\n"
	if !strings.Contains(string(got), want) || strings.Contains(string(got), " 7 |") {
		t.Fatalf("seven-line span =\n%s", got)
	}
}

func TestRenderLintTextDrawsARelatedSpanWithoutWords(t *testing.T) {
	t.Parallel()

	got := renderLabelled(
		t,
		relatedInput,
		"err :=",
		"",
		TextOptions{},
		relatedAt(relatedInput, "load()", "", ""),
	)
	if !strings.HasSuffix(got, "   |                ^^^^^^ ------\n") {
		t.Fatalf("wordless related span =\n%q", got)
	}
}
