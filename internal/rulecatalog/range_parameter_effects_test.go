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

// TestLifecycleRulesFollowRangedHelperElements covers each lifecycle rule
// that reads parameter summaries through helpers that range over a slice or
// variadic parameter. A helper ending every element discharges the
// obligation, a read-only range stays a borrow, and a conditional end stays
// ambiguous, so it is a hand-off rather than a report.
func TestLifecycleRulesFollowRangedHelperElements(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "go.mod"), "module example.com/ranged\n\ngo 1.26.0\n")
	writeFixture(
		t,
		filepath.Join(root, "helper", "helper.go"),
		`package helper

import (
	"context"
	"database/sql"
	"io"
)

func Borrow(io.Closer) {}
func BorrowCancel(context.CancelFunc) {}
func BorrowTransaction(*sql.Tx) {}

func CloseAll(closers ...io.Closer) {
	for _, closer := range closers { _ = closer.Close() }
}
func CloseSlice(closers []io.Closer) {
	for _, closer := range closers { _ = closer.Close() }
}
func CloseVia(closers ...io.Closer) { CloseSlice(closers) }
func CloseUnlessSkip(skip bool, closers ...io.Closer) {
	if skip { closers = nil }
	for _, closer := range closers { _ = closer.Close() }
}
type Closers []io.Closer

func (closers *Closers) reset() { *closers = nil }
func CloseResetting(closers Closers) {
	closers.reset()
	for _, closer := range closers { _ = closer.Close() }
}
func CloseResettingVia(closers ...io.Closer) { CloseResetting(closers) }
func ReadAll(closers ...io.Closer) {
	for _, closer := range closers { Borrow(closer) }
}
func MaybeCloseAll(close bool, closers ...io.Closer) {
	for _, closer := range closers {
		if close { _ = closer.Close() }
	}
}

func CancelAll(cancels ...context.CancelFunc) {
	for _, cancel := range cancels { cancel() }
}
func ReadCancels(cancels ...context.CancelFunc) {
	for _, cancel := range cancels { BorrowCancel(cancel) }
}
func MaybeCancelAll(invoke bool, cancels ...context.CancelFunc) {
	for _, cancel := range cancels {
		if invoke { cancel() }
	}
}

func RollbackAll(transactions ...*sql.Tx) {
	for _, transaction := range transactions { _ = transaction.Rollback() }
}
func ReadTransactions(transactions ...*sql.Tx) {
	for _, transaction := range transactions { BorrowTransaction(transaction) }
}
func MaybeRollbackAll(complete bool, transactions ...*sql.Tx) {
	for _, transaction := range transactions {
		if complete { _ = transaction.Rollback() }
	}
}
`,
	)
	path := filepath.Join(root, "sample.go")
	sample := `package sample

import (
	"context"
	"database/sql"
	"io"
	"net/http"
	"os"

	"example.com/ranged/helper"
)

func closedAll() error {
	file, err := os.Open("input")
	if err != nil { return err }
	helper.CloseAll(file)
	return nil
}

func closedSlice() error {
	file, err := os.Open("input")
	if err != nil { return err }
	helper.CloseVia(file)
	return nil
}

func readAll() error {
	file, err := os.Open("input") // want resource-not-closed
	if err != nil { return err }
	helper.ReadAll(file)
	return nil
}

func maybeClosedAll(close bool) error {
	file, err := os.Open("input")
	if err != nil { return err }
	helper.MaybeCloseAll(close, file)
	return nil
}

func usedAfterCloseAll() error {
	file, err := os.Open("input")
	if err != nil { return err }
	helper.CloseAll(file)
	_, err = file.Read(nil) // want resource-used-after-close
	return err
}

func skippedClose() error {
	file, err := os.Open("input")
	if err != nil { return err }
	helper.CloseUnlessSkip(true, file)
	_, err = file.Read(nil)
	return err
}

func resetClose() error {
	file, err := os.Open("input")
	if err != nil { return err }
	helper.CloseResettingVia(file)
	_, err = file.Read(nil)
	return err
}

func cancelledAll(parent context.Context) {
	_, cancel := context.WithCancel(parent)
	helper.CancelAll(cancel)
}

func readCancels(parent context.Context) {
	_, cancel := context.WithCancel(parent) // want context-cancel-leak
	helper.ReadCancels(cancel)
}

func maybeCancelledAll(parent context.Context, invoke bool) {
	_, cancel := context.WithCancel(parent)
	helper.MaybeCancelAll(invoke, cancel)
}

func rolledBackAll(database *sql.DB) error {
	transaction, err := database.Begin()
	if err != nil { return err }
	helper.RollbackAll(transaction)
	return nil
}

func readTransactions(database *sql.DB) error {
	transaction, err := database.Begin() // want sql-transaction-not-completed
	if err != nil { return err }
	helper.ReadTransactions(transaction)
	return nil
}

func maybeRolledBackAll(database *sql.DB, complete bool) error {
	transaction, err := database.Begin()
	if err != nil { return err }
	helper.MaybeRollbackAll(complete, transaction)
	return nil
}

func usedAfterRollbackAll(database *sql.DB) error {
	transaction, err := database.Begin()
	if err != nil { return err }
	helper.RollbackAll(transaction)
	_, err = transaction.Exec("SELECT 1") // want sql-transaction-used-after-completion
	return err
}

func closedBodies() error {
	response, err := http.Get("https://example.test")
	if err != nil { return err }
	helper.CloseAll(response.Body)
	return nil
}

func readBodies() error {
	response, err := http.Get("https://example.test")
	if err != nil { return err }
	helper.ReadAll(response.Body)
	return nil
}

func maybeClosedBodies(close bool) error {
	response, err := http.Get("https://example.test")
	if err != nil { return err }
	helper.MaybeCloseAll(close, response.Body)
	return nil
}

func usedBodyAfterCloseAll() error {
	response, err := http.Get("https://example.test")
	if err != nil { return err }
	helper.CloseAll(response.Body)
	_, err = io.ReadAll(response.Body) // want http-response-body-used-after-close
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
	overrides := map[string]rules.Severity{"http-response-body-not-closed": rules.SeverityWarn}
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
		t.Fatalf("ranged helper source ownership = %#v", result.Files)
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
		t.Fatalf("ranged helper diagnostics = %#v, want %#v", got, want)
	}
}
