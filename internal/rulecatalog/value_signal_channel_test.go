package rulecatalog_test

import (
	"go/ast"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

const valueSignalChannelInput = `package sample

import "time"

func work() {}

const stop = 1

type worker struct {
	quit chan bool
	results chan int
	Exported chan bool
}

func (w *worker) run() {
	for {
		select {
		case <-w.quit:
			return
		case w.results <- 1:
		}
	}
}

func (w *worker) stopNow() {
	w.quit <- true
}

func doneSignal() {
	done := make(chan bool)
	go func() {
		work()
		done <- true
	}()
	<-done
}

func counted() {
	var ready = make(chan int, 1)
	ready <- stop
	select {
	case <-ready:
	case <-time.After(time.Second):
	}
}

func closedOnly() {
	finished := make(chan bool)
	go func() {
		defer close(finished)
		work()
	}()
	for range finished {
	}
}

func valueUsed() bool {
	result := make(chan bool, 1)
	result <- true
	return <-result
}

func valueSent(flag bool) {
	result := make(chan bool, 1)
	result <- flag
	<-result
}

func passed(consume func(chan bool)) {
	signal := make(chan bool)
	consume(signal)
	signal <- true
}

func structSignal() {
	done := make(chan struct{})
	go func() { done <- struct{}{} }()
	<-done
}

func receivedInto() {
	ready := make(chan bool, 1)
	ready <- true
	value := <-ready
	_ = value
}

func closeOnly() {
	quiet := make(chan bool)
	close(quiet)
	<-quiet
}

func (w *worker) exported() {
	w.Exported <- true
	<-w.Exported
}
`

func TestValueSignalChannelReportsSignalOnlyChannels(t *testing.T) {
	t.Parallel()

	result := runOnePedanticRule(t, "value-signal-channel", valueSignalChannelInput)
	assertLineTexts(
		t,
		valueSignalChannelInput,
		result,
		"value-signal-channel",
		[]string{"10:quit", "30:done", "39:ready", "48:finished", "89:quiet"},
	)
	diagnostics := result.Files[0].Diagnostics
	if diagnostics[0].Message !=
		"quit carries only constant chan bool values that every receive discards, so it is a signal" ||
		diagnostics[0].Help != "make it a chan struct{} and close it or send struct{}{}" {
		t.Fatalf("value-signal-channel diagnostics = %#v", diagnostics)
	}
}

func TestValueSignalChannelRejectsUnexpectedInput(t *testing.T) {
	t.Parallel()

	rule := rules.NewValueSignalChannelRule().(rules.TypesRule)
	if _, err := rule.RunTypes(nil, &ast.File{}); err == nil {
		t.Fatal("accepted a missing context")
	}
}
