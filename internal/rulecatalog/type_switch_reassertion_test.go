package rulecatalog_test

import (
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

func TestTypeSwitchReassertionReportsStaticcheckPositivesWithSafeFixes(t *testing.T) {
	t.Parallel()

	// Adapted from Staticcheck's S1034 testdata, plus multi-type, nil and
	// default cases, shadowing and closures.
	input := `package sample

import "fmt"

func gen() interface{} { return nil }

func fn(x, y interface{}) {
	switch z := x.(type) {
	case int:
		_ = z
		fmt.Println(x.(int))
	}
	switch x.(type) {
	case int:
		fmt.Println(x.(int), y.(int))
	}
	switch x.(type) {
	case int:
		fmt.Println(x.(int))
	}
	switch x.(type) {
	case int:
		fmt.Println(x.(string))
	}
	switch x.(type) {
	case int:
		fmt.Println(y.(int))
	}
	switch (gen()).(type) {
	case int:
		fmt.Println((gen()).(int))
	}
}

func kinds(value any) {
	switch value.(type) {
	case int:
		fmt.Println(value.(int) + 1)
		{
			value := "inner"
			fmt.Println(value)
		}
		next := func() int { return value.(int) * 2 }
		fmt.Println(next())
		_, found := map[int]bool{}[1]
		_ = found
	case string, error:
		fmt.Println(value.(fmt.Stringer), value)
	case nil:
		fmt.Println(value)
	case fmt.Stringer:
	default:
		fmt.Println(value.(error), value)
	}
}
func parenthesized(value any) {
	switch (value).(type) {
	case int:
		_ = value.(int)
	}
}
`
	want := `package sample

import "fmt"

func gen() interface{} { return nil }

func fn(x, y interface{}) {
	switch z := x.(type) {
	case int:
		_ = z
		fmt.Println(x.(int))
	}
	switch x.(type) {
	case int:
		fmt.Println(x.(int), y.(int))
	}
	switch x := x.(type) {
	case int:
		fmt.Println(x)
	}
	switch x.(type) {
	case int:
		fmt.Println(x.(string))
	}
	switch x.(type) {
	case int:
		fmt.Println(y.(int))
	}
	switch (gen()).(type) {
	case int:
		fmt.Println((gen()).(int))
	}
}

func kinds(value any) {
	switch value := value.(type) {
	case int:
		fmt.Println(value + 1)
		{
			value := "inner"
			fmt.Println(value)
		}
		next := func() int { return value * 2 }
		fmt.Println(next())
		_, found := map[int]bool{}[1]
		_ = found
	case string, error:
		fmt.Println(value.(fmt.Stringer), value)
	case nil:
		fmt.Println(value)
	case fmt.Stringer:
	default:
		fmt.Println(value.(error), value)
	}
}
func parenthesized(value any) {
	switch value := (value).(type) {
	case int:
		_ = value
	}
}
`
	result := runOnePedanticRule(t, "type-switch-reassertion", input)
	type expectation struct {
		guard string
		name string
		related []string
	}
	expected := []expectation{
		{
			guard: "x.(type) {\n\tcase int:\n\t\tfmt.Println(x.(int))",
			name: "x",
			related: []string{"x.(int)"},
		},
		{
			guard: "value.(type)",
			name: "value",
			related: []string{"value.(int)", "value.(int)"},
		},
		{guard: "(value).(type)", name: "value", related: []string{"value.(int)"}},
	}
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != len(expected) {
		t.Fatalf("type-switch-reassertion result = %#v", result)
	}
	for index, diagnostic := range result.Files[0].Diagnostics {
		current := expected[index]
		guardStart := strings.Index(input, current.guard)
		if diagnostic.RuleID != "type-switch-reassertion" ||
			diagnostic.MessageKey != "type-switch-reassertion" ||
			diagnostic.Message !=
				"assigning the result of this type assertion to a variable (switch " +
					current.name +
					" := " +
					current.name +
					".(type)) could eliminate type assertions in switch cases" ||
			diagnostic.Help !=
				"bind the value with switch " +
					current.name +
					" := " +
					current.name +
					".(type) and use it in the cases" ||
			diagnostic.Range.Start != guardStart ||
			diagnostic.Range.End !=
				guardStart + guardLength(current.guard, current.name) ||
			len(diagnostic.Related) != len(current.related) ||
			len(diagnostic.Fixes) != 1 ||
			diagnostic.Fixes[0].Name != "bind-type-switch-value" ||
			diagnostic.Fixes[0].Safety != rules.FixSafe ||
			len(diagnostic.WithheldFixes) != 0 {
			t.Fatalf("type-switch-reassertion diagnostic[%d] = %#v", index, diagnostic)
		}
		searchFrom := guardStart
		for relatedIndex, related := range diagnostic.Related {
			start := strings.Index(input[searchFrom:], current.related[relatedIndex]) +
				searchFrom
			searchFrom = start + len(current.related[relatedIndex])
			if related.Range.Start != start ||
				related.Range.End != searchFrom ||
				related.Message != "could eliminate this type assertion" {
				t.Fatalf(
					"type-switch-reassertion related[%d][%d] = %#v",
					index,
					relatedIndex,
					related,
				)
			}
		}
	}
	fixed := applyRuleFixes(t, input, result, "type-switch-reassertion")
	if fixed != want {
		t.Fatalf("type-switch-reassertion fixed source =\n%s", fixed)
	}
	// The fixed source type-checks and leaves nothing to report.
	again := runOnePedanticRule(t, "type-switch-reassertion", fixed)
	if len(again.Files) != 1 || len(again.Files[0].Diagnostics) != 0 {
		t.Fatalf("type-switch-reassertion fixed result = %#v", again)
	}
}

func TestTypeSwitchReassertionIgnoresSwitchesWithoutRepeatedAssertions(t *testing.T) {
	t.Parallel()

	input := `package sample

import "fmt"

type holder struct{ value any }

func run(value, other any, h holder) {
	switch value.(type) {
	case int, string:
		fmt.Println(value.(int))
	default:
		fmt.Println(value.(string))
	}
	switch value.(type) {
	case int:
		fmt.Println(value)
	}
	switch h.value.(type) {
	case int:
		fmt.Println(h.value.(int))
	}
	switch value := other; value.(type) {
	case int:
		fmt.Println(value.(int))
	}
	switch bound := value.(type) {
	case int:
		fmt.Println(bound, value.(int))
	}
	switch value.(type) {
	case int:
		switch value.(type) {
		case string:
		}
		fmt.Println(value.(int))
	}
}
`
	result := runOnePedanticRule(t, "type-switch-reassertion", input)
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 0 {
		t.Fatalf("type-switch-reassertion negative result = %#v", result)
	}
}

func TestTypeSwitchReassertionWithholdsUnsafeFixes(t *testing.T) {
	t.Parallel()

	input := `package sample

import "fmt"

var global any

func plainUse(x any) {
	switch x.(type) {
	case int:
		fmt.Println(x, x.(int))
	}
}

func commaOk(x any) {
	switch x.(type) {
	case int:
		fmt.Println(x.(int))
		v, ok := x.(int)
		fmt.Println(v, ok)
	}
}

func commaOkDeclaration(x any) {
	switch x.(type) {
	case int:
		fmt.Println(x.(int))
		var v, ok = x.(int)
		fmt.Println(v, ok)
	}
}

func unrelatedElsewhere(x, y any) {
	switch x.(type) {
	case int:
		fmt.Println(x.(int))
	case string:
		fmt.Println(y.(string))
	}
}

func reassigned(x any) {
	switch x.(type) {
	case int:
		fmt.Println(x.(int))
	}
	x = 1
	_ = x
}

func addressed(x any) {
	switch x.(type) {
	case int:
		fmt.Println(x.(int))
	}
	_ = &x
}

func ranged(x any, values []any) {
	for _, x = range values {
	}
	switch x.(type) {
	case int:
		fmt.Println(x.(int))
	}
}

func named() (x any) {
	switch x.(type) {
	case int:
		fmt.Println(x.(int))
	}
	return 1
}

func packageLevel() {
	switch global.(type) {
	case int:
		fmt.Println(global.(int))
	}
}

func redeclared(x any) {
	switch x.(type) {
	case int:
		x := x.(int)
		fmt.Println(x + 1)
	}
}

func declared(x any) {
	switch x.(type) {
	case int:
		var x = x.(int)
		fmt.Println(x)
	}
}

func declaredInDefault(x any) {
	switch x.(type) {
	case int:
		fmt.Println(x.(int))
	default:
		x := fmt.Sprint(x)
		fmt.Println(x)
	}
}

func commented(x any) {
	switch x.(type) {
	case int:
		fmt.Println(x /* checked */ .(int))
	}
}
`
	result := runOnePedanticRule(t, "type-switch-reassertion", input)
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 13 {
		t.Fatalf("type-switch-reassertion withheld result = %#v", result)
	}
	for index, diagnostic := range result.Files[0].Diagnostics {
		if len(diagnostic.Fixes) != 0 || len(diagnostic.Related) == 0 {
			t.Fatalf("type-switch-reassertion diagnostic[%d] = %#v", index, diagnostic)
		}
		wantWithheld := 0
		if index == 12 {
			wantWithheld = 1
		}
		if len(diagnostic.WithheldFixes) != wantWithheld {
			t.Fatalf(
				"type-switch-reassertion withheld diagnostic[%d] = %#v",
				index,
				diagnostic,
			)
		}
	}
	commentedFix := result.Files[0].Diagnostics[12].WithheldFixes[0]
	if commentedFix.Name != "bind-type-switch-value" ||
		commentedFix.Reason != rules.FixWithheldComments {
		t.Fatalf("type-switch-reassertion comment withheld fix = %#v", commentedFix)
	}
}

// guardLength is the length of the reported guard: the guard text itself
// when it is exactly the assertion, or name.(type) otherwise.
func guardLength(guard, name string) int {
	if strings.HasSuffix(guard, ".(type)") {
		return len(guard)
	}
	return len(name + ".(type)")
}
