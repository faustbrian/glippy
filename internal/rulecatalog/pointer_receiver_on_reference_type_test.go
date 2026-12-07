package rulecatalog_test

import (
	"go/ast"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

const pointerReceiverOnReferenceTypeInput = `package sample

import "encoding/json"

type Set map[string]bool

func (s *Set) Has(key string) bool {
	return (*s)[key]
}

type Handler func(string)

func (h *Handler) Call(value string) {
	(*h)(value)
}

type Queue chan int

func (q *Queue) Push(value int) {
	*q <- value
}

type Generic[K comparable] map[K]int

func (g *Generic[K]) Get(key K) int {
	return (*g)[key]
}

func (s Set) Add(key string) {
	s[key] = true
}

func (s *Set) UnmarshalJSON(data []byte) error {
	var keys []string
	if err := json.Unmarshal(data, &keys); err != nil {
		return err
	}
	*s = make(Set, len(keys))
	for _, key := range keys {
		(*s)[key] = true
	}
	return nil
}

func (s *Set) Reset() {
	*s = nil
}

func helper() {}

type Counter struct{ value int }

func (c *Counter) Add() { c.value++ }

type List []int

func (l *List) Append(value int) { *l = append(*l, value) }

func (l *List) Len() int { return len(*l) }
`

func TestPointerReceiverOnReferenceTypeReportsMapFuncAndChanReceivers(t *testing.T) {
	t.Parallel()

	result := runOnePedanticRule(
		t,
		"pointer-receiver-on-reference-type",
		pointerReceiverOnReferenceTypeInput,
	)
	assertRuleRanges(
		t,
		pointerReceiverOnReferenceTypeInput,
		result,
		"pointer-receiver-on-reference-type",
		"pointer-receiver-on-reference-type",
		[]string{"*Set", "*Handler", "*Queue", "*Generic[K]"},
	)
	diagnostics := result.Files[0].Diagnostics
	if diagnostics[0].Message != "method Has has a pointer receiver on Set, a map type" ||
		diagnostics[1].Message !=
			"method Call has a pointer receiver on Handler, a function type" ||
		diagnostics[2].Message !=
			"method Push has a pointer receiver on Queue, a channel type" {
		t.Fatalf("pointer-receiver-on-reference-type diagnostics = %#v", diagnostics)
	}
}

func TestPointerReceiverOnReferenceTypeRejectsUnexpectedInput(t *testing.T) {
	t.Parallel()

	rule := rules.NewPointerReceiverOnReferenceTypeRule().(rules.TypesRule)
	if _, err := rule.RunTypes(nil, &ast.FuncDecl{}); err == nil {
		t.Fatal("pointer-receiver-on-reference-type accepted a missing context")
	}
}
