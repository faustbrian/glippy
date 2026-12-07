package rulecatalog_test

import (
	"context"
	"reflect"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/source"
)

// The fixtures write every control character as an escape sequence in an
// interpreted test string, so this file itself holds none.

func TestBidirectionalControlCharacterReportsCommentsAndRuneLiterals(t *testing.T) {
	t.Parallel()

	// The Trojan Source "commenting-out" example: the override makes the
	// admin check read as part of the comment.
	input := "package sample\n\n" +
		"func allowed(isAdmin bool) bool {\n" +
		"\t/*\u202e } \u2066if isAdmin\u2069 \u2066 begin admins only */\n" +
		"\treturn isAdmin\n" +
		"}\n\n" +
		"// \u202a\u202b\u202c\u202d \u2067\u2068 in a line comment\n" +
		"var override = '\u202e'\n"
	result := runBidirectionalControlCharacter(t, "sample.go", input)
	got := diagnosticNames(input, result)
	want := []string{
		"\u202e",
		"\u2066",
		"\u2069",
		"\u2066",
		"\u202a",
		"\u202b",
		"\u202c",
		"\u202d",
		"\u2067",
		"\u2068",
		"\u202e",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("bidirectional-control-character ranges = %q, want %q", got, want)
	}
	first := result.Diagnostics[0]
	if first.RuleID != "bidirectional-control-character" ||
		first.MessageKey != "bidirectional-control-character" ||
		first.Message !=
			"comment contains the bidirectional control character U+202E RIGHT-TO-LEFT OVERRIDE, which can make code display differently from how it compiles" ||
		first.Help !=
			"remove the character; in a rune literal, write it as an escape sequence such as '\\u202e'" ||
		len(first.Fixes) != 0 {
		t.Fatalf("bidirectional-control-character diagnostic = %#v", first)
	}
	last := result.Diagnostics[len(result.Diagnostics) - 1]
	if last.Message !=
		"rune literal contains the bidirectional control character U+202E RIGHT-TO-LEFT OVERRIDE, which can make code display differently from how it compiles" {
		t.Fatalf("bidirectional-control-character rune literal message = %q", last.Message)
	}
	names := map[string]string{
		"\u202a": "U+202A LEFT-TO-RIGHT EMBEDDING",
		"\u202b": "U+202B RIGHT-TO-LEFT EMBEDDING",
		"\u202c": "U+202C POP DIRECTIONAL FORMATTING",
		"\u202d": "U+202D LEFT-TO-RIGHT OVERRIDE",
		"\u2066": "U+2066 LEFT-TO-RIGHT ISOLATE",
		"\u2067": "U+2067 RIGHT-TO-LEFT ISOLATE",
		"\u2068": "U+2068 FIRST STRONG ISOLATE",
		"\u2069": "U+2069 POP DIRECTIONAL ISOLATE",
	}
	for index, diagnostic := range result.Diagnostics {
		name, ok := names[got[index]]
		if !ok {
			continue
		}
		want := "comment contains the bidirectional control character " +
			name +
			", which can make code display differently from how it compiles"
		if diagnostic.Message != want {
			t.Fatalf(
				"diagnostic %d message = %q, want %q",
				index,
				diagnostic.Message,
				want,
			)
		}
	}
}

func TestBidirectionalControlCharacterLeavesStringLiteralsAndOtherText(t *testing.T) {
	t.Parallel()

	for name, input := range
		map[string]string{
			// invisible-character-literal reports controls in string literals.
			"interpreted string": "package sample\n\nvar s = \"user\u202e \u2066admin\"\n",
			"raw string": "package sample\n\nvar s = `user\u202e`\n",
			"escape sequences": "package sample\n\n// \\u202e\nvar s, r = \"\\u202e\", '\\u2066'\n",
			"right-to-left letters": "package sample\n\n// \u05e9\u05dc\u05d5\u05dd \u0645\u0631\u062d\u0628\u0627\nvar r = '\u05d0'\n",
			"directional marks": "package sample\n\n// \u200e \u200f \u061c\nvar r = '\u200f'\n",
			"other format characters": "package sample\n\n// \u200b \u2060 \u00ad\n",
			"neighbouring code points": "package sample\n\n// \u2029 \u202f \u2065 \u206a\n",
		} {
		result := runBidirectionalControlCharacter(t, "sample.go", input)
		if len(result.Diagnostics) != 0 {
			t.Fatalf("%s bidirectional-control-character result = %#v", name, result)
		}
	}
}

func TestBidirectionalControlCharacterAndInvisibleCharacterLiteralSplitTheWork(t *testing.T) {
	t.Parallel()

	input := "package sample\n\n// note\u202e\nvar s, r = \"a\u202eb\", '\u202e'\n"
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
				"bidirectional-control-character": rules.SeverityWarn,
				"invisible-character-literal": rules.SeverityWarn,
			},
			SourceGoVersion: "go1.25",
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	got := make([]string, 0, len(result.Diagnostics))
	for _, diagnostic := range result.Diagnostics {
		got = append(
			got,
			diagnostic.RuleID +
				" " +
				input[diagnostic.Range.Start:diagnostic.Range.End],
		)
	}
	want := []string{
		"bidirectional-control-character \u202e",
		"invisible-character-literal \"a\u202eb\"",
		"bidirectional-control-character \u202e",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("split diagnostics = %q, want %q", got, want)
	}
}

func TestBidirectionalControlCharacterReportsGeneratedFiles(t *testing.T) {
	t.Parallel()

	// bidichk and gosec G116 scan generated files, and a generated-code
	// marker anywhere in a file must not hide a control character.
	for name, input := range
		map[string]string{
			"header marker": "// Code generated by fixture. DO NOT EDIT.\n\npackage sample\n\n// \u202e\n",
			"trailing marker": "package sample\n\n// \u202e\nvar v = 1\n\n// Code generated by fixture. DO NOT EDIT.\n",
		} {
		result := runBidirectionalControlCharacter(t, "generated.go", input)
		if got := diagnosticNames(input, result);
			!reflect.DeepEqual(got, []string{"\u202e"}) {
			t.Fatalf("%s bidirectional-control-character ranges = %q", name, got)
		}
	}
}

func TestBidirectionalControlCharacterHonorsSuppressions(t *testing.T) {
	t.Parallel()

	result := runBidirectionalControlCharacter(
		t,
		"sample.go",
		"package sample\n\n//glippy:ignore bidirectional-control-character -- fixture\nvar r = '\u202e'\n",
	)
	if len(result.Diagnostics) != 0 || len(result.Suppressed) != 1 {
		t.Fatalf("suppressed bidirectional-control-character result = %#v", result)
	}
}

func TestBidirectionalControlCharacterMetadata(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	metadata, found := registry.Metadata("bidirectional-control-character")
	if !found ||
		metadata.DefaultSeverity != rules.SeverityWarn ||
		!reflect.DeepEqual(metadata.Presets, []rules.Preset{rules.PresetSuspicious}) ||
		metadata.MinimumGoVersion != "1.25" ||
		metadata.Requirement != rules.RequireSyntax ||
		!reflect.DeepEqual(metadata.NodeInterests, []rules.NodeKind{rules.NodeFile}) ||
		!reflect.DeepEqual(
			metadata.Categories,
			[]rules.Category{rules.CategorySuspicious, rules.CategorySafety},
		) ||
		!metadata.RunOnGenerated ||
		len(metadata.Fixes) != 0 {
		t.Fatalf(
			"bidirectional-control-character metadata = %#v, found = %v",
			metadata,
			found,
		)
	}
}

func TestBidirectionalControlCharacterRejectsMissingContext(t *testing.T) {
	t.Parallel()

	rule := rules.NewBidirectionalControlCharacterRule().(rules.SyntaxRule)
	if findings, err := rule.RunSyntax(nil, nil); err == nil || findings != nil {
		t.Fatalf("RunSyntax(nil, nil) = %#v, %v", findings, err)
	}
}

func BenchmarkBidirectionalControlCharacterSyntax(b *testing.B) {
	file, err := source.Load(
		"sample.go",
		[]byte("package sample\n\n// \u202e\nvar s = \"plain\"\n"),
	)
	if err != nil {
		b.Fatal(err)
	}
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		result, runErr := runFixtureFile(
			context.Background(),
			file,
			registry,
			analysis.RunOptions{
				Presets: []rules.Preset{},
				Overrides: map[string]rules.Severity{
					"bidirectional-control-character": rules.SeverityWarn,
				},
				SourceGoVersion: "go1.25",
			},
		)
		if runErr != nil {
			b.Fatal(runErr)
		}
		if len(result.Diagnostics) != 1 {
			b.Fatalf("benchmark result = %#v", result)
		}
	}
}

func runBidirectionalControlCharacter(t testing.TB, path string, input string) analysis.Result {
	t.Helper()
	file, err := source.Load(path, []byte(input))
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
				"bidirectional-control-character": rules.SeverityWarn,
			},
			SourceGoVersion: "go1.25",
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	return result
}
