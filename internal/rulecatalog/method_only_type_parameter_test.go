package rulecatalog_test

import (
	"go/ast"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

const methodOnlyTypeParameterInput = `package sample

import (
	"fmt"
	"io"
)

type Named interface {
	Name() string
	Kind() int
}

func describe[T fmt.Stringer](value T) string {
	return value.String()
}

func both[N Named](first, second N) string {
	return first.Name() + second.Name()
}

func write[W io.Writer, S fmt.Stringer](writer W, value S) {
	writer.Write([]byte(value.String()))
}

func inline[T interface{ Close() error }](value T) error {
	return value.Close()
}

func passed[T fmt.Stringer](value T) string {
	return fmt.Sprint(value)
}

func returned[T fmt.Stringer](value T) T {
	_ = value.String()
	return value
}

func sliced[T fmt.Stringer](values []T) string {
	return values[0].String()
}

func variadic[T fmt.Stringer](values ...T) int {
	return len(values)
}

func declared[T fmt.Stringer](value T) string {
	var other T
	_ = other
	return value.String()
}

func union[T ~int | ~string](value T) T {
	return value
}

func anything[T any](value T) {}

func comparableKey[T comparable](value T) bool {
	return value == value
}

type mixed interface {
	~int
	String() string
}

func typed[T mixed](value T) string {
	return value.String()
}

func methodValue[T fmt.Stringer](value T) func() string {
	return value.String
}

func unused[T fmt.Stringer](value T) {}

func onlyInBody[T fmt.Stringer]() {
	var value T
	_ = value.String()
}

type Box[T fmt.Stringer] struct{ value T }

func (b Box[T]) Text() string {
	return b.value.String()
}

func ordered[T interface{ Less(T) bool }](first, second T) bool {
	return first.Less(second)
}

func selfOnly[T interface{ Clone() T }](value T) {
	value.Clone()
}

func assigned[T fmt.Stringer](value T) string {
	value = value
	return value.String()
}
`

func TestMethodOnlyTypeParameterReportsInterfaceSubstitutes(t *testing.T) {
	t.Parallel()

	result := runOnePedanticRule(t, "method-only-type-parameter", methodOnlyTypeParameterInput)
	assertRuleRanges(
		t,
		methodOnlyTypeParameterInput,
		result,
		"method-only-type-parameter",
		"method-only-type-parameter",
		[]string{"T", "N", "W", "S", "T"},
	)
	diagnostics := result.Files[0].Diagnostics
	if diagnostics[0].Message !=
		"type parameter T is only used to call methods of fmt.Stringer; use fmt.Stringer as the parameter type instead" ||
		diagnostics[1].Message !=
			"type parameter N is only used to call methods of Named; use Named as the parameter type instead" ||
		diagnostics[4].Message !=
			"type parameter T is only used to call methods of interface{Close() error}; use interface{Close() error} as the parameter type instead" {
		t.Fatalf("method-only-type-parameter diagnostics = %#v", diagnostics)
	}
}

func TestMethodOnlyTypeParameterRejectsUnexpectedInput(t *testing.T) {
	t.Parallel()

	rule := rules.NewMethodOnlyTypeParameterRule().(rules.TypesRule)
	if _, err := rule.RunTypes(nil, &ast.FuncDecl{}); err == nil {
		t.Fatal("method-only-type-parameter accepted a missing context")
	}
}
