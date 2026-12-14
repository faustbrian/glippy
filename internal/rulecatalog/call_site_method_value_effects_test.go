package rulecatalog_test

import (
	"path/filepath"
	"testing"
)

// TestResourceRulesJudgeMethodValuesAtCallSites covers a method value of a
// tracked resource passed to a call, which may call it later. It hands the
// value off only when the method ends it, hands it on or has no known
// summary, as a method value inside a helper summary does. A method value
// that only borrows the value, including a variadic one and Release on a
// value that has Close, leaves its caller reported, and a use after close
// gains no report. A method value that may reopen a closed value stops the
// use-after-close check, while one of a closed-resource operation, such
// as Sync, keeps it.
func TestResourceRulesJudgeMethodValuesAtCallSites(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "go.mod"), "module example.com/values\n\ngo 1.26.0\n")
	writeFixture(
		t,
		filepath.Join(root, "helper", "helper.go"),
		`package helper

import "time"

type Conn struct {
	count int
	closed bool
}

func Dial() (*Conn, error) { return &Conn{}, nil }
func (*Conn) Close() error { return nil }
func (conn *Conn) Ping() { _ = conn.count }
func (conn *Conn) Wait(...time.Duration) { _ = conn.count }
func (*Conn) Release() {}
func (conn *Conn) Read() (int, error) { return conn.count, nil }

// Reopen makes a closed connection usable again.
func (conn *Conn) Reopen() { conn.closed = false }
func (conn *Conn) Sync() error { return conn.Err() }
func (conn *Conn) Err() error { _ = conn.count; return nil }

var parked []*Conn

// Park keeps its receiver, so a method value of it hands the value on.
func (conn *Conn) Park() { parked = append(parked, conn) }

type Handle interface {
	Ping()
	Close() error
}

func DialHandle() (Handle, error) { return &Conn{}, nil }
`,
	)
	path := filepath.Join(root, "sample.go")
	sample := `package sample

import (
	"time"

	"example.com/values/helper"
)

func pinged() {
	conn, err := helper.Dial() // want resource-not-closed
	if err != nil { return }
	_ = time.AfterFunc(time.Second, conn.Ping)
}

func waited(run func(func(...time.Duration))) {
	conn, err := helper.Dial() // want resource-not-closed
	if err != nil { return }
	run(conn.Wait)
}

func released(run func(func())) {
	conn, err := helper.Dial() // want resource-not-closed
	if err != nil { return }
	run(conn.Release)
}

func closedLater(run func(func() error)) {
	conn, err := helper.Dial()
	if err != nil { return }
	run(conn.Close)
}

func parkedLater(run func(func())) {
	conn, err := helper.Dial()
	if err != nil { return }
	run(conn.Park)
}

func dispatched() {
	handle, err := helper.DialHandle()
	if err != nil { return }
	_ = time.AfterFunc(time.Second, handle.Ping)
}

func pingAfterClose(run func(func())) {
	conn, err := helper.Dial()
	if err != nil { return }
	_ = conn.Close()
	run(conn.Ping)
}

func readAfterPing(run func(func())) error {
	conn, err := helper.Dial()
	if err != nil { return err }
	defer conn.Close()
	run(conn.Ping)
	_, err = conn.Read()
	return err
}

func readAfterReopen(run func(func())) error {
	conn, err := helper.Dial()
	if err != nil { return err }
	_ = conn.Close()
	run(conn.Reopen)
	_, err = conn.Read()
	return err
}

func readAfterSync(run func(func() error)) error {
	conn, err := helper.Dial()
	if err != nil { return err }
	_ = conn.Close()
	run(conn.Sync)
	_, err = conn.Read() // want resource-used-after-close
	return err
}

func readAfterClose() error {
	conn, err := helper.Dial()
	if err != nil { return err }
	_ = conn.Close()
	_, err = conn.Read() // want resource-used-after-close
	return err
}
`
	writeFixture(t, path, sample)
	assertHelperDiagnostics(t, root, path, sample)
}

// TestValueUsedAfterConsumeStopsAtReopeningMethodValues covers a Reset
// method value passed to a call after Close. Calling Reset directly makes
// the value usable again, and the callee may call the method value, so a
// later Write is not reported. Passing either method value is itself a
// use of the consumed value, and one that only reads, such as Len,
// leaves the value consumed.
func TestValueUsedAfterConsumeStopsAtReopeningMethodValues(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "go.mod"), "module example.com/reuse\n\ngo 1.26.0\n")
	writeFixture(
		t,
		filepath.Join(root, "helper", "helper.go"),
		`package helper

type Writer struct{ count int }

func NewWriter() *Writer { return &Writer{} }
func (*Writer) Close() error { return nil }
func (writer *Writer) Write(p []byte) (int, error) { return len(p) + writer.count, nil }
func (writer *Writer) Reset() { writer.count = 0 }
func (writer *Writer) Len() int { return writer.count }
`,
	)
	path := filepath.Join(root, "sample.go")
	sample := `package sample

import "example.com/reuse/helper"

func writeAfterReset(run func(func()), p []byte) {
	writer := helper.NewWriter()
	_ = writer.Close()
	run(writer.Reset) // want value-used-after-consume
	_, _ = writer.Write(p)
}

func writeAfterLen(run func(func() int), p []byte) {
	writer := helper.NewWriter()
	_ = writer.Close()
	run(writer.Len) // want value-used-after-consume
	_, _ = writer.Write(p) // want value-used-after-consume
}
`
	writeFixture(t, path, sample)
	assertHelperDiagnostics(t, root, path, sample)
}

// TestTypestateKeepsConsumedStateThroughReadingMethodValues covers a
// method value of a value already passed to a transition. Typestate has no
// method that makes a consumed value usable again, so passing order.ID on
// is a use, and so is a later direct call.
func TestTypestateKeepsConsumedStateThroughReadingMethodValues(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "go.mod"), "module example.com/states\n\ngo 1.26.0\n")
	path := filepath.Join(root, "sample.go")
	sample := `package sample

type Pending struct{}
type Paid struct{}

type Order[S any] struct{ id string }

func New() Order[Pending] { return Order[Pending]{} }
func Pay(order Order[Pending]) Order[Paid] { return Order[Paid]{id: order.id} }
func (order Order[S]) ID() string { return order.id }

func reuse(run func(func() string)) Order[Paid] {
	order := New()
	paid := Pay(order)
	run(order.ID) // want typestate
	_ = order.ID() // want typestate
	return paid
}
`
	writeFixture(t, path, sample)
	assertHelperDiagnostics(t, root, path, sample)
}
