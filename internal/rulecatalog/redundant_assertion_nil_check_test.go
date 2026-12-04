package rulecatalog_test

import (
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

func TestRedundantAssertionNilCheckReportsStaticcheckPositivesWithSafeFixes(t *testing.T) {
	t.Parallel()

	// Adapted from Staticcheck's S1020 testdata, plus the = form.
	input := `package sample

import "fmt"

func fn(i interface{}) {
	if _, ok := i.(string); ok && i != nil {
		fmt.Println("and")
	}
	if _, ok := i.(string); i != nil && ok {
	}
	var ok bool
	if _, ok = i.(string); ok && i != nil {
	}
	if i != nil {
		if _, ok := i.(string); ok {
			fmt.Println("nested")

			if true {
				fmt.Println("deeper")
			}
		}
	}
	if i != nil {
		if _, ok := i.(string); ok {
		} else {
		}
	}
	if _, ok := (i).(string); (ok) && (i != nil) {
	}
	if i != nil {
		if _, ok := i.(string); ok {
		}
	} else {
	}
	fmt.Println(ok)
}
`
	want := `package sample

import "fmt"

func fn(i interface{}) {
	if _, ok := i.(string); ok {
		fmt.Println("and")
	}
	if _, ok := i.(string); ok {
	}
	var ok bool
	if _, ok = i.(string); ok {
	}
	if _, ok := i.(string); ok {
		fmt.Println("nested")

		if true {
			fmt.Println("deeper")
		}
	}
	if _, ok := i.(string); ok {
	} else {
	}
	if _, ok := (i).(string); ok {
	}
	if _, ok := i.(string); ok {
	}
	fmt.Println(ok)
}
`
	result := runOnePedanticRule(t, "redundant-assertion-nil-check", input)
	ranges := []string{
		"i != nil",
		"i != nil",
		"i != nil",
		"i != nil",
		"i != nil",
		"(i != nil)",
		"i != nil",
	}
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != len(ranges) {
		t.Fatalf("redundant-assertion-nil-check result = %#v", result)
	}
	searchFrom := 0
	for index, diagnostic := range result.Files[0].Diagnostics {
		start := strings.Index(input[searchFrom:], ranges[index]) + searchFrom
		searchFrom = start + len(ranges[index])
		if diagnostic.RuleID != "redundant-assertion-nil-check" ||
			diagnostic.MessageKey != "redundant-assertion-nil-check" ||
			diagnostic.Message != "when ok is true, i can't be nil" ||
			diagnostic.Help != "rely on ok and drop the nil check" ||
			diagnostic.Range.Start != start ||
			diagnostic.Range.End != searchFrom ||
			len(diagnostic.Fixes) != 1 ||
			diagnostic.Fixes[0].Name != "remove-assertion-nil-check" ||
			diagnostic.Fixes[0].Safety != rules.FixSafe ||
			len(diagnostic.Fixes[0].Edits) != 1 ||
			len(diagnostic.WithheldFixes) != 0 {
			t.Fatalf(
				"redundant-assertion-nil-check diagnostic[%d] = %#v",
				index,
				diagnostic,
			)
		}
	}
	fixed := applyRuleFixes(t, input, result, "redundant-assertion-nil-check")
	if fixed != want {
		t.Fatalf("redundant-assertion-nil-check fixed source =\n%s", fixed)
	}
	// The fixed source type-checks and leaves nothing to report.
	again := runOnePedanticRule(t, "redundant-assertion-nil-check", fixed)
	if len(again.Files) != 1 || len(again.Files[0].Diagnostics) != 0 {
		t.Fatalf("redundant-assertion-nil-check fixed result = %#v", again)
	}
}

func TestRedundantAssertionNilCheckIgnoresStaticcheckNegatives(t *testing.T) {
	t.Parallel()

	input := `package sample

type holder struct{ value any }

func fn(i interface{}, x interface{}, h holder) {
	if _, ok := i.(string); i != nil || ok {
	}
	if _, ok := i.(string); i != nil && !ok {
	}
	if _, ok := i.(string); i == nil && ok {
	}
	if _, ok := i.(string); ok && nil != i {
	}
	if _, ok := i.(string); ok && x != nil {
	}
	if v, ok := i.(string); ok && i != nil {
		_ = v
	}
	if _, ok := h.value.(string); ok && h.value != nil {
	}
	if j := 1; i != nil && j > 0 {
	}
	if _, _ = i.(string); i != nil {
	}
	if i != nil {
		if _, ok := i.(string); ok {
		} else {
			println()
		}
	}
	if i != nil {
		if _, ok := i.(string); ok {
		}
		println(i)
	}
	if i == nil {
		if _, ok := i.(string); ok {
		}
	}
	if i != nil {
		if _, ok := i.(string); !ok {
		}
	}
	if x != nil {
		if _, ok := i.(string); ok {
		}
	}
	if i != nil {
		if _, ok := x.(string); ok {
		}
	}
	if i != nil {
		if _, ok := i.(string); ok {
		}
	} else {
		println()
	}
	if i != nil {
		println()
	}
	if i != nil {
		if true {
		}
	}
	{
		nil := 0
		if _, ok := i.(string); ok && i != nil {
		}
		_ = nil
	}
}
`
	result := runOnePedanticRule(t, "redundant-assertion-nil-check", input)
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 0 {
		t.Fatalf("redundant-assertion-nil-check negative result = %#v", result)
	}
}

func TestRedundantAssertionNilCheckWithholdsUnsafeFixes(t *testing.T) {
	t.Parallel()

	input := `package sample

import "fmt"

func fn(i interface{}) {
	if _, ok := i.(string); ok && /* checked */ i != nil {
	}
	if i != nil {
		// only strings
		if _, ok := i.(string); ok {
		}
	}
	ok := true
	if i != nil {
		if _, ok = i.(string); ok {
		}
	}
	fmt.Println(ok)
	if i != nil {
		if _, ok := i.(string); ok {
			fmt.Println(` +
		"`" +
		`raw
text` +
		"`" +
		`)
		}
	}
	if i != nil {
		if _, ok := i.(string); ok {
			/*
block */
		}
	}
	if i != nil { if _, ok := i.(string); ok {} }
	if i != nil {
	if _, ok := i.(string); ok {
	}
	}
}
`
	result := runOnePedanticRule(t, "redundant-assertion-nil-check", input)
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 7 {
		t.Fatalf("redundant-assertion-nil-check withheld result = %#v", result)
	}
	for index, diagnostic := range result.Files[0].Diagnostics {
		if len(diagnostic.Fixes) != 0 {
			t.Fatalf(
				"redundant-assertion-nil-check diagnostic[%d] = %#v",
				index,
				diagnostic,
			)
		}
		switch index {
		case 0, 1:
			if len(diagnostic.WithheldFixes) != 1 ||
				diagnostic.WithheldFixes[0].Name != "remove-assertion-nil-check" ||
				diagnostic.WithheldFixes[0].Reason != rules.FixWithheldComments {
				t.Fatalf(
					"redundant-assertion-nil-check comment diagnostic[%d] = %#v",
					index,
					diagnostic,
				)
			}
		case 2:
			if len(diagnostic.WithheldFixes) != 0 ||
				len(diagnostic.Notes) != 1 ||
				!strings.Contains(diagnostic.Notes[0], "would assign ok") {
				t.Fatalf(
					"redundant-assertion-nil-check assign diagnostic = %#v",
					diagnostic,
				)
			}
		default:
			if len(diagnostic.WithheldFixes) != 0 ||
				len(diagnostic.Notes) != 1 ||
				!strings.Contains(
					diagnostic.Notes[0],
					"cannot move out one level",
				) {
				t.Fatalf(
					"redundant-assertion-nil-check dedent diagnostic[%d] = %#v",
					index,
					diagnostic,
				)
			}
		}
	}
}
