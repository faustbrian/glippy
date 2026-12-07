package rulecatalog_test

import (
	"go/ast"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

func TestStringConcatInLoopReportsAccumulatedStrings(t *testing.T) {
	t.Parallel()

	input := `package sample

var global string

func joined(items []string) string {
	out := ""
	for _, item := range items {
		out += item
	}
	return out
}

func counted(items []string) string {
	var out string
	for index := 0; index < len(items); index++ {
		if items[index] != "" {
			out = out + items[index] + ","
		} else {
			out += "-"
		}
	}
	return out
}

func nested(groups [][]string, mode int) (string, string) {
	head, tail := "", ""
	for _, group := range groups {
		switch mode {
		case 1:
			{
				head += "["
			}
		default:
			for _, item := range group {
				tail += item
			}
		}
	}
	return head, tail
}

func packageLevel(items []string) {
	for range items {
		global += "x"
	}
}

func clauses(values []any, events chan string) (string, string, string) {
	typed, received, marked := "", "", ""
	for _, value := range values {
		switch value.(type) {
		case string:
			typed += "s"
		}
		select {
		case event := <-events:
			received += event
		default:
		}
	mark:
		marked += "m"
		if value == nil {
			goto mark
		}
	}
	return typed, received, marked
}
`
	result := runOnePedanticRule(t, "string-concat-in-loop", input)
	want := []struct {
		statement string
		name string
		loop string
	}{
		{"out += item", "out", "for _, item := range items {"},
		{
			`out = out + items[index] + ","`,
			"out",
			"for index := 0; index < len(items); index++ {",
		},
		{`head += "["`, "head", "for _, group := range groups {"},
		{"tail += item", "tail", "for _, item := range group {"},
		{`global += "x"`, "global", "for range items {"},
		{`typed += "s"`, "typed", "for _, value := range values {"},
		{"received += event", "received", "for _, value := range values {"},
		{`marked += "m"`, "marked", "for _, value := range values {"},
	}
	diagnostics := result.Files[0].Diagnostics
	if len(diagnostics) != len(want) {
		t.Fatalf("string-concat-in-loop result = %#v", diagnostics)
	}
	// The package variable and the three variables sharing one loop get no
	// fix; the function-local ones do.
	wantFixes := []bool{true, true, true, true, false, false, false, false}
	for index, diagnostic := range diagnostics {
		if (len(diagnostic.Fixes) == 1) != wantFixes[index] ||
			len(diagnostic.WithheldFixes) != 0 {
			t.Fatalf("string-concat-in-loop fix[%d] = %#v", index, diagnostic.Fixes)
		}
		start := strings.Index(input, want[index].statement)
		loopStart := strings.Index(input, want[index].loop)
		if diagnostic.RuleID != "string-concat-in-loop" ||
			diagnostic.MessageKey != "string-concatenation-in-loop" ||
			diagnostic.Message !=
				"string " +
					want[index].name +
					" grows by concatenation in a loop, copying it on every iteration" ||
			diagnostic.Label != "concatenated here" ||
			diagnostic.Help !=
				"collect the parts in a strings.Builder and read it after the loop" ||
			diagnostic.Range.Start != start ||
			diagnostic.Range.End != start + len(want[index].statement) ||
			len(diagnostic.Related) != 1 ||
			diagnostic.Related[0].Label != "loop" ||
			diagnostic.Related[0].Message != "the loop repeats the concatenation" ||
			diagnostic.Related[0].Range.Start != loopStart ||
			diagnostic.Related[0].Range.End != loopStart + len("for") {
			t.Fatalf("string-concat-in-loop diagnostic[%d] = %#v", index, diagnostic)
		}
	}
}

func TestStringConcatInLoopIgnoresNearMisses(t *testing.T) {
	t.Parallel()

	input := `package sample

type Text string

type holder struct{ out string }

func readInLoop(items []string) string {
	out := ""
	for _, item := range items {
		if len(out) > 10 {
			break
		}
		out += item
	}
	return out
}

func declaredInLoop(items []string) {
	for _, item := range items {
		out := ""
		out += item
		var other string
		other += item
		_, _ = out, other
	}
}

func prepended(items []string) string {
	out := ""
	for _, item := range items {
		out = item + out
	}
	return out
}

func reassigned(items []string) string {
	out := ""
	for _, item := range items {
		out = item
	}
	return out
}

func field(items []string, h *holder) {
	for _, item := range items {
		h.out += item
	}
}

func named(items []Text) Text {
	var out Text
	for _, item := range items {
		out += item
	}
	return out
}

func multiple(items []string) (string, int) {
	out, count := "", 0
	for _, item := range items {
		out, count = out+item, count+1
	}
	return out, count
}

func numbers(items []int) int {
	total := 0
	for _, item := range items {
		total += item
	}
	return total
}

func literal(items []string) string {
	out := ""
	for _, item := range items {
		func() { out += item }()
	}
	return out
}

func outside(items []string) string {
	out := ""
	out += "x"
	_ = items
	return out
}
`
	result := runOnePedanticRule(t, "string-concat-in-loop", input)
	if diagnostics := result.Files[0].Diagnostics; len(diagnostics) != 0 {
		t.Fatalf("string-concat-in-loop near misses = %#v", diagnostics)
	}
}

func TestStringConcatInLoopFixUsesABuilder(t *testing.T) {
	t.Parallel()

	input := `package sample

import "fmt"

func joined(items []string) string {
	out := ""
	for _, item := range items {
		if item == "" {
			continue
		}
		if item == "end" {
			break
		}
		out += item
		out = out + fmt.Sprint(len(item)) + ","
		_ = func() int { return len(item) }()
	}
	return out
}
`
	result := runOnePedanticRule(t, "string-concat-in-loop", input)
	diagnostics := result.Files[0].Diagnostics
	if len(diagnostics) != 1 ||
		len(diagnostics[0].Fixes) != 1 ||
		diagnostics[0].Fixes[0].Name != "use-strings-builder" ||
		diagnostics[0].Fixes[0].Safety != rules.FixSuggestion ||
		len(diagnostics[0].Fixes[0].RequiredImports) != 1 ||
		diagnostics[0].Fixes[0].RequiredImports[0] !=
			(rules.ImportRequirement{Path: "strings", Name: "strings"}) {
		t.Fatalf("string-concat-in-loop fix result = %#v", diagnostics)
	}
	applied := applyAllSuggestedFixes(t, result)
	want := `package sample

import "fmt"

import "strings"

func joined(items []string) string {
	out := ""
	var outBuilder strings.Builder
	for _, item := range items {
		if item == "" {
			continue
		}
		if item == "end" {
			break
		}
		outBuilder.WriteString(item)
		outBuilder.WriteString(fmt.Sprint(len(item)) + ",")
		_ = func() int {
			return len(item)
		}()
	}
	out += outBuilder.String()
	return out
}
`
	if applied != want {
		t.Fatalf("string-concat-in-loop fixed source = %q", applied)
	}
	second := runOnePedanticRule(t, "string-concat-in-loop", applied)
	if len(second.Files[0].Diagnostics) != 0 {
		t.Fatalf("fixed string-concat-in-loop result = %#v", second)
	}
}

func TestStringConcatInLoopWithholdsFixesThatCouldChangeBehavior(t *testing.T) {
	t.Parallel()

	input := `package sample

func returns(items []string) string {
	out := ""
	for _, item := range items {
		if item == "stop" {
			return "early"
		}
		out += item
	}
	return out
}

func labeled(items []string) string {
	out := ""
outer:
	for _, item := range items {
		out += item
		if item == "" {
			break outer
		}
	}
	return out
}

func escapes(groups [][]string) string {
	out := ""
outer:
	for _, group := range groups {
		for _, item := range group {
			out += item
			if item == "" {
				continue outer
			}
		}
	}
	return out
}

func jumps(items []string) string {
	out := ""
	for _, item := range items {
		out += item
		if item == "" {
			goto done
		}
	}
done:
	return out
}

func taken(items []string) string {
	out := ""
	outBuilder := 1
	for _, item := range items {
		out += item
	}
	_ = outBuilder
	return out
}

func outer(items []string) string {
	outBuilder := 0
	out := ""
	{
		for _, item := range items {
			out += item
		}
	}
	_ = outBuilder
	return out
}

func sameLine(items []string) string {
	out := ""; for _, item := range items { out += item }
	return out
}

func closure(items []string) string {
	out := ""
	show := func() { println(out) }
	for _, item := range items {
		out += item
		show()
	}
	return out
}

func addressed(items []string) string {
	out := ""
	pointer := &out
	for _, item := range items {
		out += item
	}
	return *pointer
}

func recovered(items []string) (out string) {
	defer func() { _ = recover() }()
	for _, item := range items {
		out += item
	}
	return out
}

func captured(items []string) func() string {
	out := ""
	read := func() string { return out }
	for _, item := range items {
		out += item
	}
	return read
}

func literal(items []string) func() string {
	out := ""
	return func() string {
		for _, item := range items {
			out += item
		}
		return out
	}
}

func pair(items []string) (string, string) {
	left, right := "", ""
	for _, item := range items {
		left += item
		right += item
	}
	return left, right
}

func commented(items []string) string {
	out := ""
	for _, item := range items {
		out += /* part */ item
	}
	return out
}
`
	result := runOnePedanticRule(t, "string-concat-in-loop", input)
	diagnostics := result.Files[0].Diagnostics
	if len(diagnostics) != 15 {
		t.Fatalf("string-concat-in-loop withheld result = %#v", diagnostics)
	}
	last := diagnostics[len(diagnostics) - 1]
	if len(last.Fixes) != 0 ||
		len(last.WithheldFixes) != 1 ||
		last.WithheldFixes[0].Name != "use-strings-builder" ||
		last.WithheldFixes[0].Reason != rules.FixWithheldComments ||
		last.WithheldFixes[0].Message !=
			"rewriting the concatenation would remove comments" {
		t.Fatalf("string-concat-in-loop comment diagnostic = %#v", last)
	}
	for index, diagnostic := range diagnostics[:len(diagnostics) - 1] {
		if len(diagnostic.Fixes) != 0 || len(diagnostic.WithheldFixes) != 0 {
			t.Fatalf(
				"string-concat-in-loop withheld diagnostic[%d] = %#v",
				index,
				diagnostic,
			)
		}
	}
}

func TestStringConcatInLoopWithholdsTheFixWhenStringsNamesAnotherPackage(t *testing.T) {
	t.Parallel()

	input := `package sample

import strings "fmt"

func importName(items []string) string {
	out := ""
	for _, item := range items {
		out += item
	}
	return out + strings.Sprint(1)
}
`
	diagnostics := runOnePedanticRule(t, "string-concat-in-loop", input).Files[0].Diagnostics
	if len(diagnostics) != 1 || len(diagnostics[0].Fixes) != 0 {
		t.Fatalf("string-concat-in-loop import result = %#v", diagnostics)
	}
}

func TestStringConcatInLoopRejectsInvalidInput(t *testing.T) {
	t.Parallel()

	rule := rules.NewStringConcatInLoopRule().(rules.TypesRule)
	if findings, err := rule.RunTypes(nil, &ast.ForStmt{}); err == nil || findings != nil {
		t.Fatalf("RunTypes(nil, loop) = %#v, %v", findings, err)
	}
	if findings, err := rule.RunTypes(nil, &ast.Ident{}); err == nil || findings != nil {
		t.Fatalf("RunTypes(nil, identifier) = %#v, %v", findings, err)
	}
}
