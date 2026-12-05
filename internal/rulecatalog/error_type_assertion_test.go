package rulecatalog_test

import (
	"go/ast"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

// errorTypeAssertionInput holds the shapes of go-errorlint's type assertion
// check and near misses written for this rule.
const errorTypeAssertionInput = `package sample

import "fmt"

type NotFoundError struct{ ID string }

func (*NotFoundError) Error() string { return "not found" }

type ValueError struct{}

func (ValueError) Error() string { return "value" }

type temporary interface {
	error
	Temporary() bool
}

type timeout interface{ Timeout() bool }

type wrapper struct{ err error }

func (w wrapper) Error() string { return w.err.Error() }

func (w wrapper) Is(target error) bool {
	_, ok := target.(*NotFoundError)
	return ok
}

func (w wrapper) As(target any) bool {
	if pointer, ok := target.(**NotFoundError); ok {
		found, ok := w.err.(*NotFoundError)
		*pointer = found
		return ok
	}
	return false
}

var classify = func(err error) bool {
	_, ok := err.(ValueError)
	return ok
}

func positives(err error) string {
	if notFound, ok := err.(*NotFoundError); ok {
		return notFound.ID
	}
	_ = err.(temporary)
	switch err.(type) {
	case nil:
	case *NotFoundError:
	case timeout, fmt.Stringer:
	}
	switch typed := err.(type) {
	case ValueError, temporary:
		_ = typed
	}
	return ""
}

func nearMisses(err error, value any, found *NotFoundError) {
	_, _ = err.(error)
	switch err.(type) {
	case error:
	}
	_, _ = err.(timeout)
	_, _ = err.(interface{ Unwrap() error })
	_, _ = value.(*NotFoundError)
	_, _ = value.(error)
	var asError error = found
	_ = asError
	switch value.(type) {
	case *NotFoundError:
	}
}
`

func TestErrorTypeAssertionReportsAssertionsThatMissWrapping(t *testing.T) {
	t.Parallel()

	result := runOnePedanticRule(t, "error-type-assertion", errorTypeAssertionInput)
	want := []struct {
		key, text string
	}{
		{"error-type-assertion", "err.(ValueError)"},
		{"error-type-assertion", "err.(*NotFoundError)"},
		{"error-type-assertion", "err.(temporary)"},
		{"error-type-switch-case", "*NotFoundError"},
		{"error-type-switch-case", "ValueError"},
		{"error-type-switch-case", "temporary"},
	}
	diagnostics := result.Files[0].Diagnostics
	if len(diagnostics) != len(want) {
		t.Fatalf("error-type-assertion diagnostics = %#v", diagnostics)
	}
	for index, diagnostic := range diagnostics {
		reported := errorTypeAssertionInput[diagnostic.Range.Start:diagnostic.Range.End]
		if diagnostic.RuleID != "error-type-assertion" ||
			diagnostic.MessageKey != want[index].key ||
			reported != want[index].text ||
			len(diagnostic.Fixes) != 0 {
			t.Fatalf(
				"diagnostic[%d] = %s %q, want %s %q",
				index,
				diagnostic.MessageKey,
				reported,
				want[index].key,
				want[index].text,
			)
		}
	}
	if diagnostics[0].Message != "type assertion on an error misses wrapped errors" ||
		diagnostics[3].Message != "type switch case on an error misses wrapped errors" {
		t.Fatalf("messages = %q, %q", diagnostics[0].Message, diagnostics[3].Message)
	}
}

func TestErrorTypeAssertionRejectsUnexpectedInput(t *testing.T) {
	t.Parallel()

	rule := rules.NewErrorTypeAssertionRule().(rules.TypesRule)
	if _, err := rule.RunTypes(nil, &ast.File{}); err == nil {
		t.Fatal("error-type-assertion accepted a missing context")
	}
}
