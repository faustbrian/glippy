package analysis_test

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rules"
)

// TestReceiverSummariesLeaveCyclesUnknown covers methods that reach each
// other through calls, method values or parameters, or call themselves.
// Every member of such a cycle is unknown, whichever method is declared,
// and so summarized, first.
func TestReceiverSummariesLeaveCyclesUnknown(t *testing.T) {
	t.Parallel()

	header := "package project\n\nimport \"time\"\n\ntype conn struct{ count int }\n\n" +
		"func (*conn) Close() error { return nil }\nvar _ = time.Second\n"
	ring := make([]string, 8)
	for index := range ring {
		ring[index] = fmt.Sprintf(
			"func (c *conn) d%d() { c.d%d() }\n",
			index,
			(index + 1) % len(ring),
		)
	}
	for _, cycle := range
		[]struct {
			methods []string
			declarations []string
		}{
			{
				[]string{"skip"},
				[]string{
					"func (c *conn) skip() {\n\tif c.count > 0 { c.skip() }\n}\n",
				},
			},
			{
				[]string{"A", "B"},
				[]string{
					"func (c *conn) noop() {}\n",
					"func (c *conn) A() {\n\tc.helper()\n\tc.B()\n}\n",
					"func (c *conn) B() { time.AfterFunc(time.Second, c.A) }\n",
					"func (c *conn) helper() { time.AfterFunc(time.Second, c.noop) }\n",
				},
			},
			{
				[]string{"recycle"},
				[]string{
					"func (c *conn) recycle() error {\n\tif c.count > 0 { _ = c.recycle() }\n\treturn c.Close()\n}\n",
				},
			},
			{
				[]string{"ping", "pong"},
				[]string{
					"func (c *conn) ping() {\n\tif c.count > 0 { c.pong() }\n}\n",
					"func (c *conn) pong() { c.ping() }\n",
				},
			},
			{
				[]string{"reconnect"},
				[]string{
					"func (c *conn) reconnect() { retry(c) }\n",
					"func retry(c *conn) {\n\tif c.count < 3 { c.reconnect() }\n}\n",
				},
			},
			{
				[]string{"reconnect", "schedule"},
				[]string{
					"func (c *conn) reconnect() {\n\tc.count++\n\tc.schedule()\n}\n",
					"func (c *conn) schedule() { time.AfterFunc(time.Second, c.reconnect) }\n",
				},
			},
			{[]string{"d0", "d3", "d7"}, ring},
			{
				[]string{"a", "b"},
				[]string{
					"func (c *conn) a() { time.AfterFunc(time.Second, c.b) }\n",
					"func (c *conn) b() { helper(c) }\n",
					"func helper(c *conn) { c.a() }\n",
				},
			},
		} {
		inspect := "func inspect(c *conn) {\n"
		for _, name := range cycle.methods {
			inspect += "\tc." + name + "()\n"
		}
		inspect += "}\n"
		reversed := slices.Clone(cycle.declarations)
		slices.Reverse(reversed)
		for _, declarations := range [][]string{cycle.declarations, reversed} {
			source := header + strings.Join(declarations, "") + inspect
			summaries := receiverEffects(t, source)
			for _, name := range cycle.methods {
				if summary := summaries[name]; summary.Known {
					t.Errorf(
						"%s summary = %#v, want unknown in\n%s",
						name,
						summary,
						source,
					)
				}
			}
		}
	}
}

// TestReceiverSummariesEndAfterUnknownCallsOnlyWhenEnded covers a method's
// own receiver passing a call whose summary is unknown: a later Close still
// ends it, but a path that returns without an end leaves it unknown, since
// the call may have ended it.
func TestReceiverSummariesEndAfterUnknownCallsOnlyWhenEnded(t *testing.T) {
	t.Parallel()

	summaries := receiverEffects(
		t,
		`package project

import "time"

type conn struct{ count int }

func (c *conn) Mixed() int { return pick(c.drainCount(), c.size()) }
func pick(first, second int) int { return first + second }
func (c *conn) drainCount() int {
	if c.count > 0 { return c.drainCount() }
	return 0
}
func (c *conn) size() int { return c.count }
func (*conn) Close() error { return nil }
func (c *conn) Finish() error {
	c.drain()
	return c.Close()
}
func (c *conn) FinishLater(stop bool) {
	c.drain()
	if stop { return }
	c.count++
}
func (c *conn) drain() {
	if c.count > 0 { c.drain() }
}
func (c *conn) FinishAfterBranch() error {
	c.drain()
	if c.count > 0 { c.count-- }
	return c.Close()
}
func (c *conn) FinishWithoutClose() { c.drain() }

type group []*conn

func (g group) CloseAll() {
	for _, item := range g {
		item.drain()
		_ = item.Close()
	}
}
func (g group) DrainAll() {
	for _, item := range g { item.drain() }
}
func (c *conn) serve() {
	for { c.drain() }
}
func (c *conn) Start() { time.AfterFunc(0, c.serve) }

func inspect(c *conn) {
	c.Finish()
	c.FinishAfterBranch()
	c.FinishWithoutClose()
	group(nil).CloseAll()
	group(nil).DrainAll()
	c.serve()
	c.Start()
	c.FinishLater(true)
	c.Mixed()
}
`,
	)
	for _, name := range []string{"Finish", "FinishAfterBranch", "CloseAll"} {
		if summary := summaries[name]; !summary.GuaranteesAny(rules.ParameterEffectClose) {
			t.Errorf("%s summary = %#v, want a close", name, summary)
		}
	}
	if summary := summaries["Start"]; !summary.GuaranteesAny(rules.ParameterEffectTransfer) {
		t.Errorf("Start summary = %#v, want a hand-off", summary)
	}
	for _, name := range
		[]string{"FinishWithoutClose", "FinishLater", "Mixed", "serve", "DrainAll"} {
		if summary := summaries[name]; summary.Known {
			t.Errorf("%s summary = %#v, want unknown", name, summary)
		}
	}
}

// TestReceiverSummariesKeepCopiesAmbiguousPastUnknownCalls covers a copy
// that calls a method whose summary is unknown: unlike the method's own
// receiver, the copy stays ambiguous, so the receiver is handed off.
func TestReceiverSummariesKeepCopiesAmbiguousPastUnknownCalls(t *testing.T) {
	t.Parallel()

	summaries := receiverEffects(
		t,
		`package project

type walker []byte

func (walker) Close() error { return nil }
func (w walker) step() {
	if len(w) > 0 { w.step() }
}
func (w *walker) CopyStep() {
	copied := *w
	copied.step()
}

func inspect(w *walker) {
	w.CopyStep()
}
`,
	)
	if summary := summaries["CopyStep"]; !summary.GuaranteesAny(rules.ParameterEffectTransfer) {
		t.Errorf("CopyStep summary = %#v, want a hand-off", summary)
	}
}

// TestReceiverSummariesSolveDenseCyclesOnce covers twelve methods that all
// dispatch to each other: each summary is computed once, so the number of
// walks stays linear in the methods, and every member is unknown. It is not
// parallel because the step hook is package-wide.
func TestReceiverSummariesSolveDenseCyclesOnce(t *testing.T) {
	var mutex sync.Mutex
	walks := 0
	restore := analysis.SetSummaryWalkSteps(
		func(int, int) {
			mutex.Lock()
			defer mutex.Unlock()
			walks++
		},
	)
	defer restore()
	var source strings.Builder
	source.WriteString(
		"package project\n\ntype conn struct{}\n\nfunc (*conn) Close() error { return nil }\n",
	)
	for method := range 12 {
		fmt.Fprintf(&source, "func (c *conn) m%d(n int) {\n\tswitch n {\n", method)
		for target := range 12 {
			fmt.Fprintf(&source, "\tcase %d:\n\t\tc.m%d(n - 1)\n", target, target)
		}
		source.WriteString("\t}\n}\n")
	}
	source.WriteString("func inspect(c *conn) {\n\tc.m0(1)\n\tc.m11(1)\n}\n")
	summaries := receiverEffects(t, source.String())
	t.Logf("dense cycle took %d walks", walks)
	if walks > 4 * 14 {
		t.Errorf("dense cycle took %d walks, want at most four per function", walks)
	}
	for _, name := range []string{"m0", "m11"} {
		if summary := summaries[name]; summary.Known {
			t.Errorf("%s summary = %#v, want unknown", name, summary)
		}
	}
}

// TestReceiverSummariesFollowLongTaintedPathsLinearly covers a method that
// passes an unknown call, runs through a long chain of branches and then
// closes its receiver: the path still ends, and every walk takes a number
// of steps linear in its blocks. It is not parallel because the step hook
// is package-wide.
func TestReceiverSummariesFollowLongTaintedPathsLinearly(t *testing.T) {
	var mutex sync.Mutex
	var largest, largestSteps int
	restore := analysis.SetSummaryWalkSteps(
		func(blocks, steps int) {
			mutex.Lock()
			defer mutex.Unlock()
			if steps > 8 * blocks {
				t.Errorf("walk of %d blocks took %d steps", blocks, steps)
			}
			if blocks > largest {
				largest, largestSteps = blocks, steps
			}
		},
	)
	defer restore()
	var source strings.Builder
	source.WriteString(
		"package project\n\ntype conn struct{ count int }\n\n" +
			"func (*conn) Close() error { return nil }\n" +
			"func (c *conn) drain() {\n\tif c.count > 0 { c.drain() }\n}\n" +
			"func (c *conn) Finish() error {\n\tc.drain()\n",
	)
	for branch := range 2000 {
		fmt.Fprintf(&source, "\tif c.count > %d { c.count-- }\n", branch)
	}
	source.WriteString("\treturn c.Close()\n}\nfunc inspect(c *conn) {\n\tc.Finish()\n}\n")
	summaries := receiverEffects(t, source.String())
	if largest < 2000 {
		t.Fatalf("largest walk covered %d blocks, want the whole chain", largest)
	}
	t.Logf("walk of %d blocks took %d steps", largest, largestSteps)
	if summary := summaries["Finish"]; !summary.GuaranteesAny(rules.ParameterEffectClose) {
		t.Errorf("Finish summary = %#v, want a close", summary)
	}
}

// TestReceiverSummariesEndTaintedPathsOnlyAtProcessExits covers a method's
// own receiver passing an unknown call and then stopping. Only a call that
// ends the process ends the path, and it records a possible hand-off, so
// a method value of such a method is not a borrow; leaving the goroutine
// or the test, any panic and a range-body branch without a target leave
// the summary unknown.
func TestReceiverSummariesEndTaintedPathsOnlyAtProcessExits(t *testing.T) {
	t.Parallel()

	summaries := receiverEffects(
		t,
		`package project

import (
	"log"
	"os"
	"runtime"
	"syscall"
	"testing"
	"time"
)

type conn struct {
	count int
	logger *log.Logger
}

func (c *conn) drain() {
	if c.count > 0 { c.drain() }
}
func (c *conn) FinishByExit() {
	c.drain()
	os.Exit(1)
}
func (c *conn) FinishByPanic() {
	c.drain()
	panic("stop")
}
func (*conn) Close() error { return nil }
func (c *conn) CloseThenExit() {
	c.drain()
	_ = c.Close()
	os.Exit(1)
}
func (c *conn) ScheduleExit() { time.AfterFunc(time.Second, c.FinishByExit) }
func (c *conn) FinishBySyscallExit() {
	c.drain()
	syscall.Exit(1)
}
func (c *conn) FinishByFatal() {
	c.drain()
	if c.count > 0 { log.Fatal("stop") }
	log.Fatalf("stop %d", c.count)
}
func (c *conn) FinishByLoggerFatal() {
	c.drain()
	c.logger.Fatalln("stop")
}
func (c *conn) ExitOrReturn(stop bool) {
	c.drain()
	if stop { os.Exit(1) }
}
func (c *conn) ServeWithPid() {
	for {
		c.drain()
		os.Getpid()
	}
}
func (c *conn) FinishByGoexit() {
	c.drain()
	runtime.Goexit()
}
func (c *conn) FailNowWith(t *testing.T) {
	c.drain()
	t.FailNow()
}
func (c *conn) SkipWith(t *testing.T) {
	c.drain()
	t.Skip("stop")
}
func (c *conn) FatalWith(t *testing.T) {
	c.drain()
	t.Fatal("stop")
}
func (c *conn) PanicRecovered() {
	defer func() { _ = recover() }()
	c.drain()
	panic("stop")
}
func (c *conn) PanicDeferred() {
	defer log.Println("stopped")
	c.drain()
	panic("stop")
}
func (c *conn) FinishByLogPanic() {
	c.drain()
	log.Panic("stop")
}

type group []*conn

func (g group) DrainBreak() {
	for _, item := range g {
		item.drain()
		break
	}
}
func (g group) DrainContinue() {
	for _, item := range g {
		item.drain()
		continue
	}
}

func inspect(c *conn, t *testing.T) {
	c.FinishByExit()
	c.FinishByPanic()
	c.ScheduleExit()
	c.CloseThenExit()
	c.FinishBySyscallExit()
	c.FinishByFatal()
	c.FinishByLoggerFatal()
	c.ExitOrReturn(true)
	c.ServeWithPid()
	c.FinishByGoexit()
	c.FailNowWith(t)
	c.SkipWith(t)
	c.FatalWith(t)
	c.PanicRecovered()
	c.PanicDeferred()
	c.FinishByLogPanic()
	group(nil).DrainBreak()
	group(nil).DrainContinue()
}
`,
	)
	exit := rules.ParameterEffectSummary{Known: true, Kinds: rules.ParameterEffectTransfer}
	for _, name := range
		[]string{
			"FinishByExit",
			"FinishBySyscallExit",
			"FinishByFatal",
			"FinishByLoggerFatal",
		} {
		if summary := summaries[name]; summary != exit {
			t.Errorf("%s summary = %#v, want a possible hand-off", name, summary)
		}
	}
	if summary := summaries["CloseThenExit"];
		summary !=
			(rules.ParameterEffectSummary{
				Known: true,
				Always: true,
				Kinds: rules.ParameterEffectClose,
				GuaranteedKinds: rules.ParameterEffectClose,
			}) {
		t.Errorf("CloseThenExit summary = %#v, want only a close", summary)
	}
	if summary := summaries["ScheduleExit"];
		!summary.GuaranteesAny(rules.ParameterEffectTransfer) {
		t.Errorf("ScheduleExit summary = %#v, want a hand-off", summary)
	}
	for _, name := range
		[]string{
			"FinishByPanic",
			"ExitOrReturn",
			"ServeWithPid",
			"FinishByGoexit",
			"FailNowWith",
			"SkipWith",
			"FatalWith",
			"PanicRecovered",
			"PanicDeferred",
			"FinishByLogPanic",
			"DrainBreak",
			"DrainContinue",
		} {
		if summary := summaries[name]; summary.Known {
			t.Errorf("%s summary = %#v, want unknown", name, summary)
		}
	}
}

// TestReceiverSummariesScanAssignedFieldsOnce covers a method that closes a
// field of its receiver in each of a long chain of branches and then closes
// the receiver: the walk scans the method for assigned fields once, not at
// each field end, so it stays linear in its blocks. It is not parallel
// because the step hook is package-wide.
func TestReceiverSummariesScanAssignedFieldsOnce(t *testing.T) {
	var mutex sync.Mutex
	var largest, largestSteps int
	restore := analysis.SetSummaryWalkSteps(
		func(blocks, steps int) {
			mutex.Lock()
			defer mutex.Unlock()
			if steps > 8 * blocks {
				t.Errorf("walk of %d blocks took %d steps", blocks, steps)
			}
			if blocks > largest {
				largest, largestSteps = blocks, steps
			}
		},
	)
	defer restore()
	var source strings.Builder
	source.WriteString(
		"package project\n\nimport \"os\"\n\n" +
			"type conn struct {\n\tn int\n\tfile *os.File\n}\n\n" +
			"func (*conn) Close() error { return nil }\n" +
			"func (c *conn) Finish() error {\n",
	)
	for branch := range 2000 {
		fmt.Fprintf(&source, "\tif c.n > %d { _ = c.file.Close() }\n", branch)
	}
	source.WriteString("\treturn c.Close()\n}\nfunc inspect(c *conn) {\n\tc.Finish()\n}\n")
	summaries := receiverEffects(t, source.String())
	if largest < 2000 {
		t.Fatalf("largest walk covered %d blocks, want the whole chain", largest)
	}
	t.Logf("walk of %d blocks took %d steps", largest, largestSteps)
	if summary := summaries["Finish"]; !summary.GuaranteesAny(rules.ParameterEffectClose) {
		t.Errorf("Finish summary = %#v, want a close", summary)
	}
}

// TestReceiverSummariesEndTaintedPathsAtProcessExitingWrappers covers a
// method's own receiver passing an unknown call and then calling a
// function that never returns. A wrapper ends the path only when every
// path through it exits the process, directly or through another such
// wrapper, whether it is local or imported with its facts; it records
// the same possible hand-off as a direct exit, so a method value of the
// method still hands the receiver off. A wrapper that panics, recovers,
// leaves the goroutine or the test, serves forever on some path or
// returns on some path leaves the summary unknown.
func TestReceiverSummariesEndTaintedPathsAtProcessExitingWrappers(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeTypesFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/project\n\ngo 1.26.0\n",
	)
	writeTypesFixture(
		t,
		filepath.Join(root, "stop", "stop.go"),
		`package stop

import (
	"log"
	"os"
)

func Die(message string) {
	log.Print(message)
	os.Exit(1)
}

func Fail(message string) { panic(message) }

type Logger struct{ inner *log.Logger }

func (l *Logger) Fatal(message string) { l.inner.Fatal(message) }
`,
	)
	writeTypesFixture(
		t,
		filepath.Join(root, "project.go"),
		`package project

import (
	"os"
	"runtime"
	"testing"
	"time"

	"example.com/project/stop"
)

type conn struct {
	count int
	logger *stop.Logger
}

func (c *conn) drain() {
	if c.count > 0 { c.drain() }
}

func die(message string) {
	if message == "" {
		os.Exit(2)
	}
	println(message)
	os.Exit(1)
}
func dieVia(message string) { die(message) }
func dieAfter(count int) {
	for index := 0; index < count; index++ { println(index) }
	stop.Die("stop")
}
func fail(message string) { panic(message) }
func failRecovered() {
	defer func() { _ = recover() }()
	panic("stop")
}
func exitOrPanic(stop bool) {
	if stop { os.Exit(1) }
	panic("stop")
}
func exitOrGoexit(stop bool) {
	if stop { os.Exit(1) }
	runtime.Goexit()
}
func exitOrServe(stop bool) {
	if stop { os.Exit(1) }
	for { println() }
}
func exitOrReturn(stop bool) {
	if stop { os.Exit(1) }
}
func fatalWith(t *testing.T) { t.Fatal("stop") }
func exitInGoroutine() {
	go os.Exit(1)
	select {}
}

var exitFunction = os.Exit

func exitThroughValue() { exitFunction(1) }

type exiter interface{ Exit(code int) }

func exitThroughInterface(target exiter) { target.Exit(1) }
func deferThenExit() {
	defer println("stopped")
	os.Exit(1)
}

func (c *conn) FinishByDie() {
	c.drain()
	die("stop")
}
func (c *conn) FinishByDieVia() {
	c.drain()
	dieVia("stop")
}
func (c *conn) FinishByDieAfter() {
	c.drain()
	dieAfter(c.count)
}
func (c *conn) FinishByImportedDie() {
	c.drain()
	stop.Die("stop")
}
func (c *conn) FinishByImportedLogger() {
	c.drain()
	c.logger.Fatal("stop")
}
func (c *conn) dieLater() {
	c.drain()
	die("stop")
}
func (c *conn) ScheduleDie() { time.AfterFunc(time.Second, c.dieLater) }
func (c *conn) FinishByFail() {
	c.drain()
	fail("stop")
}
func (c *conn) FinishByImportedFail() {
	c.drain()
	stop.Fail("stop")
}
func (c *conn) FinishByFailRecovered() {
	c.drain()
	failRecovered()
}
func (c *conn) FinishByExitOrPanic() {
	c.drain()
	exitOrPanic(true)
}
func (c *conn) FinishByExitOrGoexit() {
	c.drain()
	exitOrGoexit(true)
}
func (c *conn) FinishByExitOrServe() {
	c.drain()
	exitOrServe(true)
}
func (c *conn) FinishByExitOrReturn() {
	c.drain()
	exitOrReturn(true)
}
func (c *conn) FatalWith(t *testing.T) {
	c.drain()
	fatalWith(t)
}
func (c *conn) FinishByExitInGoroutine() {
	c.drain()
	exitInGoroutine()
}
func (c *conn) FinishByExitThroughValue() {
	c.drain()
	exitThroughValue()
}
func (c *conn) FinishByExitThroughInterface(target exiter) {
	c.drain()
	exitThroughInterface(target)
}
func (c *conn) FinishByDeferThenExit() {
	c.drain()
	deferThenExit()
}

func inspect(c *conn, t *testing.T) {
	c.FinishByDie()
	c.FinishByDieVia()
	c.FinishByDieAfter()
	c.FinishByImportedDie()
	c.FinishByImportedLogger()
	c.ScheduleDie()
	c.FinishByFail()
	c.FinishByImportedFail()
	c.FinishByFailRecovered()
	c.FinishByExitOrPanic()
	c.FinishByExitOrGoexit()
	c.FinishByExitOrServe()
	c.FinishByExitOrReturn()
	c.FatalWith(t)
	c.FinishByExitInGoroutine()
	c.FinishByExitThroughValue()
	c.FinishByExitThroughInterface(nil)
	c.FinishByDeferThenExit()
}
`,
	)
	summaries := loadedReceiverEffects(t, root)
	exit := rules.ParameterEffectSummary{Known: true, Kinds: rules.ParameterEffectTransfer}
	for _, name := range
		[]string{
			"FinishByDie",
			"FinishByDieVia",
			"FinishByDieAfter",
			"FinishByImportedDie",
			"FinishByImportedLogger",
		} {
		if summary := summaries[name]; summary != exit {
			t.Errorf("%s summary = %#v, want a possible hand-off", name, summary)
		}
	}
	if summary := summaries["ScheduleDie"];
		!summary.GuaranteesAny(rules.ParameterEffectTransfer) {
		t.Errorf("ScheduleDie summary = %#v, want a hand-off", summary)
	}
	for _, name := range
		[]string{
			"FinishByFail",
			"FinishByImportedFail",
			"FinishByFailRecovered",
			"FinishByExitOrPanic",
			"FinishByExitOrGoexit",
			"FinishByExitOrServe",
			"FinishByExitOrReturn",
			"FatalWith",
			"FinishByExitInGoroutine",
			"FinishByExitThroughValue",
			"FinishByExitThroughInterface",
			"FinishByDeferThenExit",
		} {
		if summary := summaries[name]; summary.Known {
			t.Errorf("%s summary = %#v, want unknown", name, summary)
		}
	}
}
