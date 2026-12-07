package rulecatalog_test

import (
	"go/ast"
	"reflect"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

func TestCommentSentenceEndReportsDeclarationComments(t *testing.T) {
	t.Parallel()

	input := `package sample

// Sum adds two integers
func Sum(a, b int) int { return a + b }

// Limit caps requests
//
// It applies per client
const Limit = 10

/* Mode selects a mode */
type Mode int

/*
Store keeps values
*/
var Store map[string]string

const (
	// First is the first value
	First = 1
	// Second is the second value.
	Second = 2
)

// Schöne ist schön
var Nice = 1
`
	result := runAdoptionSyntaxRule(t, "comment-sentence-end", input)
	want := []string{
		"Sum adds two integers",
		"It applies per client",
		"Mode selects a mode",
		"Store keeps values",
		"First is the first value",
		"Schöne ist schön",
	}
	diagnostics := result.Diagnostics
	if len(diagnostics) != len(want) {
		t.Fatalf("comment-sentence-end result = %#v", diagnostics)
	}
	for index, diagnostic := range diagnostics {
		start := strings.Index(input, want[index])
		if diagnostic.RuleID != "comment-sentence-end" ||
			diagnostic.MessageKey != "comment-sentence-end" ||
			diagnostic.Message != "comment should end in a period" ||
			diagnostic.Help != "end the last sentence with a period" ||
			diagnostic.Range.Start != start ||
			diagnostic.Range.End != start + len(want[index]) ||
			len(diagnostic.Fixes) != 1 ||
			diagnostic.Fixes[0].Name != "add-period" ||
			diagnostic.Fixes[0].Safety != rules.FixSafe ||
			len(diagnostic.Fixes[0].Edits) != 1 ||
			diagnostic.Fixes[0].Edits[0].NewText != "." ||
			diagnostic.Fixes[0].Edits[0].Range.Start != diagnostic.Range.End ||
			diagnostic.Fixes[0].Edits[0].Range.End != diagnostic.Range.End {
			t.Fatalf("comment-sentence-end diagnostic[%d] = %#v", index, diagnostic)
		}
	}
}

func TestCommentSentenceEndIgnoresNearMisses(t *testing.T) {
	t.Parallel()

	input := `package sample

// Sum adds two integers.
func Sum(a, b int) int {
	// local comments are not checked
	return a + b // nor inline ones
}

// Ready reports whether it is ready?
func Ready() bool { return true }

// Stop stops it!
func Stop() {}

// Wrap wraps it (see Unwrap.)
func Wrap() {}

// Example shows usage:
//
//	value := Sum(1, 2)
func Example() {}

// Spec follows https://example.com/spec
func Spec() {}

// Hidden is generated.
//
//go:generate echo hidden
func Hidden() {}

// Suppressed is suppressed
//
//nolint:all
func Suppressed() {}

// Secure is checked by hand
// #nosec
func Secure() {}

// ----------
func Divider() {}

// 第一个。
func Chinese() {}

// 函数？
func Question() {}

var Undocumented = 1

type T struct {
	// Field comments are not checked
	Field int
}

const (
	Inline = 1 // inline comments in blocks are not checked

		// Indented comments in blocks are not checked
	Indented = 2
)

// Output: example output
func Output() {}

/*
#include <stdio.h>
*/
func Cgo() {}
`
	result := runAdoptionSyntaxRule(t, "comment-sentence-end", input)
	if diagnostics := result.Diagnostics; len(diagnostics) != 0 {
		t.Fatalf("comment-sentence-end near misses = %#v", diagnostics)
	}
}

func TestCommentSentenceEndFixAddsThePeriod(t *testing.T) {
	t.Parallel()

	input := `package sample

// Sum adds two integers
func Sum(a, b int) int { return a + b }

/* Mode selects a mode */
type Mode int
`
	applied := applyFirstFixes(
		t,
		input,
		runAdoptionSyntaxRule(t, "comment-sentence-end", input).Diagnostics,
	)
	want := `package sample

// Sum adds two integers.
func Sum(a, b int) int { return a + b }

/* Mode selects a mode. */
type Mode int
`
	if applied != want {
		t.Fatalf("comment-sentence-end fixed source = %q", applied)
	}
}

func TestCommentSentenceEndMetadataAndInvalidInput(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	metadata, found := registry.Metadata("comment-sentence-end")
	if !found ||
		metadata.DefaultSeverity != rules.SeverityWarn ||
		!reflect.DeepEqual(metadata.Presets, []rules.Preset{rules.PresetPedantic}) ||
		metadata.MinimumGoVersion != "1.25" ||
		metadata.Requirement != rules.RequireSyntax ||
		!reflect.DeepEqual(metadata.NodeInterests, []rules.NodeKind{rules.NodeFile}) ||
		!reflect.DeepEqual(metadata.Categories, []rules.Category{rules.CategoryStyle}) ||
		metadata.RunOnGenerated ||
		len(metadata.Fixes) != 1 ||
		metadata.Fixes[0].Name != "add-period" ||
		metadata.Why == "" ||
		!strings.Contains(metadata.Documentation, "godot v1.5.6") {
		t.Fatalf("comment-sentence-end metadata = %#v, found = %v", metadata, found)
	}
	rule := rules.NewCommentSentenceEndRule().(rules.SyntaxRule)
	if findings, err := rule.RunSyntax(nil, &ast.File{}); err == nil || findings != nil {
		t.Fatalf("RunSyntax(nil, file) = %#v, %v", findings, err)
	}
}

func TestCommentSentenceEndSkipsCgoPreamblesAndDirectives(t *testing.T) {
	t.Parallel()

	input := "package sample\n\n" +
		"// static int helper(void) { return 1; }\n" +
		"import \"C\"\n\n" +
		"// External calls into C\n" +
		"//\n" +
		"//extern puts\n" +
		"func external()\n\n" +
		"// Mapped is generated\n" +
		"//line generated.go:10\n" +
		"func Mapped() {}\n"
	if diagnostics := runAdoptionSyntaxRule(t, "comment-sentence-end", input).Diagnostics;
		len(diagnostics) != 0 {
		t.Fatalf("comment-sentence-end cgo and directives = %#v", diagnostics)
	}
}

func TestCommentSentenceEndKeepsOffsetsAfterCarriageReturns(t *testing.T) {
	t.Parallel()

	input := "package sample\r\n\r\n/* Mode selects\r\na mode */\r\ntype Mode int\r\n"
	diagnostics := runAdoptionSyntaxRule(t, "comment-sentence-end", input).Diagnostics
	start := strings.Index(input, "a mode")
	if len(diagnostics) != 1 ||
		diagnostics[0].Range.Start != start ||
		diagnostics[0].Range.End != start + len("a mode") {
		t.Fatalf("comment-sentence-end CRLF = %#v", diagnostics)
	}
	if fixed := applyFirstFixes(t, input, diagnostics);
		!strings.Contains(fixed, "\r\na mode. */\r\n") {
		t.Fatalf("comment-sentence-end CRLF fixed = %q", fixed)
	}
}
