package rulecatalog_test

import (
	"sort"
	"strings"
	"testing"
)

// formattingBorrowStarts runs ruleID over input and returns the start
// offsets of its diagnostics in order.
func formattingBorrowStarts(t *testing.T, ruleID, input string) []int {
	t.Helper()
	root := pgxLifecycleModule(t, map[string]string{"sample/sample.go": input})
	result := runPGXLifecycleRule(t, root, ruleID)
	starts := make([]int, 0)
	for _, file := range result.Files {
		for _, diagnostic := range file.Diagnostics {
			starts = append(starts, diagnostic.Range.Start)
		}
	}
	sort.Ints(starts)
	return starts
}

func assertFormattingBorrowStarts(t *testing.T, ruleID, input string, markers ...string) {
	t.Helper()
	want := make([]int, 0, len(markers))
	for _, marker := range markers {
		offset := strings.Index(input, marker)
		if offset < 0 {
			t.Fatalf("marker %q not found", marker)
		}
		want = append(want, offset)
	}
	sort.Ints(want)
	got := formattingBorrowStarts(t, ruleID, input)
	if len(got) != len(want) {
		t.Fatalf("%s starts = %v, want %v", ruleID, got, want)
	}
	for index := range want {
		if got[index] != want[index] {
			t.Fatalf("%s starts = %v, want %v", ruleID, got, want)
		}
	}
}

func TestResourceNotClosedTreatsFormattingAsBorrow(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"bufio"
	"fmt"
	"log"
	"log/slog"
	"os"
)

func printed() {
	printedFile, _ := os.Create("a")
	fmt.Printf("opened %v\n", printedFile)
}

func logged(logger *log.Logger) {
	loggedFile, _ := os.Create("b")
	logger.Println("opened", loggedFile)
}

func attr() {
	attrFile, _ := os.Create("c")
	slog.Info("opened", slog.Any("file", attrFile), slog.Group("g", "f", attrFile))
}

func written() {
	writtenFile, _ := os.Create("d")
	fmt.Fprintf(writtenFile, "x")
}

func describe(f *os.File) { slog.Debug("file", "f", f) }

func viaHelper() {
	helperFile, _ := os.Create("e")
	describe(helperFile)
}

func closed() {
	closedFile, _ := os.Create("f")
	log.Printf("opened %v", closedFile)
	_ = closedFile.Close()
}

func kept() *log.Logger {
	keptFile, _ := os.Create("g")
	return log.New(keptFile, "", 0)
}

func buffered() *bufio.Writer {
	bufferedFile, _ := os.Create("h")
	return bufio.NewWriter(bufferedFile)
}
`
	assertFormattingBorrowStarts(
		t,
		"resource-not-closed",
		input,
		"printedFile, _",
		"loggedFile, _",
		"attrFile, _",
		"writtenFile, _",
		"helperFile, _",
	)
}

func TestSQLTransactionNotCompletedTreatsFormattingAsBorrow(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"
	"database/sql"
	"log/slog"
)

func logged(ctx context.Context, db *sql.DB) error {
	loggedTx, err := db.BeginTx(ctx, nil)
	if err != nil { return err }
	slog.InfoContext(ctx, "begun", "tx", loggedTx)
	return nil
}

func committed(ctx context.Context, db *sql.DB) error {
	committedTx, err := db.BeginTx(ctx, nil)
	if err != nil { return err }
	slog.InfoContext(ctx, "begun", "tx", committedTx)
	return committedTx.Commit()
}
`
	assertFormattingBorrowStarts(t, "sql-transaction-not-completed", input, "loggedTx, err")
}

func TestPGXRowsNotClosedTreatsFormattingAsBorrow(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"
	"log"

	"github.com/jackc/pgx/v5/pgxpool"
)

func logged(ctx context.Context, pool *pgxpool.Pool) error {
	loggedRows, err := pool.Query(ctx, "SELECT 1")
	if err != nil { return err }
	log.Printf("rows %v", loggedRows)
	return nil
}

func closed(ctx context.Context, pool *pgxpool.Pool) error {
	closedRows, err := pool.Query(ctx, "SELECT 1")
	if err != nil { return err }
	defer closedRows.Close()
	log.Printf("rows %v", closedRows)
	return nil
}
`
	assertFormattingBorrowStarts(t, "pgx-rows-not-closed", input, "loggedRows, err")
}

func TestPGXConnNotReleasedTreatsFormattingAsBorrow(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/jackc/pgx/v5/pgxpool"
)

func logged(ctx context.Context, pool *pgxpool.Pool, logger *slog.Logger) error {
	loggedConn, err := pool.Acquire(ctx)
	if err != nil { return err }
	(*slog.Logger).Warn(logger, "acquired", "conn", loggedConn)
	return nil
}

func described(ctx context.Context, pool *pgxpool.Pool) (string, error) {
	describedConn, err := pool.Acquire(ctx)
	if err != nil { return "", err }
	return fmt.Sprint(describedConn), nil
}

func released(ctx context.Context, pool *pgxpool.Pool) error {
	releasedConn, err := pool.Acquire(ctx)
	if err != nil { return err }
	defer releasedConn.Release()
	slog.Info("acquired", "conn", releasedConn)
	return nil
}
`
	assertFormattingBorrowStarts(
		t,
		"pgx-conn-not-released",
		input,
		"loggedConn, err",
		"describedConn, err",
	)
}

func TestPGXResourceRulesIgnoreFormattingBeforeErrorGuard(t *testing.T) {
	t.Parallel()

	rowsInput := `package sample

import (
	"context"
	"log/slog"

	"github.com/jackc/pgx/v5/pgxpool"
)

func logged(ctx context.Context, pool *pgxpool.Pool) error {
	loggedRows, err := pool.Query(ctx, "SELECT 1")
	slog.Debug("q", "rows", loggedRows, "err", err)
	if err != nil { return err }
	return nil
}
`
	assertFormattingBorrowStarts(t, "pgx-rows-not-closed", rowsInput, "loggedRows, err")

	connInput := `package sample

import (
	"context"
	"log/slog"

	"github.com/jackc/pgx/v5/pgxpool"
)

func logged(ctx context.Context, pool *pgxpool.Pool) error {
	loggedConn, err := pool.Acquire(ctx)
	slog.Debug("q", "conn", loggedConn, "err", err)
	if err != nil { return err }
	return nil
}
`
	assertFormattingBorrowStarts(t, "pgx-conn-not-released", connInput, "loggedConn, err")
}

func TestStatementOutsideTransactionTreatsFormattingAsBorrow(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"
	"database/sql"
	"log"
)

func logged(ctx context.Context, db *sql.DB) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil { return err }
	defer tx.Rollback()
	log.Printf("tx %v", tx)
	if _, err := db.ExecContext(ctx, "UPDATE audit SET seen = true"); err != nil { return err }
	return tx.Commit()
}
`
	assertFormattingBorrowStarts(t, "statement-outside-transaction", input, "db.ExecContext")
}

func TestHTTPResponseBodyNotClosedTreatsFormattingAsBorrow(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"fmt"
	"net/http"
)

func logged() error {
	loggedResponse, err := http.Get("https://example.com")
	if err != nil { return err }
	fmt.Println(loggedResponse)
	return nil
}
`
	assertFormattingBorrowStarts(
		t,
		"http-response-body-not-closed",
		input,
		"loggedResponse, err",
	)
}

func TestContextCancelLeakTreatsFormattingAsBorrow(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"
	"log"
	"log/slog"
	"os"
)

func logged(parent context.Context) context.Context {
	child, loggedCancel := context.WithCancel(parent)
	slog.Info("cancel", "f", loggedCancel)
	return child
}

func kept() *slog.Logger {
	keptFile, _ := os.Create("x")
	return slog.New(slog.NewJSONHandler(keptFile, nil))
}

func output() {
	outputFile, _ := os.Create("y")
	log.SetOutput(outputFile)
}
`
	assertFormattingBorrowStarts(t, "context-cancel-leak", input, "child, loggedCancel")
	assertFormattingBorrowStarts(t, "resource-not-closed", input)
}
