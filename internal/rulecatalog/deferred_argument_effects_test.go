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
	defer run(func() *helper.Writer { writer = helper.NewWriter(); return writer }()) // want value-used-after-consume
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
	run(func() *helper.Writer { writer = helper.NewWriter(); return writer }()) // want value-used-after-consume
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
