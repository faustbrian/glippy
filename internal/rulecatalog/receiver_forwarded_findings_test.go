package rulecatalog_test

import (
	"path/filepath"
	"testing"
)

// TestResourceNotClosedFollowsReceiversForwardedToHelpers covers methods
// that pass their receiver to a helper in the same package. A helper that
// only reads the value leaves an unclosed caller reported, and so does a
// helper that calls back into the method, while a helper whose summary is
// unknown on its own hands the value off (DEVELOP-7482).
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
`
	writeFixture(t, path, sample)
	assertHelperDiagnostics(t, root, path, sample)
}
