package rulecatalog_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/source"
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

type flag bool

func named() {
	stopped := make(chan flag, 1)
	stopped <- true
	<-stopped
	_ = len(stopped)
}

func reassigned() {
	var restart chan bool
	restart = make(chan bool, 1)
	restart <- true
	<-restart
}

func literal() {
	w := worker{quit: make(chan bool, 1)}
	w.quit <- true
	<-w.quit
}

func listed() {
	var first, second = make(chan bool, 1), make(chan bool, 1)
	var third, fourth chan bool = make(chan bool), nil
	first <- true
	<-first
	second <- true
	<-second
	third <- true
	<-third
	fourth = third
	_ = fourth
}

func pair() (chan bool, chan bool) { return nil, nil }

func fromCall() {
	var left, right = pair()
	left <- true
	<-left
	right <- true
	<-right
}

func reset() {
	pause := make(chan bool, 1)
	pause <- true
	<-pause
	pause = nil
}

type pauser struct {
	pause chan bool
}

func pausers() {
	p := pauser{pause: nil}
	p.pause <- true
	<-p.pause
}

type pump struct {
	c chan bool
}

func pumps() {
	c := make(chan bool, 1)
	p := &pump{c}
	p.c <- true
	<-p.c
}

type valve struct {
	open chan bool
}

func valves() {
	v := valve{make(chan bool, 1)}
	v.open <- true
	<-v.open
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
		[]string{
			"10:quit",
			"30:done",
			"39:ready",
			"48:finished",
			"89:quiet",
			"97:stopped",
			"104:restart",
			"117:first",
			"117:second",
			"168:open",
		},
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

func TestValueSignalChannelReadsTheFileWithoutPackageSyntax(t *testing.T) {
	t.Parallel()

	input := "package sample\n\nfunc run() {\n\tdone := make(chan bool)\n\tgo func() { done <- true }()\n\t<-done\n}\n"
	file, err := source.Load("sample.go", []byte(input))
	if err != nil {
		t.Fatal(err)
	}
	fileSet := token.NewFileSet()
	syntax, err := parser.ParseFile(fileSet, "sample.go", input, parser.ParseComments)
	if err != nil {
		t.Fatal(err)
	}
	info := &types.Info{
		Defs: map[*ast.Ident]types.Object{},
		Uses: map[*ast.Ident]types.Object{},
		Types: map[ast.Expr]types.TypeAndValue{},
	}
	package_, err := (&types.Config{}).Check("sample", fileSet, []*ast.File{syntax}, info)
	if err != nil {
		t.Fatal(err)
	}
	rule := rules.NewValueSignalChannelRule().(rules.TypesRule)
	for _, packageSyntax := range []*rules.PackageSyntax{nil, rules.NewPackageSyntax(nil)} {
		ctx := rules.NewTypesContext(
			file,
			syntax,
			fileSet,
			"sample",
			package_,
			info,
			false,
			rules.OptionSet{},
			packageSyntax,
		)
		findings, err := rule.RunTypes(ctx, syntax)
		if err != nil ||
			len(findings) != 1 ||
			input[findings[0].Range.Start:findings[0].Range.End] != "done" {
			t.Fatalf("findings = %#v, %v", findings, err)
		}
	}
}
