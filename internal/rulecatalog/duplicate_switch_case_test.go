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

func TestDuplicateSwitchCaseReportsRepeatedCases(t *testing.T) {
	t.Parallel()

	input := `package sample

type point struct{ x, y int }

func classify(value, low, high int, p point, s []int) string {
	switch value {
	case low:
		return "low"
	case high, low:
		return "again"
	case high:
		return "high"
	case low:
		return "third"
	}
	switch {
	case value > high:
		return "above"
	case value < low:
		return "below"
	case value > high:
		return "unreachable"
	}
	switch p.x {
	case s[0], p.y, s[0]:
		return "same"
	}
	switch v := value; {
	case v == low, (v == low):
		return "parenthesized"
	}
	return ""
}
`
	result := runDuplicateSwitchCase(t, input)
	want := []string{"low", "high", "value > high", "s[0]", "(v == low)"}
	if got := diagnosticNames(input, result); !reflect.DeepEqual(got, want) {
		t.Fatalf("duplicate-switch-case ranges = %#v, want %#v", got, want)
	}
	first := result.Diagnostics[0]
	if first.Range.Start != indexAfter(input, "case high, low", "low") ||
		first.Message != "case expression occurs more than once in this switch" ||
		first.Label != "repeated here" ||
		first.Help !=
			"change the repeated case or remove it, since the later one never matches" ||
		len(first.Related) != 1 ||
		first.Related[0].Range.Start != indexAfter(input, "case low", "low") ||
		first.Related[0].Label != "first matched here" ||
		len(first.Fixes) != 0 {
		t.Fatalf("duplicate-switch-case diagnostic = %#v", first)
	}
}

func TestDuplicateSwitchCaseIgnoresCasesThatMayDiffer(t *testing.T) {
	t.Parallel()

	input := `package sample

func next() int { return 0 }

func classify(value int, ch chan int, p *int) string {
	switch value {
	case next(), next():
		return "calls"
	case <-ch, <-ch:
		return "receives"
	}
	switch value {
	case *p:
		return "before"
	case next(), *p:
		return "after a call"
	}
	switch any(p) {
	case &value, &value:
		return "addresses"
	}
	switch value {
	case 1, 2:
		return "distinct"
	default:
		return "default"
	}
	switch x := any(value).(type) {
	case int:
		_ = x
	}
	select {
	case <-ch:
	case <-ch:
	}
	return ""
}
`
	result := runDuplicateSwitchCase(t, input)
	if len(result.Diagnostics) != 0 {
		t.Fatalf("duplicate-switch-case diagnostics = %#v", result.Diagnostics)
	}
	rule := rules.NewDuplicateSwitchCaseRule().(rules.SyntaxRule)
	if findings, err := rule.RunSyntax(nil, nil); err == nil || findings != nil {
		t.Fatalf("RunSyntax(nil, nil) = %#v, %v", findings, err)
	}
}

func indexAfter(input, anchor, text string) int {
	start := 0
	for index := range len(input) - len(anchor) + 1 {
		if input[index:index + len(anchor)] == anchor {
			start = index
			break
		}
	}
	for index := start; index + len(text) <= len(input); index++ {
		if input[index:index + len(text)] == text {
			return index
		}
	}
	return -1
}

func runDuplicateSwitchCase(t testing.TB, input string) analysis.Result {
	t.Helper()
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
				"duplicate-switch-case": rules.SeverityWarn,
			},
			SourceGoVersion: "go1.25",
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	return result
}
