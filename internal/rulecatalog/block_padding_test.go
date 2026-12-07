package rulecatalog_test

import (
	"go/ast"
	"reflect"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/source"
)

func TestBlockPaddingReportsLeadingAndTrailingBlankLines(t *testing.T) {
	t.Parallel()

	input := "package sample\n\n" +
		"func leading() {\n\n\tprintln()\n}\n\n" +
		"func trailing() {\n\tprintln()\n\n}\n\n" +
		"func both(ok bool) {\n\tif ok {\n\n\n\t\tprintln()\n\n\t}\n}\n\n" +
		"func comment() { // opens\n\n\tprintln()\n}\n\n" +
		"func commented() {\n\n\t// first\n\tprintln()\n\t// last\n\n}\n\n" +
		"var literal = func() {\n\n\tprintln()\n}\n\n" +
		"func spaces() {\n  \t\n\tprintln()\n}\n\n" +
		"func cases(value int) {\n\tswitch value {\n\n\tcase 1:\n\n\t\tprintln()\n\n\t}\n}\n\n" +
		"func closingComment() {\n\tprintln()\n\n\t/* end */ }\n\n" +
		"func choose(events chan int) {\n\tselect {\n\n\tcase <-events:\n\t}\n}\n\n" +
		"func between() {\n\n\t/* note */\n\n\tprintln()\n}\n"
	diagnostics := runAdoptionSyntaxRule(t, "block-padding", input).Diagnostics
	want := []struct {
		blank string
		after string
		message string
	}{
		{"\n", "func leading() {\n", "leading"},
		{"\n", "func trailing() {\n\tprintln()\n", "trailing"},
		{"\n\n", "\tif ok {\n", "leading"},
		{"\n", "\t\tprintln()\n", "trailing"},
		{"\n", "func comment() { // opens\n", "leading"},
		{"\n", "func commented() {\n", "leading"},
		{"\n", "\t// last\n", "trailing"},
		{"\n", "var literal = func() {\n", "leading"},
		{"  \t\n", "func spaces() {\n", "leading"},
		{"\n", "\tswitch value {\n", "leading"},
		{"\n", "\t\tprintln()\n", "trailing"},
		{"\n", "func closingComment() {\n\tprintln()\n", "trailing"},
		{"\n", "\tselect {\n", "leading"},
		{"\n", "func between() {\n", "leading"},
	}
	if len(diagnostics) != len(want) {
		t.Fatalf("block-padding result = %#v", diagnostics)
	}
	searchFrom := 0
	for index, diagnostic := range diagnostics {
		start := searchFrom +
			strings.Index(input[searchFrom:], want[index].after) +
			len(want[index].after)
		if diagnostic.RuleID != "block-padding" ||
			diagnostic.MessageKey != "block-padding" ||
			diagnostic.Message !=
				"block has an unnecessary " + want[index].message + " blank line" ||
			diagnostic.Help != "remove the blank line" ||
			diagnostic.Range.Start != start ||
			diagnostic.Range.End != start + len(want[index].blank) ||
			len(diagnostic.Fixes) != 1 ||
			diagnostic.Fixes[0].Name != "remove-blank-lines" ||
			diagnostic.Fixes[0].Safety != rules.FixSafe ||
			len(diagnostic.Fixes[0].Edits) != 1 ||
			diagnostic.Fixes[0].Edits[0].Range != diagnostic.Range ||
			diagnostic.Fixes[0].Edits[0].NewText != "" {
			t.Fatalf("block-padding diagnostic[%d] = %#v", index, diagnostic)
		}
		searchFrom = start
	}
	fixed := applyFirstFixes(t, input, diagnostics)
	if strings.Contains(fixed, "{\n\n") ||
		strings.Contains(fixed, "\n\n\t}") ||
		strings.Contains(fixed, "{\n  \t\n") {
		t.Fatalf("block-padding fixed source = %q", fixed)
	}
	if after := runAdoptionSyntaxRule(t, "block-padding", fixed).Diagnostics; len(after) != 0 {
		t.Fatalf("block-padding after fix = %#v", after)
	}
}

func TestBlockPaddingKeepsBlockCommentsEndingOnTheClosingLine(t *testing.T) {
	t.Parallel()

	input := "package sample\n\nfunc f() {\n\tprintln()\n\n\t/* start\n\tend */ }\n"
	if diagnostics := runAdoptionSyntaxRule(t, "block-padding", input).Diagnostics;
		len(diagnostics) != 0 {
		t.Fatalf("block-padding closing block comment = %#v", diagnostics)
	}
}

func TestBlockPaddingHandlesCarriageReturns(t *testing.T) {
	t.Parallel()

	input := "package sample\r\n\r\nfunc f() {\r\n\r\n\tprintln()\r\n\r\n}\r\n"
	diagnostics := runAdoptionSyntaxRule(t, "block-padding", input).Diagnostics
	leading := strings.Index(input, "{\r\n") + len("{\r\n")
	trailing := strings.Index(input, "println()\r\n") + len("println()\r\n")
	if len(diagnostics) != 2 ||
		diagnostics[0].Range != (source.Range{Start: leading, End: leading + 2}) ||
		diagnostics[1].Range != (source.Range{Start: trailing, End: trailing + 2}) {
		t.Fatalf("block-padding CRLF = %#v", diagnostics)
	}
	fixed := applyFirstFixes(t, input, diagnostics)
	if fixed != "package sample\r\n\r\nfunc f() {\r\n\tprintln()\r\n}\r\n" {
		t.Fatalf("block-padding CRLF fixed = %q", fixed)
	}
}

func TestBlockPaddingIgnoresNearMisses(t *testing.T) {
	t.Parallel()

	input := `package sample

func empty() {}

func emptyLines() {

}

func tight() {
	println()
}

func grouped() {
	println()

	println()
}

func oneLine() { println() }

func multiline(ok bool) {
	if ok &&
		!ok {
		println()
	}
}

func wrapped() { /* opens
	and continues */

	println()
}

type T struct {

	field int

}
`
	if diagnostics := runAdoptionSyntaxRule(t, "block-padding", input).Diagnostics;
		len(diagnostics) != 0 {
		t.Fatalf("block-padding near misses = %#v", diagnostics)
	}
}

func TestBlockPaddingMetadataAndInvalidInput(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	metadata, found := registry.Metadata("block-padding")
	if !found ||
		metadata.DefaultSeverity != rules.SeverityWarn ||
		!reflect.DeepEqual(metadata.Presets, []rules.Preset{rules.PresetRestriction}) ||
		metadata.MinimumGoVersion != "1.25" ||
		metadata.Requirement != rules.RequireSyntax ||
		!reflect.DeepEqual(metadata.NodeInterests, []rules.NodeKind{rules.NodeBlockStmt}) ||
		!reflect.DeepEqual(metadata.Categories, []rules.Category{rules.CategoryStyle}) ||
		metadata.RunOnGenerated ||
		len(metadata.Fixes) != 1 ||
		metadata.Fixes[0].Name != "remove-blank-lines" ||
		metadata.Why == "" ||
		!strings.Contains(metadata.Documentation, "whitespace v0.2.0") {
		t.Fatalf("block-padding metadata = %#v, found = %v", metadata, found)
	}
	rule := rules.NewBlockPaddingRule().(rules.SyntaxRule)
	if findings, err := rule.RunSyntax(nil, &ast.BlockStmt{}); err == nil || findings != nil {
		t.Fatalf("RunSyntax(nil, block) = %#v, %v", findings, err)
	}
}
