package rulecatalog_test

import (
	"path/filepath"
	"testing"
)

// TestResourceNotClosedFollowsReceiversForwardedToHelpers covers methods
// that pass their receiver to a helper in the same package. A helper that
// only reads the value leaves an unclosed caller reported, and so does a
// helper that calls back into the method or a standard library callee
// without a summary, while a local helper whose summary is unknown on its
// own hands the value off. A Write that hands its receiver off that way is
// still an operation on a closed value (DEVELOP-7482).
func TestResourceNotClosedFollowsReceiversForwardedToHelpers(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/forwarded\n\ngo 1.26.0\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "helper", "helper.go"),
		`package helper

import "encoding/json"

type Conn struct{ count int }

func Dial() (*Conn, error) { return &Conn{}, nil }
func (*Conn) Close() error { return nil }

var Sink = func(*Conn) {}

func Keep(conn *Conn) { Sink(conn) }
func Look(conn *Conn) int { return conn.count }
func (conn *Conn) Park() { Keep(conn) }
func (conn *Conn) Peek() int { return Look(conn) }
func (conn *Conn) Retry() { Again(conn) }
func Again(conn *Conn) {
	if conn.count > 0 { conn.Retry() }
	Sink(conn)
}
func (conn *Conn) Write(data []byte) (int, error) {
	Keep(conn)
	return len(data), nil
}
func (conn *Conn) WithCount(count int) *Conn {
	peer := *conn
	peer.count = count
	return &peer
}
func (conn *Conn) WriteJSON(value any) error { return json.NewEncoder(conn).Encode(value) }
`,
	)
	path := filepath.Join(root, "sample.go")
	sample := `package sample

import "example.com/forwarded/helper"

func parked() {
	conn, err := helper.Dial()
	if err != nil { return }
	conn.Park()
}

func peeked() int {
	conn, err := helper.Dial() // want resource-not-closed
	if err != nil { return 0 }
	return conn.Peek()
}

func retried() {
	conn, err := helper.Dial() // want resource-not-closed
	if err != nil { return }
	conn.Retry()
}

func encoded(value any) error {
	conn, err := helper.Dial() // want resource-not-closed
	if err != nil { return err }
	return conn.WriteJSON(value)
}

func writtenAfterClose(data []byte) error {
	conn, err := helper.Dial()
	if err != nil { return err }
	_ = conn.Close()
	_, err = conn.Write(data) // want resource-used-after-close
	return err
}

// Park is no operation, so handing a closed value off is no use of it.
func parkedAfterClose() {
	conn, err := helper.Dial()
	if err != nil { return }
	_ = conn.Close()
	conn.Park()
}

// An open value handed off by Write is no longer known to share its copy's
// state, so closing the copy does not close it.
func writtenBeforeCopyClosed(data []byte) error {
	conn, err := helper.Dial()
	if err != nil { return err }
	peer := conn.WithCount(1)
	_, _ = conn.Write(data)
	_ = peer.Close()
	_, err = conn.Write(data)
	return err
}
`
	writeFixture(t, path, sample)
	assertHelperDiagnostics(t, root, path, sample)
}

// TestValueUsedAfterConsumeReportsForwardingWriteOnce covers a Write that
// hands its receiver to an opaque local helper after the value was
// consumed: the consume check reports the use once, not the operation as
// well (DEVELOP-7482).
func TestValueUsedAfterConsumeReportsForwardingWriteOnce(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "go.mod"), "module example.com/consumed\n\ngo 1.26.0\n")
	path := filepath.Join(root, "sample.go")
	sample := `package sample

type pipe struct{ closed bool }

func (p *pipe) Close() error { p.closed = true; return nil }
func (p *pipe) Write(data []byte) (int, error) { stash(p); return len(data), nil }

var hold = func(*pipe) {}

func stash(p *pipe) { hold(p) }

func reused(p *pipe, data []byte) {
	_ = p.Close()
	_, _ = (p).Write(data) // want value-used-after-consume
}
`
	writeFixture(t, path, sample)
	assertHelperDiagnostics(t, root, path, sample)
}
