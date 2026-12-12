package rulecatalog_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

const fakeTestifyAssert = `package assert

type TestingT interface{ Errorf(string, ...any) }

func Equal(t TestingT, expected, actual any, _ ...any) bool { return true }
func Equalf(t TestingT, expected, actual any, _ string, _ ...any) bool { return true }
func NotEqual(t TestingT, expected, actual any, _ ...any) bool { return true }
func Same(t TestingT, expected, actual any, _ ...any) bool { return true }
func InDelta(t TestingT, expected, actual any, _ float64, _ ...any) bool { return true }
func JSONEq(t TestingT, expected, actual string, _ ...any) bool { return true }
func Contains(t TestingT, s, contains any, _ ...any) bool { return true }
func ErrorIs(t TestingT, err, target error, _ ...any) bool { return true }

type Assertions struct{ t TestingT }

func New(t TestingT) *Assertions { return &Assertions{t} }

func (a *Assertions) Equal(expected, actual any, _ ...any) bool { return true }
func (a *Assertions) NotEqual(expected, actual any, _ ...any) bool { return true }
`

const fakeTestifyRequire = `package require

type TestingT interface {
	Errorf(string, ...any)
	FailNow()
}

func EqualValues(t TestingT, expected, actual any, _ ...any) {}
func Exactly(t TestingT, expected, actual any, _ ...any) {}
`

func TestTestifyExpectedActualReportsSwappedArguments(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type point struct{ X, Y int }

type Celsius float64

const limit = 10

func compute() int { return 1 }

func TestSwapped(t *testing.T) {
	got := compute()
	assert.Equal(t, got, 3)
	assert.Equalf(t, got, limit, "limit")
	require.EqualValues(t, got, Celsius(2))
	origin := &point{}
	assert.Same(t, origin, &point{X: 1})
	assert.InDelta(t, float64(got), 2.5, 0.1)
	assert.JSONEq(t, string(rune(got)), "{}")
	is := assert.New(t)
	is.NotEqual(got, nil)
	assert.Equal(t, []point{{X: got}}, []point{{X: 1, Y: 2}})
	(*assert.Assertions).Equal(is, got, "x")
}
`
	diagnostics := runTestifyRules(t, "testify-expected-actual", input)
	want := []struct {
		name, actual string
	}{
		{"Equal", "3)"},
		{"Equalf", "limit, \"limit\""},
		{"EqualValues", "Celsius(2)"},
		{"Same", "&point{X: 1}"},
		{"InDelta", "2.5"},
		{"JSONEq", "\"{}\""},
		{"NotEqual", "nil)"},
		{"Equal", "[]point{{X: 1, Y: 2}}"},
		{"Equal", "\"x\")"},
	}
	if len(diagnostics) != len(want) {
		t.Fatalf("diagnostics = %#v", diagnostics)
	}
	searchFrom := strings.Index(input, "got := compute()")
	for index, diagnostic := range diagnostics {
		start := searchFrom + strings.Index(input[searchFrom:], want[index].actual)
		searchFrom = start + 1
		if diagnostic.MessageKey != "testify-expected-actual" ||
			diagnostic.Range.Start != start ||
			diagnostic.Message !=
				want[index].name +
					" takes the expected value first, but the constant is passed as the actual value, so a failure labels the two values the wrong way round" ||
			diagnostic.Help !=
				"swap the arguments so the expected value comes before the actual one" ||
			len(diagnostic.Fixes) != 0 {
			t.Fatalf("diagnostic[%d] = %#v, want start %d", index, diagnostic, start)
		}
	}
}

func TestTestifyExpectedActualIgnoresCorrectOrder(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func compute() int { return 1 }

func TestOrdered(t *testing.T) {
	got, want := compute(), compute()
	assert.Equal(t, 3, got)
	assert.Equal(t, want, got)
	assert.Equal(t, 1, 2)
	assert.Equal(t, []int{1}, []int{got})
	assert.Equal(t, &got, &got)
	assert.Contains(t, []int{got}, 1)
	assert.Equal(t, int64(got), int64(1)+int64(got))
	_ = fmtLike(got, 3)
}

func fmtLike(_, _ int) int { return 0 }
`
	if diagnostics := runTestifyRules(t, "testify-expected-actual", input);
		len(diagnostics) != 0 {
		t.Fatalf("diagnostics = %#v", diagnostics)
	}
}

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

func TestTestifyArgumentRulesRequireTypes(t *testing.T) {
	t.Parallel()

	for _, rule := range
		[]rules.Rule{
			rules.NewTestifyExpectedActualRule(),
			rules.NewTestifyErrorEqualityRule(),
		} {
		if _, err := rule.(rules.TypesRule).RunTypes(nil, nil); err == nil {
			t.Fatalf("%s RunTypes(nil, nil) error = nil", rule.Metadata().ID)
		}
	}
}

func runTestifyRules(t *testing.T, ruleID, input string) []rules.Diagnostic {
	t.Helper()
	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/sample\n\ngo 1.25.0\n\nrequire github.com/stretchr/testify v1.0.0\n\nreplace github.com/stretchr/testify => ./testify\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "testify", "go.mod"),
		"module github.com/stretchr/testify\n\ngo 1.25.0\n",
	)
	writeFixture(t, filepath.Join(root, "testify", "assert", "assert.go"), fakeTestifyAssert)
	writeFixture(t, filepath.Join(root, "testify", "require", "require.go"), fakeTestifyRequire)
	writeFixture(t, filepath.Join(root, "sample_test.go"), input)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	result, err := runFixturePackages(
		context.Background(),
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{ruleID: rules.SeverityWarn},
			SourceGoVersion: "go1.25",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			ModuleMode: analysis.ModuleReadonly,
			Tests: true,
		},
	)
	if err != nil || len(result.LoadDiagnostics) != 0 {
		t.Fatalf("fixture = %#v, %v", result, err)
	}
	for _, file := range result.Files {
		if strings.HasSuffix(file.Path, "sample_test.go") {
			return file.Diagnostics
		}
	}
	return nil
}
