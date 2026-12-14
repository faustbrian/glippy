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
// method value of a parameter, and a close on one path and a hand-off on
// the other. Their callers are silent,
// a use after them gains no report, and a helper that only reads still
// leaves its caller reported.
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
	assertHelperDiagnostics(t, root, path, sample)
}

// TestResourceRulesFollowMethodValuesOfPlainTypes covers a parenthesized
// method value in a range, which go/cfg adds to a block bare, and method
// values of Release, Commit and Rollback on a type that is neither a pgx
// pool nor a transaction, which hand the value off only when the method
// ends it.
func TestResourceRulesFollowMethodValuesOfPlainTypes(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "go.mod"), "module example.com/plain\n\ngo 1.26.0\n")
	writeFixture(
		t,
		filepath.Join(root, "helper", "helper.go"),
		`package helper

type Server struct{}

func Listen() (*Server, error) { return &Server{}, nil }
func (*Server) Close() error { return nil }
func (*Server) All(func(int) bool) {}

// Each ranges over a parenthesized method value that only reads.
func Each(server *Server) { for range (server.All) {} }

type Job struct{}

func Start() (*Job, error) { return &Job{}, nil }
func (*Job) Close() error { return nil }
func (*Job) Release() {}
func (*Job) Commit() error { return nil }
func (job *Job) Rollback() error { return job.Close() }

func Released(job *Job, run func(func())) { run(job.Release) }
func Committed(job *Job, run func(func() error)) { run(job.Commit) }
func RolledBack(job *Job, run func(func() error)) { run(job.Rollback) }
`,
	)
	path := filepath.Join(root, "sample.go")
	sample := `package sample

import "example.com/plain/helper"

func each() {
	server, err := helper.Listen() // want resource-not-closed
	if err != nil { return }
	helper.Each(server)
}

func released(run func(func())) {
	job, err := helper.Start() // want resource-not-closed
	if err != nil { return }
	helper.Released(job, run)
}

func committed(run func(func() error)) {
	job, err := helper.Start() // want resource-not-closed
	if err != nil { return }
	helper.Committed(job, run)
}

func rolledBack(run func(func() error)) {
	job, err := helper.Start()
	if err != nil { return }
	helper.RolledBack(job, run)
}
`
	writeFixture(t, path, sample)
	assertHelperDiagnostics(t, root, path, sample)
}

// TestResourceNotClosedStillReportsPromotedAndForwardedReceivers records
// the helper shapes an obligation still cannot follow, because a summary
// for them is missing or unknown. A promoted method is never summarized for
// the embedding value, whether the embedded type is in another package or
// the standard library, so a promoted Shutdown that closes it leaves the
// caller reported, directly or through a method that forwards to it
// (DEVELOP-7481). A method that forwards its receiver to a helper with an
// unknown summary is unknown itself and leaves its caller reported, while
// calling that helper directly hands the value off (DEVELOP-7482). Each
// such report is a known false positive.
func TestResourceNotClosedStillReportsPromotedAndForwardedReceivers(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "go.mod"), "module example.com/promoted\n\ngo 1.26.0\n")
	writeFixture(
		t,
		filepath.Join(root, "base", "base.go"),
		`package base

type Base struct{ open bool }

func (*Base) Close() error { return nil }
func (base *Base) Shutdown() error { return base.Close() }
func (base *Base) Name() string { return "" }
`,
	)
	writeFixture(
		t,
		filepath.Join(root, "helper", "helper.go"),
		`package helper

import (
	"context"
	"net/http"

	"example.com/promoted/base"
)

type Local struct{ *base.Base }

func OpenLocal() (*Local, error) { return &Local{Base: &base.Base{}}, nil }

// Stop forwards to a promoted method of an embedded type.
func (local *Local) Stop() error { return local.Shutdown() }

// Sink is a dynamic function, so the summary of Keep is unknown.
var Sink = func(*Local) {}

func Keep(local *Local) { Sink(local) }

// Park forwards its receiver to Keep.
func (local *Local) Park() { Keep(local) }

type Server struct{ *http.Server }

func NewServer() (*Server, error) { return &Server{Server: &http.Server{}}, nil }

// Stop forwards to a promoted method of a standard library type.
func (server *Server) Stop(ctx context.Context) error { return server.Shutdown(ctx) }
`,
	)
	path := filepath.Join(root, "sample.go")
	sample := `package sample

import (
	"context"

	"example.com/promoted/helper"
)

// DEVELOP-7481: a promoted method is never summarized.
func promotedLocal() error {
	value, err := helper.OpenLocal() // want resource-not-closed
	if err != nil { return err }
	return value.Shutdown()
}

// DEVELOP-7481
func forwardedLocal() error {
	value, err := helper.OpenLocal() // want resource-not-closed
	if err != nil { return err }
	return value.Stop()
}

// DEVELOP-7481
func promotedExternal(ctx context.Context) error {
	server, err := helper.NewServer() // want resource-not-closed
	if err != nil { return err }
	return server.Shutdown(ctx)
}

// DEVELOP-7481
func forwardedExternal(ctx context.Context) error {
	server, err := helper.NewServer() // want resource-not-closed
	if err != nil { return err }
	return server.Stop(ctx)
}

func kept() {
	value, err := helper.OpenLocal()
	if err != nil { return }
	helper.Keep(value)
}

// DEVELOP-7482: Park forwards to Keep, whose summary is unknown.
func parked() {
	value, err := helper.OpenLocal() // want resource-not-closed
	if err != nil { return }
	value.Park()
}
`
	writeFixture(t, path, sample)
	assertHelperDiagnostics(t, root, path, sample)
}

// assertHelperDiagnostics checks that the rules named by the sample's want
// comments report exactly those lines of the analyzed sample.
func assertHelperDiagnostics(t *testing.T, root, path, sample string) {
	t.Helper()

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
