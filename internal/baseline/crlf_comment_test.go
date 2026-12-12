package baseline_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/baseline"
	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/source"
)

// crlfCommentInput holds two block comments that span CRLF line endings, a
// third without a carriage return, and a raw string. Before DEVELOP-6805 a
// range that ended at a block comment ended one byte short per \r inside it,
// because go/ast measures ast.Comment.End from the \r-stripped text.
const crlfCommentInput = "package sample\r\n\r\n" +
	"/* first\r\n   header */\r\n" +
	"func first() {}\r\n\r\n" +
	"/* second\r\n   header\r\n */\r\n" +
	"func second() {}\r\n\r\n" +
	"/* plain */\r\n" +
	"func third() {}\r\n"

func crlfCommentDiagnostics(file *source.File, short bool) []rules.Diagnostic {
	diagnostics := make([]rules.Diagnostic, 0, 3)
	for _, comment := range
		[]string{
			"/* first\r\n   header */",
			"/* second\r\n   header\r\n */",
			"/* plain */",
		} {
		start := strings.Index(crlfCommentInput, comment)
		end := start + len(comment)
		if short {
			end -= strings.Count(comment, "\r")
		}
		diagnostics = append(
			diagnostics,
			baselineDiagnostic(
				file,
				"malformed-generated-header",
				"malformed-generated-header",
				source.Range{Start: start, End: end},
			),
		)
	}
	return diagnostics
}

func TestApplyMatchesBaselinesWhoseBlockCommentRangeEndedShortInCRLFFiles(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	file := loadBaselineFileWithSource(t, filepath.Join(root, "file.go"), crlfCommentInput)
	short := crlfCommentDiagnostics(file, true)
	full := crlfCommentDiagnostics(file, false)
	// The baseline was generated while the ranges ended short.
	document, err := baseline.Generate(
		root,
		[]baseline.InputFile{{File: file, Diagnostics: short}},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(document.Entries) != 3 {
		t.Fatalf("Generate() = %#v", document)
	}
	result, err := baseline.Apply(
		root,
		document,
		[]baseline.InputFile{{File: file, Diagnostics: full}},
		baseline.ApplyOptions{ReportStale: true},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Files[0].Baselined) != 3 ||
		len(result.Files[0].Diagnostics) != 0 ||
		len(result.Problems) != 0 {
		t.Fatalf("Apply() = %#v", result)
	}

	// A baseline generated from the full ranges matches them exactly.
	current, err := baseline.Generate(
		root,
		[]baseline.InputFile{{File: file, Diagnostics: full}},
	)
	if err != nil {
		t.Fatal(err)
	}
	result, err = baseline.Apply(
		root,
		current,
		[]baseline.InputFile{{File: file, Diagnostics: full}},
		baseline.ApplyOptions{ReportStale: true},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Files[0].Baselined) != 3 || len(result.Problems) != 0 {
		t.Fatalf("Apply(current) = %#v", result)
	}
}

func TestApplyDoesNotMatchAShortCommentRangeThatNeverEndedAtTheComment(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	file := loadBaselineFileWithSource(t, filepath.Join(root, "file.go"), crlfCommentInput)
	full := crlfCommentDiagnostics(file, false)
	// A finding on the first line of the comment alone is a different
	// finding; it must not own the full-comment finding.
	start := strings.Index(crlfCommentInput, "/* first")
	firstLine := baselineDiagnostic(
		file,
		"malformed-generated-header",
		"malformed-generated-header",
		source.Range{Start: start, End: start + len("/* first")},
	)
	document, err := baseline.Generate(
		root,
		[]baseline.InputFile{{File: file, Diagnostics: []rules.Diagnostic{firstLine}}},
	)
	if err != nil {
		t.Fatal(err)
	}
	result, err := baseline.Apply(
		root,
		document,
		[]baseline.InputFile{{File: file, Diagnostics: full[:1]}},
		baseline.ApplyOptions{},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Files[0].Baselined) != 0 || len(result.Files[0].Diagnostics) != 1 {
		t.Fatalf("Apply() = %#v", result)
	}
}

func TestApplyMatchesARangeEndingInWhitespaceWithoutAnEarlierKey(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	file := loadBaselineFileWithSource(t, filepath.Join(root, "file.go"), crlfCommentInput)
	line := "func first() {}\r\n"
	start := strings.Index(crlfCommentInput, line)
	diagnostic := baselineDiagnostic(
		file,
		"malformed-generated-header",
		"malformed-generated-header",
		source.Range{Start: start, End: start + len(line)},
	)
	inputs := []baseline.InputFile{{File: file, Diagnostics: []rules.Diagnostic{diagnostic}}}
	document, err := baseline.Generate(root, inputs)
	if err != nil {
		t.Fatal(err)
	}
	result, err := baseline.Apply(
		root,
		document,
		inputs,
		baseline.ApplyOptions{ReportStale: true},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Files[0].Baselined) != 1 || len(result.Problems) != 0 {
		t.Fatalf("Apply() = %#v", result)
	}
}

func TestApplyCountsOnlyTheCarriageReturnsTheScannerStrips(t *testing.T) {
	t.Parallel()

	// go/scanner keeps the \r of "*\r/" inside a block comment, because
	// dropping it would close the comment early, so the earlier range was
	// short by one byte here, not two.
	comment := "/* a *\r/ b\r\n */"
	input := "package sample\r\n\r\n" + comment + "\r\nfunc first() {}\r\n"
	root := t.TempDir()
	file := loadBaselineFileWithSource(t, filepath.Join(root, "file.go"), input)
	start := strings.Index(input, comment)
	diagnostic := func(end int) rules.Diagnostic {
		return baselineDiagnostic(
			file,
			"malformed-generated-header",
			"malformed-generated-header",
			source.Range{Start: start, End: end},
		)
	}
	full := diagnostic(start + len(comment))
	document, err := baseline.Generate(
		root,
		[]baseline.InputFile{
			{
				File: file,
				Diagnostics: []rules.Diagnostic{
					diagnostic(start + len(comment) - 1),
				},
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	result, err := baseline.Apply(
		root,
		document,
		[]baseline.InputFile{{File: file, Diagnostics: []rules.Diagnostic{full}}},
		baseline.ApplyOptions{},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Files[0].Baselined) != 1 {
		t.Fatalf("Apply() = %#v", result)
	}
}

// TestApplyMatchesBaselinesWhoseLineCommentRangeEndedShort covers line
// comments holding a lone carriage return. Before DEVELOP-7371 such a
// comment ended at its first carriage return, so a range taken from the
// token, as comment-sentence-end's, stopped there; and a range taken from
// go/ast's comment end, as package-comment-form's, ended one byte short per
// carriage return. Baselines generated then hold those shorter ranges.
func TestApplyMatchesBaselinesWhoseLineCommentRangeEndedShort(t *testing.T) {
	t.Parallel()

	const input = "// Package sample does one\rthing\npackage sample\n\n// one\rtwo\nfunc run() {}\n"
	root := t.TempDir()
	file := loadBaselineFileWithSource(t, filepath.Join(root, "file.go"), input)
	packageComment := strings.Index(input, "// Package")
	packageEnd := packageComment + len("// Package sample does one\rthing")
	sentence := strings.Index(input, "one\rtwo")
	sentenceEnd := sentence + len("one\rtwo")
	for _, test := range
		[]struct {
			name, rule string
			start, shortEnd, end int
		}{
			{
				name: "comment token range",
				rule: "comment-sentence-end",
				start: sentence,
				shortEnd: sentence + len("one"),
				end: sentenceEnd,
			},
			{
				name: "go/ast comment end",
				rule: "package-comment-form",
				start: packageComment,
				shortEnd: packageEnd - 1,
				end: packageEnd,
			},
		} {
		t.Run(
			test.name,
			func(t *testing.T) {
				t.Parallel()

				diagnostic := func(end int) rules.Diagnostic {
					return baselineDiagnostic(
						file,
						test.rule,
						test.rule,
						source.Range{Start: test.start, End: end},
					)
				}
				document, err := baseline.Generate(
					root,
					[]baseline.InputFile{
						{
							File: file,
							Diagnostics: []rules.Diagnostic{
								diagnostic(test.shortEnd),
							},
						},
					},
				)
				if err != nil {
					t.Fatal(err)
				}
				result, err := baseline.Apply(
					root,
					document,
					[]baseline.InputFile{
						{
							File: file,
							Diagnostics: []rules.Diagnostic{
								diagnostic(test.end),
							},
						},
					},
					baseline.ApplyOptions{ReportStale: true},
				)
				if err != nil {
					t.Fatal(err)
				}
				if len(result.Files[0].Baselined) != 1 ||
					len(result.Files[0].Diagnostics) != 0 ||
					len(result.Problems) != 0 {
					t.Fatalf("Apply() = %#v", result)
				}
			},
		)
	}
}
