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
// gains no report.
func TestResourceRulesJudgeMethodValuesAtCallSites(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "go.mod"), "module example.com/values\n\ngo 1.26.0\n")
	writeFixture(
		t,
		filepath.Join(root, "helper", "helper.go"),
		`package helper

import "time"

type Conn struct{ count int }

func Dial() (*Conn, error) { return &Conn{}, nil }
func (*Conn) Close() error { return nil }
func (conn *Conn) Ping() { _ = conn.count }
func (conn *Conn) Wait(...time.Duration) { _ = conn.count }
func (*Conn) Release() {}
func (conn *Conn) Read() (int, error) { return conn.count, nil }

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
