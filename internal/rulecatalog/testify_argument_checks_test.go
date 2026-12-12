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
func NotEqualf(t TestingT, expected, actual any, _ string, _ ...any) bool { return true }
func NotEqualValues(t TestingT, expected, actual any, _ ...any) bool { return true }
func Same(t TestingT, expected, actual any, _ ...any) bool { return true }
func InDelta(t TestingT, expected, actual any, _ float64, _ ...any) bool { return true }
func JSONEq(t TestingT, expected, actual string, _ ...any) bool { return true }
func IsType(t TestingT, expectedType, object any, _ ...any) bool { return true }
func NotSame(t TestingT, expected, actual any, _ ...any) bool { return true }
func InEpsilon(t TestingT, expected, actual any, _ float64, _ ...any) bool { return true }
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
	assert.IsType(t, got, point{})
	assert.NotSame(t, origin, &point{})
	assert.InEpsilon(t, float64(got), 1.5, 0.1)
	require.Exactly(t, got, map[string]int{"a": 1})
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
		{"IsType", "point{})"},
		{"NotSame", "&point{})"},
		{"InEpsilon", "1.5"},
		{"Exactly", "map[string]int{\"a\": 1}"},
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
					" takes the expected value first, but a fixed value is passed as the actual one" ||
			diagnostic.Help !=
				"swap the arguments so the expected value comes before the actual one, as testify's failure messages and tolerances assume" ||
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
	key := "a"
	assert.Equal(t, got, map[string]int{key: 1})
	assert.Equal(t, got, []*map[string]int{{key: 1}})
	_ = fmtLike(got, 3)
}

func fmtLike(_, _ int) int { return 0 }
`
	if diagnostics := runTestifyRules(t, "testify-expected-actual", input);
		len(diagnostics) != 0 {
		t.Fatalf("diagnostics = %#v", diagnostics)
	}
}

func TestTestifyExpectedActualRequiresTypes(t *testing.T) {
	t.Parallel()

	rule := rules.NewTestifyExpectedActualRule().(rules.TypesRule)
	if _, err := rule.RunTypes(nil, nil); err == nil {
		t.Fatal("RunTypes(nil, nil) error = nil")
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
