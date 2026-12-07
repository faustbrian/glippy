package rulecatalog_test

import (
	"go/ast"
	"reflect"
	"strings"
	"testing"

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
	result := runRulesOnSource(t, input, "channel-parameter-direction")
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
	direction := rules.NewChannelParameterDirectionRule().(rules.TypesRule)
	if _, err := direction.RunTypes(nil, &ast.FuncDecl{}); err == nil {
		t.Fatal("channel-parameter-direction accepted a missing context")
	}
}
