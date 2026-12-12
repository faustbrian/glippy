package rulecatalog_test

import (
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

func TestTestifyErrorEqualityReportsErrorComparisons(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var ErrNotFound = errors.New("not found")

type parseError struct{}

func (*parseError) Error() string { return "parse" }

func load() error { return nil }

func TestErrors(t *testing.T) {
	err := load()
	assert.Equal(t, ErrNotFound, err)
	assert.NotEqual(t, ErrNotFound, err)
	require.Exactly(t, err, error(&parseError{}))
	assert.Equalf(t, ErrNotFound, err, "load")
	assert.NotEqualValues(t, ErrNotFound, err)
	(*assert.Assertions).Equal(assert.New(t), ErrNotFound, err)
	assert.Equal(t, nil, err)
	assert.NotEqual(t, err, nil)
	assert.New(t).Equal(err, nil)
	require.EqualValues(t, nil, err)
	assert.NotEqualf(t, error(nil), err, "load")
}
`
	diagnostics := runTestifyRules(t, "testify-error-equality", input)
	value := " compares two errors by value, which fails once the code wraps the error"
	isHelp := "use ErrorIs for a sentinel, ErrorAs for an error type, or EqualError when only the message matters"
	notIsHelp := "use NotErrorIs, which follows the wrap chain"
	nilMessage := " compares an error with nil"
	noErrorHelp := "use NoError, which reports the error itself when the assertion fails"
	errorHelp := "use Error, which states that an error was expected"
	want := []struct {
		key, call, message, help string
	}{
		{
			"testify-error-equality",
			"assert.Equal(t, ErrNotFound, err)",
			"Equal" + value,
			isHelp,
		},
		{
			"testify-error-equality",
			"assert.NotEqual(t, ErrNotFound, err)",
			"NotEqual" + value,
			notIsHelp,
		},
		{
			"testify-error-equality",
			"require.Exactly(t, err, error(&parseError{}))",
			"Exactly" + value,
			isHelp,
		},
		{
			"testify-error-equality",
			"assert.Equalf(t, ErrNotFound, err, \"load\")",
			"Equalf" + value,
			isHelp,
		},
		{
			"testify-error-equality",
			"assert.NotEqualValues(t, ErrNotFound, err)",
			"NotEqualValues" + value,
			notIsHelp,
		},
		{
			"testify-error-equality",
			"(*assert.Assertions).Equal(assert.New(t), ErrNotFound, err)",
			"Equal" + value,
			isHelp,
		},
		{
			"testify-error-nil",
			"assert.Equal(t, nil, err)",
			"Equal" + nilMessage,
			noErrorHelp,
		},
		{
			"testify-error-nil",
			"assert.NotEqual(t, err, nil)",
			"NotEqual" + nilMessage,
			errorHelp,
		},
		{
			"testify-error-nil",
			"assert.New(t).Equal(err, nil)",
			"Equal" + nilMessage,
			noErrorHelp,
		},
		{
			"testify-error-nil",
			"require.EqualValues(t, nil, err)",
			"EqualValues" + nilMessage,
			noErrorHelp,
		},
		{
			"testify-error-nil",
			"assert.NotEqualf(t, error(nil), err, \"load\")",
			"NotEqualf" + nilMessage,
			errorHelp,
		},
	}
	if len(diagnostics) != len(want) {
		t.Fatalf("diagnostics = %#v", diagnostics)
	}
	for index, diagnostic := range diagnostics {
		start := strings.Index(input, want[index].call)
		if diagnostic.MessageKey != want[index].key ||
			diagnostic.Range.Start != start ||
			diagnostic.Range.End != start + len(want[index].call) ||
			diagnostic.Message != want[index].message ||
			diagnostic.Help != want[index].help ||
			len(diagnostic.Fixes) != 0 {
			t.Fatalf("diagnostic[%d] = %#v, want start %d", index, diagnostic, start)
		}
	}
}

func TestTestifyErrorEqualityIgnoresOtherComparisons(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
)

var ErrNotFound = errors.New("not found")

func load() error { return nil }

func TestOther(t *testing.T) {
	err := load()
	assert.ErrorIs(t, err, ErrNotFound)
	assert.Equal(t, "not found", err.Error())
	var value any = err
	assert.Equal(t, value, ErrNotFound)
	assert.Equal(t, nil, value)
	assert.Contains(t, []error{err}, ErrNotFound)
	assert.Equal(t, 1, 2)
	var target *parseError
	assert.NotEqual(t, nil, target)
	assert.Equal(t, (*parseError)(nil), err)
	check(t, err)
	assert.Equal(t, &parseError{}, newParseError())
}

type parseError struct{}

func (*parseError) Error() string { return "parse" }

func newParseError() *parseError { return &parseError{} }

func check[E error](t *testing.T, e E) { assert.Equal(t, nil, e) }
`
	if diagnostics := runTestifyRules(t, "testify-error-equality", input);
		len(diagnostics) != 0 {
		t.Fatalf("diagnostics = %#v", diagnostics)
	}
}

func TestTestifyErrorEqualityRequiresTypes(t *testing.T) {
	t.Parallel()

	rule := rules.NewTestifyErrorEqualityRule().(rules.TypesRule)
	if _, err := rule.RunTypes(nil, nil); err == nil {
		t.Fatal("RunTypes(nil, nil) error = nil")
	}
}
