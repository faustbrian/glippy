package rulecatalog_test

import (
	"reflect"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

func TestRedundantTypeDeclarationReportsZeroValueInitializers(t *testing.T) {
	t.Parallel()

	input := `package sample

import "time"

type Mode int

var count int = 0

var ratio float64 = 0.0

var phase complex128 = 0i

var name string = ""

var raw string = ` +
		"``" +
		`

var letter rune = '\x00'

var ready bool = false

var mode Mode = 0

var delay time.Duration = 0

var items []int = nil

var failure error = nil

var anything any = nil

var parenthesized int = (0)

func run() {
	var local int = 0
	var commented int /* starts empty */ = 0
	_, _ = local, commented
}
`
	result := runOnePedanticRule(t, "redundant-type-declaration", input)
	want := []string{
		"0",
		"0.0",
		"0i",
		`""`,
		"``",
		`'\x00'`,
		"false",
		"0",
		"0",
		"nil",
		"nil",
		"nil",
		"(0)",
		"0",
		"0",
	}
	names := []string{
		"count",
		"ratio",
		"phase",
		"name",
		"raw",
		"letter",
		"ready",
		"mode",
		"delay",
		"items",
		"failure",
		"anything",
		"parenthesized",
		"local",
		"commented",
	}
	assertRuleRanges(
		t,
		input,
		result,
		"redundant-type-declaration",
		"zero-value-initializer",
		want,
	)
	for index, diagnostic := range result.Files[0].Diagnostics {
		if diagnostic.Message !=
			"should drop = " +
				want[index] +
				" from declaration of var " +
				names[index] +
				"; it is the zero value" ||
			diagnostic.Help != "omit the initializer and keep the explicit type" {
			t.Fatalf("zero-value diagnostic[%d] = %#v", index, diagnostic)
		}
		if names[index] == "commented" {
			if len(diagnostic.Fixes) != 0 ||
				!reflect.DeepEqual(
					diagnostic.WithheldFixes,
					[]rules.WithheldFix{
						{
							Name: "remove-zero-value-initializer",
							Reason: rules.FixWithheldComments,
							Message: "removing this initializer would remove comments",
						},
					},
				) {
				t.Fatalf("commented zero-value diagnostic = %#v", diagnostic)
			}
			continue
		}
		if len(diagnostic.Fixes) != 1 ||
			diagnostic.Fixes[0].Name != "remove-zero-value-initializer" ||
			diagnostic.Fixes[0].Safety != rules.FixSafe ||
			len(diagnostic.Fixes[0].Edits) != 1 ||
			diagnostic.Fixes[0].Edits[0].NewText != "" ||
			input[diagnostic.
				Fixes[0].
				Edits[0].
				Range.
				Start:diagnostic.Fixes[0].Edits[0].Range.End] !=
				" = " + want[index] {
			t.Fatalf("zero-value fix[%d] = %#v", index, diagnostic.Fixes)
		}
	}
}

func TestRedundantTypeDeclarationKeepsNonZeroAndUntypedInitializers(t *testing.T) {
	t.Parallel()

	input := `package sample

const zero = 0

var inferred = 0

var one int = 1

var named int = zero

var converted int64 = int64(0)

var negative int = -0

var truth bool = true

var label string = "x"

var boxed any = 0

var flag any = false

var _ int = 0

var first, second int = 0, 0

func generic[T int | float64]() T {
	var value T = 0
	return value
}

func run() {
	_, _, _, _, _, _, _, _, _, _, _, _ = inferred, one, named, converted, negative, truth, label, boxed, flag, first, second, generic[int]()
}
`
	result := runOnePedanticRule(t, "redundant-type-declaration", input)
	for _, diagnostic := range result.Files[0].Diagnostics {
		if diagnostic.MessageKey == "zero-value-initializer" {
			t.Fatalf("zero-value negative diagnostic = %#v", diagnostic)
		}
	}
}
