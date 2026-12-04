package rulecatalog_test

import (
	"go/ast"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

func TestEscapedRegexpLiteralReportsDoubledBackslashesWithSafeFixes(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"regexp"
	"strings"
)

func run() {
	_ = regexp.MustCompile("\\.")
	_, _ = regexp.Compile("\\.")
	_ = regexp.MustCompile("\\d+\\.\\d+")
	_ = regexp.MustCompilePOSIX("\\[x\\]")
	_, _ = regexp.CompilePOSIX("a\\\\b")
	_, _ = regexp.MatchString("^\\w+$", "word")
	_, _ = regexp.Match("\\s", nil)
	_, _ = regexp.MatchReader("\\S", strings.NewReader(""))
	_ = regexp.MustCompile(("é\\w"))
	_ = regexp.MustCompile("\\.\\"+"x")
}
`
	result := runOnePedanticRule(t, "escaped-regexp-literal", input)
	want := []struct {
		literal string
		raw string
		function string
	}{
		{literal: `"\\."`, raw: "`\\.`", function: "MustCompile"},
		{literal: `"\\."`, raw: "`\\.`", function: "Compile"},
		{literal: `"\\d+\\.\\d+"`, raw: "`\\d+\\.\\d+`", function: "MustCompile"},
		{literal: `"\\[x\\]"`, raw: "`\\[x\\]`", function: "MustCompilePOSIX"},
		{literal: `"a\\\\b"`, raw: "`a\\\\b`", function: "CompilePOSIX"},
		{literal: `"^\\w+$"`, raw: "`^\\w+$`", function: "MatchString"},
		{literal: `"\\s"`, raw: "`\\s`", function: "Match"},
		{literal: `"\\S"`, raw: "`\\S`", function: "MatchReader"},
		{literal: `"é\\w"`, raw: "`é\\w`", function: "MustCompile"},
	}
	diagnostics := result.Files[0].Diagnostics
	if len(diagnostics) != len(want) {
		t.Fatalf("escaped-regexp-literal result = %#v", result)
	}
	searchFrom := 0
	for index, diagnostic := range diagnostics {
		expected := want[index]
		start := strings.Index(input[searchFrom:], expected.literal) + searchFrom
		searchFrom = start + len(expected.literal)
		value, err := strconv.Unquote(expected.literal)
		if err != nil {
			t.Fatal(err)
		}
		rawValue, err := strconv.Unquote(expected.raw)
		if err != nil || rawValue != value {
			t.Fatalf("raw literal %s does not hold %q: %v", expected.raw, value, err)
		}
		if diagnostic.RuleID != "escaped-regexp-literal" ||
			diagnostic.MessageKey != "escaped-regexp-literal" ||
			diagnostic.Message !=
				"pattern passed to regexp." +
					expected.function +
					" escapes backslashes in an interpreted string literal" ||
			diagnostic.Help != "write the pattern as a raw string literal" ||
			diagnostic.Range.Start != start ||
			diagnostic.Range.End != start + len(expected.literal) ||
			len(diagnostic.Fixes) != 1 ||
			diagnostic.Fixes[0].Name != "use-raw-string" ||
			diagnostic.Fixes[0].Safety != rules.FixSafe ||
			len(diagnostic.Fixes[0].Edits) != 1 ||
			diagnostic.Fixes[0].Edits[0].Range != diagnostic.Range ||
			diagnostic.Fixes[0].Edits[0].NewText != expected.raw {
			t.Fatalf("escaped-regexp-literal diagnostic[%d] = %#v", index, diagnostic)
		}
	}
}

func TestEscapedRegexpLiteralIgnoresLiteralsARawStringCannotHold(t *testing.T) {
	t.Parallel()

	input := "package sample\n\nimport \"regexp\"\n\n" +
		"const pattern = \"\\\\.\"\n\n" +
		"func dynamic() string { return \"\" }\n\n" +
		"func run(variable string) {\n" +
		"\t_ = regexp.MustCompile(`\\\\.`)\n" +
		"\t_ = regexp.MustCompile(\"\\\\.`\")\n" +
		"\t_ = regexp.MustCompile(\"(?m:^lease (.+?) {\\n((?s).+?)\\\\n}\\n)\")\n" +
		"\t_ = regexp.MustCompile(\"\\\\*/[ \\t\\n\\r\\f\\v]*;\")\n" +
		"\t_ = regexp.MustCompile(\"\\\\\\\"quoted\")\n" +
		"\t_ = regexp.MustCompile(\"\\\\.\\x41\")\n" +
		"\t_ = regexp.MustCompile(\"\\\\.\\u00e9\")\n" +
		"\t_ = regexp.MustCompile(\"plain\")\n" +
		"\t_ = regexp.MustCompile(\"\\\\.\\r\")\n" +
		"\t_ = regexp.MustCompile(dynamic())\n" +
		"\t_ = regexp.MustCompile(variable)\n" +
		"\t_ = regexp.MustCompile(pattern)\n" +
		"\t_ = regexp.MustCompile(\"\\\\.\" + \"x\")\n" +
		"\t_ = regexp.QuoteMeta(\"\\\\.\")\n" +
		"\t_, _ = regexp.MatchString(\"x\", \"\\\\.\")\n" +
		"\t_ = regexp.MustCompile(\"x\").MatchString(\"a\\\\.b\")\n" +
		"\t_ = dynamic()\n" +
		"}\n"
	result := runOnePedanticRule(t, "escaped-regexp-literal", input)
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 0 {
		t.Fatalf("escaped-regexp-literal negative result = %#v", result)
	}
}

func TestEscapedRegexpLiteralIgnoresLookalikeFunctions(t *testing.T) {
	t.Parallel()

	input := `package sample

type compiler struct{}

func (compiler) MustCompile(pattern string) string { return pattern }

func MustCompile(pattern string) string { return pattern }

func run(regexp compiler) {
	_ = regexp.MustCompile("\\.")
	_ = MustCompile("\\.")
}
`
	result := runOnePedanticRule(t, "escaped-regexp-literal", input)
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 0 {
		t.Fatalf("escaped-regexp-literal lookalike result = %#v", result)
	}
}

func TestEscapedRegexpLiteralFixKeepsThePatternAndCompiles(t *testing.T) {
	t.Parallel()

	input := "package sample\n\nimport \"regexp\"\n\n" +
		"var patterns = []*regexp.Regexp{\n" +
		"\tregexp.MustCompile(\"\\\\d+\\\\.\\\\d+\"),\n" +
		"\tregexp.MustCompile(\"a\\\\\\\\b\"),\n" +
		"\tregexp.MustCompile(\"é\\\\w\"),\n" +
		"}\n"
	result := runOnePedanticRule(t, "escaped-regexp-literal", input)
	applied := applyAllSafeFixes(t, result)
	want := "package sample\n\nimport \"regexp\"\n\n" +
		"var patterns = []*regexp.Regexp{\n" +
		"\tregexp.MustCompile(`\\d+\\.\\d+`),\n" +
		"\tregexp.MustCompile(`a\\\\b`),\n" +
		"\tregexp.MustCompile(`é\\w`),\n" +
		"}\n"
	if applied != want {
		t.Fatalf("escaped-regexp-literal fixed source = %q", applied)
	}
	for _, pattern := range []string{`\d+\.\d+`, `a\\b`, `é\w`} {
		if regexp.MustCompile(pattern).String() != pattern {
			t.Fatalf("pattern %q does not round-trip", pattern)
		}
	}
	second := runOnePedanticRule(t, "escaped-regexp-literal", applied)
	if len(second.Files) != 1 || len(second.Files[0].Diagnostics) != 0 {
		t.Fatalf("fixed escaped-regexp-literal result = %#v", second)
	}
}

func TestEscapedRegexpLiteralMetadata(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	metadata, found := registry.Metadata("escaped-regexp-literal")
	if !found ||
		metadata.DefaultSeverity != rules.SeverityWarn ||
		!reflect.DeepEqual(metadata.Presets, []rules.Preset{rules.PresetStyle}) ||
		metadata.MinimumGoVersion != "1.25" ||
		metadata.Requirement != rules.RequireTypes ||
		!reflect.DeepEqual(metadata.NodeInterests, []rules.NodeKind{rules.NodeCallExpr}) ||
		!reflect.DeepEqual(metadata.Categories, []rules.Category{rules.CategoryStyle}) ||
		metadata.RunOnGenerated ||
		metadata.RunDespiteTypeErrors ||
		len(metadata.Fixes) != 1 ||
		metadata.Fixes[0].Name != "use-raw-string" ||
		metadata.Fixes[0].Safety != rules.FixSafe ||
		!strings.Contains(metadata.Documentation, "Staticcheck's S1007") {
		t.Fatalf("escaped-regexp-literal metadata = %#v, found = %v", metadata, found)
	}
}

func TestEscapedRegexpLiteralRejectsInvalidInput(t *testing.T) {
	t.Parallel()

	rule := rules.NewEscapedRegexpLiteralRule().(rules.TypesRule)
	if findings, err := rule.RunTypes(nil, nil); err == nil || findings != nil {
		t.Fatalf("RunTypes(nil, nil) = %#v, %v", findings, err)
	}
	if findings, err := rule.RunTypes(nil, &ast.CallExpr{}); err == nil || findings != nil {
		t.Fatalf("RunTypes(nil, call) = %#v, %v", findings, err)
	}
}

func BenchmarkEscapedRegexpLiteralPackageAnalysis(b *testing.B) {
	benchmarkPedanticExpressionRule(
		b,
		"escaped-regexp-literal",
		"package sample\nimport \"regexp\"\nvar pattern = regexp.MustCompile(\"\\\\d+\")\n",
	)
}
