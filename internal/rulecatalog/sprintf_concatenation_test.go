package rulecatalog_test

import (
	"go/ast"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

func TestSprintfConcatenationReportsStringOnlyFormats(t *testing.T) {
	t.Parallel()

	input := `package sample

import "fmt"

type Text = string

const separator = "/"

func run(a, b string, alias Text) []string {
	return []string{
		fmt.Sprintf("%s%s", a, b),
		fmt.Sprintf("prefix %s", a),
		fmt.Sprintf("%s suffix", a),
		fmt.Sprintf("%[1]s suffix", a),
		fmt.Sprintf("%s=%s; 100%%", a, b),
		fmt.Sprintf("%v"+separator+"%s", alias, "literal"),
		fmt.Sprintf("<%s>", a+b),
		fmt.Sprintf("%s\n\t\"%s\"", a, b),
		fmt.Sprintf(` +
		"`" +
		`SELECT %s
FROM \d` +
		"`" +
		`, a),
	}
}
`
	result := runOnePedanticRule(t, "sprintf-concatenation", input)
	want := []struct {
		call string
		fix string
	}{
		{`fmt.Sprintf("%s%s", a, b)`, "a + b"},
		{`fmt.Sprintf("prefix %s", a)`, `"prefix " + a`},
		{`fmt.Sprintf("%s suffix", a)`, `a + " suffix"`},
		{`fmt.Sprintf("%[1]s suffix", a)`, `a + " suffix"`},
		{`fmt.Sprintf("%s=%s; 100%%", a, b)`, `a + "=" + b + "; 100%"`},
		{`fmt.Sprintf("%v"+separator+"%s", alias, "literal")`, `alias + "/" + "literal"`},
		{`fmt.Sprintf("<%s>", a+b)`, `"<" + (a+b) + ">"`},
		{`fmt.Sprintf("%s\n\t\"%s\"", a, b)`, `a + "\n\t\"" + b + "\""`},
		{"fmt.Sprintf(`SELECT %s\nFROM \\d`, a)", "`SELECT ` + a + `\nFROM \\d`"},
	}
	diagnostics := result.Files[0].Diagnostics
	if len(diagnostics) != len(want) {
		t.Fatalf("sprintf-concatenation result = %#v", diagnostics)
	}
	for index, diagnostic := range diagnostics {
		start := strings.Index(input, want[index].call)
		if diagnostic.RuleID != "sprintf-concatenation" ||
			diagnostic.MessageKey != "string-only-format" ||
			diagnostic.Message !=
				"fmt.Sprintf that only joins strings is slower than concatenation" ||
			diagnostic.Help != "concatenate the strings with +" ||
			diagnostic.Range.Start != start ||
			diagnostic.Range.End != start + len(want[index].call) ||
			len(diagnostic.WithheldFixes) != 0 ||
			len(diagnostic.Fixes) != 1 {
			t.Fatalf("sprintf-concatenation diagnostic[%d] = %#v", index, diagnostic)
		}
		fix := diagnostic.Fixes[0]
		if fix.Name != "concatenate-strings" ||
			fix.Safety != rules.FixSuggestion ||
			len(fix.Edits) != 1 ||
			fix.Edits[0].NewText != want[index].fix ||
			fix.Edits[0].Range != diagnostic.Range ||
			len(fix.RequiredImports) != 0 {
			t.Fatalf("sprintf-concatenation fix[%d] = %#v", index, fix)
		}
	}
}

func TestSprintfConcatenationIgnoresNearMisses(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"errors"
	"fmt"
)

type Name string

type Label string

func (Label) String() string { return "label" }

func run(a, b string, name Name, label Label, data []byte, i int, format string) []string {
	err := errors.New("failed")
	return []string{
		fmt.Sprintf("%s", a),
		fmt.Sprintf("plain"),
		fmt.Sprintf("%d%s", i, a),
		fmt.Sprintf("%5s%s", a, b),
		fmt.Sprintf("%-s%s", a, b),
		fmt.Sprintf("%q%s", a, b),
		fmt.Sprintf("%[1]s%[1]s", a),
		fmt.Sprintf("%[2]s%[1]s", a, b),
		fmt.Sprintf("%s%s", a, name),
		fmt.Sprintf("%s%s", a, label),
		fmt.Sprintf("%s%s", a, data),
		fmt.Sprintf("%s%s", a, err),
		fmt.Sprintf("%s%s", a),
		fmt.Sprintf("%s%s", a, b, a),
		fmt.Sprintf("%s%", a),
		fmt.Sprintf(format, a, b),
		fmt.Sprintf("%s%s", []any{a, b}...),
		fmt.Sprint(a, b),
	}
}
`
	result := runOnePedanticRule(t, "sprintf-concatenation", input)
	if diagnostics := result.Files[0].Diagnostics; len(diagnostics) != 0 {
		t.Fatalf("sprintf-concatenation near misses = %#v", diagnostics)
	}
}

func TestSprintfConcatenationParenthesizesOperands(t *testing.T) {
	t.Parallel()

	input := `package sample

import "fmt"

func run(a, b string, n int, value string) (byte, string, bool) {
	first := fmt.Sprintf("%s-%s", a, b)[0]
	prefix := fmt.Sprintf("%s-%s", a, b)[:n]
	switch value {
	case fmt.Sprintf("%s-%s", a, b):
		return first, prefix, true
	case fmt.Sprintf("%s-%s", "x", "y"):
		return first, prefix, false
	}
	return first, prefix, len(fmt.Sprintf("%s-%s", "x", "y")) > 0
}
`
	result := runOnePedanticRule(t, "sprintf-concatenation", input)
	diagnostics := result.Files[0].Diagnostics
	if len(diagnostics) != 5 ||
		len(diagnostics[3].Fixes) != 0 ||
		len(diagnostics[4].Fixes) != 0 {
		t.Fatalf("sprintf-concatenation context result = %#v", diagnostics)
	}
	applied := applyAllSuggestedFixes(t, result)
	want := `package sample

import "fmt"

func run(a, b string, n int, value string) (byte, string, bool) {
	first := (a + "-" + b)[0]
	prefix := (a + "-" + b)[:n]
	switch value {
	case (a + "-" + b):
		return first, prefix, true
	case fmt.Sprintf("%s-%s", "x", "y"):
		return first, prefix, false
	}
	return first, prefix, len(fmt.Sprintf("%s-%s", "x", "y")) > 0
}
`
	if applied != want {
		t.Fatalf("sprintf-concatenation parenthesized source = %q", applied)
	}
}

func TestSprintfConcatenationFixesCompileAndWithholdOverComments(t *testing.T) {
	t.Parallel()

	input := `package sample

import "fmt"

func run(a, b string) []string {
	return []string{
		fmt.Sprintf("%s-%s", a, b),
		fmt.Sprintf("[%s]", a),
	}
}
`
	applied := applyAllSuggestedFixes(t, runOnePedanticRule(t, "sprintf-concatenation", input))
	want := `package sample

func run(a, b string) []string {
	return []string{a + "-" + b, "[" + a + "]"}
}
`
	if applied != want {
		t.Fatalf("sprintf-concatenation fixed source = %q", applied)
	}
	commented := `package sample

import "fmt"

func run(a, b string) []string {
	return []string{
		fmt.Sprintf("%s-%s" /* format */, a, b),
		fmt.Sprintf("%s-%s", a /* first */, b),
	}
}
`
	result := runOnePedanticRule(t, "sprintf-concatenation", commented)
	diagnostics := result.Files[0].Diagnostics
	if len(diagnostics) != 2 {
		t.Fatalf("sprintf-concatenation comment result = %#v", diagnostics)
	}
	for index, diagnostic := range diagnostics {
		if len(diagnostic.Fixes) != 0 ||
			len(diagnostic.WithheldFixes) != 1 ||
			diagnostic.WithheldFixes[0].Name != "concatenate-strings" ||
			diagnostic.WithheldFixes[0].Reason != rules.FixWithheldComments ||
			diagnostic.WithheldFixes[0].Message !=
				"replacing this formatting call would remove comments" {
			t.Fatalf(
				"sprintf-concatenation comment diagnostic[%d] = %#v",
				index,
				diagnostic,
			)
		}
	}
}

func TestSprintfConcatenationRejectsInvalidInput(t *testing.T) {
	t.Parallel()

	rule := rules.NewSprintfConcatenationRule().(rules.TypesRule)
	if findings, err := rule.RunTypes(nil, nil); err == nil || findings != nil {
		t.Fatalf("RunTypes(nil, nil) = %#v, %v", findings, err)
	}
	if findings, err := rule.RunTypes(nil, &ast.CallExpr{}); err == nil || findings != nil {
		t.Fatalf("RunTypes(nil, call) = %#v, %v", findings, err)
	}
}
