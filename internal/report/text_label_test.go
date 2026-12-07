package report

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/source"
)

const labelInput = "package sample\n\nfunc run() error {\n\terr := load()\n\treturn err\n}\n"

// renderLabelled renders one error on the first anchor with a label and the
// given related spans.
func renderLabelled(
	t *testing.T,
	input string,
	anchor string,
	label string,
	options TextOptions,
	related ...rules.Related,
) string {
	t.Helper()
	file, err := source.Load("/project/source.go", []byte(input))
	if err != nil {
		t.Fatal(err)
	}
	start := strings.Index(input, anchor)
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
				Range: source.Range{Start: start, End: start + len(anchor)},
				Label: label,
				Related: related,
			},
		},
	}
	got, err := RenderLintTextWith([]LintTextInput{{File: file, Result: result}}, options)
	if err != nil {
		t.Fatal(err)
	}
	return string(got)
}

func relatedAt(input, anchor, label, message string) rules.Related {
	start := strings.Index(input, anchor)
	return rules.Related{
		Range: source.Range{Start: start, End: start + len(anchor)},
		Label: label,
		Message: message,
	}
}

func TestRenderLintTextWritesThePrimaryLabelAfterTheCarets(t *testing.T) {
	t.Parallel()

	got := renderLabelled(
		t,
		labelInput,
		"return err",
		"returned here without context",
		TextOptions{},
	)
	want := "error[label-rule]: labelled\n" +
		"  --> /project/source.go:5:2\n" +
		"   |\n" +
		" 5 |         return err\n" +
		"   |         ^^^^^^^^^^ returned here without context\n"
	if got != want {
		t.Fatalf("labelled =\n%q\nwant:\n%q", got, want)
	}
}

func TestRenderLintTextWritesALongLabelBelowItsSpan(t *testing.T) {
	t.Parallel()

	label := strings.Repeat("long label ", 9) + "end"
	got := renderLabelled(t, labelInput, "return err", label, TextOptions{})
	want := "error[label-rule]: labelled\n" +
		"  --> /project/source.go:5:2\n" +
		"   |\n" +
		" 5 |         return err\n" +
		"   |         ^^^^^^^^^^\n" +
		"   |         |\n" +
		"   |         " +
		label +
		"\n"
	if got != want {
		t.Fatalf("long label =\n%q\nwant:\n%q", got, want)
	}
}

func TestRenderLintTextLabelsTwoSpansOnOneLine(t *testing.T) {
	t.Parallel()

	got := renderLabelled(
		t,
		labelInput,
		"err :=",
		"error assigned here",
		TextOptions{},
		relatedAt(labelInput, "load()", "returns the error", "loader"),
	)
	want := "error[label-rule]: labelled\n" +
		"  --> /project/source.go:4:2\n" +
		"   |\n" +
		" 4 |         err := load()\n" +
		"   |         ^^^^^^ ------ returns the error\n" +
		"   |         |\n" +
		"   |         error assigned here\n"
	if got != want {
		t.Fatalf("two labels =\n%q\nwant:\n%q", got, want)
	}
}

func TestRenderLintTextLabelsThreeSpansAndDrawsTheOthers(t *testing.T) {
	t.Parallel()

	input := "package sample\n\nfunc run() {\n\tval := load()\n\tuse(val)\n}\n"
	got := renderLabelled(
		t,
		input,
		"val",
		"first",
		TextOptions{},
		relatedAt(input, ":=", "second", "assignment"),
		relatedAt(input, "load", "third", "call"),
		relatedAt(input, "use", "elsewhere", "the use"),
		relatedAt(input, "(val)", "", "unlabelled"),
	)
	want := "error[label-rule]: labelled\n" +
		"  --> /project/source.go:4:2\n" +
		"   |\n" +
		" 4 |         val := load()\n" +
		"   |         ^^^ -- ---- third\n" +
		"   |         |   |\n" +
		"   |         |   second\n" +
		"   |         first\n" +
		" 5 |         use(val)\n" +
		"   |         -------- unlabelled\n" +
		"   |         |\n" +
		"   |         elsewhere\n"
	if got != want {
		t.Fatalf("three labels =\n%q\nwant:\n%q", got, want)
	}
}

func TestRenderLintTextPaintsLabelsInTheirSpanColours(t *testing.T) {
	t.Parallel()

	got := renderLabelled(
		t,
		labelInput,
		"err :=",
		"error assigned here",
		TextOptions{Color: true},
		relatedAt(labelInput, "load()", "returns the error", "loader"),
	)
	gutter := painted(colorBlue, "   |")
	want := gutter +
		"         " +
		painted(colorRed, "^^^^^^") +
		" " +
		painted(colorBlue, "------") +
		" " +
		painted(colorBlue, "returns the error") +
		"\n" +
		gutter +
		"         " +
		painted(colorRed, "|") +
		"\n" +
		gutter +
		"         " +
		painted(colorRed, "error assigned here") +
		"\n"
	if !strings.HasSuffix(got, want) {
		t.Fatalf("coloured labels =\n%q\nwant suffix:\n%q", got, want)
	}
}

func TestRenderLintTextLabelsTheLastLineOfAMultiLineSpan(t *testing.T) {
	t.Parallel()

	got := renderLabelled(
		t,
		labelInput,
		"err := load()\n\treturn err",
		"flows here",
		TextOptions{},
	)
	want := " 4 |         err := load()\n" +
		"   |         ^^^^^^^^^^^^^\n" +
		" 5 |         return err\n" +
		"   | ^^^^^^^^^^^^^^^^^^ flows here\n"
	if !strings.HasSuffix(got, want) {
		t.Fatalf("multi-line label =\n%q\nwant suffix:\n%q", got, want)
	}
}

func TestRenderLintTextFramesRelatedSpansOnLongLinesApart(t *testing.T) {
	t.Parallel()

	input := "package sample\n\nvar value = \"" + strings.Repeat("a", 200) + "\" + other\n"
	got := renderLabelled(
		t,
		input,
		"value",
		"declared here",
		TextOptions{},
		relatedAt(input, "other", "used here", "the use"),
	)
	if !strings.Contains(got, "^^^^^ declared here\n") ||
		!strings.Contains(got, "  ::: /project/source.go:3:218\n") ||
		!strings.Contains(got, "-----\n") ||
		!strings.HasSuffix(got, "used here\n") {
		t.Fatalf("long line labels =\n%s", got)
	}
}

func TestRenderLintTextOrdersLabelsLeftOfThePrimarySpan(t *testing.T) {
	t.Parallel()

	input := "package sample\n\nfunc run() {\n\tval := load()\n}\n"
	got := renderLabelled(
		t,
		input,
		"load()",
		"call",
		TextOptions{},
		relatedAt(input, "val", "declared", "declaration"),
		relatedAt(input, "load", "same column", "callee"),
	)
	want := " 4 |         val := load()\n" +
		"   |         ---    ^^^^^^\n" +
		"   |         |      |\n" +
		"   |         |      | same column\n" +
		"   |         |      call\n" +
		"   |         declared\n"
	if !strings.HasSuffix(got, want) {
		t.Fatalf("left labels =\n%q\nwant suffix:\n%q", got, want)
	}
}

func TestRenderLintTextStacksLabelsThatShareAColumn(t *testing.T) {
	t.Parallel()

	input := "package sample\n\nfunc run() {\n\tval := load()\n}\n"
	long := strings.Repeat("callee ", 14) + "end"
	got := renderLabelled(
		t,
		input,
		"load()",
		"call",
		TextOptions{},
		relatedAt(input, "load", long, "callee"),
	)
	want := " 4 |         val := load()\n" +
		"   |                ^^^^^^\n" +
		"   |                |\n" +
		"   |                | " +
		long +
		"\n" +
		"   |                call\n"
	if !strings.HasSuffix(got, want) {
		t.Fatalf("shared column labels =\n%q\nwant suffix:\n%q", got, want)
	}
}

func TestLintDiagnosticJSONCarriesLabelsOnlyWhenSet(t *testing.T) {
	t.Parallel()

	labelled, err := json.Marshal(
		lintDiagnostic(
			rules.Diagnostic{
				Label: "error assigned here",
				Related: []rules.Related{{Message: "use", Label: "used here"}},
			},
		),
	)
	if err != nil {
		t.Fatal(err)
	}
	plain, err := json.Marshal(
		lintDiagnostic(rules.Diagnostic{Related: []rules.Related{{Message: "use"}}}),
	)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(labelled), `"label":"error assigned here"`) ||
		!strings.Contains(string(labelled), `"label":"used here"`) ||
		strings.Contains(string(plain), `"label"`) {
		t.Fatalf("labelled = %s, plain = %s", labelled, plain)
	}
}
