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
		"   |\n" +
		" 4 |         value, err := load()\n" +
		"   |                ^^^^^^\n" +
		"   |\n" +
		"  ::: /project/source.go:12:2\n" +
		"    |\n" +
		" 12 |         return nil\n" +
		"    |         ---------- last return\n" +
		"   |\n" +
		"  ::: /project/source.go:5:2\n" +
		"   |\n" +
		" 5 |         if err != nil {\n" +
		"   |         ---------------\n" +
		" 6 |                 return err\n" +
		"   | --------------------------\n" +
		" 7 |         }\n" +
		"   | --------- checked here\n"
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
