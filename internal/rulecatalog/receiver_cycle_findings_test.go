package rulecatalog_test

import (
	"context"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

// TestResourceRulesReportThroughRecursiveMethods covers resources whose
// methods recurse or call each other without ending the resource, so a
// caller that never closes it leaks it. A method that calls into such a
// cycle and then closes the resource still closes it for a caller in
// another package.
func TestResourceRulesReportThroughRecursiveMethods(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "go.mod"), "module example.com/cycles\n\ngo 1.26.0\n")
	writeFixture(
		t,
		filepath.Join(root, "helper", "helper.go"),
		`package helper

import (
	"os"
	"time"
)

type Decoder struct{ offset int }

func OpenDecoder() (*Decoder, error) { return &Decoder{}, nil }
func (*Decoder) Close() error { return nil }
func (decoder *Decoder) Skip(count int) {
	if count > 0 {
		decoder.offset++
		decoder.Skip(count - 1)
	}
}
func (decoder *Decoder) Ping(count int) {
	if count > 0 { decoder.Pong(count - 1) }
}
func (decoder *Decoder) Pong(count int) { decoder.Ping(count) }

type Conn struct{ count int }

func Dial() (*Conn, error) { return &Conn{}, nil }
func (*Conn) Close() error { return nil }
func (conn *Conn) Finish() error {
	conn.reconnect()
	return conn.Close()
}
func (conn *Conn) reconnect() { Retry(conn) }
func Retry(conn *Conn) {
	if conn.count < 3 { conn.reconnect() }
}
func (conn *Conn) drain() {
	if conn.count > 0 {
		conn.count--
		conn.drain()
		return
	}
	_ = conn.Close()
}
func (conn *Conn) FinishWithoutClose() { conn.drain() }
func (conn *Conn) Schedule() { time.AfterFunc(time.Second, conn.FinishWithoutClose) }
func (conn *Conn) handle() { conn.handle() }
func (conn *Conn) serve() {
	for { conn.handle() }
}
func (conn *Conn) Start() { time.AfterFunc(0, conn.serve) }
func (conn *Conn) FinishThenExit() {
	conn.drain()
	os.Exit(0)
}
func (conn *Conn) stopExit() {
	conn.drain()
	os.Exit(0)
}
func (conn *Conn) ScheduleExit() { time.AfterFunc(time.Second, conn.stopExit) }
func (conn *Conn) Watch() {
	if conn.count == 0 {
		_ = conn.Close()
		return
	}
	time.AfterFunc(time.Second, conn.Watch)
}
`,
	)
	path := filepath.Join(root, "sample.go")
	sample := `package sample

import "example.com/cycles/helper"

func skipped() error {
	decoder, err := helper.OpenDecoder() // want resource-not-closed
	if err != nil { return err }
	decoder.Skip(3)
	return nil
}

func pinged() error {
	decoder, err := helper.OpenDecoder() // want resource-not-closed
	if err != nil { return err }
	decoder.Ping(3)
	return nil
}

func retried() error {
	conn, err := helper.Dial() // want resource-not-closed
	if err != nil { return err }
	helper.Retry(conn)
	return nil
}

func scheduled() error {
	conn, err := helper.Dial()
	if err != nil { return err }
	conn.Schedule()
	return nil
}

func started() error {
	conn, err := helper.Dial()
	if err != nil { return err }
	conn.Start()
	return nil
}

func watched() error {
	conn, err := helper.Dial()
	if err != nil { return err }
	conn.Watch()
	return nil
}

func exited() error {
	conn, err := helper.Dial()
	if err != nil { return err }
	conn.FinishThenExit()
	return nil
}

func scheduledExit() error {
	conn, err := helper.Dial()
	if err != nil { return err }
	conn.ScheduleExit()
	return nil
}

func finished() error {
	conn, err := helper.Dial()
	if err != nil { return err }
	return conn.Finish()
}
`
	writeFixture(t, path, sample)
	want := make(map[string][]int)
	for index, line := range strings.Split(sample, "\n") {
		if _, rule, found := strings.Cut(line, "// want "); found {
			want[rule] = append(want[rule], index + 1)
		}
	}
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	overrides := make(map[string]rules.Severity)
	for rule := range want {
		overrides[rule] = rules.SeverityWarn
	}
	result, err := runFixturePackages(
		context.Background(),
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: overrides,
			SourceGoVersion: "go1.26",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Files) != 1 || result.Files[0].Path != path {
		t.Fatalf("cycle source ownership = %#v", result.Files)
	}
	physical, found := result.Sources.Lookup(path)
	if !found {
		t.Fatal("analyzed source is missing")
	}
	got := make(map[string][]int)
	for _, diagnostic := range result.Files[0].Diagnostics {
		position, valid := physical.Position(diagnostic.Range.Start)
		if !valid {
			t.Fatalf("diagnostic has invalid range: %#v", diagnostic)
		}
		got[diagnostic.RuleID] = append(got[diagnostic.RuleID], position.Line)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("cycle diagnostics = %#v, want %#v", got, want)
	}
}
