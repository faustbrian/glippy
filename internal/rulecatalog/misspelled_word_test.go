package rulecatalog_test

import (
	"context"
	"go/ast"
	"reflect"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/source"
)

func TestMisspelledWordReportsCommentsAndStrings(t *testing.T) {
	t.Parallel()

	input := `package sample

// Recieve reads the next message and returns it seperately.
// Mirrors live at Untill.Example.org.
func Recieve() string {
	/* ACCOMODATE THE CALLER */
	return "occured twice: " + ` +
		"`untill done`" +
		`
}
`
	result := runAdoptionSyntaxRule(t, "misspelled-word", input)
	want := []struct {
		word string
		correction string
		inString bool
	}{
		{"Recieve", "Receive", false},
		{"seperately", "separately", false},
		{"Untill", "Until", false},
		{"ACCOMODATE", "ACCOMMODATE", false},
		{"occured", "occurred", true},
		{"untill", "until", true},
	}
	diagnostics := result.Diagnostics
	if len(diagnostics) != len(want) {
		t.Fatalf("misspelled-word result = %#v", diagnostics)
	}
	for index, diagnostic := range diagnostics {
		start := strings.Index(input, want[index].word)
		safety, fixName := rules.FixSafe, "correct-spelling"
		if want[index].inString {
			safety, fixName = rules.FixSuggestion, "correct-string-spelling"
		}
		if diagnostic.RuleID != "misspelled-word" ||
			diagnostic.MessageKey != "misspelled-word" ||
			diagnostic.Message !=
				"`" +
					want[index].word +
					"` is a misspelling of `" +
					want[index].correction +
					"`" ||
			diagnostic.Help != "write `" + want[index].correction + "`" ||
			diagnostic.Range.Start != start ||
			diagnostic.Range.End != start + len(want[index].word) ||
			len(diagnostic.Fixes) != 1 ||
			diagnostic.Fixes[0].Name != fixName ||
			diagnostic.Fixes[0].Safety != safety ||
			len(diagnostic.Fixes[0].Edits) != 1 ||
			diagnostic.Fixes[0].Edits[0].Range != diagnostic.Range ||
			diagnostic.Fixes[0].Edits[0].NewText != want[index].correction {
			t.Fatalf("misspelled-word diagnostic[%d] = %#v", index, diagnostic)
		}
	}
}

func TestMisspelledWordIgnoresNearMisses(t *testing.T) {
	t.Parallel()

	input := `package sample

// Receive reads the next message. RecieveAll is an identifier in prose,
// and so is recieveAll. See https://example.com/recieve and
// /var/lib/recieve or mail recieve@example.com about recieve.example.com.
// Paths such as (/tmp/recieve) and [/tmp/recieve] and ReCieve are skipped
// too, as is a path at the end such as /tmp/recieve
func Receive(recieve string) string {
	_ = "\nto"
	_ = "/provider\\other/acs"
	return recieve + "occurred" + "x"
}
`
	result := runAdoptionSyntaxRule(t, "misspelled-word", input)
	if diagnostics := result.Diagnostics; len(diagnostics) != 0 {
		t.Fatalf("misspelled-word near misses = %#v", diagnostics)
	}
}

func TestMisspelledWordFixCorrectsComments(t *testing.T) {
	t.Parallel()

	input := `package sample

// Recieve reads it.
func Recieve() {}
`
	applied := applyFirstFixes(
		t,
		input,
		runAdoptionSyntaxRule(t, "misspelled-word", input).Diagnostics,
	)
	want := `package sample

// Receive reads it.
func Recieve() {}
`
	if applied != want {
		t.Fatalf("misspelled-word fixed source = %q", applied)
	}
}

func TestMisspelledWordMetadataAndInvalidInput(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	metadata, found := registry.Metadata("misspelled-word")
	if !found ||
		metadata.DefaultSeverity != rules.SeverityWarn ||
		!reflect.DeepEqual(metadata.Presets, []rules.Preset{rules.PresetPedantic}) ||
		metadata.MinimumGoVersion != "1.25" ||
		metadata.Requirement != rules.RequireSyntax ||
		!reflect.DeepEqual(metadata.NodeInterests, []rules.NodeKind{rules.NodeFile}) ||
		!reflect.DeepEqual(metadata.Categories, []rules.Category{rules.CategoryStyle}) ||
		metadata.RunOnGenerated ||
		len(metadata.Fixes) != 2 ||
		metadata.Fixes[0].Name != "correct-spelling" ||
		metadata.Fixes[1].Name != "correct-string-spelling" ||
		metadata.Why == "" ||
		!strings.Contains(metadata.Documentation, "misspell v0.8.0") {
		t.Fatalf("misspelled-word metadata = %#v, found = %v", metadata, found)
	}
	rule := rules.NewMisspelledWordRule().(rules.SyntaxRule)
	if findings, err := rule.RunSyntax(nil, &ast.File{}); err == nil || findings != nil {
		t.Fatalf("RunSyntax(nil, file) = %#v, %v", findings, err)
	}
}

func TestMisspelledWordReportsIdentifiersOnlyWhenAsked(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"example.com/recieve"
	"example.com/untill/v2"
)

var _ = recieve.Untill + untill.Recieve

const UNKOWN_CODE = 1

func Recieve(recieveAll int) int { return recieveAll }

var seperately = Recieve(UNKOWN_CODE)
`
	run := func(identifiers bool) []rules.Diagnostic {
		file, err := source.Load("sample.go", []byte(input))
		if err != nil {
			t.Fatal(err)
		}
		registry, err := rulecatalog.NewRegistry()
		if err != nil {
			t.Fatal(err)
		}
		result, err := runFixtureFile(
			context.Background(),
			file,
			registry,
			analysis.RunOptions{
				Presets: []rules.Preset{},
				Overrides: map[string]rules.Severity{
					"misspelled-word": rules.SeverityWarn,
				},
				RuleOptions: map[string]rules.OptionSet{
					"misspelled-word": rules.NewOptionSet(
						map[string]rules.OptionValue{
							"identifiers": rules.BooleanOption(
								identifiers,
							),
						},
					),
				},
				SourceGoVersion: "go1.25",
			},
		)
		if err != nil {
			t.Fatal(err)
		}
		return result.Diagnostics
	}
	if diagnostics := run(false); len(diagnostics) != 0 {
		t.Fatalf("misspelled-word without identifiers = %#v", diagnostics)
	}
	want := []struct {
		offset, word, correction string
	}{
		{"UNKOWN_CODE = 1", "UNKOWN", "UNKNOWN"},
		{"Recieve(recieveAll", "Recieve", "Receive"},
		{"seperately =", "seperately", "separately"},
		{"Recieve(UNKOWN_CODE)", "Recieve", "Receive"},
		{"UNKOWN_CODE)", "UNKOWN", "UNKNOWN"},
	}
	diagnostics := run(true)
	if len(diagnostics) != len(want) {
		t.Fatalf("misspelled-word identifiers = %#v", diagnostics)
	}
	for index, diagnostic := range diagnostics {
		start := strings.Index(input, want[index].offset)
		if diagnostic.Message !=
			"`" +
				want[index].word +
				"` is a misspelling of `" +
				want[index].correction +
				"`" ||
			diagnostic.Help !=
				"rename it and its uses to `" + want[index].correction + "`" ||
			diagnostic.Range.Start != start ||
			diagnostic.Range.End != start + len(want[index].word) ||
			len(diagnostic.Fixes) != 0 {
			t.Fatalf("misspelled-word identifier[%d] = %#v", index, diagnostic)
		}
	}
}

func TestMisspelledWordSkipsTextThatToolsRead(t *testing.T) {
	t.Parallel()

	input := "package sample\n\n" +
		"// #define RECIEVE 1\n" +
		"import \"C\"\n\n" +
		"import (\n\t// RECIEVE is defined in C\n\t\"C\"\n)\n\n" +
		"import _ \"example.com/recieve\"\n\n" +
		"//go:embed recieve.txt\n" +
		"var embedded string\n\n" +
		"//extern recieve\n" +
		"func external()\n\n" +
		"//export recieve\n" +
		"func exported() {}\n\n" +
		"// Use `recieve` or [recieve] here.\n" +
		"type T struct {\n\tName string `json:\"recieve\"`\n}\n\n" +
		"func Example() {\n\tprintln(\"recieve\")\n\t// Output:\n\t// recieve\n}\n\n" +
		"func ExampleOther() {\n\t// Unordered output: recieve\n}\n\n" +
		"func ExampleLower() {\n\t// output: recieve\n}\n\n" +
		"func ExampleBlock() {\n\t/* Output: recieve */\n}\n"
	diagnostics := runAdoptionSyntaxRule(t, "misspelled-word", input).Diagnostics
	start := strings.Index(input, "recieve\")")
	if len(diagnostics) != 1 ||
		diagnostics[0].Range.Start != start ||
		diagnostics[0].Fixes[0].Name != "correct-string-spelling" {
		t.Fatalf("misspelled-word tool text = %#v", diagnostics)
	}
}

func TestMisspelledWordKeepsOffsetsAfterCarriageReturns(t *testing.T) {
	t.Parallel()

	input := "package sample\r\n\r\n" +
		"/* first line\r\n   seperately here */\r\n" +
		"var text = `a\r\nb\r\nuntill`\r\n"
	diagnostics := runAdoptionSyntaxRule(t, "misspelled-word", input).Diagnostics
	want := []string{"seperately", "untill"}
	if len(diagnostics) != len(want) {
		t.Fatalf("misspelled-word CRLF = %#v", diagnostics)
	}
	for index, diagnostic := range diagnostics {
		start := strings.Index(input, want[index])
		if diagnostic.Range.Start != start ||
			diagnostic.Range.End != start + len(want[index]) {
			t.Fatalf("misspelled-word CRLF diagnostic[%d] = %#v", index, diagnostic)
		}
	}
	fixed := applyFirstFixes(t, input, diagnostics)
	if !strings.Contains(fixed, "   separately here */") ||
		!strings.Contains(fixed, "b\r\nuntil`") {
		t.Fatalf("misspelled-word CRLF fixed = %q", fixed)
	}
}
