package rulecatalog_test

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

func TestTimerResetResultReportsInsideRangeOverFuncBody(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"iter"
	"time"
)

func drainEach(seq iter.Seq[int], t *time.Timer) {
	for range seq {
		if !t.Reset(time.Second) {
			<-t.C
		}
	}
}

func resetEach(seq iter.Seq2[int, string], t *time.Timer) {
	for _, name := range seq {
		_ = name
		t.Reset(time.Second)
	}
}
`
	result := runOnePedanticRule(t, "timer-reset-result", input)
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 1 {
		t.Fatalf("timer-reset-result result = %#v", result)
	}
	diagnostic := result.Files[0].Diagnostics[0]
	start := strings.Index(input, "t.Reset(time.Second)")
	if diagnostic.RuleID != "timer-reset-result" ||
		diagnostic.Range.Start != start ||
		diagnostic.Range.End != start + len("t.Reset(time.Second)") {
		t.Fatalf("timer-reset-result diagnostic = %#v", diagnostic)
	}
}

func TestGoroutineTestTerminationReportsInsideRangeOverFuncBody(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"iter"
	"testing"
)

type suite struct{ t *testing.T }

func (s *suite) each(seq iter.Seq[int]) {
	for range seq {
		go func() { s.t.Fatal() }()
	}
}
`
	result := runAdoptionVetRule(
		t,
		"goroutine-test-termination",
		"go1.25",
		map[string]string{"sample.go": input},
	)
	if len(result.LoadDiagnostics) != 0 ||
		len(result.Files) != 1 ||
		len(result.Files[0].Diagnostics) != 1 {
		t.Fatalf("goroutine-test-termination result = %#v", result)
	}
	diagnostic := result.Files[0].Diagnostics[0]
	start := strings.Index(input, "go func() { s.t.Fatal() }()")
	if diagnostic.RuleID != "goroutine-test-termination" ||
		diagnostic.Range.Start != start ||
		diagnostic.Range.End != start + len("go func() { s.t.Fatal() }()") {
		t.Fatalf("goroutine-test-termination diagnostic = %#v", diagnostic)
	}
}

// rangeOverFuncLoops runs every SSA rule inside range-over-func loop bodies:
// nested loops, function literals inside loops, loops inside function
// literals, generic iterators, assigned keys and values, and loops that
// leave through break, continue, goto, return and defer.
const rangeOverFuncLoops = `package sample

import (
	"encoding/hex"
	"errors"
	"fmt"
	"iter"
	"os"
	"runtime"
	"strconv"
	"time"
)

type myError struct{}

func (*myError) Error() string { return "x" }

func pairs() iter.Seq2[int, string] {
	return func(yield func(int, string) bool) {
		_ = yield(1, "a")
	}
}

func numbers() iter.Seq[int] {
	return func(yield func(int) bool) {
		_ = yield(1)
	}
}

func typedNil(seq iter.Seq[int]) error {
	var failure *myError
	for range seq {
		return failure
	}
	return nil
}

func unchanged(seq iter.Seq[int]) {
	for range seq {
		i := 0
		for j := 0; j < 3; i++ {
			println(i)
		}
	}
}

func overwritten(seq iter.Seq[int]) error {
	for range seq {
		err := errors.New("first")
		err = errors.New("second")
		return err
	}
	return nil
}

func ineffective(seq iter.Seq[int]) int {
	total := 0
	for value := range seq {
		count := value
		count = 2
		total += count
	}
	return total
}

func wrapped(seq iter.Seq[int]) error {
	for range seq {
		var err error
		return fmt.Errorf("wrap: %w", err)
	}
	return nil
}

func narrowing(seq iter.Seq[string]) []int8 {
	result := make([]int8, 0)
	for text := range seq {
		value, _ := strconv.Atoi(text)
		result = append(result, int8(value))
	}
	return result
}

func removeTemp(seq iter.Seq[int]) {
	for range seq {
		_ = os.RemoveAll(os.TempDir())
	}
}

func assertion(seq iter.Seq[any]) {
	for value := range seq {
		if value, ok := value.(string); ok {
			println(value)
		} else {
			println(value)
		}
	}
}

func mapKey(seq iter.Seq[[]byte], counts map[string]int) int {
	total := 0
	for name := range seq {
		key := string(name)
		total += counts[key]
	}
	return total
}

func encode(seq iter.Seq[[]byte]) {
	for buffer := range seq {
		hex.Encode(buffer, buffer)
	}
}

type resource struct{}

func (*resource) Close() {}

func finalize(seq iter.Seq[int]) {
	for range seq {
		value := &resource{}
		runtime.SetFinalizer(value, func(*resource) { value.Close() })
	}
}

func parameter(seq iter.Seq[int]) int {
	total := 0
	for range seq {
		total += func(value int) int {
			value = 10
			return value * 2
		}(1)
	}
	return total
}

func nilDeref(seq iter.Seq[*int]) int {
	for pointer := range seq {
		if pointer == nil {
			return *pointer
		}
	}
	return 0
}

func timers(seq iter.Seq[int], t *time.Timer) {
	for range seq {
		if !t.Reset(time.Second) {
			<-t.C
		}
	}
}

func nested(outer iter.Seq[int], inner iter.Seq2[int, string]) (int, error) {
	var key int
	var name string
	defer println("done")
Outer:
	for value := range outer {
		for key, name = range inner {
			if key == value {
				continue Outer
			}
			if name == "" {
				break Outer
			}
			if key < 0 {
				goto Done
			}
			defer println(name)
			func() {
				for range numbers() {
					var failure *myError
					_ = failure
				}
			}()
		}
		if value > 5 {
			return value, nil
		}
	}
Done:
	return key, nil
}

func literals() func(iter.Seq[int]) error {
	return func(seq iter.Seq[int]) error {
		for range seq {
			var failure *myError
			return failure
		}
		return nil
	}
}

func generic[T any](seq iter.Seq[T], t *time.Timer) {
	for range seq {
		if !t.Reset(time.Second) {
			<-t.C
		}
	}
}

func overInt(t *time.Timer) {
	for range 3 {
		if !t.Reset(time.Second) {
			<-t.C
		}
	}
	for _, value := range pairs() {
		println(value)
	}
}
`

func TestSSARulesRunOnceInsideRangeOverFuncBodies(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/rangeoverfunc\n\ngo 1.25.0\n",
	)
	writeFixture(t, filepath.Join(root, "sample.go"), rangeOverFuncLoops)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	overrides := make(map[string]rules.Severity)
	for _, id := range registry.IDs() {
		metadata, _ := registry.Metadata(id)
		if metadata.Requirement == rules.RequireSSA {
			overrides[id] = rules.SeverityWarn
		}
	}
	if len(overrides) < 16 {
		t.Fatalf("SSA rules = %d", len(overrides))
	}
	result, err := analysis.RunPackages(
		context.Background(),
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: overrides,
			SourceGoVersion: "go1.25",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.LoadDiagnostics) != 0 || len(result.Files) != 1 {
		t.Fatalf("range-over-func result = %#v", result)
	}
	seen := make(map[string]bool)
	got := make([]string, 0)
	for _, diagnostic := range result.Files[0].Diagnostics {
		key := fmt.Sprintf(
			"%s %d:%d %s",
			diagnostic.RuleID,
			diagnostic.Range.Start,
			diagnostic.Range.End,
			diagnostic.Message,
		)
		if seen[key] {
			t.Fatalf("diagnostic reported twice: %s", key)
		}
		seen[key] = true
		got = append(
			got,
			diagnostic.RuleID +
				" " +
				rangeOverFuncLoops[diagnostic.Range.Start:diagnostic.Range.End],
		)
	}
	// typedNil's failure is declared outside the loop, so the yield function
	// reads it through a captured variable, which typed-nil-error-return
	// does not follow, as for a function literal.
	want := []string{
		"loop-condition-unchanged j < 3",
		"overwritten-error err",
		"ineffective-assignment count",
		"nil-error-wrap err",
		"narrowing-integer-conversion int8(value)",
		"dangerous-remove-all os.RemoveAll(os.TempDir())",
		"failed-type-assertion-value value",
		"map-key-conversion-not-inlined string(name)",
		"overlapping-encoder-slices buffer",
		"finalizer-captures-object runtime.SetFinalizer(value, func(*resource) { value.Close() })",
		"overwritten-parameter value",
		"nilness *",
		"timer-reset-result t.Reset(time.Second)",
		"typed-nil-error-return failure",
		"timer-reset-result t.Reset(time.Second)",
		"timer-reset-result t.Reset(time.Second)",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("range-over-func diagnostics = %q", got)
	}
}

func TestNarrowingIntegerConversionIgnoresEnclosingChecksInRangeOverFuncBody(t *testing.T) {
	t.Parallel()

	input := `package sample

import "iter"

func use(int8) {}

func overIterator(seq iter.Seq[int], n int) {
	if n < 0 || n > 127 {
		return
	}
	for range seq {
		use(int8(n))
	}
}

func inLiteral(n int) {
	if n < 0 || n > 127 {
		return
	}
	func() { use(int8(n)) }()
}

func overSlice(values []int, n int) {
	if n < 0 || n > 127 {
		return
	}
	for range values {
		use(int8(n))
	}
}
`
	result := runOnePedanticRule(t, "narrowing-integer-conversion", input)
	functions := []string{"func overIterator", "func inLiteral"}
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != len(functions) {
		t.Fatalf("narrowing-integer-conversion result = %#v", result)
	}
	for index, diagnostic := range result.Files[0].Diagnostics {
		body := strings.Index(input, functions[index])
		start := body + strings.Index(input[body:], "int8(n)")
		if diagnostic.RuleID != "narrowing-integer-conversion" ||
			diagnostic.Range.Start != start ||
			diagnostic.Range.End != start + len("int8(n)") {
			t.Fatalf(
				"narrowing-integer-conversion diagnostic[%d] = %#v",
				index,
				diagnostic,
			)
		}
	}
}

func TestTimerResetResultKeepsEnclosingFindingsBesideRangeOverFuncBody(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"iter"
	"time"
)

func around(seq iter.Seq[int], t *time.Timer) {
	if !t.Reset(time.Second) {
		<-t.C
	}
	for range seq {
		if !t.Reset(2 * time.Second) {
			<-t.C
		}
	}
	if !t.Reset(3 * time.Second) {
		<-t.C
	}
}
`
	result := runOnePedanticRule(t, "timer-reset-result", input)
	calls := []string{
		"t.Reset(time.Second)",
		"t.Reset(2 * time.Second)",
		"t.Reset(3 * time.Second)",
	}
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != len(calls) {
		t.Fatalf("timer-reset-result result = %#v", result)
	}
	for index, diagnostic := range result.Files[0].Diagnostics {
		start := strings.Index(input, calls[index])
		if diagnostic.Range.Start != start ||
			diagnostic.Range.End != start + len(calls[index]) {
			t.Fatalf("timer-reset-result diagnostic[%d] = %#v", index, diagnostic)
		}
	}
}
