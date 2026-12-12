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

const tautologicalTestifyAssert = `package assert

type TestingT interface{ Errorf(string, ...any) }

func Equal(TestingT, any, any, ...any) bool { return true }
func NotEqual(TestingT, any, any, ...any) bool { return true }
func EqualValues(TestingT, any, any, ...any) bool { return true }
func True(TestingT, bool, ...any) bool { return true }
func False(TestingT, bool, ...any) bool { return true }
func Contains(TestingT, any, any, ...any) bool { return true }
func CallerInfo() []string { return nil }

type Assertions struct{ t TestingT }

func New(t TestingT) *Assertions { return &Assertions{t} }
func (*Assertions) Equal(any, any, ...any) bool { return true }
func (*Assertions) True(bool, ...any) bool { return true }
`

const tautologicalTestifyRequire = `package require

type TestingT interface{ Errorf(string, ...any); FailNow() }

func EqualValues(TestingT, any, any, ...any) {}
func Exactly(TestingT, any, any, ...any) {}
`

func TestTautologicalTestAssertionReportsFixedChecks(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func compute() int { return 5 }

func TestJustAssigned(t *testing.T) {
	a := 5
	if a != 5 {
		compute()
		t.Fatal("a changed")
	}
	var seven = 7
	if seven < 7 {
		t.Fatal(seven)
	}
	var err error
	if err != nil {
		t.Errorf("unexpected %v", err)
	}
	name := "x"
	name = "y"
	if name == "z" {
		t.Error("bad name")
	} else if 3 > 4 {
		t.FailNow()
	}
	complement := ^7
	if complement != -8 {
		t.Fatal(complement)
	}
	ratio := float64(1) / 4
	if ratio != 0.25 {
		t.Fatal(ratio)
	}
	timeout := time.Duration(2)
	if timeout != time.Duration(2)*1 {
		t.Fatalf("timeout %v", timeout)
	}
	got := compute()
	same := got
	if got != same {
		t.Fail()
	}
}

func TestTestify(t *testing.T) {
	assert.Equal(t, 5, 5)
	want := "ok"
	require.EqualValues(t, want, "ok")
	assert.True(t, true)
	ok := false
	assert.False(t, ok)
	is := assert.New(t)
	is.Equal(1, 1)
	is.True(1 < 2)
	(*assert.Assertions).True(is, true)
	got := compute()
	alias := got
	require.Exactly(t, got, alias)
	assert.Equal(t, got, got)
	ch := make(chan int)
	other := ch
	if ch != other {
		t.Fatal("channels")
	}
	pair := [2]int{compute(), 1}
	pairCopy := pair
	if pair != pairCopy {
		t.Fatal("arrays")
	}
	point := struct{ x int }{compute()}
	pointCopy := point
	assert.Equal(t, point, pointCopy)
}

func BenchmarkFixed(b *testing.B) {
	n := 1
	if n != 1 {
		b.Fatal(n)
	}
}
`
	result := runTautologicalTestAssertion(t, input)
	want := []string{
		"a != 5",
		"seven < 7",
		"err != nil",
		`name == "z"`,
		"3 > 4",
		"complement != -8",
		"ratio != 0.25",
		"timeout != time.Duration(2)*1",
		"got != same",
		"assert.Equal(t, 5, 5)",
		`require.EqualValues(t, want, "ok")`,
		"assert.True(t, true)",
		"assert.False(t, ok)",
		"is.Equal(1, 1)",
		"is.True(1 < 2)",
		"(*assert.Assertions).True(is, true)",
		"require.Exactly(t, got, alias)",
		"assert.Equal(t, got, got)",
		"ch != other",
		"pair != pairCopy",
		"assert.Equal(t, point, pointCopy)",
		"n != 1",
	}
	var diagnostics []rules.Diagnostic
	for _, file := range result.Files {
		if strings.HasSuffix(file.Path, "sample_test.go") {
			diagnostics = file.Diagnostics
		}
	}
	if len(diagnostics) != len(want) {
		t.Fatalf("tautological-test-assertion diagnostics = %#v", diagnostics)
	}
	searchFrom := 0
	for index, diagnostic := range diagnostics {
		start := searchFrom + strings.Index(input[searchFrom:], want[index])
		text := input[diagnostic.Range.Start:diagnostic.Range.End]
		if diagnostic.Range.Start != start || text != want[index] {
			t.Fatalf(
				"diagnostic[%d] = %q at %d, want %q at %d",
				index,
				text,
				diagnostic.Range.Start,
				want[index],
				start,
			)
		}
		searchFrom = diagnostic.Range.End
	}
	constant := diagnostics[0]
	if constant.Message !=
		"both sides of this check are fixed before the test runs, so its outcome never depends on the code under test" ||
		constant.Help !=
			"compare the result of the code under test with the expected value" ||
		len(constant.Fixes) != 0 {
		t.Fatalf("constant diagnostic = %#v", constant)
	}
	if same := diagnostics[8].Message;
		same !=
			"both sides of this check are the same value, so its outcome never depends on the code under test" {
		t.Fatalf("same-value message = %q", same)
	}
	if fixed := diagnostics[11].Message;
		fixed !=
			"the value this assertion checks is fixed before the test runs, so its outcome never depends on the code under test" {
		t.Fatalf("boolean message = %q", fixed)
	}
}

func TestTautologicalTestAssertionIgnoresChecksThatCanFail(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"math"
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"
)

const limit = 5

func compute() int { return 5 }

func set(p *int) { *p = 7 }

func TestCanFail(t *testing.T) {
	got := compute()
	if got != 5 {
		t.Fatal(got)
	}
	captured := 5
	run := func() { captured = compute() }
	run()
	if captured != 5 {
		t.Fatal(captured)
	}
	addressed := 5
	set(&addressed)
	if addressed != 5 {
		t.Fatal(addressed)
	}
	for i := 0; i < 3; i++ {
		if i != 0 {
			t.Log(i)
		}
	}
	counter := 0
	counter++
	if counter != 1 {
		t.Fatal(counter)
	}
	sum := 1
	sum += 1
	if sum != 2 {
		t.Fatal(sum)
	}
	platform := runtime.GOOS
	if platform != "linux" {
		t.Fatal(platform)
	}
	if runtime.GOARCH == "386" {
		t.Fatal("unsupported")
	}
	if limit != 5 {
		t.Fatal("limit")
	}
	x, y := compute(), compute()
	if x != y {
		t.Fatal(x, y)
	}
	f := math.NaN()
	g := f
	if f != g {
		t.Error("NaN")
	}
	if f != f {
		t.Fatal("identical operands are another rule's")
	}
	fixed := 5
	if fixed != 5 {
		t.Log("not a failure")
	}
	if fixed != 5 {
		func() { t.Fatal("inside a closure") }()
	}
	hooks := struct{ fn func() }{fn: func() {}}
	if fixed != 5 {
		hooks.fn()
	}
	ranged := 0
	if ranged != 0 {
		t.Fatal(ranged)
	}
	for ranged = range []int{4} {
	}
	_ = assert.CallerInfo()
	assert.Equal(t, got, 5)
	assert.True(t, got == 5)
	assert.Contains(t, "ab", "a")
	assert.Equal(t, compute(), compute())
	is := assert.New(t)
	is.True(got > 0)
}

type limb = uint32

type real float32

type word uint16

type counter int

func (c *counter) inc() { *c++ }

type measured struct{ value float64 }

func parse() any { return 1 }

func generic[T comparable](t *testing.T, got T) {
	want := got
	if got != want {
		t.Fatal(got)
	}
}

func TestOnlySSAProvesChanged(t *testing.T) {
	done := false
	finish := func() { done = true }
	finish()
	if done != true {
		t.Fatal("not done")
	}
	state := 1
	for range 3 {
		if state != 1 {
			t.Fatal(state)
		}
		state = 2
	}
	var count counter
	count.inc()
	if count != 0 {
		t.Fatal(count)
	}
	if ^uint(0)>>32 == 0 {
		t.Fatal("needs a 64-bit target")
	}
	width := ^uint(0)
	if width == 0 {
		t.Fatal(width)
	}
	if ^uintptr(0) == 1 << 32 - 1 {
		t.Fatal("32-bit target")
	}
	parenthesized := ""
	(parenthesized) = runtime.GOOS
	if parenthesized == "windows" {
		t.Fatal("unsupported")
	}
	sum := real(0.1) + real(0.2)
	if sum != 0.3 {
		t.Fatal(sum)
	}
	var tenth real = 0.1
	if tenth != 0.1000000001 {
		t.Fatal(tenth)
	}
	if ^limb(0) != 0xFFFFFFFF {
		t.Fatal("64-bit limb")
	}
	if ^word(0) != 0xFFFF {
		t.Fatal("wide word")
	}
	assert.EqualValues(t, 1, 1.5)
	var nilAssertions *assert.Assertions
	(*assert.Assertions).True(nilAssertions, compute() > 0)
	for i := 0; i < 3; i++ {
		if i != 0 {
			t.Fatal(i)
		}
	}
	for i := range 3 {
		if i != 0 {
			t.Fatal(i)
		}
	}
	for _, want := range []int{1, 2} {
		if want != 1 {
			t.Error(want)
		}
	}
	value := parse()
	alias := value
	if value != alias {
		t.Fatal(value)
	}
	sample := measured{value: 1}
	copied := sample
	assert.Equal(t, sample, copied)
	generic(t, 1)
}

func TestLoopVariable(t *testing.T) {
	for _, want := range []int{1, 2} {
		if compute() != want {
			t.Error(want)
		}
	}
	state := 1
	for range 3 {
		if state != 1 {
			t.Fatal(state)
		}
		state = compute()
	}
}
`
	other := `package sample

import "testing"

func helper(t *testing.T) {
	a := 5
	if a != 5 {
		t.Fatal(a)
	}
}
`
	for _, goarch := range []string{"", "386"} {
		result := runTautologicalTestAssertionOn(t, goarch, input, "helper.go", other)
		for _, file := range result.Files {
			if len(file.Diagnostics) != 0 {
				t.Fatalf(
					"%s %s diagnostics = %#v",
					goarch,
					file.Path,
					file.Diagnostics,
				)
			}
		}
	}

	debug, ok := rules.NewTautologicalTestAssertionRule().(rules.SSADebugRule)
	if !ok {
		t.Fatal("tautological-test-assertion must request SSA debug information")
	}
	debug.RequiresSSADebug()
	rule := rules.NewTautologicalTestAssertionRule().(rules.SSARule)
	if findings, err := rule.RunSSA(nil); err == nil || findings != nil {
		t.Fatalf("RunSSA(nil) = %#v, %v", findings, err)
	}
}

func runTautologicalTestAssertion(
	t *testing.T,
	input string,
	extra ...string,
) analysis.PackageResult {
	t.Helper()
	return runTautologicalTestAssertionOn(t, "", input, extra...)
}

func runTautologicalTestAssertionOn(
	t *testing.T,
	goarch string,
	input string,
	extra ...string,
) analysis.PackageResult {
	t.Helper()
	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/tautology\n\ngo 1.25.0\n\nrequire github.com/stretchr/testify v1.0.0\n\nreplace github.com/stretchr/testify => ./testify\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "testify", "go.mod"),
		"module github.com/stretchr/testify\n\ngo 1.25.0\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "testify", "assert", "assert.go"),
		tautologicalTestifyAssert,
	)
	writeFixture(
		t,
		filepath.Join(root, "testify", "require", "require.go"),
		tautologicalTestifyRequire,
	)
	writeFixture(t, filepath.Join(root, "sample_test.go"), input)
	for index := 0; index + 1 < len(extra); index += 2 {
		writeFixture(t, filepath.Join(root, extra[index]), extra[index + 1])
	}
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	result, err := runFixturePackages(
		context.Background(),
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{
				"tautological-test-assertion": rules.SeverityWarn,
			},
			SourceGoVersion: "go1.25",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			ModuleMode: analysis.ModuleReadonly,
			Tests: true,
			GOOS: map[bool]string{true: "linux"}[goarch != ""],
			GOARCH: goarch,
		},
	)
	if err != nil || len(result.LoadDiagnostics) != 0 || len(result.SourceProblems) != 0 {
		t.Fatalf("tautological-test-assertion fixture = %#v, %v", result, err)
	}
	return result
}
