package rulecatalog_test

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

// pgxLifecycleModule writes a module with stub pgx v5 lifecycle APIs so
// fixtures can exercise rows and transactions without a network dependency.
func pgxLifecycleModule(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/pgxlifecycle\n\ngo 1.25.0\n\nrequire github.com/jackc/pgx/v5 v5.0.0\n\nreplace github.com/jackc/pgx/v5 => ./pgx\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "pgx", "go.mod"),
		"module github.com/jackc/pgx/v5\n\ngo 1.25.0\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "pgx", "pgx.go"),
		`package pgx

import "context"

type Rows interface {
	Close()
	Err() error
	Next() bool
	Scan(...any) error
}

type TxOptions struct{}

type Conn struct{}

func (*Conn) Query(context.Context, string, ...any) (Rows, error) { return nil, nil }
func (*Conn) Begin(context.Context) (Tx, error) { return nil, nil }
func (*Conn) BeginTx(context.Context, TxOptions) (Tx, error) { return nil, nil }

type Tx interface {
	Begin(context.Context) (Tx, error)
	Commit(context.Context) error
	Rollback(context.Context) error
	Exec(context.Context, string, ...any) (int64, error)
	Query(context.Context, string, ...any) (Rows, error)
}

type TxBeginner interface {
	Begin(context.Context) (Tx, error)
}

func BeginFunc(context.Context, TxBeginner, func(Tx) error) error { return nil }

func CollectRows[T any](Rows, func(Rows) (T, error)) ([]T, error) { return nil, nil }
`,
	)
	writeFixture(
		t,
		filepath.Join(root, "pgx", "pgxpool", "pool.go"),
		`package pgxpool

import (
	"context"

	"github.com/jackc/pgx/v5"
)

type Pool struct{}

func (*Pool) Query(context.Context, string, ...any) (pgx.Rows, error) { return nil, nil }
func (*Pool) Begin(context.Context) (pgx.Tx, error) { return nil, nil }
func (*Pool) BeginTx(context.Context, pgx.TxOptions) (pgx.Tx, error) { return nil, nil }
func (*Pool) Acquire(context.Context) (*Conn, error) { return nil, nil }

type Conn struct{}

func (*Conn) Begin(context.Context) (pgx.Tx, error) { return nil, nil }
func (*Conn) BeginTx(context.Context, pgx.TxOptions) (pgx.Tx, error) { return nil, nil }
func (*Conn) Release() {}

type Tx struct{}

func (*Tx) Begin(context.Context) (pgx.Tx, error) { return nil, nil }
`,
	)
	for name, content := range files {
		writeFixture(t, filepath.Join(root, name), content)
	}
	return root
}

func runPGXLifecycleRule(t *testing.T, root, ruleID string) analysis.PackageResult {
	t.Helper()
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	result, err := analysis.RunPackages(
		context.Background(),
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{ruleID: rules.SeverityWarn},
			SourceGoVersion: "go1.25",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"./sample/..."},
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.LoadDiagnostics) != 0 || len(result.SourceProblems) != 0 {
		t.Fatalf(
			"%s fixture did not load: %#v %#v",
			ruleID,
			result.LoadDiagnostics,
			result.SourceProblems,
		)
	}
	return result
}

func TestUncheckedRowsErrorReportsPGXRows(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"log"
	"context"
	"database/sql"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func connUnchecked(ctx context.Context, conn *pgx.Conn) error {
	connRows, err := conn.Query(ctx, "SELECT 1")
	if err != nil { return err }
	defer connRows.Close()
	for connRows.Next() {}
	return nil
}

func poolPartial(ctx context.Context, pool *pgxpool.Pool, report bool) error {
	poolRows, err := pool.Query(ctx, "SELECT 1")
	if err != nil { return err }
	defer poolRows.Close()
	for poolRows.Next() {}
	if report { return poolRows.Err() }
	return nil
}

func txUnchecked(ctx context.Context, tx pgx.Tx) {
	txRows, _ := tx.Query(ctx, "SELECT 1")
	for txRows.Next() {}
}

func sqlUnchecked(rows *sql.Rows) {
	for sqlRows := rows; sqlRows.Next(); {}
}

func ownedParameter(ownedRows pgx.Rows) {
	defer ownedRows.Close()
	for ownedRows.Next() {}
}

func borrowedRows(rows pgx.Rows) {
	for rows.Next() {}
}

func borrowedSQLRows(rows *sql.Rows) {
	for rows.Next() {}
}

var visit = func(rows pgx.Rows) {
	for rows.Next() {}
}

type cursor struct{ pgx.Rows }

func promotedNext(ctx context.Context, pool *pgxpool.Pool) {
	rows, _ := pool.Query(ctx, "SELECT 1")
	wrappedRows := cursor{rows}
	defer wrappedRows.Close()
	for wrappedRows.Next() {}
}

func insertedBreak(ctx context.Context, pool *pgxpool.Pool) ([]int, error) {
	insertedRows, err := pool.Query(ctx, "INSERT INTO t (v) VALUES (1), (2) RETURNING id")
	if err != nil { return nil, err }
	defer insertedRows.Close()
	var ids []int
	for insertedRows.Next() {
		if len(ids) == 1 { ids = ids[:1]; break }
		ids = append(ids, 0)
	}
	return ids, insertedRows.Err()
}

func selectPage(ctx context.Context, pool *pgxpool.Pool, query string) ([]int, error) {
	rows, err := pool.Query(ctx, "SELECT id FROM t ORDER BY id LIMIT 3")
	if err != nil { return nil, err }
	defer rows.Close()
	var ids []int
	for rows.Next() {
		if len(ids) == 2 { break }
		ids = append(ids, 0)
	}
	if err := rows.Err(); err != nil { return nil, err }
	dynamic, err := pool.Query(ctx, query)
	if err != nil { return nil, err }
	defer dynamic.Close()
	for dynamic.Next() { break }
	return ids, dynamic.Err()
}

func closedBreak(ctx context.Context, pool *pgxpool.Pool) ([]int, error) {
	rows, err := pool.Query(ctx, "INSERT INTO t (v) VALUES (1), (2) RETURNING id")
	if err != nil { return nil, err }
	var ids []int
outer:
	for rows.Next() {
		for range ids {
			break
		}
		switch len(ids) {
		case 1:
			break outer
		}
		ids = append(ids, 0)
	}
	rows.Close()
	return ids, rows.Err()
}

func deferredAfterLoop(ctx context.Context, pool *pgxpool.Pool) ([]int, error) {
	rows, err := pool.Query(ctx, "DELETE FROM t RETURNING id")
	if err != nil { return nil, err }
	var ids []int
	for rows.Next() { break }
	defer rows.Close()
	noop := func() { rows.Close() }
	noop()
	rows.Close()
	return ids, rows.Err()
}

func closeBeforeBreak(ctx context.Context, pool *pgxpool.Pool) ([]int, error) {
	rows, err := pool.Query(ctx, "INSERT INTO t (v) VALUES (1), (2) RETURNING id")
	if err != nil { return nil, err }
	defer rows.Close()
	var ids []int
loop:
	for rows.Next() {
		if len(ids) == 1 { rows.Close(); break }
		switch len(ids) {
		case 2:
			rows.Close()
			break loop
		}
		select {
		case <-ctx.Done():
			rows.Close()
			break loop
		default:
		}
		ids = append(ids, 0)
	}
	return ids, rows.Err()
}

func branchAcquisitions(ctx context.Context, pool *pgxpool.Pool, insert bool) ([]int, error) {
	var rows pgx.Rows
	var err error
	if insert {
		rows, err = pool.Query(ctx, "INSERT INTO t (v) VALUES (1) RETURNING id")
	} else {
		rows, err = pool.Query(ctx, "SELECT id FROM t")
	}
	if err != nil { return nil, err }
	defer rows.Close()
	var ids []int
	for rows.Next() { break }
	// DEVELOP-6648: the INSERT branch reaches this loop too, but only the
	// last acquisition in source order is read, so this is not reported.
	return ids, rows.Err()
}

func reachingSelect(ctx context.Context, pool *pgxpool.Pool) ([]int, error) {
	rows, err := pool.Query(ctx, "INSERT INTO t (v) VALUES (1) RETURNING id")
	if err != nil { return nil, err }
	rows.Close()
	rows, err = pool.Query(ctx, "SELECT id FROM t", "returning")
	if err != nil { return nil, err }
	defer rows.Close()
	var ids []int
	for rows.Next() { break }
	if err := rows.Err(); err != nil { return nil, err }
	rows.Close()
	rows, err = pool.Query(ctx, "DELETE FROM t RETURNING id")
	if err != nil { return nil, err }
	for rows.Next() {}
	return ids, rows.Err()
}

func openRows() pgx.Rows { return nil }

func unknownQuery() error {
	rows := openRows()
	defer rows.Close()
	for rows.Next() { break }
	return rows.Err()
}

func innerBreakOnly(ctx context.Context, pool *pgxpool.Pool) error {
	rows, err := pool.Query(ctx, "SELECT 1")
	if err != nil { return err }
	defer rows.Close()
	for rows.Next() {
		for {
			break
		}
		func() {
			for {
				break
			}
		}()
	}
	return rows.Err()
}

func handedOff(ctx context.Context, pool *pgxpool.Pool) error {
	rows, err := pool.Query(ctx, "SELECT 1")
	if err != nil { return err }
	defer rows.Close()
	for rows.Next() {}
	return finish(rows)
}

func finish(rows pgx.Rows) error { return rows.Err() }

func returnedAfterLoop(ctx context.Context, pool *pgxpool.Pool) (pgx.Rows, error) {
	rows, err := pool.Query(ctx, "SELECT 1")
	if err != nil { return nil, err }
	for rows.Next() {}
	return rows, nil
}

func loggedSQL(db *sql.DB, logger *log.Logger) error {
	loggedRows, err := db.Query("SELECT 1")
	if err != nil { return err }
	defer loggedRows.Close()
	for loggedRows.Next() {}
	logger.Println(loggedRows)
	log.Printf("%v", loggedRows)
	return nil
}

func checked(ctx context.Context, pool *pgxpool.Pool) error {
	rows, err := pool.Query(ctx, "SELECT 1")
	if err != nil { return err }
	defer rows.Close()
	for rows.Next() {}
	return rows.Err()
}

func checkedCondition(rows pgx.Rows) error {
	for rows.Next() {}
	if err := rows.Err(); err != nil { return err }
	return nil
}

func collected(ctx context.Context, pool *pgxpool.Pool) ([]int, error) {
	rows, err := pool.Query(ctx, "SELECT 1")
	if err != nil { return nil, err }
	return pgx.CollectRows(rows, func(pgx.Rows) (int, error) { return 0, nil })
}

type lookalike struct{}
func (*lookalike) Next() bool { return false }
func (*lookalike) Err() error { return nil }
func unrelated(rows *lookalike) {
	for rows.Next() {}
}
`
	root := pgxLifecycleModule(t, map[string]string{"sample/sample.go": input})
	result := runPGXLifecycleRule(t, root, "unchecked-rows-error")
	assertRuleRanges(
		t,
		input,
		result,
		"unchecked-rows-error",
		"rows-error-not-checked",
		[]string{
			"connRows.Next()",
			"poolRows.Next()",
			"txRows.Next()",
			"sqlRows.Next()",
			"ownedRows.Next()",
			"wrappedRows.Next()",
			"insertedRows.Next()",
			"loggedRows.Next()",
		},
	)
}

func TestSQLTransactionNotCompletedReportsPGXTransactions(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"
	"errors"

	"example.com/pgxlifecycle/helper"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func poolMissing(ctx context.Context, pool *pgxpool.Pool) error {
	poolTx, err := pool.Begin(ctx)
	if err != nil { return err }
	_, err = poolTx.Exec(ctx, "UPDATE t SET v = 1")
	return err
}

func poolTxPartial(ctx context.Context, pool *pgxpool.Pool, commit bool) error {
	partialTx, err := pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil { return err }
	if commit { return partialTx.Commit(ctx) }
	return errors.New("not committed")
}

func connMissing(ctx context.Context, conn *pgx.Conn) error {
	connTx, err := conn.BeginTx(ctx, pgx.TxOptions{})
	if err != nil { return err }
	_, _ = connTx.Exec(ctx, "UPDATE t SET v = 1")
	return nil
}

func acquiredMissing(ctx context.Context, conn *pgxpool.Conn) error {
	acquiredTx, err := conn.Begin(ctx)
	if err != nil { return err }
	_, _ = acquiredTx.Exec(ctx, "UPDATE t SET v = 1")
	return nil
}

func savepointMissing(ctx context.Context, outer pgx.Tx) error {
	savepointTx, err := outer.Begin(ctx)
	if err != nil { return err }
	_, _ = savepointTx.Exec(ctx, "UPDATE t SET v = 1")
	return nil
}

func borrowedByHelper(ctx context.Context, pool *pgxpool.Pool) error {
	borrowedTx, err := pool.Begin(ctx)
	if err != nil { return err }
	helper.Borrow(ctx, borrowedTx)
	return nil
}

func deferredRollback(ctx context.Context, pool *pgxpool.Pool) error {
	tx, err := pool.Begin(ctx)
	if err != nil { return err }
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, "UPDATE t SET v = 1"); err != nil { return err }
	return tx.Commit(ctx)
}

func completedBranches(ctx context.Context, conn *pgx.Conn, commit bool) error {
	tx, err := conn.Begin(ctx)
	if err != nil { return err }
	if commit { return tx.Commit(ctx) }
	return tx.Rollback(ctx)
}

func completedByHelper(ctx context.Context, pool *pgxpool.Pool) error {
	tx, err := pool.Begin(ctx)
	if err != nil { return err }
	helper.Complete(ctx, tx)
	return nil
}

func transferred(ctx context.Context, pool *pgxpool.Pool) (pgx.Tx, error) {
	tx, err := pool.Begin(ctx)
	if err != nil { return nil, err }
	return tx, nil
}

func callbackManaged(ctx context.Context, pool *pgxpool.Pool) error {
	return run(ctx, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE t SET v = 1")
		return err
	})
}

func run(context.Context, func(pgx.Tx) error) error { return nil }

func connBeginMissing(ctx context.Context, conn *pgx.Conn) error {
	connBeginTx, err := conn.Begin(ctx)
	if err != nil { return err }
	_, _ = connBeginTx.Exec(ctx, "UPDATE t SET v = 1")
	return nil
}

func acquiredBeginMissing(ctx context.Context, conn *pgxpool.Conn) error {
	acquiredBeginTx, err := conn.BeginTx(ctx, pgx.TxOptions{})
	if err != nil { return err }
	_, _ = acquiredBeginTx.Exec(ctx, "UPDATE t SET v = 1")
	return nil
}

func poolSavepointMissing(ctx context.Context, outer *pgxpool.Tx) error {
	poolSavepointTx, err := outer.Begin(ctx)
	if err != nil { return err }
	_, _ = poolSavepointTx.Exec(ctx, "UPDATE t SET v = 1")
	return nil
}

type wrapper struct{}

func (*wrapper) Begin(context.Context) (pgx.Tx, error) { return nil, nil }

func wrapped(ctx context.Context, db *wrapper) error {
	wrapperTx, err := db.Begin(ctx)
	if err != nil { return err }
	_, _ = wrapperTx.Exec(ctx, "UPDATE t SET v = 1")
	return nil
}

func beginTx(ctx context.Context, pool *pgxpool.Pool) (pgx.Tx, error) { return pool.Begin(ctx) }

func lowerWrapped(ctx context.Context, pool *pgxpool.Pool) error {
	lowerTx, err := beginTx(ctx, pool)
	if err != nil { return err }
	_, _ = lowerTx.Exec(ctx, "UPDATE t SET v = 1")
	return nil
}

type beginner interface {
	BeginTx(context.Context, pgx.TxOptions) (pgx.Tx, error)
}

func throughInterface(ctx context.Context, db beginner) error {
	interfaceTx, err := db.BeginTx(ctx, pgx.TxOptions{})
	if err != nil { return err }
	_, _ = interfaceTx.Exec(ctx, "UPDATE t SET v = 1")
	return nil
}

type embeddedPool struct{ *pgxpool.Pool }

func promoted(ctx context.Context, db embeddedPool) error {
	promotedTx, err := db.Begin(ctx)
	if err != nil { return err }
	_, _ = promotedTx.Exec(ctx, "UPDATE t SET v = 1")
	return nil
}

func beginFunc(ctx context.Context, pool *pgxpool.Pool) error {
	return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE t SET v = 1")
		return err
	})
}

type session struct{ current pgx.Tx }

func (s *session) Tx() (pgx.Tx, error) { return s.current, nil }

func getter(ctx context.Context, s *session) error {
	tx, err := s.Tx()
	if err != nil { return err }
	_, _ = tx.Exec(ctx, "UPDATE t SET v = 1")
	return nil
}

func txFromContext(context.Context) (pgx.Tx, error) { return nil, nil }

func contextGetter(ctx context.Context) error {
	tx, err := txFromContext(ctx)
	if err != nil { return err }
	_, _ = tx.Exec(ctx, "UPDATE t SET v = 1")
	return nil
}

func valueCall(ctx context.Context, begin []func() (pgx.Tx, error)) error {
	tx, err := begin[0]()
	if err != nil { return err }
	_, _ = tx.Exec(ctx, "UPDATE t SET v = 1")
	return nil
}

type unitOfWork struct{ tx pgx.Tx }

func storedInField(ctx context.Context, pool *pgxpool.Pool) (*unitOfWork, error) {
	tx, err := pool.Begin(ctx)
	if err != nil { return nil, err }
	work := &unitOfWork{}
	work.tx = tx
	return work, nil
}
`
	root := pgxLifecycleModule(
		t,
		map[string]string{
			"sample/sample.go": input,
			"helper/helper.go": `package helper

import (
	"context"

	"github.com/jackc/pgx/v5"
)

func Borrow(context.Context, pgx.Tx) {}

func Complete(ctx context.Context, tx pgx.Tx) { _ = tx.Rollback(ctx) }
`,
		},
	)
	result := runPGXLifecycleRule(t, root, "sql-transaction-not-completed")
	assertRuleRanges(
		t,
		input,
		result,
		"sql-transaction-not-completed",
		"transaction-not-completed",
		[]string{
			"poolTx",
			"partialTx",
			"connTx",
			"acquiredTx",
			"savepointTx",
			"borrowedTx",
			"connBeginTx",
			"acquiredBeginTx",
			"poolSavepointTx",
			"wrapperTx",
			"lowerTx",
			"interfaceTx",
			"promotedTx",
		},
	)
}

func TestSQLTransactionNotCompletedCoversPoolOnlyPackages(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"

	"github.com/jackc/pgx/v5/pgxpool"
)

func poolOnly(ctx context.Context, pool *pgxpool.Pool) error {
	poolOnlyTx, err := pool.Begin(ctx)
	if err != nil { return err }
	_, err = poolOnlyTx.Exec(ctx, "UPDATE t SET v = 1")
	return err
}
`
	root := pgxLifecycleModule(t, map[string]string{"sample/sample.go": input})
	result := runPGXLifecycleRule(t, root, "sql-transaction-not-completed")
	assertRuleRanges(
		t,
		input,
		result,
		"sql-transaction-not-completed",
		"transaction-not-completed",
		[]string{"poolOnlyTx"},
	)
}

func TestSQLTransactionNotCompletedFollowsPromotedBeginWithoutDirectImport(t *testing.T) {
	t.Parallel()

	input := `package sample

import "example.com/pgxlifecycle/store"

func promoted(db store.DB) error {
	promotedTx, err := db.Begin()
	if err != nil { return err }
	_, _ = promotedTx.Exec("UPDATE t SET v = 1")
	return nil
}

func completed(db store.DB) error {
	tx, err := db.Begin()
	if err != nil { return err }
	return tx.Commit()
}
`
	root := pgxLifecycleModule(
		t,
		map[string]string{
			"sample/sample.go": input,
			"store/store.go": `package store

import "database/sql"

type DB struct{ *sql.DB }
`,
		},
	)
	result := runPGXLifecycleRule(t, root, "sql-transaction-not-completed")
	assertRuleRanges(
		t,
		input,
		result,
		"sql-transaction-not-completed",
		"transaction-not-completed",
		[]string{"promotedTx"},
	)
}
