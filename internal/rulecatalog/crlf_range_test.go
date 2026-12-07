package rulecatalog_test

import (
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/source"
)

func assertDiagnosticRanges(
	t *testing.T,
	ruleID string,
	input string,
	got []source.Range,
	want []string,
) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%s ranges = %#v, want %q", ruleID, got, want)
	}
	searchFrom := 0
	for index, text := range want {
		start := searchFrom + strings.Index(input[searchFrom:], text)
		if got[index] != (source.Range{Start: start, End: start + len(text)}) {
			t.Fatalf(
				"%s range[%d] = %#v, want [%d,%d) %q",
				ruleID,
				index,
				got[index],
				start,
				start + len(text),
				text,
			)
		}
		searchFrom = start + len(text)
	}
}

func TestInvisibleCharacterLiteralRangeCoversAMultiLineCRLFRawString(t *testing.T) {
	t.Parallel()

	input := "package sample\r\n\r\nvar text = `first\r\nsec​ond\r\nthird`\r\n"
	result := runAdoptionSyntaxRule(t, "invisible-character-literal", input)
	ranges := make([]source.Range, len(result.Diagnostics))
	for index, diagnostic := range result.Diagnostics {
		ranges[index] = diagnostic.Range
	}
	assertDiagnosticRanges(
		t,
		"invisible-character-literal",
		input,
		ranges,
		[]string{"`first\r\nsec​ond\r\nthird`"},
	)
}

func TestCommentMissingSpaceRangesInACRLFFile(t *testing.T) {
	t.Parallel()

	// comment-missing-space reports only line comments, so the CRLF block
	// comment is left alone; each line comment's range ends before its \r.
	input := "package sample\r\n\r\n" +
		"/*first\r\n  second*/\r\n\r\n" +
		"//one\r\n//two\r\n" +
		"var value = 1 //trailing\r\n"
	diagnostics := runCommentMissingSpace(t, input)
	ranges := make([]source.Range, len(diagnostics))
	for index, diagnostic := range diagnostics {
		ranges[index] = diagnostic.Range
	}
	assertDiagnosticRanges(
		t,
		"comment-missing-space",
		input,
		ranges,
		[]string{"//one", "//trailing"},
	)
	fixed := applyFirstFixes(t, input, diagnostics)
	want := "package sample\r\n\r\n" +
		"/*first\r\n  second*/\r\n\r\n" +
		"// one\r\n// two\r\n" +
		"var value = 1 // trailing\r\n"
	if fixed != want {
		t.Fatalf("comment-missing-space CRLF fixed = %q, want %q", fixed, want)
	}
}

func TestMalformedGeneratedHeaderRangeCoversACRLFBlockComment(t *testing.T) {
	t.Parallel()

	input := "/* This file was automatically generated\r\n   by foogen. */\r\npackage sample\r\n"
	result := runAdoptionSyntaxRule(t, "malformed-generated-header", input)
	ranges := make([]source.Range, len(result.Diagnostics))
	for index, diagnostic := range result.Diagnostics {
		ranges[index] = diagnostic.Range
	}
	assertDiagnosticRanges(
		t,
		"malformed-generated-header",
		input,
		ranges,
		[]string{"/* This file was automatically generated\r\n   by foogen. */"},
	)
}

func TestCommentMissingSpaceRangeCoversALoneCarriageReturn(t *testing.T) {
	t.Parallel()

	// go/scanner strips a lone \r inside a line comment from its text; the
	// range still covers the whole physical comment.
	input := "package sample\n\n//one\rtwo\nvar value = 1\n"
	diagnostics := runCommentMissingSpace(t, input)
	ranges := make([]source.Range, len(diagnostics))
	for index, diagnostic := range diagnostics {
		ranges[index] = diagnostic.Range
	}
	assertDiagnosticRanges(t, "comment-missing-space", input, ranges, []string{"//one\rtwo"})
}
