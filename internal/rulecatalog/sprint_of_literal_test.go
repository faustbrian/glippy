package rulecatalog_test

import (
	"go/ast"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

func TestSprintOfLiteralReportsStringLiterals(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"fmt"
	format "fmt"
)

type label string

func use(string) {}

func run(text string, out chan string) []string {
	first := fmt.Sprint("foo")
	var second = format.Sprint(` +
		"`raw`" +
		`)
	use(fmt.Sprint("argument"))
	out <- fmt.Sprint("sent")
	values := map[string]string{"key": fmt.Sprint("value")}
	_ = values
	switch text {
	case fmt.Sprint("a"), "b":
	}
	keys := map[string]int{fmt.Sprint("k"): 1}
	_ = keys
	_ = len(fmt.Sprint("abc"))
	_ = fmt.Sprint("idx")[1]
	_ = fmt.Sprint("sub")[1:]
	_ = label(fmt.Sprint("named"))
	_ = fmt.Sprint("left") + text
	_ = fmt.Sprint(("inner"))
	return []string{first, second, fmt.Sprint("element"), (fmt.Sprint("paren"))}
}

func result() string {
	return fmt.Sprint("returned")
}
`
	result := runOnePedanticRule(t, "sprint-of-literal", input)
	want := []struct {
		call string
		fix string
	}{
		{call: `fmt.Sprint("foo")`, fix: `"foo"`},
		{call: "format.Sprint(`raw`)", fix: "`raw`"},
		{call: `fmt.Sprint("argument")`, fix: `"argument"`},
		{call: `fmt.Sprint("sent")`, fix: `"sent"`},
		{call: `fmt.Sprint("value")`, fix: `"value"`},
		{call: `fmt.Sprint("a")`},
		{call: `fmt.Sprint("k")`},
		{call: `fmt.Sprint("abc")`},
		{call: `fmt.Sprint("idx")`},
		{call: `fmt.Sprint("sub")`},
		{call: `fmt.Sprint("named")`},
		{call: `fmt.Sprint("left")`},
		{call: `fmt.Sprint(("inner"))`, fix: `"inner"`},
		{call: `fmt.Sprint("element")`, fix: `"element"`},
		{call: `fmt.Sprint("paren")`, fix: `"paren"`},
		{call: `fmt.Sprint("returned")`, fix: `"returned"`},
	}
	diagnostics := result.Files[0].Diagnostics
	if len(diagnostics) != len(want) {
		t.Fatalf("sprint-of-literal result = %#v", result)
	}
	for index, diagnostic := range diagnostics {
		start := strings.Index(input, want[index].call)
		end := start + len(want[index].call)
		if diagnostic.RuleID != "sprint-of-literal" ||
			diagnostic.MessageKey != "string-literal" ||
			diagnostic.Message != "fmt.Sprint returns this string literal unchanged" ||
			diagnostic.Help != "use the string literal directly" ||
			diagnostic.Range.Start != start ||
			diagnostic.Range.End != end ||
			len(diagnostic.WithheldFixes) != 0 ||
			(len(diagnostic.Fixes) == 1) != (want[index].fix != "") {
			t.Fatalf("sprint-of-literal diagnostic[%d] = %#v", index, diagnostic)
		}
		if want[index].fix == "" {
			continue
		}
		fix := diagnostic.Fixes[0]
		if fix.Name != "use-string-literal" ||
			fix.Safety != rules.FixSafe ||
			len(fix.Edits) != 1 ||
			fix.Edits[0].NewText != want[index].fix ||
			fix.Edits[0].Range != diagnostic.Range {
			t.Fatalf("sprint-of-literal fix[%d] = %#v", index, fix)
		}
	}
}

func TestSprintOfLiteralFixUsesTheLiteralAndCompiles(t *testing.T) {
	t.Parallel()

	input := `package sample

import "fmt"

func run() []string {
	first := fmt.Sprint("first")
	return []string{first, fmt.Sprint("second")}
}
`
	applied := applyAllSafeFixes(t, runOnePedanticRule(t, "sprint-of-literal", input))
	want := `package sample

func run() []string {
	first := "first"
	return []string{first, "second"}
}
`
	if applied != want {
		t.Fatalf("sprint-of-literal fixed source = %q", applied)
	}
	second := runOnePedanticRule(t, "sprint-of-literal", applied)
	if len(second.Files) != 1 || len(second.Files[0].Diagnostics) != 0 {
		t.Fatalf("fixed sprint-of-literal result = %#v", second)
	}
}

func TestSprintOfLiteralWithholdsFixesThatWouldDropComments(t *testing.T) {
	t.Parallel()

	input := `package sample

import "fmt"

func run() []string {
	return []string{
		fmt.Sprint( /* before */ "a"),
		fmt.Sprint("b" /* after */),
	}
}
`
	result := runOnePedanticRule(t, "sprint-of-literal", input)
	if len(result.Files[0].Diagnostics) != 2 {
		t.Fatalf("sprint-of-literal comment result = %#v", result)
	}
	for index, diagnostic := range result.Files[0].Diagnostics {
		if len(diagnostic.Fixes) != 0 ||
			len(diagnostic.WithheldFixes) != 1 ||
			diagnostic.WithheldFixes[0].Name != "use-string-literal" ||
			diagnostic.WithheldFixes[0].Reason != rules.FixWithheldComments ||
			diagnostic.WithheldFixes[0].Message !=
				"replacing this call would remove comments" {
			t.Fatalf(
				"sprint-of-literal comment diagnostic[%d] = %#v",
				index,
				diagnostic,
			)
		}
	}
}

func TestSprintOfLiteralIgnoresOtherCalls(t *testing.T) {
	t.Parallel()

	input := `package sample

import "fmt"

const constant = "constant"

func Sprint(values ...any) string { return "" }

func run(text string, values []any) []string {
	return []string{
		fmt.Sprint(text),
		fmt.Sprint(constant),
		fmt.Sprint("a", "b"),
		fmt.Sprint(1),
		fmt.Sprint('r'),
		fmt.Sprint(values...),
		fmt.Sprintln("line"),
		fmt.Sprintf("format"),
		Sprint("local"),
	}
}
`
	result := runOnePedanticRule(t, "sprint-of-literal", input)
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 0 {
		t.Fatalf("sprint-of-literal negative result = %#v", result)
	}
}

func TestSprintOfLiteralFixesADotImportedSprint(t *testing.T) {
	t.Parallel()

	input := `package sample

import . "fmt"

func run() string {
	return Sprint("ready")
}
`
	result := runOnePedanticRule(t, "sprint-of-literal", input)
	if len(result.Files[0].Diagnostics) != 1 ||
		len(result.Files[0].Diagnostics[0].Fixes) != 1 ||
		len(result.Files[0].Diagnostics[0].Fixes[0].Edits) != 1 ||
		result.Files[0].Diagnostics[0].Fixes[0].Edits[0].NewText != `"ready"` {
		t.Fatalf("sprint-of-literal dot import result = %#v", result)
	}
}

func TestSprintOfLiteralDoesNotOverlapUnnecessaryFormat(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "go.mod"), "module example.com/literal\n\ngo 1.25.0\n")
	writeFixture(
		t,
		filepath.Join(root, "sample.go"),
		`package sample

import . "fmt"

func run() []string {
	return []string{Sprint("foo"), Sprintf("foo")}
}
`,
	)
	result := runRulesInDirectory(t, root, "sprint-of-literal", "unnecessary-format")
	got := make([]string, 0, 2)
	for _, diagnostic := range result.Files[0].Diagnostics {
		got = append(got, diagnostic.RuleID)
	}
	if !reflect.DeepEqual(got, []string{"sprint-of-literal", "unnecessary-format"}) {
		t.Fatalf("combined rule IDs = %v", got)
	}
}

func TestSprintOfLiteralMetadata(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	metadata, found := registry.Metadata("sprint-of-literal")
	if !found ||
		metadata.DefaultSeverity != rules.SeverityWarn ||
		!reflect.DeepEqual(metadata.Presets, []rules.Preset{rules.PresetStyle}) ||
		metadata.MinimumGoVersion != "1.25" ||
		metadata.Requirement != rules.RequireTypes ||
		!reflect.DeepEqual(metadata.NodeInterests, []rules.NodeKind{rules.NodeCallExpr}) ||
		metadata.RunOnGenerated ||
		metadata.RunDespiteTypeErrors ||
		len(metadata.Fixes) != 1 ||
		metadata.Fixes[0].Name != "use-string-literal" ||
		metadata.Fixes[0].Safety != rules.FixSafe ||
		!strings.Contains(metadata.Documentation, "Staticcheck's S1039") {
		t.Fatalf("sprint-of-literal metadata = %#v, found = %v", metadata, found)
	}
}

func TestSprintOfLiteralRejectsInvalidInput(t *testing.T) {
	t.Parallel()

	rule := rules.NewSprintOfLiteralRule().(rules.TypesRule)
	if findings, err := rule.RunTypes(nil, nil); err == nil || findings != nil {
		t.Fatalf("RunTypes(nil, nil) = %#v, %v", findings, err)
	}
	if findings, err := rule.RunTypes(nil, &ast.CallExpr{}); err == nil || findings != nil {
		t.Fatalf("RunTypes(nil, call) = %#v, %v", findings, err)
	}
}

func BenchmarkSprintOfLiteralPackageAnalysis(b *testing.B) {
	benchmarkPedanticExpressionRule(
		b,
		"sprint-of-literal",
		"package sample\nimport \"fmt\"\nfunc run() string { return fmt.Sprint(\"ready\") }\n",
	)
}
