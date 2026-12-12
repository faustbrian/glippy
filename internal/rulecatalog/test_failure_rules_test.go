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

const testFailureLibrary = `package assertlib

import "testing"

func Equal(t testing.TB, got, want any) {
	if got != want {
		t.Errorf("got %v, want %v", got, want)
	}
}

func Sub(t *testing.T) {}

type Assertions struct{ t testing.TB }

func New(t testing.TB) *Assertions { return &Assertions{t: t} }

func (a *Assertions) Equal(got, want any) { Equal(a.t, got, want) }
`

func TestNeverFailingTestReportsTestsWithoutAFailurePath(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"fmt"
	"testing"
)

type Shape interface{ Area() float64 }

type square struct{}

func (square) Area() float64 { return 1 }

func (*square) Scale(float64) {}

type suite struct{ t *testing.T }

type options struct{ now func() int }

type tree struct {
	kids []tree
	name string
}

var holder suite

func compute() (int, error) { return 1, nil }

func identity[T any](value T) T { return value }

type label string

func (label) String() string { return "label" }

func noteAll(values ...testing.TB) {
	for _, value := range values {
		value.Log("noted")
	}
}

var (
	anyValue any = square{}
	ready = make(chan int)
	numbers = []int{1, 2}
	pointer = new(int)
	divisor = 1
	box = &struct{ n int }{}
)

func TestDiscards(t *testing.T) {
	_, _ = compute()
}

func TestCompileOnly(t *testing.T) {
	t.Parallel()
	var _ Shape = square{}
	_ = compute
	const _ = 1
	_ = Shape(square{})
	var shape *square
	var _ func(float64) = shape.Scale
	var _ = func() (int, error) { return compute() }
	var _ = identity[int]
	var _ = square{}.Area
}

func TestAssertion(t *testing.T) { _ = anyValue.(Shape) }

func TestReceive(t *testing.T) { _ = <-ready }

func TestReceiveStatement(t *testing.T) { <-ready }

func TestIndex(t *testing.T) { _ = numbers[1] }

func TestSliced(t *testing.T) { _ = numbers[1:] }

func TestDeref(t *testing.T) { _ = *pointer }

func TestDivide(t *testing.T) { _ = 1 / divisor }

func TestFieldDeref(t *testing.T) { _ = box.n }

func TestSliceToArray(t *testing.T) { _ = [2]int(numbers) }

func TestSliceToArrayPointer(t *testing.T) { _ = (*[2]int)(numbers) }

func TestValueMethod(t *testing.T) {
	var shape *square
	var _ = shape.Area
}

func TestEmpty(t *testing.T) {}

func TestMethodExpression(t *testing.T) {
	(*testing.T).Parallel(t)
	testing.TB.Helper(t)
}

var counter struct{ n int }

func TestLocalType(t *testing.T) {
	type local int
	var _ local
}

func TestNamedVar(t *testing.T) {
	var value = 1
	_ = value
}

func TestFieldAssign(t *testing.T) { counter.n = 1 }

func TestLoop(t *testing.T) {
	for range 1 {
	}
}

func TestLogs(t *testing.T) {
	got, err := compute()
	t.Logf("%d %v %d", got, err, len("x"))
	_ = t.TempDir()
	logOnly(t, got)
	logOnly(t, got)
	noteAll(t)
	_ = options{now: nil}
	_ = fmt.Sprint(pointer)
	_ = square{}.Area() + float64(len(label("x").String()))
	holder.t.Log("x")
	t.Run("nested", func(t *testing.T) { t.Log("ok") })
}

func logOnly(t *testing.T, value int) {
	t.Helper()
	t.Log(value)
}

func TestRaceOnly(t *testing.T) {
	done := make(chan struct{})
	go func() {
		_, _ = compute()
		close(done)
	}()
	<-done
}

func TestTimeoutOnly(t *testing.T) {
	done := make(chan struct{})
	go close(done)
	select {
	case <-done:
	}
}

func smokeSub(t *testing.T) { _, _ = compute() }

func TestNamedSmokeSubtest(t *testing.T) {
	t.Run("named", smokeSub)
}

func TestSubtests(t *testing.T) {
	t.Run("checks", func(t *testing.T) {
		if _, err := compute(); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("smoke", func(t *testing.T) {
		_, _ = compute()
	})
	t.Run("compile", func(t *testing.T) { var _ Shape = square{} })
	t.Run("outer", func(t *testing.T) {
		t.Run("inner fails", func(t *testing.T) { t.Error("x") })
		t.Run("inner smoke", func(t *testing.T) {})
	})
	t.Run("skipped", func(t *testing.T) { t.Skip("later") })
	t.Run("named", smokeSub)
}
`
	result := runTestFailureRules(
		t,
		neverFailingTestID,
		map[string]string{"sample_test.go": input},
	)
	assertTestFailureDiagnostics(
		t,
		input,
		result,
		[]testFailureDiagnostic{
			{"never-failing-test", "TestDiscards", 0},
			{"compile-only-test", "TestCompileOnly", 0},
			{"never-failing-test", "TestAssertion", 0},
			{"never-failing-test", "TestReceive", 0},
			{"never-failing-test", "TestReceiveStatement", 0},
			{"never-failing-test", "TestIndex", 0},
			{"never-failing-test", "TestSliced", 0},
			{"never-failing-test", "TestDeref", 0},
			{"never-failing-test", "TestDivide", 0},
			{"never-failing-test", "TestFieldDeref", 0},
			{"never-failing-test", "TestSliceToArray", 0},
			{"never-failing-test", "TestSliceToArrayPointer", 0},
			{"never-failing-test", "TestValueMethod", 0},
			{"never-failing-test", "TestEmpty", 0},
			{"never-failing-test", "TestMethodExpression", 0},
			{"never-failing-test", "TestLocalType", 0},
			{"never-failing-test", "TestNamedVar", 0},
			{"never-failing-test", "TestFieldAssign", 0},
			{"never-failing-test", "TestLoop", 0},
			{"never-failing-test", "TestLogs", 0},
			{"never-failing-test", "TestRaceOnly", 0},
			{"never-failing-test", "TestTimeoutOnly", 0},
			{"never-failing-test", "TestNamedSmokeSubtest", 0},
			{"never-failing-subtest", "func(t *testing.T) { var _ Shape", 18},
			{"never-failing-subtest", "func(t *testing.T) {})", 18},
		},
	)
	diagnostics := result.Files[0].Diagnostics
	if diagnostics[0].Message !=
		"TestDiscards has no path to a failure: it never calls Error, Fatal or Fail, directly or through a helper, so it passes unless the code panics" ||
		diagnostics[0].Help !=
			"check the results the test computes, or suppress the finding with the reason when the race detector, a panic or the timeout is the test's oracle" ||
		diagnostics[1].Message !=
			"TestCompileOnly only checks what the compiler already checks: its body assigns to the blank identifier and runs nothing" ||
		diagnostics[1].Help !=
			"move the compile-time assertions to package level, such as var _ Interface = (*Type)(nil), and delete the test" ||
		len(diagnostics[0].Fixes) != 0 {
		t.Fatalf("never-failing-test diagnostics = %#v", diagnostics)
	}
}

func TestNeverFailingTestIgnoresTestsThatCanFail(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"fmt"
	"log"
	"os"
	"runtime"
	"testing"

	"example.com/testfailure/assertlib"
)

type harness struct{ t *testing.T }

func (h *harness) check() { h.t.Error("x") }

type reporter interface{ Errorf(string, ...any) }

func checkEqual(r reporter, got, want int) {
	if got != want {
		r.Errorf("got %d, want %d", got, want)
	}
}

func checkAnonymous(r interface{ Errorf(string, ...any) }) { r.Errorf("x") }

func checkGeneric[R reporter](r R, got, want int) {
	if got != want {
		r.Errorf("got %d, want %d", got, want)
	}
}

type runner struct{ run func() }

var hook = func() {}

func compute() (int, error) { return 1, nil }

func assertOK(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func wrap(t *testing.T) { _, err := compute(); assertOK(t, err) }

func walk(t *testing.T, depth int) {
	if depth > 0 {
		walk(t, depth-1)
	}
}

func checkSub(t *testing.T) { t.Error("x") }

func TestErrors(t *testing.T) { t.Errorf("x") }

func TestHelper(t *testing.T) { _, err := compute(); assertOK(t, err) }

func TestHelperChain(t *testing.T) { wrap(t) }

func TestLibrary(t *testing.T) { assertlib.Equal(t, 1, 1) }

func TestPanics(t *testing.T) {
	if got, _ := compute(); got != 1 {
		panic("bad")
	}
}

func TestExits(t *testing.T) {
	if _, err := compute(); err != nil {
		os.Exit(1)
	}
}

func TestLogFatal(t *testing.T) { log.Fatal("x") }

func TestLogPanic(t *testing.T) { log.Panicf("x") }

func TestClosure(t *testing.T) {
	check := func(v int) {
		if v != 1 {
			t.Errorf("got %d", v)
		}
	}
	got, _ := compute()
	check(got)
}

func TestMethodValue(t *testing.T) {
	report := t.Errorf
	report("x")
}

func TestStruct(t *testing.T) {
	h := harness{t: t}
	h.check()
}

func TestReporter(t *testing.T) { checkEqual(t, 1, 1) }

func TestAnonymousReporter(t *testing.T) { checkAnonymous(t) }

func TestHook(t *testing.T) { hook() }

func TestRunnerField(t *testing.T) {
	r := runner{run: func() {}}
	r.run()
}

func TestCapturedClosure(t *testing.T) {
	equal := func(got, want int) {
		if got != want {
			t.Errorf("got %d, want %d", got, want)
		}
	}
	t.Run("one", func(t *testing.T) { equal(1, 1) })
}

func TestGenericReporter(t *testing.T) { checkGeneric(t, 1, 1) }

func expectEqual(got, want int) {
	if got != want {
		panic(fmt.Sprintf("got %d, want %d", got, want))
	}
}

func fatalUnless(ok bool) {
	if !ok {
		log.Fatal("mismatch")
	}
}

type expected int

func (e expected) check(got int) {
	if got != int(e) {
		panic("mismatch")
	}
}

func TestPanickingHelper(t *testing.T) { expectEqual(1, 1) }

type named string

func (named) String() string { return "named" }

func TestTableField(t *testing.T) {
	for _, tc := range []struct{ check func() }{{check: func() {}}} {
		tc.check()
	}
}

func TestLocalAlias(t *testing.T) {
	logf := t.Logf
	logf("done")
}

func TestInterfaceMethod(t *testing.T) {
	var value fmt.Stringer = named("x")
	_ = value.String()
}

func TestFatalHelper(t *testing.T) { fatalUnless(true) }

func TestHelperMethod(t *testing.T) { expected(3).check(3) }

func TestGoexit(t *testing.T) {
	if got, _ := compute(); got != 1 {
		runtime.Goexit()
	}
}

func TestNamedSubtest(t *testing.T) { t.Run("x", checkSub) }

func TestForeignSubtest(t *testing.T) { t.Run("x", assertlib.Sub) }

func TestFunctionValueSubtest(t *testing.T) {
	run := func(t *testing.T) {}
	t.Run("x", run)
}

func makeSub() func(*testing.T) { return func(*testing.T) {} }

func TestBuiltSubtest(t *testing.T) { t.Run("x", makeSub()) }

func TestNamedCleanup(t *testing.T) { t.Cleanup(func() {}); t.Cleanup(cleanup) }

func cleanup() { panic("cleanup failed") }

func TestRecursive(t *testing.T) { walk(t, 3) }

func TestConversion(t *testing.T) { _ = testing.TB(t) }

func TestPrinted(t *testing.T) { _ = fmt.Sprint(t) }

func TestSkipped(t *testing.T) { t.Skip("later") }

func TestMain(m *testing.M) { m.Run() }

func Testable(t *testing.T) {}

func TestTwo(t *testing.T, extra int) {}

func BenchmarkNothing(b *testing.B) {}

func FuzzNothing(f *testing.F) {}

func helper(t *testing.T) {}
`
	result := runTestFailureRules(
		t,
		neverFailingTestID,
		map[string]string{
			"sample_test.go": input,
			"assertlib/assert.go": testFailureLibrary,
			"sample.go": "package sample\n\nimport \"testing\"\n\nfunc TestLike(t *testing.T) {}\n",
		},
	)
	for _, file := range result.Files {
		if len(file.Diagnostics) != 0 {
			t.Fatalf("never-failing-test diagnostics = %#v", file.Diagnostics)
		}
	}
}

func TestNonFailingAssertionHelperReportsHelpersThatCannotFail(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"regexp"
	"testing"

	"example.com/testfailure/assertlib"
)

type suite struct{}

func assertEqual(t *testing.T, got, want int) {
	t.Helper()
	if got != want {
		t.Logf("got %d, want %d", got, want)
	}
}

func checkNothing(tb testing.TB) {}

func (suite) verifyState(t *testing.T, state string) { _ = state }

func Must(t *testing.T) {}

func assertFails(t *testing.T) { t.Errorf("x") }

func requireDocker(t *testing.T) { t.Skip("no docker") }

func mustChdir(t *testing.T, dir string) { t.Chdir(dir) }

func checkResult(t *testing.T) bool { return true }

func assertDelegates(t *testing.T) { assertlib.Equal(t, 1, 1) }

func assertStubbed(t *testing.T) { assertStub(t) }

func checklist(t *testing.T) {}

type fixture struct {
	t *testing.T
	rows map[int]bool
}

func (f *fixture) fail(format string, args ...any) { f.t.Fatalf(format, args...) }

func (f *fixture) requireRow(t *testing.T, id int) {
	t.Helper()
	if !f.rows[id] {
		f.fail("row %d missing", id)
	}
}

func must(err error) {
	if err != nil {
		panic(err)
	}
}

func mustSucceed(t *testing.T, err error) { must(err) }

func assertCompiles(t *testing.T) { _ = regexp.MustCompile("a") }

type reporter interface{ Errorf(string, ...any) }

func checkEqual(r reporter, got, want int) {
	if got != want {
		r.Errorf("got %d, want %d", got, want)
	}
}

func assertTotal(t *testing.T, got int) { checkEqual(t, got, 30) }

func mustEqual[T comparable](got, want T) {
	if got != want {
		panic("mismatch")
	}
}

func assertCount(t *testing.T, got int) { mustEqual[int64](int64(got), 3) }

func assertThroughValue(t *testing.T, got int) {
	equal := func(a, b int) {}
	equal(got, 3)
}

func discard(string) {}

func assertString(t *testing.T, value any) { discard(value.(string)) }

func mustPair[A, B comparable](a A, b B) {
	if any(a) == any(b) {
		panic("equal")
	}
}

func assertPair(t *testing.T) { mustPair[int, string](1, "a") }

func checkString(t *testing.T, value any) {
	_, _ = value.(string)
	switch value.(type) {
	}
}

func assertKinds(t *testing.T, value any, other int) {
	kind, count := value.(string), other
	_, _ = kind, count
}

func verifyKind(t *testing.T, value any) {
	var _, _ = value.(string)
}

func assertNoTesting(value int) {}

func TestUses(t *testing.T) { assertFails(t) }
`
	result := runTestFailureRules(
		t,
		"non-failing-assertion-helper",
		map[string]string{
			"sample_test.go": input,
			"assertlib/assert.go": testFailureLibrary,
			"sample.go": "package sample\n\nimport \"testing\"\n\nfunc RequireReady(t testing.TB) { t.Helper() }\n\nfunc assertStub(t *testing.T)\n",
			"stub.s": "",
		},
	)
	var library, tests analysis.Result
	for _, file := range result.Files {
		switch filepath.Base(file.Path) {
		case "sample.go":
			library = file
		case "sample_test.go":
			tests = file
		}
	}
	assertTestFailureDiagnostics(
		t,
		input,
		analysis.PackageResult{Files: []analysis.Result{tests}},
		[]testFailureDiagnostic{
			{"non-failing-assertion-helper", "assertEqual", 0},
			{"non-failing-assertion-helper", "checkNothing", 0},
			{"non-failing-assertion-helper", "verifyState", 0},
			{"non-failing-assertion-helper", "Must", 0},
			{"non-failing-assertion-helper", "checkString", 0},
			{"non-failing-assertion-helper", "verifyKind", 0},
		},
	)
	if len(library.Diagnostics) != 1 ||
		library.Diagnostics[0].Message !=
			"RequireReady is named as an assertion but can never fail the test: it calls no Error, Fatal or Fail, directly or through another helper" ||
		library.Diagnostics[0].Help !=
			"report the mismatch with t.Error or t.Fatal, or rename the helper if it does not assert" {
		t.Fatalf(
			"non-failing-assertion-helper library diagnostics = %#v",
			library.Diagnostics,
		)
	}
}

func TestUnconditionallySkippedTestReportsLeadingSkips(t *testing.T) {
	t.Parallel()

	input := `package sample

import "testing"

var ready = make(chan struct{})

var hook = func() {}

func TestSkip(t *testing.T) {
	t.Skip("flaky")
	t.Error("never runs")
}

func TestParallelSkip(t *testing.T) {
	t.Parallel()
	t.Skipf("broken until %d", 2027)
}

func TestSkipNow(t *testing.T) { t.SkipNow() }

func TestShort(t *testing.T) {
	if testing.Short() {
		t.Skip("short")
	}
}

func TestLaterSkip(t *testing.T) {
	_ = 1
	t.Skip("later")
}

func TestReceives(t *testing.T) {
	<-ready
	t.Skip("later")
}

func TestHook(t *testing.T) {
	hook()
	t.Skip("later")
}

func TestLogFirst(t *testing.T) {
	t.Log("x")
	t.Skip("later")
}

func TestOnlyParallel(t *testing.T) { t.Parallel() }

func TestSubtestSkip(t *testing.T) {
	t.Run("x", func(t *testing.T) { t.Skip("later") })
}

func BenchmarkSkip(b *testing.B) { b.Skip("later") }
`
	result := runTestFailureRules(
		t,
		"unconditionally-skipped-test",
		map[string]string{"sample_test.go": input},
	)
	assertTestFailureDiagnostics(
		t,
		input,
		result,
		[]testFailureDiagnostic{
			{"unconditionally-skipped-test", `t.Skip("flaky")`, 0},
			{"unconditionally-skipped-test", `t.Skipf("broken until %d", 2027)`, 0},
			{"unconditionally-skipped-test", "t.SkipNow()", 0},
		},
	)
	diagnostic := result.Files[0].Diagnostics[0]
	if diagnostic.Message !=
		"TestSkip always skips: its first statement is a skip, so the test never runs" ||
		diagnostic.Help !=
			"fix or delete the test, or skip only under the condition that keeps it from running" {
		t.Fatalf("unconditionally-skipped-test diagnostic = %#v", diagnostic)
	}
}

func TestTestFailureRulesRequireTypes(t *testing.T) {
	t.Parallel()

	for _, rule := range
		[]rules.Rule{
			rules.NewNeverFailingTestRule(),
			rules.NewNonFailingAssertionHelperRule(),
			rules.NewUnconditionallySkippedTestRule(),
		} {
		typed := rule.(rules.TypesRule)
		if findings, err := typed.RunTypes(nil, nil); err == nil || findings != nil {
			t.Fatalf("%s RunTypes(nil) = %#v, %v", rule.Metadata().ID, findings, err)
		}
	}
}

const neverFailingTestID = "never-failing-test"

type testFailureDiagnostic struct {
	key string
	text string
	length int
}

// assertTestFailureDiagnostics checks the diagnostics of the first file in
// order; each starts at the first occurrence of text after the previous one
// and spans length bytes, or all of text when length is zero.
func assertTestFailureDiagnostics(
	t *testing.T,
	input string,
	result analysis.PackageResult,
	want []testFailureDiagnostic,
) {
	t.Helper()
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != len(want) {
		t.Fatalf("result = %#v", result)
	}
	searchFrom := 0
	for index, diagnostic := range result.Files[0].Diagnostics {
		relative := strings.Index(input[searchFrom:], want[index].text)
		if relative < 0 {
			t.Fatalf("missing diagnostic text %q", want[index].text)
		}
		start := searchFrom + relative
		length := want[index].length
		if length == 0 {
			length = len(want[index].text)
		}
		if diagnostic.MessageKey != want[index].key ||
			diagnostic.Range.Start != start ||
			diagnostic.Range.End != start + length {
			t.Fatalf(
				"diagnostic[%d] = %#v, want %#v at %d",
				index,
				diagnostic,
				want[index],
				start,
			)
		}
		searchFrom = start + length
	}
}

func TestNeverFailingTestReportsSubtestsThatCaptureNothingThatCanFail(t *testing.T) {
	t.Parallel()

	library := `package sample

func compute() (int, error) { return 1, nil }

func Compute() (int, error) { return compute() }

type options struct{ onErr func(error) }

func process(o options) { _ = o }
`
	input := `package sample

import (
	"sync/atomic"
	"testing"

	"example.com/subtests/counters"
	"github.com/stretchr/testify/require"
)

type stack[T any] struct{}

func (stack[T]) push() {}

type plainRow struct {
	name string
	n int
	sizes [2]int
}

type caseRow struct {
	name string
	in []int
}

type node struct{ next *node }

type harness struct{ t *testing.T }

func (h harness) check(ok bool) {
	if !ok {
		h.t.Fatal("check failed")
	}
}

type deeper struct{ h harness }

type suite struct{ t *testing.T }

func (s *suite) Require() *require.Assertions { return require.New(s.t) }

type checker interface{ Check() }

var shared *require.Assertions

var limit = 3

func checkShared(n int) { shared.True(n == 1) }

func TestCaptures(t *testing.T) {
	if _, err := compute(); err != nil {
		t.Fatal(err)
	}
	row := plainRow{name: "a"}
	count := 3
	grid := [2]int{}
	t.Run("free", func(t *testing.T) {
		_, _ = compute()
		_ = row.sizes[0]
		_ = count + limit
		_ = grid[0]
	})
	is := require.New(t)
	t.Run("assertion object", func(t *testing.T) { is.True(true) })
	s := &suite{t: t}
	t.Run("suite accessor", func(t *testing.T) { s.Require().True(true) })
	alias := is
	t.Run("alias", func(t *testing.T) { alias.True(true) })
	h := deeper{h: harness{t: t}}
	t.Run("nested harness", func(t *testing.T) { h.h.check(true) })
	t.Run("nested harness log", func(t *testing.T) { h.h.t.Log("x") })
	verify := func() { t.Error("x") }
	t.Run("closure", func(t *testing.T) { verify() })
	method := h.h.check
	t.Run("method value", func(t *testing.T) { method(true) })
	var c checker
	t.Run("interface", func(t *testing.T) { c.Check() })
	t.Run("parent test", func(t2 *testing.T) { t.Log("x") })
	t.Run("own failure", func(t *testing.T) { t.Error("x") })
	opts := options{onErr: func(err error) { t.Error(err) }}
	t.Run("function field", func(t *testing.T) { process(opts) })
	shared = require.New(t)
	t.Run("package assertion", func(t *testing.T) { shared.True(true) })
	t.Run("test helper", func(t *testing.T) { checkShared(1) })
	var id int
	t.Run("writes", func(t *testing.T) { id, _ = compute() })
	t.Run("increments", func(t *testing.T) { count++ })
	t.Run("address", func(t *testing.T) { _ = &row })
	t.Run("range assign", func(t *testing.T) {
		for count = range 2 {
		}
	})
	t.Run("array write", func(t *testing.T) { grid[1] = 2 })
	t.Run("deref write", func(t *testing.T) { (*&row).n = 2 })
	var hits atomic.Int64
	t.Run("pointer method", func(t *testing.T) { hits.Add(1) })
	t.Run("pointer method value", func(t *testing.T) { add := hits.Add; _ = add })
	var buffer [4]int
	t.Run("array slice", func(t *testing.T) { copy(buffer[:], []int{1}) })
	var pending stack[int]
	t.Run("generic test method", func(t *testing.T) { pending.push() })
	t.Run("package write", func(t *testing.T) { counters.Count = 1 })
	t.Run("package pointer method", func(t *testing.T) { counters.Hits.Add(1) })
	if hits.Load() != 1 || buffer[0] != 1 {
		t.Fatal(hits.Load(), buffer)
	}
	results := make([]int, 1)
	t.Run("slice", func(t *testing.T) { results[0] = 1 })
	t.Run("reference", func(t *testing.T) { _ = caseRow{}.in; _ = (&node{}).next; _ = len(results) })
	if id != 1 || results[0] != 1 {
		t.Fatal(id, results)
	}
	t.Run("skipped", func(t *testing.T) {
		t.Skip("later")
		t.Run("inner", func(t *testing.T) {})
	})
}

func TestCannotFail(t *testing.T) {
	t.Run("only", func(t *testing.T) {})
}
`
	external := `package sample_test

import (
	"testing"

	"example.com/subtests"
)

func TestExternal(t *testing.T) {
	if _, err := sample.Compute(); err != nil {
		t.Fatal(err)
	}
	t.Run("export helper", func(t *testing.T) { sample.ExportedCheck(1) })
	t.Run("external free", func(t *testing.T) { _, _ = sample.Compute() })
}
`
	testify := `package require

type TestingT interface {
	Errorf(string, ...any)
	FailNow()
}

type Assertions struct{ t TestingT }

func New(t TestingT) *Assertions { return &Assertions{t} }

func (a *Assertions) True(value bool, _ ...any) {
	if !value {
		a.t.FailNow()
	}
}
`
	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/subtests\n\ngo 1.25.0\n\nrequire github.com/stretchr/testify v1.0.0\n\nreplace github.com/stretchr/testify => ./testify\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "testify", "go.mod"),
		"module github.com/stretchr/testify\n\ngo 1.25.0\n",
	)
	writeFixture(t, filepath.Join(root, "testify", "require", "require.go"), testify)
	writeFixture(t, filepath.Join(root, "sample.go"), library)
	writeFixture(t, filepath.Join(root, "sample_test.go"), input)
	writeFixture(
		t,
		filepath.Join(root, "export_test.go"),
		"package sample\n\nfunc ExportedCheck(n int) { _ = n }\n",
	)
	writeFixture(t, filepath.Join(root, "external_test.go"), external)
	writeFixture(
		t,
		filepath.Join(root, "counters", "counters.go"),
		"package counters\n\nimport \"sync/atomic\"\n\nvar Count int\n\nvar Hits atomic.Int64\n",
	)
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
				neverFailingTestID: rules.SeverityWarn,
			},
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
	var diagnostics, externalDiagnostics []rules.Diagnostic
	for _, file := range result.Files {
		switch filepath.Base(file.Path) {
		case "sample_test.go":
			diagnostics = file.Diagnostics
		case "external_test.go":
			externalDiagnostics = file.Diagnostics
		}
	}
	if len(externalDiagnostics) != 1 ||
		externalDiagnostics[0].MessageKey != "never-failing-subtest" ||
		externalDiagnostics[0].Range.Start !=
			strings.Index(external, "func(t *testing.T) { _, _ = sample.Compute()") {
		t.Fatalf("external diagnostics = %#v", externalDiagnostics)
	}
	if len(diagnostics) != 2 {
		t.Fatalf("never-failing-test diagnostics = %#v", diagnostics)
	}
	free := strings.Index(input, "func(t *testing.T) {\n\t\t_, _ = compute()")
	if diagnostics[0].MessageKey != "never-failing-subtest" ||
		diagnostics[0].Range.Start != free ||
		diagnostics[0].Message !=
			"this subtest has no path to a failure: it never calls Error, Fatal or Fail, directly or through a helper, and captures nothing that could, so it passes unless the code panics" ||
		diagnostics[0].Help !=
			"check the results the subtest computes, or suppress the finding with the reason when the race detector, a panic or the timeout is its oracle" {
		t.Fatalf("subtest diagnostic = %#v", diagnostics[0])
	}
	// A test that cannot fail is reported once, as a test.
	if diagnostics[1].MessageKey != "never-failing-test" ||
		diagnostics[1].Range.Start != strings.Index(input, "TestCannotFail") {
		t.Fatalf("test diagnostic = %#v", diagnostics[1])
	}
}

func runTestFailureRules(
	t *testing.T,
	ruleID string,
	files map[string]string,
) analysis.PackageResult {
	t.Helper()
	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/testfailure\n\ngo 1.25.0\n",
	)
	for name, content := range files {
		writeFixture(t, filepath.Join(root, name), content)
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
	if err != nil {
		t.Fatal(err)
	}
	return result
}
