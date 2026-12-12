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
	require.Exactly(t, err, &parseError{})
	assert.Equal(t, nil, err)
	assert.NotEqual(t, err, nil)
	assert.New(t).Equal(err, nil)
}
`
	diagnostics := runTestifyRules(t, "testify-error-equality", input)
	want := []struct {
		key, call, message, help string
	}{
		{
			"testify-error-equality",
			"assert.Equal(t, ErrNotFound, err)",
			"Equal compares two errors by value, which fails once the code wraps the error",
			"use ErrorIs, which follows the wrap chain, or EqualError when only the message matters",
		},
		{
			"testify-error-equality",
			"assert.NotEqual(t, ErrNotFound, err)",
			"NotEqual compares two errors by value, which fails once the code wraps the error",
			"use NotErrorIs, which follows the wrap chain",
		},
		{
			"testify-error-equality",
			"require.Exactly(t, err, &parseError{})",
			"Exactly compares two errors by value, which fails once the code wraps the error",
			"use ErrorIs, which follows the wrap chain, or EqualError when only the message matters",
		},
		{
			"testify-error-nil",
			"assert.Equal(t, nil, err)",
			"Equal compares an error with nil",
			"use NoError, which reports the error itself when the assertion fails",
		},
		{
			"testify-error-nil",
			"assert.NotEqual(t, err, nil)",
			"NotEqual compares an error with nil",
			"use Error, which reports the error itself when the assertion fails",
		},
		{
			"testify-error-nil",
			"assert.New(t).Equal(err, nil)",
			"Equal compares an error with nil",
			"use NoError, which reports the error itself when the assertion fails",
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
}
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
