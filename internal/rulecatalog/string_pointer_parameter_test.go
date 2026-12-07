package rulecatalog_test

import (
	"go/ast"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

const stringPointerParameterInput = `package sample

import "strings"

type Name string

func greet(name *string) string {
	if name == nil {
		return "hello"
	}
	prefix := "hello "
	prefix = prefix + ""
	return strings.TrimSpace(prefix + *name)
}

func pair(first, second *string, count int) int {
	return len(*first) + len(*second) + count
}

type Client struct{}

func (Client) Find(id *string) {}

type Getter interface {
	Get(key *string) bool
}

type Lookup struct{}

func (*Lookup) Get(key *string) bool {
	return key != nil
}

func fill(out *string) {
	*out = "filled"
}

func extend(out *string) {
	*out += "!"
}

func named(name *Name) {}

func value(name string) {}

func blank(_ *string) {}

func indirect(names map[string]*string) {
	*names["a"] = "b"
}

func double(name **string) {}

func slice(names *[]string) {}

var literal = func(name *string) {}
`

func TestStringPointerParameterReportsReadOnlyStringPointers(t *testing.T) {
	t.Parallel()

	result := runOnePedanticRule(t, "string-pointer-parameter", stringPointerParameterInput)
	assertRuleRanges(
		t,
		stringPointerParameterInput,
		result,
		"string-pointer-parameter",
		"string-pointer-parameter",
		[]string{"name", "first", "second", "id"},
	)
	if message := result.Files[0].Diagnostics[1].Message;
		message != "parameter first is a *string; pass the string by value" {
		t.Fatalf("string-pointer-parameter message = %q", message)
	}
}

func TestStringPointerParameterRejectsUnexpectedInput(t *testing.T) {
	t.Parallel()

	rule := rules.NewStringPointerParameterRule().(rules.TypesRule)
	if _, err := rule.RunTypes(nil, &ast.FuncDecl{}); err == nil {
		t.Fatal("string-pointer-parameter accepted a missing context")
	}
}
