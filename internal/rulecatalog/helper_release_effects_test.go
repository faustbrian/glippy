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

// TestResourceRulesFollowHelpersThatReleaseTheirValue covers helpers that
// release a caller's resource in ways a summary used to read as a borrow: a
// method value of a parameter, a close through a receiver field, a close on
// one path and a hand-off on the other, and a recursive receiver. Their
// callers are silent, a use after them gains no report, and a helper that
// only reads still leaves its caller reported.
func TestResourceRulesFollowHelpersThatReleaseTheirValue(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "go.mod"), "module example.com/releases\n\ngo 1.26.0\n")
	writeFixture(
		t,
		filepath.Join(root, "helper", "helper.go"),
		`package helper

import "os"

type Resource struct{ count int }

func Open() (*Resource, error) { return &Resource{}, nil }
func (*Resource) Close() error { return nil }
func (value *Resource) Read() (int, error) { return value.count, nil }
func (value *Resource) Less(int, int) bool { return value.count > 0 }

func CloseVia(value *Resource) error {
	closeIt := value.Close
	return closeIt()
}

func CloseViaDeclared(value *Resource) error {
	var closeIt = value.Close
	return closeIt()
}

func CloseViaDeclaredAlias(value *Resource) error {
	var alias = value
	return alias.Close()
}

func CloseViaArgument(value *Resource) error { return run(value.Close) }

func run(operation func() error) error { return operation() }

func CloseCopy(value *Resource) error {
	copied := *value
	closeIt := copied.Close
	return closeIt()
}

func (value *Resource) All(yield func(int) bool) { yield(value.count) }

// Each discards its value and ranges over a method value that only reads
// it.
func Each(value *Resource) {
	var _ = value
	for range value.All {}
}

// Stat calls a method of its file directly, which is not a method value.
func Stat(file *os.File) { _, _ = file.Stat() }

func (value *Resource) Stop() { _ = value.count }

// Stopped hands on a Stop method value that only reads its receiver; no
// rule ends a value with Stop, so the method value is a borrow.
func Stopped(value *Resource, run func(func())) { run(value.Stop) }

// Sorted hands on a method value that only reads its receiver.
func Sorted(value *Resource, sort func(func(int, int) bool)) { sort(value.Less) }

var parked = make(chan *Resource, 1)

func CloseOrPark(value *Resource, keep bool) error {
	if keep {
		parked <- value
		return nil
	}
	return value.Close()
}

func (value *Resource) CloseOrPark(keep bool) error {
	if keep {
		parked <- value
		return nil
	}
	return value.Close()
}

func (value *Resource) CloseAfter(rounds int) error {
	if rounds > 0 {
		return value.CloseAfter(rounds - 1)
	}
	return value.Close()
}

type Conn struct{ file *os.File }

func Dial() (*Conn, error) { return &Conn{}, nil }
func (conn *Conn) Close() error { return conn.file.Close() }
func (conn *Conn) Read() (int, error) { return 0, nil }
func (conn *Conn) Shutdown() error { return conn.file.Close() }
func (conn *Conn) Name() string { return conn.file.Name() }

func ShutdownConn(conn *Conn) error { return conn.file.Close() }

// ShutdownVia forwards its receiver to a helper that closes it through a
// method value.
func (value *Resource) ShutdownVia() error { return CloseVia(value) }

type Lease struct{}

func Borrow() (*Lease, error) { return &Lease{}, nil }
func (*Lease) Close() error { return nil }
func (*Lease) Release() {}
func (*Lease) Read() (int, error) { return 0, nil }

type Pooled interface {
	Release()
	Close() error
}

var pooled = make(chan Pooled, 1)

// ReleaseOrPark releases its value, which may still need closing, and then
// either parks or closes it.
func ReleaseOrPark(value Pooled, keep bool) error {
	value.Release()
	if keep {
		pooled <- value
		return nil
	}
	return value.Close()
}
`,
	)
	path := filepath.Join(root, "sample.go")
	sample := `package sample

import (
	"os"

	"example.com/releases/helper"
)

func viaMethodValue() error {
	value, err := helper.Open()
	if err != nil { return err }
	return helper.CloseVia(value)
}

func viaDeclaredMethodValue() error {
	value, err := helper.Open()
	if err != nil { return err }
	return helper.CloseViaDeclared(value)
}

func viaDeclaredAlias() error {
	value, err := helper.Open()
	if err != nil { return err }
	return helper.CloseViaDeclaredAlias(value)
}

func viaMethodArgument() error {
	value, err := helper.Open()
	if err != nil { return err }
	return helper.CloseViaArgument(value)
}

func viaCopiedMethodValue() error {
	value, err := helper.Open()
	if err != nil { return err }
	return helper.CloseCopy(value)
}

func each() {
	value, err := helper.Open() // want resource-not-closed
	if err != nil { return }
	helper.Each(value)
}

func stat() {
	file, err := os.Open("data") // want resource-not-closed
	if err != nil { return }
	helper.Stat(file)
}

func stopped(run func(func())) {
	value, err := helper.Open() // want resource-not-closed
	if err != nil { return }
	helper.Stopped(value, run)
}

func sorted(sort func(func(int, int) bool)) {
	value, err := helper.Open() // want resource-not-closed
	if err != nil { return }
	helper.Sorted(value, sort)
}

func closeOrPark(keep bool) error {
	value, err := helper.Open()
	if err != nil { return err }
	return helper.CloseOrPark(value, keep)
}

func closeOrParkMethod(keep bool) error {
	value, err := helper.Open()
	if err != nil { return err }
	return value.CloseOrPark(keep)
}

func closeAfter() error {
	value, err := helper.Open()
	if err != nil { return err }
	return value.CloseAfter(2)
}

func shutdown() error {
	conn, err := helper.Dial()
	if err != nil { return err }
	return conn.Shutdown()
}

func shutdownConn() error {
	conn, err := helper.Dial()
	if err != nil { return err }
	return helper.ShutdownConn(conn)
}

func named() string {
	conn, err := helper.Dial() // want resource-not-closed
	if err != nil { return "" }
	return conn.Name()
}

func readAfterMethodValue() error {
	value, err := helper.Open()
	if err != nil { return err }
	_ = helper.CloseVia(value)
	_, err = value.Read()
	return err
}

func readAfterCloseOrPark(keep bool) error {
	value, err := helper.Open()
	if err != nil { return err }
	_ = value.CloseOrPark(keep)
	_, err = value.Read()
	return err
}

func readAfterCloseAfter() error {
	value, err := helper.Open()
	if err != nil { return err }
	_ = value.CloseAfter(1)
	_, err = value.Read()
	return err
}

func readAfterShutdown() error {
	conn, err := helper.Dial()
	if err != nil { return err }
	_ = conn.Shutdown()
	_, err = conn.Read()
	return err
}

func shutdownVia() error {
	value, err := helper.Open()
	if err != nil { return err }
	return value.ShutdownVia()
}

func releaseOrPark(keep bool) error {
	lease, err := helper.Borrow()
	if err != nil { return err }
	return helper.ReleaseOrPark(lease, keep)
}

func readAfterReleaseOrPark(keep bool) error {
	lease, err := helper.Borrow()
	if err != nil { return err }
	_ = helper.ReleaseOrPark(lease, keep)
	_, err = lease.Read()
	return err
}

func readAfterShutdownVia() error {
	value, err := helper.Open()
	if err != nil { return err }
	_ = value.ShutdownVia()
	_, err = value.Read()
	return err
}

func readAfterClose() error {
	value, err := helper.Open()
	if err != nil { return err }
	_ = value.Close()
	_, err = value.Read() // want resource-used-after-close
	return err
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
		t.Fatalf("helper source ownership = %#v", result.Files)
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
		t.Fatalf("helper diagnostics = %#v, want %#v", got, want)
	}
}
