package rulecatalog_test

import (
	"go/ast"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

const handQuotedStringVerbInput = `package sample

import (
	"fmt"
	"io"
	"log"
	"testing"
)

type label string

type formatted string

func (formatted) Format(fmt.State, rune) {}

type named struct{}

func (named) String() string { return "named" }

func printf(format string, args ...any) {}

func cases(name string, data []byte, tag label, w io.Writer, t *testing.T, tb testing.TB, logger *log.Logger, count int, custom formatted, stringer named, format string) {
	_ = fmt.Errorf("open \"%s\"", name)
	log.Printf("'%s'\n", name)
	_ = fmt.Errorf(` +
	"`key \"%s\" missing`" +
	`, name)
	t.Logf("\"%s\"\n", data)
	t.Errorf("got \"%s\"", tag)
	tb.Fatalf("got '%s'", name)
	logger.Printf("'%s'", name)
	log.Fatalf("%d \"%s\"", count, name)
	_ = fmt.Sprintf("open \"%s\"", name)
	fmt.Printf("'%s'\n", name)
	fmt.Fprintf(w, "\"%s\"\n", data)
	_ = fmt.Errorf("\"%s'", name)
	_ = fmt.Errorf("\"%v\"", name)
	_ = fmt.Errorf("\"%5s\"", name)
	_ = fmt.Errorf("\"%[1]s\"", name)
	_ = fmt.Errorf("\"%s\"", custom)
	_ = fmt.Errorf("\"%s\"", stringer)
	_ = fmt.Errorf("%s", name)
	_ = fmt.Errorf("%q", name)
	_ = fmt.Errorf(format, name)
	_ = fmt.Errorf("\"%s\"")
	_ = fmt.Errorf("\"%s\"", []any{name}...)
	log.Print("\"%s\"", name)
	_ = fmt.Errorf("%!")
	printf("\"%s\"", name)
	t.Errorf("want \\\"%s\\\"", name)
	t.Errorf("want \\\"%s\"", name)
	(func(string, ...any) {})("\"%s\"", name)
}
`

func TestHandQuotedStringVerbReportsQuotedPercentS(t *testing.T) {
	t.Parallel()

	result := runOnePedanticRule(t, "hand-quoted-string-verb", handQuotedStringVerbInput)
	assertRuleRanges(
		t,
		handQuotedStringVerbInput,
		result,
		"hand-quoted-string-verb",
		"hand-quoted-string-verb",
		[]string{
			`"open \"%s\""`,
			`"'%s'\n"`,
			"`key \"%s\" missing`",
			`"\"%s\"\n"`,
			`"got \"%s\""`,
			`"got '%s'"`,
			`"'%s'"`,
			`"%d \"%s\""`,
		},
	)
	for _, diagnostic := range result.Files[0].Diagnostics {
		if diagnostic.Message !=
			"the format quotes %s by hand; %q quotes the value and escapes quotes and control characters inside it" ||
			len(diagnostic.Fixes) != 0 ||
			len(diagnostic.Related) != 1 ||
			diagnostic.Related[0].Label != "value quoted by hand" {
			t.Fatalf("hand-quoted-string-verb diagnostic = %#v", diagnostic)
		}
	}
}

func TestHandQuotedStringVerbRejectsUnexpectedInput(t *testing.T) {
	t.Parallel()

	rule := rules.NewHandQuotedStringVerbRule().(rules.TypesRule)
	if _, err := rule.RunTypes(nil, &ast.CallExpr{}); err == nil {
		t.Fatal("hand-quoted-string-verb accepted a missing context")
	}
}
