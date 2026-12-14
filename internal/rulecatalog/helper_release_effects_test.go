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
// method value of a parameter, a close through a receiver field, and a
// close on one path and a hand-off on the other. Their callers are silent,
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

// TestResourceRulesFollowValueClosesPastFieldEnds covers helpers that end
// a field of their value and then the value itself, which still close the
// caller's value; and helpers that replace the field they closed or close
// only a local, which hand nothing off.
func TestResourceRulesFollowValueClosesPastFieldEnds(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "go.mod"), "module example.com/fields\n\ngo 1.26.0\n")
	writeFixture(
		t,
		filepath.Join(root, "helper", "helper.go"),
		`package helper

import "os"

type Server struct{ ln *os.File }

func Listen() (*Server, error) { return &Server{}, nil }
func (*Server) Close() error { return nil }
func (*Server) Accept() (int, error) { return 0, nil }

// Stop closes its listener field and then itself on every path.
func (server *Server) Stop() error {
	if err := server.ln.Close(); err != nil {
		_ = server.Close()
		return err
	}
	return server.Close()
}

// Drain closes only its listener field, on a path that returns later.
func (server *Server) Drain() error {
	if err := server.ln.Close(); err != nil { return err }
	return nil
}

// Halt closes its listener field beside a call on itself.
func (server *Server) Halt() error {
	err, _ := server.ln.Close(), server.flush()
	return err
}

// flush follows Halt, so its summary is built inside the walk of Halt.
func (*Server) flush() error { return nil }

// Shutdown closes its listener field and clears it.
func (server *Server) Shutdown() error { err := server.ln.Close(); server.ln = nil; return err }

// Maybe closes its listener field on one path only, and both paths join.
func (server *Server) Maybe(keep bool) {
	if keep { _ = server.ln.Name() } else { _ = server.ln.Close() }
}

var Sink = func(*Server) {}

// Retain hands itself to a call with an unknown summary, then closes its
// listener field.
func (server *Server) Retain() error { server.park(); return server.ln.Close() }
func (server *Server) park() { Sink(server) }

// Probe closes a file of its own, not a field of its server.
func Probe(server *Server) { file, _ := os.Open("probe"); _, _ = file.Close(), os.Stdin.Close() }

type Releaser interface{ Release() }

type Holder struct{ conn Releaser }

func Hold() (*Holder, error) { return &Holder{}, nil }
func (*Holder) Close() error { return nil }
func (*Holder) Read() (int, error) { return 0, nil }

// Finish releases its connection field and then closes itself.
func (holder *Holder) Finish() error { holder.conn.Release(); return holder.Close() }

type Log struct {
	file *os.File
	name string
}

func OpenLog() (*Log, error) { return &Log{}, nil }
func (*Log) Close() error { return nil }

// Rotate closes its file and keeps a new one in the same field.
func (log *Log) Rotate(path string) (err error) {
	_ = log.file.Close()
	log.file, err = os.Create(path)
	return err
}

// Retire closes its file and assigns another field, or the file field of
// another log, which leaves its own file closed.
func (log *Log) Retire(next *Log) { _ = log.file.Close(); log.name = "old"; next.file = os.Stdout }

type Inner struct{ file *os.File }

type Outer struct{ Inner }

func OpenOuter() (*Outer, error) { return &Outer{}, nil }
func (*Outer) Close() error { return nil }

// Renew closes its promoted file and keeps a new one through the explicit
// path to the same field.
func (outer *Outer) Renew(path string) (err error) {
	_ = outer.file.Close()
	outer.Inner.file, err = os.Create(path)
	return err
}

// Drop closes its file through a parenthesized selector.
func (outer *Outer) Drop() error { return (outer.Inner.file).Close() }

type Pair struct{ primary, backup Log }

func OpenPair() (*Pair, error) { return &Pair{}, nil }
func (*Pair) Close() error { return nil }

// Swap closes both files and replaces only the primary one.
func (pair *Pair) Swap(path string) (err error) {
	_, _ = pair.backup.file.Close(), pair.primary.file.Close()
	pair.primary.file, err = os.Create(path)
	return err
}
`,
	)
	path := filepath.Join(root, "sample.go")
	sample := `package sample

import "example.com/fields/helper"

func acceptAfterStop() error {
	server, err := helper.Listen()
	if err != nil { return err }
	_ = server.Stop()
	_, err = server.Accept() // want resource-used-after-close
	return err
}

func readAfterFinish() error {
	holder, err := helper.Hold()
	if err != nil { return err }
	_ = holder.Finish()
	_, err = holder.Read() // want resource-used-after-close
	return err
}

func drain() error { server, _ := helper.Listen(); return server.Drain() }
func shutdown() { server, _ := helper.Listen(); defer server.Shutdown() }
func retain() error { server, _ := helper.Listen(); return server.Retain() }
func swap() error { pair, _ := helper.OpenPair(); return pair.Swap("next") }
func maybe(keep bool) { server, _ := helper.Listen(); server.Maybe(keep) } // want resource-not-closed
func halt() error { server, _ := helper.Listen(); return server.Halt() }
func retire(next *helper.Log) { log, _ := helper.OpenLog(); log.Retire(next) }

func drop() error { outer, _ := helper.OpenOuter(); return outer.Drop() }

func rotate() error { log, _ := helper.OpenLog(); return log.Rotate("next") } // want resource-not-closed
func renew() error { outer, _ := helper.OpenOuter(); return outer.Renew("next") } // want resource-not-closed
func probe() { server, _ := helper.Listen(); helper.Probe(server) } // want resource-not-closed
`
	writeFixture(t, path, sample)
	assertHelperDiagnostics(t, root, path, sample)
}

// TestResourceNotClosedFollowsPromotedReceivers covers methods promoted
// from an embedded type. A promoted Shutdown that closes an embedded local
// type discharges the embedding value, by pointer or by value embedding,
// directly or through a method that forwards to it, and gains no
// resource-used-after-close report, while a promoted method that only
// borrows leaves the caller reported, as does one whose value gets Close
// from itself or from another field (DEVELOP-7481). Shutdown on an
// *http.Server closes it under its keyed standard library model, directly,
// promoted or forwarded (DEVELOP-7519), while any other standard library
// method has no summary and a promoted call of one is skipped as before: a
// method that only calls one still borrows its receiver, so passing it as
// a method value is no hand-off. A method that forwards its receiver to a helper with an
// unknown summary hands the value off, as calling that helper directly
// does (DEVELOP-7482).
func TestResourceNotClosedFollowsPromotedReceivers(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "go.mod"), "module example.com/promoted\n\ngo 1.26.0\n")
	writeFixture(
		t,
		filepath.Join(root, "base", "base.go"),
		`package base

type Base struct{ Hook func() }

func (*Base) Close() error { return nil }
func (base *Base) Shutdown() error { return base.Close() }
func (base *Base) Name() string { return "" }

// Parker hands its receiver off and has no Close.
type Parker struct{}

var parked []*Parker

func (parker *Parker) Park() { parked = append(parked, parker) }
`,
	)
	// Settle has build variants, so its summary is withheld and unknown
	// without any cycle, as a unit-level probe of ReceiverEffect showed.
	writeFixture(
		t,
		filepath.Join(root, "helper", "settle_linux.go"),
		"package helper\n\nfunc (drifter *Drifter) Settle() error { return drifter.Close() }\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "helper", "settle_other.go"),
		"//go:build !linux\n\npackage helper\n\nfunc (drifter *Drifter) Settle() error { return nil }\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "helper", "helper.go"),
		`package helper

import (
	"context"
	"io"
	"net/http"
	"testing"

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

// Rest calls Park, which hands its receiver off, so Rest does too.
func (local *Local) Rest() error { local.Park(); return nil }

// Owned declares its own Close, which a promoted Shutdown never calls.
type Owned struct{ *base.Base }

func (*Owned) Close() error { return nil }

func OpenOwned() (*Owned, error) { return &Owned{Base: &base.Base{}}, nil }

// Stop forwards to the promoted Shutdown, not to Close.
func (owned *Owned) Stop() error { return owned.Shutdown() }

// Mixed gets Park and Close from different fields.
type Mixed struct {
	*base.Parker
	*base.Base
}

func OpenMixed() (*Mixed, error) { return &Mixed{Parker: &base.Parker{}, Base: &base.Base{}}, nil }

// OpenManaged registers a promoted Shutdown as the value's cleanup.
func OpenManaged(t *testing.T) *Local {
	value := &Local{Base: &base.Base{}}
	t.Cleanup(func() { _ = value.Shutdown() })
	return value
}

// Pipe reads from its own field, not from the embedded value.
type Pipe struct {
	*base.Base
	Source io.Reader
}

func OpenPipe() (*Pipe, error) { return &Pipe{Base: &base.Base{}}, nil }

func (pipe *Pipe) Read(data []byte) (int, error) { return pipe.Source.Read(data) }

// Stop forwards to the promoted Shutdown.
func (pipe *Pipe) Stop() error { return pipe.Shutdown() }

// Stream embeds an interface, whose methods have no static callee.
type Stream struct{ io.ReadCloser }

func OpenStream() (*Stream, error) { return &Stream{}, nil }

// Drain reads through the embedded interface before closing it.
func (stream *Stream) Drain() error {
	_, _ = stream.Read(nil)
	return stream.Close()
}

// Value embeds the base type by value.
type Value struct{ base.Base }

func OpenValue() (*Value, error) { return &Value{}, nil }

type Server struct{ *http.Server }

func NewRaw() (*http.Server, error) { return &http.Server{}, nil }

func NewServer() (*Server, error) { return &Server{Server: &http.Server{}}, nil }

// Stop forwards to a promoted method of a standard library type.
func (server *Server) Stop(ctx context.Context) error { return server.Shutdown(ctx) }

// Serve calls a promoted standard library method, which has no fact.
func (server *Server) Serve() error { return server.ListenAndServe() }

// Front is declared before back, which it embeds.
type Front struct{ *back }

func OpenFront() (*Front, error) { return &Front{back: &back{}}, nil }

// Stop forwards to a promoted method declared later in the package.
func (front *Front) Stop() error { return front.Shutdown() }

type back struct{}

func (*back) Close() error { return nil }

func (value *back) Shutdown() error { return value.Close() }

// Holder embeds Local, whose Park hands its receiver off.
type Holder struct{ *Local }

func OpenHolder() (*Holder, error) { return &Holder{Local: &Local{Base: &base.Base{}}}, nil }

// Stash calls the promoted Park, which hands its receiver off, so Stash
// does too.
func (holder *Holder) Stash() error { holder.Park(); return nil }

// inner is summarized in the same pass as Outer.
type inner struct{}

func (*inner) Close() error { return nil }

func (value *inner) Shutdown() error { return value.Close() }

type Outer struct{ *inner }

func OpenOuterLocal() (*Outer, error) { return &Outer{inner: &inner{}}, nil }

// Stop forwards to a promoted method of the same package.
func (outer *Outer) Stop() error { return outer.Shutdown() }

// Drifter's Settle has an unknown summary; see settle_linux.go.
type Drifter struct{}

func (*Drifter) Close() error { return nil }

type Anchor struct{ *Drifter }

func OpenAnchor() (*Anchor, error) { return &Anchor{Drifter: &Drifter{}}, nil }

// Moor calls the promoted Settle, which is skipped, so Moor borrows.
func (anchor *Anchor) Moor() error { return anchor.Settle() }

// Group runs functions later.
type Group struct{}

func (*Group) Go(func() error) {}
`,
	)
	path := filepath.Join(root, "sample.go")
	sample := `package sample

import (
	"context"
	"testing"

	"example.com/promoted/helper"
)

func promotedLocal() error {
	value, err := helper.OpenLocal()
	if err != nil { return err }
	return value.Shutdown()
}

func forwardedLocal() error {
	value, err := helper.OpenLocal()
	if err != nil { return err }
	return value.Stop()
}

// The keyed model closes the server.
func rawExternal(ctx context.Context) error {
	server, err := helper.NewRaw()
	if err != nil { return err }
	return server.Shutdown(ctx)
}

func promotedExternal(ctx context.Context) error {
	server, err := helper.NewServer()
	if err != nil { return err }
	return server.Shutdown(ctx)
}

func forwardedExternal(ctx context.Context) error {
	server, err := helper.NewServer()
	if err != nil { return err }
	return server.Stop(ctx)
}

func hooked() error {
	value, err := helper.OpenLocal()
	if err != nil { return err }
	value.Hook()
	return value.Shutdown()
}

func drained() error {
	stream, err := helper.OpenStream()
	if err != nil { return err }
	return stream.Drain()
}

// An embedded Shutdown does not call the value's own Close.
func ownedPromoted() error {
	owned, err := helper.OpenOwned() // want resource-not-closed
	if err != nil { return err }
	return owned.Shutdown()
}

func ownedForwarded() error {
	owned, err := helper.OpenOwned() // want resource-not-closed
	if err != nil { return err }
	return owned.Stop()
}

// Park hands off the embedded Parker, not the Base that Close closes.
func mixedPark() {
	mixed, err := helper.OpenMixed() // want resource-not-closed
	if err != nil { return }
	mixed.Park()
}

func managed(t *testing.T) string {
	value := helper.OpenManaged(t)
	return value.Name()
}

// A forwarded close ends the value, as a promoted Close does on main.
func forwardedReadAfterStop() error {
	pipe, err := helper.OpenPipe()
	if err != nil { return err }
	if err := pipe.Stop(); err != nil { return err }
	_, err = pipe.Read(nil) // want resource-used-after-close
	return err
}

// Rest hands its receiver off, so its method value hands the value off.
func rested(group *helper.Group) {
	value, err := helper.OpenLocal()
	if err != nil { return }
	group.Go(value.Rest)
}

// Park hands its receiver to an opaque helper, as a direct call does.
func parkedExpression() {
	value, err := helper.OpenLocal()
	if err != nil { return }
	(*helper.Local).Park(value)
}

func samePackage() error {
	outer, err := helper.OpenOuterLocal()
	if err != nil { return err }
	return outer.Stop()
}

func declaredLater() error {
	front, err := helper.OpenFront()
	if err != nil { return err }
	return front.Stop()
}

// The promoted Park hands its receiver off, so Stash does too and its
// method value is a hand-off, like Rest.
func stashed(group *helper.Group) {
	holder, err := helper.OpenHolder()
	if err != nil { return }
	group.Go(holder.Stash)
}

// A borrowing method value is no hand-off.
// A promoted local callee with an unknown summary is skipped, as the
// standard library one in served is, so Moor borrows and its method value
// is no hand-off.
func moored(group *helper.Group) error {
	anchor, err := helper.OpenAnchor() // want resource-not-closed
	if err != nil { return err }
	group.Go(anchor.Moor)
	return nil
}

func served(group *helper.Group) error {
	server, err := helper.NewServer() // want resource-not-closed
	if err != nil { return err }
	group.Go(server.Serve)
	return nil
}

// A promoted standard library method expression closes the server too.
func expressedExternal(ctx context.Context) error {
	server, err := helper.NewServer()
	if err != nil { return err }
	return (*helper.Server).Shutdown(server, ctx)
}

// A promoted Shutdown ends the embedded value, not the reader Read uses.
func readAfterShutdown() error {
	pipe, err := helper.OpenPipe()
	if err != nil { return err }
	if err := pipe.Shutdown(); err != nil { return err }
	_, err = pipe.Read(nil)
	return err
}

func promotedValue() error {
	value, err := helper.OpenValue()
	if err != nil { return err }
	return value.Shutdown()
}

func promotedExpression() error {
	value, err := helper.OpenLocal()
	if err != nil { return err }
	return (*helper.Local).Shutdown(value)
}

// A promoted method that only borrows leaves the value open.
func promotedBorrow() string {
	value, err := helper.OpenLocal() // want resource-not-closed
	if err != nil { return "" }
	return value.Name()
}

func kept() {
	value, err := helper.OpenLocal()
	if err != nil { return }
	helper.Keep(value)
}

// Park forwards to Keep, whose summary is unknown.
func parked() {
	value, err := helper.OpenLocal()
	if err != nil { return }
	value.Park()
}
`
	writeFixture(t, path, sample)
	assertHelperDiagnostics(t, root, path, sample, "resource-used-after-close")
}

// TestResourceNotClosedEndsHTTPServersAtShutdown covers the keyed model
// for (*net/http.Server).Shutdown and Close, which close the server: a
// direct, promoted, value-embedded or forwarded call, a parameter
// forwarder and a test cleanup all discharge it, while a server that is
// never shut down, shut down on one path only, or whose embedding value
// declares its own Close is still reported. A Shutdown method of another
// package named Server proves nothing. ListenAndServe after Shutdown
// returns ErrServerClosed under the documented contract, so it is no
// resource-used-after-close report, but value-used-after-consume, which
// treats Shutdown as consuming, reports it. Close after a failed Shutdown
// is the documented way to force it, so neither rule reports it, on the
// server itself or promoted (DEVELOP-7519).
func TestResourceNotClosedEndsHTTPServersAtShutdown(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "go.mod"), "module example.com/servers\n\ngo 1.26.0\n")
	writeFixture(
		t,
		filepath.Join(root, "fake", "fake.go"),
		`package fake

import "context"

// Server only shares the standard library names.
type Server struct{ open bool }

func (*Server) Close() error { return nil }

func (server *Server) Shutdown(context.Context) error { server.open = false; return nil }

func New() (*Server, error) { return &Server{}, nil }
`,
	)
	writeFixture(
		t,
		filepath.Join(root, "helper", "helper.go"),
		`package helper

import (
	"context"
	"net/http"
	"testing"
)

func NewRaw() (*http.Server, error) { return &http.Server{}, nil }

type Server struct{ *http.Server }

func NewServer() (*Server, error) { return &Server{Server: &http.Server{}}, nil }

// Stop forwards to the promoted Shutdown.
func (server *Server) Stop(ctx context.Context) error { return server.Shutdown(ctx) }

// Halt forwards to the promoted Close.
func (server *Server) Halt() error { return server.Close() }

// Value embeds the server by value.
type Value struct{ http.Server }

func NewValue() (*Value, error) { return &Value{}, nil }

// Owned declares its own Close, which a promoted Shutdown never calls.
type Owned struct{ *http.Server }

func (*Owned) Close() error { return nil }

func NewOwned() (*Owned, error) { return &Owned{Server: &http.Server{}}, nil }

// Stop forwards a server parameter to Shutdown.
func Stop(ctx context.Context, server *http.Server) error { return server.Shutdown(ctx) }

// Managed registers Shutdown as the server's cleanup.
func Managed(t *testing.T) *http.Server {
	server := &http.Server{}
	t.Cleanup(func() { _ = server.Shutdown(context.Background()) })
	return server
}
`,
	)
	path := filepath.Join(root, "sample.go")
	sample := `package sample

import (
	"context"
	"testing"

	"example.com/servers/fake"
	"example.com/servers/helper"
)

func direct(ctx context.Context) error {
	server, err := helper.NewRaw()
	if err != nil { return err }
	return server.Shutdown(ctx)
}

func directClose() error {
	server, err := helper.NewRaw()
	if err != nil { return err }
	return server.Close()
}

func promoted(ctx context.Context) error {
	server, err := helper.NewServer()
	if err != nil { return err }
	return server.Shutdown(ctx)
}

func promotedValue(ctx context.Context) error {
	server, err := helper.NewValue()
	if err != nil { return err }
	return server.Shutdown(ctx)
}

func forwarded(ctx context.Context) error {
	server, err := helper.NewServer()
	if err != nil { return err }
	return server.Stop(ctx)
}

func forwardedClose() error {
	server, err := helper.NewServer()
	if err != nil { return err }
	return server.Halt()
}

func forwardedParameter(ctx context.Context) error {
	server, err := helper.NewRaw()
	if err != nil { return err }
	return helper.Stop(ctx, server)
}

func deferred(ctx context.Context) error {
	server, err := helper.NewServer()
	if err != nil { return err }
	defer server.Shutdown(ctx)
	return server.ListenAndServe()
}

func managed(t *testing.T) string {
	server := helper.Managed(t)
	return server.Addr
}

func neverShutDown() error {
	server, err := helper.NewRaw() // want resource-not-closed
	if err != nil { return err }
	return server.ListenAndServe()
}

func promotedNeverShutDown() error {
	server, err := helper.NewServer() // want resource-not-closed
	if err != nil { return err }
	return server.ListenAndServe()
}

func shutDownOnOnePath(ctx context.Context, done bool) error {
	server, err := helper.NewRaw() // want resource-not-closed
	if err != nil { return err }
	if done { return server.Shutdown(ctx) }
	return nil
}

// An embedded Shutdown does not call the value's own Close.
func ownedPromoted(ctx context.Context) error {
	server, err := helper.NewOwned() // want resource-not-closed
	if err != nil { return err }
	return server.Shutdown(ctx)
}

// The model is keyed by package, not by method name.
func lookalike(ctx context.Context) error {
	server, err := fake.New() // want resource-not-closed
	if err != nil { return err }
	return server.Shutdown(ctx)
}

// ListenAndServe after Shutdown returns ErrServerClosed by contract, which
// is no closed-handle operation but does use the consumed server.
func serveAfterShutdown(ctx context.Context) error {
	server, err := helper.NewRaw()
	if err != nil { return err }
	_ = server.Shutdown(ctx)
	return server.ListenAndServe() // want value-used-after-consume
}

// Close forces a Shutdown whose context expired.
func closeAfterShutdown(ctx context.Context) error {
	server, err := helper.NewServer()
	if err != nil { return err }
	if err := server.Shutdown(ctx); err != nil { return server.Close() }
	return nil
}

// The same on the server itself, whose Shutdown both rules follow.
func closeAfterRawShutdown(ctx context.Context) error {
	server, err := helper.NewRaw()
	if err != nil { return err }
	if err := server.Shutdown(ctx); err != nil { return server.Close() }
	return nil
}
`
	writeFixture(t, path, sample)
	assertHelperDiagnostics(t, root, path, sample, "resource-used-after-close")
}

// assertHelperDiagnostics checks that the rules named by the sample's want
// comments report exactly those lines of the analyzed sample, and that each
// quiet rule reports nothing.
func assertHelperDiagnostics(t *testing.T, root, path, sample string, quiet ...string) {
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
	for _, rule := range quiet {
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
