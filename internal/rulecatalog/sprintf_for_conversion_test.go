package rulecatalog_test

import (
	"go/ast"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

func TestSprintfForConversionReportsPerfsprintConversions(t *testing.T) {
	t.Parallel()

	input := `package sample

import "fmt"

type Count = int

func run(
	i int,
	i8 int8,
	i16 int16,
	i32 int32,
	i64 int64,
	u uint,
	u8 byte,
	u16 uint16,
	u32 uint32,
	u64 uint64,
	b bool,
	data []byte,
	sum [4]byte,
	count Count,
) []string {
	return []string{
		fmt.Sprintf("%d", i),
		fmt.Sprintf("%v", i),
		fmt.Sprint(i),
		fmt.Sprintf("%[1]d", i),
		fmt.Sprintf("%d", i+1),
		fmt.Sprintf("%d", count),
		fmt.Sprintf("%d", i8),
		fmt.Sprintf("%v", i16),
		fmt.Sprintf("%d", i32+1),
		fmt.Sprintf("%d", i64),
		fmt.Sprintf("%d", u),
		fmt.Sprintf("%x", u8),
		fmt.Sprintf("%d", u16),
		fmt.Sprintf("%v", u32),
		fmt.Sprintf("%x", u64),
		fmt.Sprintf("%d", u64),
		fmt.Sprintf("%t", b),
		fmt.Sprint(b),
		fmt.Sprintf("%x", data),
		fmt.Sprintf("%x", sum),
		fmt.Sprintf("%x", [2]byte{1, 2}),
	}
}
`
	result := runOnePedanticRule(t, "sprintf-for-conversion", input)
	want := []struct {
		call string
		function string
		fix string
	}{
		{`fmt.Sprintf("%d", i)`, "strconv.Itoa", "strconv.Itoa(i)"},
		{`fmt.Sprintf("%v", i)`, "strconv.Itoa", "strconv.Itoa(i)"},
		{`fmt.Sprint(i)`, "strconv.Itoa", "strconv.Itoa(i)"},
		{`fmt.Sprintf("%[1]d", i)`, "strconv.Itoa", "strconv.Itoa(i)"},
		{`fmt.Sprintf("%d", i+1)`, "strconv.Itoa", "strconv.Itoa(i+1)"},
		{`fmt.Sprintf("%d", count)`, "strconv.Itoa", "strconv.Itoa(count)"},
		{`fmt.Sprintf("%d", i8)`, "strconv.Itoa", "strconv.Itoa(int(i8))"},
		{`fmt.Sprintf("%v", i16)`, "strconv.Itoa", "strconv.Itoa(int(i16))"},
		{`fmt.Sprintf("%d", i32+1)`, "strconv.Itoa", "strconv.Itoa(int(i32+1))"},
		{`fmt.Sprintf("%d", i64)`, "strconv.FormatInt", "strconv.FormatInt(i64, 10)"},
		{`fmt.Sprintf("%d", u)`, "strconv.FormatUint", "strconv.FormatUint(uint64(u), 10)"},
		{
			`fmt.Sprintf("%x", u8)`,
			"strconv.FormatUint",
			"strconv.FormatUint(uint64(u8), 16)",
		},
		{
			`fmt.Sprintf("%d", u16)`,
			"strconv.FormatUint",
			"strconv.FormatUint(uint64(u16), 10)",
		},
		{
			`fmt.Sprintf("%v", u32)`,
			"strconv.FormatUint",
			"strconv.FormatUint(uint64(u32), 10)",
		},
		{`fmt.Sprintf("%x", u64)`, "strconv.FormatUint", "strconv.FormatUint(u64, 16)"},
		{`fmt.Sprintf("%d", u64)`, "strconv.FormatUint", "strconv.FormatUint(u64, 10)"},
		{`fmt.Sprintf("%t", b)`, "strconv.FormatBool", "strconv.FormatBool(b)"},
		{`fmt.Sprint(b)`, "strconv.FormatBool", "strconv.FormatBool(b)"},
		{`fmt.Sprintf("%x", data)`, "hex.EncodeToString", "hex.EncodeToString(data)"},
		{`fmt.Sprintf("%x", sum)`, "hex.EncodeToString", "hex.EncodeToString(sum[:])"},
		{`fmt.Sprintf("%x", [2]byte{1, 2})`, "hex.EncodeToString", ""},
	}
	diagnostics := result.Files[0].Diagnostics
	if len(diagnostics) != len(want) {
		t.Fatalf("sprintf-for-conversion result = %#v", diagnostics)
	}
	for index, diagnostic := range diagnostics {
		start := strings.Index(input, want[index].call)
		if diagnostic.RuleID != "sprintf-for-conversion" ||
			diagnostic.MessageKey != "formatting-conversion" ||
			diagnostic.Message !=
				"formatting one value with fmt is slower than " +
					want[index].function ||
			diagnostic.Help != "call " + want[index].function + " instead" ||
			diagnostic.Range.Start != start ||
			diagnostic.Range.End != start + len(want[index].call) ||
			len(diagnostic.WithheldFixes) != 0 ||
			(len(diagnostic.Fixes) == 1) != (want[index].fix != "") {
			t.Fatalf("sprintf-for-conversion diagnostic[%d] = %#v", index, diagnostic)
		}
		if want[index].fix == "" {
			continue
		}
		fix := diagnostic.Fixes[0]
		packagePath := "strconv"
		if strings.HasPrefix(want[index].fix, "hex.") {
			packagePath = "encoding/hex"
		}
		if fix.Name != "call-conversion-function" ||
			fix.Safety != rules.FixSuggestion ||
			len(fix.Edits) != 1 ||
			fix.Edits[0].NewText != want[index].fix ||
			fix.Edits[0].Range != diagnostic.Range ||
			len(fix.RequiredImports) != 1 ||
			fix.RequiredImports[0] !=
				(rules.ImportRequirement{
					Path: packagePath,
					Name: want[index].function[:strings.Index(
						want[index].function,
						".",
					)],
				}) {
			t.Fatalf("sprintf-for-conversion fix[%d] = %#v", index, fix)
		}
	}
}

func TestSprintfForConversionIgnoresNearMisses(t *testing.T) {
	t.Parallel()

	input := `package sample

import "fmt"

type ID int

func (ID) String() string { return "id" }

type Flag bool

type Bytes []byte

type Byte uint8

func generic[T int](value T) string { return fmt.Sprintf("%d", value) }

func run(
	i int,
	id ID,
	flag Flag,
	f float64,
	text string,
	data []byte,
	bytes Bytes,
	elements []Byte,
	pointer uintptr,
	runes []rune,
	format string,
	err error,
) []string {
	return []string{
		fmt.Sprintf("%d", id),
		fmt.Sprintf("%t", flag),
		fmt.Sprintf("%d", f),
		fmt.Sprintf("%5d", i),
		fmt.Sprintf("%+d", i),
		fmt.Sprintf("%x", i),
		fmt.Sprintf("%X", data),
		fmt.Sprintf("%x", text),
		fmt.Sprintf("%v", data),
		fmt.Sprintf("%d", data),
		fmt.Sprintf("%x", bytes),
		fmt.Sprintf("%x", elements),
		fmt.Sprintf("%d", pointer),
		fmt.Sprintf("%x", runes),
		fmt.Sprintf("%s", i),
		fmt.Sprintf("%s", data),
		fmt.Sprintf("%#x", data),
		fmt.Sprintf("%#x", pointer),
		fmt.Sprintf("%d", err),
		fmt.Sprint(err),
		fmt.Sprintf("%d %d", i, i),
		fmt.Sprintf("%[2]d", i),
		fmt.Sprintf(format, i),
		fmt.Sprintf("%d", i, i),
		fmt.Sprint(i, i),
		fmt.Sprint(text),
		fmt.Sprintln(i),
		fmt.Sprintf("%d"),
		fmt.Sprintf("%d", []any{i}...),
		generic(i),
	}
}
`
	result := runOnePedanticRule(t, "sprintf-for-conversion", input)
	if diagnostics := result.Files[0].Diagnostics; len(diagnostics) != 0 {
		t.Fatalf("sprintf-for-conversion near misses = %#v", diagnostics)
	}
}

func TestSprintfForConversionFixesCompile(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"fmt"
	str "strings"
)

func run(i int, i8 int8, u uint, b bool, data []byte, sum [4]byte) []string {
	return []string{
		str.ToUpper(fmt.Sprintf("%d", i)),
		fmt.Sprintf("%d", i8),
		fmt.Sprintf("%x", u),
		fmt.Sprint(b),
		fmt.Sprintf("%x", data),
		fmt.Sprintf("%x", sum),
	}
}
`
	applied := applyAllSuggestedFixes(t, runOnePedanticRule(t, "sprintf-for-conversion", input))
	want := `package sample

import (
	str "strings"
	"encoding/hex"
	"strconv"
)

func run(i int, i8 int8, u uint, b bool, data []byte, sum [4]byte) []string {
	return []string{
		str.ToUpper(strconv.Itoa(i)),
		strconv.Itoa(int(i8)),
		strconv.FormatUint(uint64(u), 16),
		strconv.FormatBool(b),
		hex.EncodeToString(data),
		hex.EncodeToString(sum[:]),
	}
}
`
	if applied != want {
		t.Fatalf("sprintf-for-conversion fixed source = %q", applied)
	}
	second := runOnePedanticRule(t, "sprintf-for-conversion", applied)
	if len(second.Files[0].Diagnostics) != 0 {
		t.Fatalf("fixed sprintf-for-conversion result = %#v", second)
	}
}

func TestSprintfForConversionUsesImportedNamesAndWithholdsUnsafeFixes(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"fmt"
	conv "strconv"
)

func shadowed(i int) string {
	hex := "x"
	_ = hex
	return fmt.Sprintf("%x", []byte(hex))
}

func run(i int) []string {
	return []string{
		fmt.Sprintf("%d", i),
		fmt.Sprintf( /* verb */ "%d", i),
		fmt.Sprintf("%d", i /* value */),
		conv.Quote(""),
	}
}
`
	result := runOnePedanticRule(t, "sprintf-for-conversion", input)
	diagnostics := result.Files[0].Diagnostics
	if len(diagnostics) != 4 {
		t.Fatalf("sprintf-for-conversion result = %#v", diagnostics)
	}
	if len(diagnostics[0].Fixes) != 0 || len(diagnostics[0].WithheldFixes) != 0 {
		t.Fatalf("shadowed hex diagnostic = %#v", diagnostics[0])
	}
	if len(diagnostics[1].Fixes) != 1 ||
		diagnostics[1].Fixes[0].Edits[0].NewText != "conv.Itoa(i)" ||
		diagnostics[1].Fixes[0].RequiredImports[0] !=
			(rules.ImportRequirement{Path: "strconv", Name: "conv"}) {
		t.Fatalf("aliased strconv diagnostic = %#v", diagnostics[1])
	}
	for _, diagnostic := range diagnostics[2:] {
		if len(diagnostic.Fixes) != 0 ||
			len(diagnostic.WithheldFixes) != 1 ||
			diagnostic.WithheldFixes[0].Name != "call-conversion-function" ||
			diagnostic.WithheldFixes[0].Reason != rules.FixWithheldComments ||
			diagnostic.WithheldFixes[0].Message !=
				"replacing this formatting call would remove comments" {
			t.Fatalf("comment diagnostic = %#v", diagnostic)
		}
	}
}

func TestSprintfForConversionRejectsInvalidInput(t *testing.T) {
	t.Parallel()

	rule := rules.NewSprintfForConversionRule().(rules.TypesRule)
	if findings, err := rule.RunTypes(nil, nil); err == nil || findings != nil {
		t.Fatalf("RunTypes(nil, nil) = %#v, %v", findings, err)
	}
	if findings, err := rule.RunTypes(nil, &ast.CallExpr{}); err == nil || findings != nil {
		t.Fatalf("RunTypes(nil, call) = %#v, %v", findings, err)
	}
}
