package rulecatalog_test

import (
	"context"
	"fmt"
	"go/ast"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

func TestChannelBufferSizeReportsConstantBuffersAboveOne(t *testing.T) {
	t.Parallel()

	input := `package sample

const queue = 8

type events chan string

func sizes(n int) {
	_ = make(chan int, 2)
	_ = make(chan struct{}, 64)
	_ = make(chan int, queue)
	_ = make(events, 3)
	_ = make(chan<- int, 1 << 4)

	_ = make(chan int)
	_ = make(chan int, 0)
	_ = make(chan int, 1)
	_ = make(chan int, 1 << 0)
	_ = make(chan int, n)
	_ = make(chan int, len("ab"))
	_ = make([]int, 5)
	_ = make(map[string]int, 5)
}

func generic[C ~chan int]() C {
	return make(C, 4)
}

func shadowed() {
	make := func(_ chan int, size int) int { return size }
	_ = make(nil, 5)
}
`
	result := runRulesOnSource(t, input, "channel-buffer-size")
	want := []string{"2", "64", "queue", "3", "1 << 4", "len(\"ab\")", "4"}
	diagnostics := result.Files[0].Diagnostics
	got := make([]string, 0, len(diagnostics))
	for _, diagnostic := range diagnostics {
		got = append(got, input[diagnostic.Range.Start:diagnostic.Range.End])
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("channel-buffer-size spans = %q, want %q", got, want)
	}
	if diagnostics[2].Message != "channel buffer size is 8, not zero or one" ||
		diagnostics[2].Help !=
			"use an unbuffered channel or a buffer of one, or record why this size is right" {
		t.Fatalf("channel-buffer-size diagnostic = %#v", diagnostics[2])
	}
}

func TestChannelParameterDirectionReportsOneWayUses(t *testing.T) {
	t.Parallel()

	input := `package sample

type stream chan int

func produce(out chan int, values []int) {
	for _, value := range values {
		out <- value
	}
	close(out)
}

func consume(in chan int) (total int) {
	for value := range in {
		total += value
	}
	return total
}

func both(in, out chan string, done chan struct{}) {
	select {
	case value := <-in:
		out <- value
	case <-done:
	}
}

func measure(in chan int) int {
	if in == nil || nil == in {
		return 0
	}
	_, ok := <-in
	_ = ok
	return len(in) + cap(in)
}

func inLiteral(out chan error) {
	go func() { out <- nil }()
}

// Near misses.

func alreadyDirected(out chan<- int, in <-chan int) {
	out <- <-in
}

func sendAndReceive(ch chan int) {
	ch <- 1
	<-ch
}

func passedOn(ch chan int) {
	produce(ch, nil)
}

func assigned(ch chan int) {
	ch = nil
	<-ch
}

func receiveAndClose(ch chan int) {
	<-ch
	close(ch)
}

func returned(ch chan int) chan int {
	<-ch
	return ch
}

func named(ch stream) {
	ch <- 1
}

func unused(_ chan int, ignored chan int) {}

func compared(a, b chan int) bool {
	<-a
	<-b
	return a == b
}

var handler func(chan int) = sink

func sink(ch chan int) {
	ch <- 1
}

type worker struct{}

func (worker) Run(ch chan int) {
	ch <- 1
}

func literal() {
	_ = func(ch chan int) { ch <- 1 }
}

func generic[T any](ch chan T, value T) {
	ch <- value
}

func pair[K, V any](ch chan K, key K, _ V) {
	ch <- key
}

func instantiate(ch chan int, keys chan int) {
	generic[int](ch, 1)
	pair[int, string](keys, 1, "")
}

func captured(ch chan int) func() chan int {
	return func() chan int { return ch }
}
`
	got, want := channelDirectionFindings(t, input)
	want = []string{
		"out chan int|parameter out is only sent on, so declare it chan<- int|out chan<- int",
		"in chan int|parameter in is only received from, so declare it <-chan int|in <-chan int",
		"in, out chan string|parameter in is only received from, so declare it <-chan string|",
		"in, out chan string|parameter out is only sent on, so declare it chan<- string|",
		"done chan struct{}|parameter done is only received from, so declare it <-chan struct{}|done <-chan struct{}",
		"in chan int|parameter in is only received from, so declare it <-chan int|in <-chan int",
		"out chan error|parameter out is only sent on, so declare it chan<- error|out chan<- error",
		"ch chan T|parameter ch is only sent on, so declare it chan<- T|ch chan<- T",
		"ch chan K|parameter ch is only sent on, so declare it chan<- K|ch chan<- K",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf(
			"channel-parameter-direction =\n%s\nwant\n%s",
			strings.Join(got, "\n"),
			strings.Join(want, "\n"),
		)
	}
}

// channelDirectionFindings returns each finding as its field source, message
// and the field source after its suggestion fix, empty when none is offered.
func channelDirectionFindings(t *testing.T, input string) (got, want []string) {
	t.Helper()
	result := runChannelDirection(t, map[string]string{"sample.go": input}, true)
	for _, diagnostic := range result.Files[0].Diagnostics {
		field := input[diagnostic.Range.Start:diagnostic.Range.End]
		fixed := ""
		if len(diagnostic.Fixes) == 1 {
			fix := diagnostic.Fixes[0]
			if fix.Name != "declare-channel-direction" ||
				fix.Safety != rules.FixSuggestion ||
				len(fix.Edits) != 1 {
				t.Fatalf("channel-parameter-direction fix = %#v", fix)
			}
			edit := fix.Edits[0]
			fixed = input[diagnostic.Range.Start:edit.Range.Start] +
				edit.NewText +
				input[edit.Range.End:diagnostic.Range.End]
		}
		got = append(got, field + "|" + diagnostic.Message + "|" + fixed)
	}
	return got, nil
}

func TestChannelRulesRejectUnexpectedInput(t *testing.T) {
	t.Parallel()

	size := rules.NewChannelBufferSizeRule().(rules.TypesRule)
	if _, err := size.RunTypes(nil, &ast.CallExpr{}); err == nil {
		t.Fatal("channel-buffer-size accepted a missing context")
	}
	direction := rules.NewChannelParameterDirectionRule().(rules.PackageRule)
	if _, err := direction.RunPackage(nil); err == nil {
		t.Fatal("channel-parameter-direction accepted a missing context")
	}
}

// runChannelDirection runs channel-parameter-direction over the files, with
// or without the package's test variant.
func runChannelDirection(t *testing.T, files map[string]string, tests bool) analysis.PackageResult {
	t.Helper()
	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/direction\n\ngo 1.25.0\n",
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
			Overrides: map[string]rules.Severity{
				"channel-parameter-direction": rules.SeverityWarn,
			},
			SourceGoVersion: "go1.25",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			Tests: tests,
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.LoadDiagnostics) != 0 != strings.Contains(files["sample_test.go"], "broken") {
		t.Fatalf("channel-parameter-direction load = %#v", result.LoadDiagnostics)
	}
	return result
}

func TestChannelParameterDirectionSeesTestFilesBeforeFixing(t *testing.T) {
	t.Parallel()

	source := `package sample

func produce(out chan int) {
	out <- 1
}

func consume(in chan int) int {
	return <-in
}
`
	inPackage := `package sample

import "testing"

var cases = []func(chan int){produce}

func TestCases(t *testing.T) { _ = cases }
`
	tagged := `//go:build integration

package sample

var tagged = []func(chan int) int{consume}
`
	findings := func(result analysis.PackageResult) []string {
		got := make([]string, 0)
		for _, file := range result.Files {
			for _, diagnostic := range file.Diagnostics {
				got = append(
					got,
					fmt.Sprintf(
						"%s|%d",
						diagnostic.Message,
						len(diagnostic.Fixes),
					),
				)
			}
		}
		return got
	}
	// The test file uses produce as a value, so only consume is reported,
	// with its fix.
	got := findings(
		runChannelDirection(
			t,
			map[string]string{"sample.go": source, "sample_test.go": inPackage},
			true,
		),
	)
	want := []string{"parameter in is only received from, so declare it <-chan int|1"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("with tests = %q, want %q", got, want)
	}
	// Without the test variant the test file is unseen, so both are
	// reported and neither offers a fix.
	got = findings(
		runChannelDirection(
			t,
			map[string]string{"sample.go": source, "sample_test.go": inPackage},
			false,
		),
	)
	want = []string{
		"parameter out is only sent on, so declare it chan<- int|0",
		"parameter in is only received from, so declare it <-chan int|0",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("without tests = %q, want %q", got, want)
	}
	// A test file the build excludes may use the function as a value, so the
	// fix is withheld.
	got = findings(
		runChannelDirection(
			t,
			map[string]string{
				"sample.go": source,
				"sample_test.go": inPackage,
				"tagged_test.go": tagged,
			},
			true,
		),
	)
	want = []string{"parameter in is only received from, so declare it <-chan int|0"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("with an excluded test file = %q, want %q", got, want)
	}
	// A non-test file the build excludes may use the function as a value,
	// so the fix is withheld.
	got = findings(
		runChannelDirection(
			t,
			map[string]string{
				"sample.go": source,
				"sample_test.go": inPackage,
				"integration.go": "//go:build integration\n\npackage sample\n\nvar tagged = []func(chan int) int{consume}\n",
			},
			true,
		),
	)
	want = []string{"parameter in is only received from, so declare it <-chan int|0"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("with an excluded package file = %q, want %q", got, want)
	}
	// An ill-typed test variant may have lost the value use, so nothing is
	// reported.
	got = findings(
		runChannelDirection(
			t,
			map[string]string{
				"sample.go": source,
				"sample_test.go": "package sample\n\nfunc broken() { var value string = 1; _ = value }\n",
			},
			true,
		),
	)
	if len(got) != 0 {
		t.Fatalf("with an ill-typed test variant = %q", got)
	}
}
