package rulecatalog_test

import (
	"path/filepath"
	"testing"
)

// TestResourceUsedAfterCloseJudgesDeferredArgumentsAtTheDefer covers code
// nested in a deferred call's arguments, which Go evaluates at the defer
// statement. An immediately invoked literal that rebinds the resource and a
// nested call given its address both run there, as they do in an immediate
// call, so a later Read is not reported. The deferred call itself runs only
// at return, so an address or literal passed straight to it, and a deferred
// literal, leave a Read before the return reported, even beside a nested
// call that does not touch it. A go statement may run
// its call at any time and stops the check either way.
func TestResourceUsedAfterCloseJudgesDeferredArgumentsAtTheDefer(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "go.mod"), "module example.com/deferred\n\ngo 1.26.0\n")
	writeFixture(
		t,
		filepath.Join(root, "helper", "helper.go"),
		`package helper

type Conn struct{ count int }

func Dial() (*Conn, error) { return &Conn{}, nil }
func (*Conn) Close() error { return nil }
func (conn *Conn) Read() (int, error) { return conn.count, nil }
`,
	)
	path := filepath.Join(root, "sample.go")
	sample := `package sample

import "example.com/deferred/helper"

func readAfterDeferredInvokedLiteral(
	run func(*helper.Conn),
	open func() *helper.Conn,
) error {
	conn, err := helper.Dial()
	if err != nil { return err }
	_ = conn.Close()
	defer run(func() *helper.Conn { conn = open(); return conn }())
	_, err = conn.Read()
	return err
}

func readAfterDeferredNestedAddress(
	run func(int),
	wrap func(**helper.Conn) int,
) error {
	conn, err := helper.Dial()
	if err != nil { return err }
	_ = conn.Close()
	defer run(wrap(&conn))
	_, err = conn.Read()
	return err
}

func readAfterDeferredFunctionFromAddress(wrap func(**helper.Conn) func()) error {
	conn, err := helper.Dial()
	if err != nil { return err }
	_ = conn.Close()
	defer wrap(&conn)()
	_, err = conn.Read()
	return err
}

func readAfterDeferredNestedHelper(run func(int), describe func(*helper.Conn) int) error {
	conn, err := helper.Dial()
	if err != nil { return err }
	_ = conn.Close()
	defer run(describe(conn))
	_, err = conn.Read()
	return err
}

func readAfterInvokedLiteral(
	run func(*helper.Conn),
	open func() *helper.Conn,
) error {
	conn, err := helper.Dial()
	if err != nil { return err }
	_ = conn.Close()
	run(func() *helper.Conn { conn = open(); return conn }())
	_, err = conn.Read()
	return err
}

func readAfterNestedAddress(run func(int), wrap func(**helper.Conn) int) error {
	conn, err := helper.Dial()
	if err != nil { return err }
	_ = conn.Close()
	run(wrap(&conn))
	_, err = conn.Read()
	return err
}

func readBeforeDeferredAddress(run func(**helper.Conn)) error {
	conn, err := helper.Dial()
	if err != nil { return err }
	_ = conn.Close()
	defer run(&conn)
	_, err = conn.Read() // want resource-used-after-close
	return err
}

func readBeforeDeferredLiteral(open func() *helper.Conn) error {
	conn, err := helper.Dial()
	if err != nil { return err }
	_ = conn.Close()
	defer func() { conn = open() }()
	_, err = conn.Read() // want resource-used-after-close
	return err
}

func readBeforeDeferredLiteralArgument(
	run func(func()),
	open func() *helper.Conn,
) error {
	conn, err := helper.Dial()
	if err != nil { return err }
	_ = conn.Close()
	defer run(func() { conn = open() })
	_, err = conn.Read() // want resource-used-after-close
	return err
}

func readBeforeDeferredLiteralBesideCall(
	run func(func(), int),
	open func() *helper.Conn,
	count func() int,
) error {
	conn, err := helper.Dial()
	if err != nil { return err }
	_ = conn.Close()
	defer run(func() { conn = open() }, count())
	_, err = conn.Read() // want resource-used-after-close
	return err
}

func readBeforeDeferredCompositeAddress(run func([]**helper.Conn)) error {
	conn, err := helper.Dial()
	if err != nil { return err }
	_ = conn.Close()
	defer run([]**helper.Conn{&conn})
	_, err = conn.Read() // want resource-used-after-close
	return err
}

func readAfterAsynchronousInvokedLiteral(
	run func(*helper.Conn),
	open func() *helper.Conn,
) error {
	conn, err := helper.Dial()
	if err != nil { return err }
	_ = conn.Close()
	go run(func() *helper.Conn { conn = open(); return conn }())
	_, err = conn.Read()
	return err
}

func readAfterAsynchronousNestedAddress(
	run func(int),
	wrap func(**helper.Conn) int,
) error {
	conn, err := helper.Dial()
	if err != nil { return err }
	_ = conn.Close()
	go run(wrap(&conn))
	_, err = conn.Read()
	return err
}
`
	writeFixture(t, path, sample)
	assertHelperDiagnostics(t, root, path, sample)
}

// TestValueUsedAfterConsumeJudgesDeferredArgumentsAtTheDefer covers the
// same shapes after a consuming Close: code nested in a deferred call's
// arguments runs at the defer statement and may rebind the value, so a
// later Write is not reported, as after an immediate call, while the
// deferred call itself runs only at return. A statement that refers to
// the consumed value is itself a use, deferred or not.
func TestValueUsedAfterConsumeJudgesDeferredArgumentsAtTheDefer(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "go.mod"), "module example.com/consumed\n\ngo 1.26.0\n")
	writeFixture(
		t,
		filepath.Join(root, "helper", "helper.go"),
		`package helper

type Writer struct{ count int }

func NewWriter() *Writer { return &Writer{} }
func (*Writer) Close() error { return nil }
func (writer *Writer) Write(p []byte) (int, error) { return len(p) + writer.count, nil }
`,
	)
	path := filepath.Join(root, "sample.go")
	sample := `package sample

import "example.com/consumed/helper"

func writeAfterDeferredInvokedLiteral(run func(*helper.Writer), p []byte) {
	writer := helper.NewWriter()
	_ = writer.Close()
	defer run(func() *helper.Writer { writer = helper.NewWriter(); return writer }())
	_, _ = writer.Write(p)
}

func writeAfterDeferredNestedAddress(
	run func(int),
	wrap func(**helper.Writer) int,
	p []byte,
) {
	writer := helper.NewWriter()
	_ = writer.Close()
	defer run(wrap(&writer)) // want value-used-after-consume
	_, _ = writer.Write(p)
}

func writeAfterInvokedLiteral(run func(*helper.Writer), p []byte) {
	writer := helper.NewWriter()
	_ = writer.Close()
	run(func() *helper.Writer { writer = helper.NewWriter(); return writer }())
	_, _ = writer.Write(p)
}

func writeAfterNestedAddress(run func(int), wrap func(**helper.Writer) int, p []byte) {
	writer := helper.NewWriter()
	_ = writer.Close()
	run(wrap(&writer)) // want value-used-after-consume
	_, _ = writer.Write(p)
}

func writeBeforeDeferredAddress(run func(**helper.Writer), p []byte) {
	writer := helper.NewWriter()
	_ = writer.Close()
	defer run(&writer) // want value-used-after-consume
	_, _ = writer.Write(p) // want value-used-after-consume
}

func writeBeforeDeferredLiteral(p []byte) {
	writer := helper.NewWriter()
	_ = writer.Close()
	defer func() { writer = helper.NewWriter() }()
	_, _ = writer.Write(p) // want value-used-after-consume
}

func writeAfterAsynchronousNestedAddress(
	run func(int),
	wrap func(**helper.Writer) int,
	p []byte,
) {
	writer := helper.NewWriter()
	_ = writer.Close()
	go run(wrap(&writer)) // want value-used-after-consume
	_, _ = writer.Write(p)
}
`
	writeFixture(t, path, sample)
	assertHelperDiagnostics(t, root, path, sample)
}

// TestValueUsedAfterConsumeTreatsReplacingLiteralsAsReplacement covers
// an immediately invoked literal that refers to the consumed value. One
// that assigns the variable before any read of it on every path that
// returns reads only the new value, whether it is called in place, in a
// deferred or go call's arguments, or as the deferred or go call
// itself, where the goroutine reads its own write unless another one
// races with it, as long as the statement references the variable
// nowhere else except as the target of a plain = or := assignment. Any
// other reference in the statement, before or after the literal, keeps
// the literal a use, because Go does not order every such read against
// the call. A literal that reads the variable first, takes it as an
// argument, assigns it only on some paths, reads it on the right of its
// own assignment or assigns it only in a nested literal is still a use,
// and so is one that assigns it in a select case or defers any call,
// since a recovered panic returns without the assignment. A literal on
// the right of && or || may not run and replaces nothing, and a
// replacing literal nested in another invoked literal is still
// reported, a known false positive.
func TestValueUsedAfterConsumeTreatsReplacingLiteralsAsReplacement(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "go.mod"), "module example.com/consumed\n\ngo 1.26.0\n")
	writeFixture(
		t,
		filepath.Join(root, "helper", "helper.go"),
		`package helper

type Writer struct{ count int }

func NewWriter() *Writer { return &Writer{} }
func (*Writer) Close() error { return nil }
func (writer *Writer) Write(p []byte) (int, error) { return len(p) + writer.count, nil }
func (writer *Writer) Len() int { return writer.count }

type Handle int

func (Handle) Close() error { return nil }
`,
	)
	path := filepath.Join(root, "sample.go")
	sample := `package sample

import (
	"io"

	"example.com/consumed/helper"
)

func replacedInAsynchronousArgument(run func(*helper.Writer)) {
	writer := helper.NewWriter()
	_ = writer.Close()
	go run(func() *helper.Writer { writer = helper.NewWriter(); return writer }())
}

func replacedInDeferredLiteral(p []byte) {
	writer := helper.NewWriter()
	_ = writer.Close()
	defer func() { writer = helper.NewWriter(); _, _ = writer.Write(p) }()
}

func replacedInAsynchronousLiteral(p []byte) {
	writer := helper.NewWriter()
	_ = writer.Close()
	go func() { writer = helper.NewWriter(); _, _ = writer.Write(p) }()
}

func replacedOnEveryBranch(run func(*helper.Writer), fresh bool) {
	writer := helper.NewWriter()
	_ = writer.Close()
	run(func() *helper.Writer {
		if fresh {
			writer = helper.NewWriter()
		} else {
			writer = &helper.Writer{}
		}
		return writer
	}())
}

func replacedAfterPanic(run func(*helper.Writer), broken bool) {
	writer := helper.NewWriter()
	_ = writer.Close()
	run(func() *helper.Writer {
		if broken {
			panic("broken")
		}
		writer = helper.NewWriter()
		return writer
	}())
}

func replacedBesideOperand(run func(*helper.Writer, *helper.Writer)) {
	writer := helper.NewWriter()
	_ = writer.Close()
	run(writer, func() *helper.Writer { writer = helper.NewWriter(); return writer }()) // want value-used-after-consume
}

func replacedThroughParentheses(run func(*helper.Writer)) {
	writer := helper.NewWriter()
	_ = writer.Close()
	run((func() *helper.Writer { (writer) = helper.NewWriter(); return writer })())
}

func replacedBeforeAnotherLiteral(run func(*helper.Writer, *helper.Writer)) {
	writer := helper.NewWriter()
	_ = writer.Close()
	run(
		func() *helper.Writer { writer = helper.NewWriter(); return writer }(),
		func() *helper.Writer { return nil }(),
	)
}

func readInNestedReplacingLiteral(run func(*helper.Writer)) {
	writer := helper.NewWriter()
	_ = writer.Close()
	run(func() *helper.Writer {
		return func() *helper.Writer { writer = helper.NewWriter(); return writer }() // want value-used-after-consume
	}())
}

func replacedAfterLoop(run func(*helper.Writer), more func() bool) {
	writer := helper.NewWriter()
	_ = writer.Close()
	run(func() *helper.Writer {
		count := 0
		for more() {
			count++
		}
		writer = helper.NewWriter()
		return writer
	}())
}

func readInLaterCall(run func(*helper.Writer, int)) {
	writer := helper.NewWriter()
	_ = writer.Close()
	run(func() *helper.Writer { writer = helper.NewWriter(); return writer }(), writer.Len()) // want value-used-after-consume
}

func readBetweenReplacingLiterals(run func(*helper.Writer, int, *helper.Writer)) {
	writer := helper.NewWriter()
	_ = writer.Close()
	run(
		func() *helper.Writer { writer = helper.NewWriter(); return writer }(), // want value-used-after-consume
		writer.Len(),
		func() *helper.Writer { writer = helper.NewWriter(); return writer }(),
	)
}

func replacedBesideConversion(run func(io.Writer, *helper.Writer)) {
	writer := helper.NewWriter()
	_ = writer.Close()
	run(io.Writer(writer), func() *helper.Writer { writer = helper.NewWriter(); return writer }()) // want value-used-after-consume
}

func replacedBesideBuiltin(run func(int, *helper.Writer)) {
	writer := helper.NewWriter()
	_ = writer.Close()
	run(len([]*helper.Writer{writer}), func() *helper.Writer { writer = helper.NewWriter(); return writer }()) // want value-used-after-consume
}

func replacedBesideStoredLiteral(run func(func() int, *helper.Writer)) {
	writer := helper.NewWriter()
	_ = writer.Close()
	run(func() int { return writer.Len() }, func() *helper.Writer { writer = helper.NewWriter(); return writer }()) // want value-used-after-consume
}

func replacedBesideLiteralInEarlierCall(
	run func(int, *helper.Writer),
	wrap func(func() int) int,
) {
	writer := helper.NewWriter()
	_ = writer.Close()
	run(wrap(func() int { return writer.Len() }), func() *helper.Writer { writer = helper.NewWriter(); return writer }()) // want value-used-after-consume
}

func replacedInLeftOperand(run func(bool, int), fresh bool) {
	writer := helper.NewWriter()
	_ = writer.Close()
	run(func() bool { writer = helper.NewWriter(); return true }() && fresh, writer.Len()) // want value-used-after-consume
}

func replacedBesideNestedDefer(run func(*helper.Writer)) {
	writer := helper.NewWriter()
	_ = writer.Close()
	run(func() *helper.Writer {
		finish := func() { defer func() {}() }
		writer = helper.NewWriter()
		finish()
		return writer
	}())
}

func replacedAfterOtherSelect(run func(*helper.Writer), ready chan *helper.Writer) {
	writer := helper.NewWriter()
	_ = writer.Close()
	run(func() *helper.Writer {
		select {
		case other := <-ready:
			_ = other
		default:
		}
		writer = helper.NewWriter()
		return writer
	}())
}

func shadowedInLiteral(run func(*helper.Writer)) {
	writer := helper.NewWriter()
	_ = writer.Close()
	run(func(writer *helper.Writer) *helper.Writer { return writer }(helper.NewWriter()))
}

func readBeforeReplacing(run func(*helper.Writer), p []byte) {
	writer := helper.NewWriter()
	_ = writer.Close()
	run(func() *helper.Writer {
		_, _ = writer.Write(p) // want value-used-after-consume
		writer = helper.NewWriter()
		return writer
	}())
}

func replacedOnSomePaths(run func(*helper.Writer), fresh bool) {
	writer := helper.NewWriter()
	_ = writer.Close()
	run(func() *helper.Writer {
		if fresh {
			writer = helper.NewWriter()
		}
		return writer // want value-used-after-consume
	}())
}

func replacedInLoop(run func(*helper.Writer), more func() bool) {
	writer := helper.NewWriter()
	_ = writer.Close()
	run(func() *helper.Writer {
		for more() {
			writer = helper.NewWriter()
		}
		return writer // want value-used-after-consume
	}())
}

func replacedFromItself(run func(*helper.Writer), wrap func(*helper.Writer) *helper.Writer) {
	writer := helper.NewWriter()
	_ = writer.Close()
	run(func() *helper.Writer { writer = wrap(writer); return writer }()) // want value-used-after-consume
}

func replacedInNestedLiteral(run func(*helper.Writer)) {
	writer := helper.NewWriter()
	_ = writer.Close()
	run(func() *helper.Writer {
		replace := func() { writer = helper.NewWriter() }
		replace()
		return writer // want value-used-after-consume
	}())
}

func readBesideStoredLiteral(run func(*helper.Writer, func())) {
	writer := helper.NewWriter()
	_ = writer.Close()
	run(writer, func() { _ = func() *helper.Writer { writer = helper.NewWriter(); return writer }() }) // want value-used-after-consume
}

func readBesideConditionalLiteral(fresh bool) {
	writer := helper.NewWriter()
	_ = writer.Close()
	func(*helper.Writer) { if fresh { writer = helper.NewWriter() } }(writer) // want value-used-after-consume
}

func incrementedInLiteral(run func(helper.Handle)) {
	handle := helper.Handle(1)
	_ = handle.Close()
	run(func() helper.Handle { handle += 1; return handle }()) // want value-used-after-consume
}

func readInEarlierCall(run func(int, *helper.Writer)) {
	writer := helper.NewWriter()
	_ = writer.Close()
	run(writer.Len(), func() *helper.Writer { writer = helper.NewWriter(); return writer }()) // want value-used-after-consume
}

func readInEarlierParenthesizedLiteral(run func(int, *helper.Writer)) {
	writer := helper.NewWriter()
	_ = writer.Close()
	run((func() int { return writer.Len() })(), func() *helper.Writer { writer = helper.NewWriter(); return writer }()) // want value-used-after-consume
}

func readThroughConversionInEarlierCall(
	run func(int, *helper.Writer),
	describe func(io.Writer) int,
) {
	writer := helper.NewWriter()
	_ = writer.Close()
	run(describe(io.Writer(writer)), func() *helper.Writer { writer = helper.NewWriter(); return writer }()) // want value-used-after-consume
}

func readBesidePartialReplacement(run func(*helper.Writer, *helper.Writer), fresh bool) {
	writer := helper.NewWriter()
	_ = writer.Close()
	run(writer, func() *helper.Writer { if fresh { writer = helper.NewWriter(); return writer }; return nil }()) // want value-used-after-consume
}

func readAfterSelectReplacement(run func(*helper.Writer), ready chan *helper.Writer) {
	writer := helper.NewWriter()
	_ = writer.Close()
	run(func() *helper.Writer {
		select {
		case writer = <-ready:
		default:
		}
		return writer // want value-used-after-consume
	}())
}

func readAfterRecoveredReplacement(run func(*helper.Writer, int), broken bool) {
	writer := helper.NewWriter()
	_ = writer.Close()
	run(func() *helper.Writer {
		defer func() { recover() }()
		if broken {
			panic("broken")
		}
		writer = helper.NewWriter()
		return writer // want value-used-after-consume
	}(), writer.Len())
}

func readAsLiteralArgument() {
	writer := helper.NewWriter()
	_ = writer.Close()
	func(*helper.Writer) { writer = helper.NewWriter() }(writer) // want value-used-after-consume
}

func readAfterNestedDeferredArgumentReplacement(
	run func(*helper.Writer),
	cleanup func(*helper.Writer),
) {
	writer := helper.NewWriter()
	_ = writer.Close()
	run(func() *helper.Writer {
		defer cleanup(func() *helper.Writer { writer = helper.NewWriter(); return writer }()) // want value-used-after-consume
		return writer
	}())
}

func readAfterNestedConditionalReplacement(run func(*helper.Writer), fresh bool) {
	writer := helper.NewWriter()
	_ = writer.Close()
	run(func() *helper.Writer {
		_ = fresh && func() bool { writer = helper.NewWriter(); return true }()
		return writer // want value-used-after-consume
	}())
}

func readAfterConditionalReplacement(run func(bool, int), fresh bool) {
	writer := helper.NewWriter()
	_ = writer.Close()
	run(fresh || func() bool { writer = helper.NewWriter(); return true }(), writer.Len()) // want value-used-after-consume
}

func readAfterNestedConditionalArgument(
	run func(bool, int),
	check func(*helper.Writer) bool,
	fresh bool,
) {
	writer := helper.NewWriter()
	_ = writer.Close()
	run(fresh && check(func() *helper.Writer { writer = helper.NewWriter(); return writer }()), writer.Len()) // want value-used-after-consume
}

func compoundBesideReplacement(run func(helper.Handle, helper.Handle)) {
	handle := helper.Handle(1)
	_ = handle.Close()
	run(func() helper.Handle { handle += 1; return 0 }(), func() helper.Handle { handle = helper.Handle(2); return handle }()) // want value-used-after-consume
}

func replacedIntoItself() {
	writer := helper.NewWriter()
	_ = writer.Close()
	writer = func() *helper.Writer { writer = helper.NewWriter(); return writer }()
}

func readInDeferredLiteral(p []byte) {
	writer := helper.NewWriter()
	_ = writer.Close()
	defer func() { _, _ = writer.Write(p); writer = helper.NewWriter() }() // want value-used-after-consume
}

func readInAsynchronousLiteral(p []byte) {
	writer := helper.NewWriter()
	_ = writer.Close()
	go func() { _, _ = writer.Write(p); writer = helper.NewWriter() }() // want value-used-after-consume
}

func storedLiteral(p []byte) func() {
	writer := helper.NewWriter()
	_ = writer.Close()
	return func() { _, _ = writer.Write(p) } // want value-used-after-consume
}
`
	writeFixture(t, path, sample)
	assertHelperDiagnostics(t, root, path, sample)
}

// TestChannelUsedAfterCloseJudgesDeferredArgumentsAtTheDefer covers code
// nested in a deferred call's arguments, which runs at the defer statement
// as it would in an immediate call. An immediately invoked literal that
// rebinds the channel and a nested call given its address may leave it
// open, so a later send is not reported. A nested helper given the channel
// becomes unknown, as an immediate helper call does. The deferred call
// itself runs only at return, so an address or literal passed straight to
// it, even beside an unrelated nested call, a deferred literal, a nested
// len and a deferred close leave a send before the return reported.
func TestChannelUsedAfterCloseJudgesDeferredArgumentsAtTheDefer(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "go.mod"), "module example.com/channels\n\ngo 1.26.0\n")
	path := filepath.Join(root, "sample.go")
	sample := `package sample

func sendAfterDeferredInvokedLiteral(run func(int)) {
	channel := make(chan int, 1)
	close(channel)
	defer run(func() int { channel = make(chan int, 1); return 0 }())
	channel <- 1
}

func sendAfterDeferredNestedAddress(run func(int), wrap func(*chan int) int) {
	channel := make(chan int, 1)
	close(channel)
	defer run(wrap(&channel))
	channel <- 1
}

func sendAfterDeferredFunctionFromAddress(wrap func(*chan int) func()) {
	channel := make(chan int, 1)
	close(channel)
	defer wrap(&channel)()
	channel <- 1
}

func sendAfterDeferredNestedHelper(run func(int), describe func(chan int) int) {
	channel := make(chan int, 1)
	close(channel)
	defer run(describe(channel))
	channel <- 1
}

func sendBeforeDeferredAddress(run func(*chan int)) {
	channel := make(chan int, 1)
	close(channel)
	defer run(&channel)
	channel <- 1 // want channel-used-after-close
}

func sendBeforeDeferredLiteral() {
	channel := make(chan int, 1)
	close(channel)
	defer func() { channel = make(chan int, 1) }()
	channel <- 1 // want channel-used-after-close
}

func sendBeforeDeferredLiteralArgument(run func(func())) {
	channel := make(chan int, 1)
	close(channel)
	defer run(func() { channel = make(chan int, 1) })
	channel <- 1 // want channel-used-after-close
}

func sendBeforeDeferredLiteralBesideCall(run func(func(), int), count func() int) {
	channel := make(chan int, 1)
	close(channel)
	defer run(func() { channel = make(chan int, 1) }, count())
	channel <- 1 // want channel-used-after-close
}

func sendBeforeDeferredLength(run func(int)) {
	channel := make(chan int, 1)
	close(channel)
	defer run(len(channel))
	channel <- 1 // want channel-used-after-close
}

func sendBeforeDeferredClose() {
	channel := make(chan int, 1)
	defer close(channel)
	close(channel)
	channel <- 1 // want channel-used-after-close
}

func sendAfterAsynchronousInvokedLiteral(run func(int)) {
	channel := make(chan int, 1)
	close(channel)
	go run(func() int { channel = make(chan int, 1); return 0 }())
	channel <- 1
}
`
	writeFixture(t, path, sample)
	assertHelperDiagnostics(t, root, path, sample)
}

// TestWaitGroupNegativeCounterJudgesDeferredArgumentsAtTheDefer covers code
// nested in a deferred call's arguments, which runs at the defer statement
// as it would in an immediate call. An immediately invoked literal that
// calls Add and a nested call given the WaitGroup's address may raise the
// counter, so a later Done is not reported. The deferred call itself runs
// only at return, so an address or literal passed straight to it, even
// beside an unrelated nested call, a deferred literal and a deferred Add
// leave a Done before the return reported.
func TestWaitGroupNegativeCounterJudgesDeferredArgumentsAtTheDefer(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "go.mod"), "module example.com/groups\n\ngo 1.26.0\n")
	path := filepath.Join(root, "sample.go")
	sample := `package sample

import "sync"

func doneAfterDeferredInvokedLiteral(run func(int)) {
	var group sync.WaitGroup
	defer run(func() int { group.Add(1); return 0 }())
	group.Done()
}

func doneAfterDeferredNestedAddress(run func(int), wrap func(*sync.WaitGroup) int) {
	var group sync.WaitGroup
	defer run(wrap(&group))
	group.Done()
}

func doneAfterDeferredFunctionFromAddress(wrap func(*sync.WaitGroup) func()) {
	var group sync.WaitGroup
	defer wrap(&group)()
	group.Done()
}

func doneBeforeDeferredAddress(run func(*sync.WaitGroup)) {
	var group sync.WaitGroup
	defer run(&group)
	group.Done() // want waitgroup-negative-counter
}

func doneBeforeDeferredLiteral() {
	var group sync.WaitGroup
	defer func() { group.Add(1) }()
	group.Done() // want waitgroup-negative-counter
}

func doneBeforeDeferredLiteralArgument(run func(func())) {
	var group sync.WaitGroup
	defer run(func() { group.Add(1) })
	group.Done() // want waitgroup-negative-counter
}

func doneBeforeDeferredLiteralBesideCall(run func(func(), int), count func() int) {
	var group sync.WaitGroup
	defer run(func() { group.Add(1) }, count())
	group.Done() // want waitgroup-negative-counter
}

func doneBeforeDeferredAdd() {
	var group sync.WaitGroup
	defer group.Add(1)
	group.Done() // want waitgroup-negative-counter
}

func doneAfterAsynchronousInvokedLiteral(run func(int)) {
	var group sync.WaitGroup
	go run(func() int { group.Add(1); return 0 }())
	group.Done()
}
`
	writeFixture(t, path, sample)
	assertHelperDiagnostics(t, root, path, sample)
}

// TestSQLTransactionUsedAfterCompletionJudgesDeferredArgumentsAtTheDefer
// covers code nested in a deferred call's arguments, which Go evaluates at
// the defer statement. A Commit or Rollback there completes the
// transaction, and a statement there runs on it, as in an immediate call,
// while a literal that rebinds the transaction or a helper given it makes
// its state unknown. The deferred call itself, a deferred literal and a
// literal passed straight to it run only at return. A go statement's
// arguments are likewise evaluated at the statement, but its call may run
// at any time, so a call that still refers to the transaction itself stops
// the check.
func TestSQLTransactionUsedAfterCompletionJudgesDeferredArgumentsAtTheDefer(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/transactions\n\ngo 1.26.0\n",
	)
	path := filepath.Join(root, "sample.go")
	sample := `package sample

import (
	"database/sql"
	"log"
)

func execAfterDeferredNestedRollback(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil { return err }
	defer log.Print(tx.Rollback())
	_, err = tx.Exec("update") // want sql-transaction-used-after-completion
	return err
}

func execInDeferredArgumentsAfterCommit(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil { return err }
	if err := tx.Commit(); err != nil { return err }
	defer log.Print(tx.Exec("update")) // want sql-transaction-used-after-completion
	return nil
}

func execAfterDeferredInvokedLiteral(
	db *sql.DB,
	run func(*sql.Tx),
	begin func() *sql.Tx,
) error {
	tx, err := db.Begin()
	if err != nil { return err }
	_ = tx.Commit()
	defer run(func() *sql.Tx { tx = begin(); return tx }())
	_, err = tx.Exec("update")
	return err
}

func execAfterDeferredNestedHandOff(
	db *sql.DB,
	run func(int),
	keep func(*sql.Tx) int,
) error {
	tx, err := db.Begin()
	if err != nil { return err }
	_ = tx.Commit()
	defer run(keep(tx))
	_, err = tx.Exec("update")
	return err
}

func execBeforeDeferredRollback(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil { return err }
	defer tx.Rollback()
	_, err = tx.Exec("update")
	return err
}

func execBeforeDeferredCompletingHelper(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil { return err }
	defer finish(tx)
	_, err = tx.Exec("update")
	return err
}

func execBeforeDeferredLiteral(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil { return err }
	defer func() { _ = tx.Rollback() }()
	_, err = tx.Exec("update")
	return err
}

func execBeforeDeferredLiteralArgument(
	db *sql.DB,
	run func(func()),
	begin func() *sql.Tx,
) error {
	tx, err := db.Begin()
	if err != nil { return err }
	_ = tx.Commit()
	defer run(func() { tx = begin() })
	_, err = tx.Exec("update") // want sql-transaction-used-after-completion
	return err
}

func execAfterAsynchronousNestedRollback(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil { return err }
	go log.Print(tx.Rollback())
	_, err = tx.Exec("update") // want sql-transaction-used-after-completion
	return err
}

func execInAsynchronousArgumentsAfterCommit(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil { return err }
	if err := tx.Commit(); err != nil { return err }
	go log.Print(tx.Exec("update")) // want sql-transaction-used-after-completion
	return nil
}

func execAfterAsynchronousCallGivenTransaction(db *sql.DB, run func(*sql.Tx, error)) error {
	tx, err := db.Begin()
	if err != nil { return err }
	go run(tx, tx.Rollback())
	_, err = tx.Exec("update")
	return err
}

func execAfterAsynchronousLiteral(db *sql.DB, begin func() *sql.Tx) error {
	tx, err := db.Begin()
	if err != nil { return err }
	go func(error) { tx = begin() }(tx.Rollback())
	_, err = tx.Exec("update")
	return err
}

func execAfterAsynchronousCompletingHelper(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil { return err }
	go finish(tx)
	_, err = tx.Exec("update")
	return err
}

func execAfterAsynchronousInvokedLiteral(
	db *sql.DB,
	run func(*sql.Tx),
	begin func() *sql.Tx,
) error {
	tx, err := db.Begin()
	if err != nil { return err }
	_ = tx.Commit()
	go run(func() *sql.Tx { tx = begin(); return tx }())
	_, err = tx.Exec("update")
	return err
}

func finish(tx *sql.Tx) { _ = tx.Rollback() }
`
	writeFixture(t, path, sample)
	assertHelperDiagnostics(t, root, path, sample)
}
