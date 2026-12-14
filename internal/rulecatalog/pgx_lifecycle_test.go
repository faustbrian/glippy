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
	Values() ([]any, error)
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

func CollectRows[T any](rows Rows, _ func(Rows) (T, error)) ([]T, error) {
	defer rows.Close()
	return nil, nil
}

func ForEachRow(rows Rows, _ []any, _ func() error) (int64, error) {
	defer rows.Close()
	return 0, nil
}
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
func (*Conn) Hijack() *pgx.Conn { return nil }
func (*Conn) Conn() *pgx.Conn { return nil }
func (*Conn) Exec(context.Context, string, ...any) (int64, error) { return 0, nil }
func (*Conn) Query(context.Context, string, ...any) (pgx.Rows, error) { return nil, nil }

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
	result, err := runFixturePackages(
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
	var branchRows pgx.Rows
	var err error
	if insert {
		branchRows, err = pool.Query(ctx, "INSERT INTO t (v) VALUES (1) RETURNING id")
	} else {
		branchRows, err = pool.Query(ctx, "SELECT id FROM t")
	}
	if err != nil { return nil, err }
	defer branchRows.Close()
	var ids []int
	for branchRows.Next() { break }
	return ids, branchRows.Err()
}

type store struct{ pool *pgxpool.Pool }

func (s *store) query(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
	return s.pool.Query(ctx, sql, args...)
}

func helperReturning(ctx context.Context, s *store) ([]int, error) {
	helperRows, err := s.query(ctx, "INSERT INTO t (v) VALUES (1) RETURNING id")
	if err != nil { return nil, err }
	defer helperRows.Close()
	var ids []int
	for helperRows.Next() { break }
	return ids, helperRows.Err()
}

type statement string

func (s *store) queryStatement(ctx context.Context, sql statement, args ...any) (pgx.Rows, error) {
	return s.pool.Query(ctx, string(sql), args...)
}

func namedQueryType(ctx context.Context, s *store) ([]int, error) {
	namedRows, err := s.queryStatement(ctx, "INSERT INTO t (v) VALUES (1) RETURNING id")
	if err != nil { return nil, err }
	defer namedRows.Close()
	var ids []int
	for namedRows.Next() { break }
	return ids, namedRows.Err()
}

func (s *store) queryByID(ctx context.Context, id int, args ...any) (pgx.Rows, error) {
	return s.pool.Query(ctx, "SELECT id FROM t WHERE id = $1", append([]any{id}, args...)...)
}

func idQuery(ctx context.Context, s *store) ([]int, error) {
	rows, err := s.queryByID(ctx, 1)
	if err != nil { return nil, err }
	defer rows.Close()
	var ids []int
	for rows.Next() { break }
	return ids, rows.Err()
}

func deadRows(ctx context.Context, pool *pgxpool.Pool) ([]int, error) {
	rows, err := pool.Query(ctx, "SELECT id FROM t")
	if err != nil { return nil, err }
	defer rows.Close()
	var ids []int
	for rows.Next() {
		break
		rows, err = pool.Query(ctx, "INSERT INTO t (v) VALUES (1) RETURNING id")
	}
	return ids, rows.Err()
}

func cteReturning(ctx context.Context, pool *pgxpool.Pool) ([]int, error) {
	cteRows, err := pool.Query(ctx, "WITH d AS (DELETE FROM t RETURNING id) SELECT id FROM d")
	if err != nil { return nil, err }
	defer cteRows.Close()
	var ids []int
	for cteRows.Next() { break }
	return ids, cteRows.Err()
}

func returningWords(ctx context.Context, pool *pgxpool.Pool) ([]int, error) {
	var ids []int
	commented, err := pool.Query(ctx, "SELECT id FROM t -- returning id\n/* RETURNING */")
	if err != nil { return nil, err }
	defer commented.Close()
	for commented.Next() { break }
	if err := commented.Err(); err != nil { return nil, err }
	literal, err := pool.Query(ctx, "SELECT id FROM t WHERE note = 'returning id'")
	if err != nil { return nil, err }
	defer literal.Close()
	for literal.Next() { break }
	if err := literal.Err(); err != nil { return nil, err }
	quoted, err := pool.Query(ctx, "SELECT $body$ RETURNING id $body$ FROM t")
	if err != nil { return nil, err }
	defer quoted.Close()
	for quoted.Next() { break }
	return ids, quoted.Err()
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
			"branchRows.Next()",
			"helperRows.Next()",
			"namedRows.Next()",
			"cteRows.Next()",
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

func TestPGXRowsNotClosedReportsOpenRows(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"
	"errors"

	"example.com/pgxlifecycle/helper"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var errNegative = errors.New("negative")

func earlyExit(ctx context.Context, pool *pgxpool.Pool) ([]int, error) {
	exitRows, err := pool.Query(ctx, "SELECT id FROM t")
	if err != nil { return nil, err }
	var ids []int
	for exitRows.Next() {
		var id int
		if err := exitRows.Scan(&id); err != nil { return nil, err }
		if id < 0 { return nil, errNegative }
		ids = append(ids, id)
	}
	return ids, exitRows.Err()
}

func readAll(rows pgx.Rows, err error) error { return err }

func handedToReader(ctx context.Context, pool *pgxpool.Pool) error {
	readerRows, err := pool.Query(ctx, "SELECT id FROM t")
	return readAll(readerRows, err)
}

func scanReturn(ctx context.Context, pool *pgxpool.Pool) ([]int, error) {
	rows, err := pool.Query(ctx, "SELECT id FROM t")
	if err != nil { return nil, err }
	var ids []int
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil { return nil, err }
		var values []any
		values, err = rows.Values()
		if err != nil { return nil, err }
		_ = values
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func storedNext(ctx context.Context, pool *pgxpool.Pool) (bool, error) {
	rows, err := pool.Query(ctx, "SELECT id FROM t")
	if err != nil { return false, err }
	first := rows.Next()
	if !first { return false, rows.Err() }
	rows.Close()
	return true, nil
}

func guardInLoop(ctx context.Context, pool *pgxpool.Pool, ids []int) {
	for range ids {
		rows, err := pool.Query(ctx, "SELECT id FROM t")
		if err != nil { continue }
		rows.Close()
	}
}

type reader struct{}

func (reader) read(rows pgx.Rows, err error) (bool, error) {
	if err != nil { return false, err }
	defer rows.Close()
	return rows.Next(), nil
}

func readerReassigns(ctx context.Context, pool *pgxpool.Pool, r reader) error {
	rows, err := pool.Query(ctx, "SELECT id FROM t")
	_, err = r.read(rows, err)
	return err
}

func readSingle(rows pgx.Rows, err error) error {
	if err != nil { return err }
	defer rows.Close()
	return nil
}

func forward(rows pgx.Rows, err error) error { return readSingle(rows, err) }

func chained(ctx context.Context, pool *pgxpool.Pool) error {
	rows, err := pool.Query(ctx, "SELECT id FROM t")
	return forward(rows, err)
}

var errDone = errors.New("done")

func guardVariants(ctx context.Context, pool *pgxpool.Pool, ready bool) error {
	rows, err := pool.Query(ctx, "SELECT 1")
	observe(err)
	if nil != err { return err }
	if err == errDone { rows.Close(); return nil }
	rows.Close()
	other, otherErr := pool.Query(ctx, "SELECT 2")
	if otherErr == nil || ready {
		if other != nil { other.Close() }
		return nil
	}
	return otherErr
}

func conjunction(ctx context.Context, pool *pgxpool.Pool, ready bool) error {
	conjunctionRows, err := pool.Query(ctx, "SELECT 1")
	if err == nil && ready {
		conjunctionRows.Close()
		return nil
	}
	return err
}

func observe(error) {}

func guardAfterStatements(ctx context.Context, pool *pgxpool.Pool) error {
	rows, err := pool.Query(ctx, "SELECT id FROM t")
	observe(err)
	if err != nil { return err }
	rows.Close()
	return nil
}

func breakOut(ctx context.Context, conn *pgx.Conn) error {
	breakRows, _ := conn.Query(ctx, "SELECT id FROM t")
	for breakRows.Next() {
		break
	}
	return nil
}

func neverRead(ctx context.Context, tx pgx.Tx) error {
	unreadRows, err := tx.Query(ctx, "SELECT id FROM t")
	if err != nil { return err }
	if unreadRows == nil { return errors.New("no rows") }
	return nil
}

func borrowed(ctx context.Context, pool *pgxpool.Pool) error {
	borrowedRows, err := pool.Query(ctx, "SELECT id FROM t")
	if err != nil { return err }
	helper.BorrowRows(borrowedRows)
	return nil
}

func deferred(ctx context.Context, pool *pgxpool.Pool) error {
	rows, err := pool.Query(ctx, "SELECT id FROM t")
	if err != nil { return err }
	defer rows.Close()
	for rows.Next() {
		if err := rows.Scan(); err != nil { return err }
	}
	return rows.Err()
}

func branchesGuarded(ctx context.Context, pool *pgxpool.Pool, first bool) error {
	var rows pgx.Rows
	var err error
	if first {
		rows, err = pool.Query(ctx, "SELECT 1")
	} else if !first {
		rows, err = pool.Query(ctx, "SELECT 2")
	} else {
		rows, err = pool.Query(ctx, "SELECT 3")
	}
	if err != nil { return err }
	defer rows.Close()
	return nil
}

type narrowRows interface {
	Next() bool
	Close()
}

func narrowed(ctx context.Context, pool *pgxpool.Pool) error {
	var rows narrowRows
	var err error
	rows, err = pool.Query(ctx, "SELECT 1")
	if err != nil { return err }
	defer rows.Close()
	return nil
}

func handedWithError(ctx context.Context, pool *pgxpool.Pool) error {
	rows, err := pool.Query(ctx, "SELECT 1")
	return helper.ReadRows(rows, err)
}

func drained(ctx context.Context, pool *pgxpool.Pool) error {
	rows, err := pool.Query(ctx, "SELECT id FROM t")
	if err != nil { return err }
	for rows.Next() {}
	return rows.Err()
}

func single(ctx context.Context, conn *pgx.Conn) (int, error) {
	rows, err := conn.Query(ctx, "SELECT id FROM t")
	if err != nil { return 0, err }
	if !rows.Next() { return 0, rows.Err() }
	var id int
	err = rows.Scan(&id)
	rows.Close()
	return id, err
}

func collected(ctx context.Context, pool *pgxpool.Pool) ([]int, error) {
	rows, err := pool.Query(ctx, "SELECT id FROM t")
	if err != nil { return nil, err }
	return pgx.CollectRows(rows, func(pgx.Rows) (int, error) { return 0, nil })
}

func eachRow(ctx context.Context, conn *pgxpool.Conn) error {
	rows, _ := conn.Query(ctx, "SELECT id FROM t")
	_, err := pgx.ForEachRow(rows, nil, func() error { return nil })
	return err
}

func closedByHelper(ctx context.Context, pool *pgxpool.Pool) error {
	rows, err := pool.Query(ctx, "SELECT id FROM t")
	if err != nil { return err }
	helper.CloseRows(rows)
	return nil
}

func returned(ctx context.Context, pool *pgxpool.Pool) (pgx.Rows, error) {
	rows, err := pool.Query(ctx, "SELECT id FROM t")
	if err != nil { return nil, err }
	return rows, nil
}

type lookalikeRows struct{}
func (*lookalikeRows) Next() bool { return false }
func (*lookalikeRows) Close() {}
func open() *lookalikeRows { return nil }
func unrelated() {
	rows := open()
	for rows.Next() { break }
}
`
	root := pgxLifecycleModule(
		t,
		map[string]string{
			"sample/sample.go": input,
			"helper/helper.go": `package helper

import "github.com/jackc/pgx/v5"

func BorrowRows(pgx.Rows) {}

func CloseRows(rows pgx.Rows) { rows.Close() }

func ReadRows(rows pgx.Rows, err error) error {
	if err != nil { return err }
	defer rows.Close()
	return nil
}
`,
		},
	)
	result := runPGXLifecycleRule(t, root, "pgx-rows-not-closed")
	assertRuleRanges(
		t,
		input,
		result,
		"pgx-rows-not-closed",
		"rows-not-closed",
		[]string{
			"exitRows",
			"readerRows",
			"conjunctionRows",
			"breakRows",
			"unreadRows",
			"borrowedRows",
		},
	)
}

func TestPGXConnNotReleasedReportsAcquiredConnections(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"

	"example.com/pgxlifecycle/helper"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func missing(ctx context.Context, pool *pgxpool.Pool) error {
	missingConn, err := pool.Acquire(ctx)
	if err != nil { return err }
	_, err = missingConn.Exec(ctx, "SELECT 1")
	return err
}

func partial(ctx context.Context, pool *pgxpool.Pool, fail bool) error {
	partialConn, err := pool.Acquire(ctx)
	if err != nil { return err }
	if fail { return nil }
	partialConn.Release()
	return nil
}

func borrowed(ctx context.Context, pool *pgxpool.Pool) error {
	borrowedConn, err := pool.Acquire(ctx)
	if err != nil { return err }
	helper.BorrowConn(borrowedConn)
	return nil
}

func deferred(ctx context.Context, pool *pgxpool.Pool) error {
	conn, err := pool.Acquire(ctx)
	if err != nil { return err }
	defer conn.Release()
	_, err = conn.Exec(ctx, "SELECT 1")
	return err
}

func hijacked(ctx context.Context, pool *pgxpool.Pool) (*pgx.Conn, error) {
	conn, err := pool.Acquire(ctx)
	if err != nil { return nil, err }
	return conn.Hijack(), nil
}

func releasedByHelper(ctx context.Context, pool *pgxpool.Pool) error {
	conn, err := pool.Acquire(ctx)
	if err != nil { return err }
	helper.ReleaseConn(conn)
	return nil
}

func releaseHandedBack(ctx context.Context, pool *pgxpool.Pool) (*pgx.Conn, func(), error) {
	conn, err := pool.Acquire(ctx)
	if err != nil { return nil, nil, err }
	return conn.Conn(), conn.Release, nil
}

func hijackedByHelper(ctx context.Context, pool *pgxpool.Pool) error {
	conn, err := pool.Acquire(ctx)
	if err != nil { return err }
	_ = helper.HijackConn(conn)
	return nil
}

func releasedThroughInterface(ctx context.Context, pool *pgxpool.Pool) error {
	conn, err := pool.Acquire(ctx)
	if err != nil { return err }
	helper.ReleaseThroughInterface(conn)
	return nil
}

func returned(ctx context.Context, pool *pgxpool.Pool) (*pgxpool.Conn, error) {
	conn, err := pool.Acquire(ctx)
	if err != nil { return nil, err }
	return conn, nil
}

func acquireLocal(ctx context.Context, pool *pgxpool.Pool) (*pgxpool.Conn, error) {
	if pool == nil { return nil, nil }
	ready := func() bool { return true }
	_ = ready()
	conn, err := pool.Acquire(ctx)
	if err != nil { return nil, err }
	return conn, nil
}

func wrappedAcquire(ctx context.Context, pool *pgxpool.Pool) error {
	localConn, err := acquireLocal(ctx, pool)
	if err != nil { return err }
	_, err = localConn.Exec(ctx, "SELECT 1")
	return err
}

type embeddedPool struct{ *pgxpool.Pool }

func promotedAcquire(ctx context.Context, pool embeddedPool) error {
	promotedConn, err := pool.Acquire(ctx)
	if err != nil { return err }
	_, err = promotedConn.Exec(ctx, "SELECT 1")
	return err
}

type session struct{ conn *pgxpool.Conn }

func (s *session) Conn() (*pgxpool.Conn, error) { return s.conn, nil }

func getter(ctx context.Context, s *session) error {
	conn, err := s.Conn()
	if err != nil { return err }
	_, err = conn.Exec(ctx, "SELECT 1")
	return err
}

func throughValue(ctx context.Context, acquire func(context.Context) (*pgxpool.Conn, error)) error {
	conn, err := acquire(ctx)
	if err != nil { return err }
	_, err = conn.Exec(ctx, "SELECT 1")
	return err
}

func nilOnly(context.Context) (*pgxpool.Conn, error) { return nil, nil }

func fromNilOnly(ctx context.Context) error {
	conn, err := nilOnly(ctx)
	if err != nil { return err }
	_, err = conn.Exec(ctx, "SELECT 1")
	return err
}

type wrapperPool struct{}
func (*wrapperPool) Acquire(context.Context) (*pgxpool.Conn, error) { return nil, nil }
func wrappedPool(ctx context.Context, pool *wrapperPool) error {
	conn, err := pool.Acquire(ctx)
	if err != nil { return err }
	_, err = conn.Exec(ctx, "SELECT 1")
	return err
}

func lookup(context.Context) *pgxpool.Conn { return nil }

func notAcquired(ctx context.Context) error {
	conn := lookup(ctx)
	_, err := conn.Exec(ctx, "SELECT 1")
	return err
}
`
	root := pgxLifecycleModule(
		t,
		map[string]string{
			"sample/sample.go": input,
			"helper/helper.go": `package helper

import (
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func BorrowConn(*pgxpool.Conn) {}

func ReleaseConn(conn *pgxpool.Conn) { conn.Release() }

func HijackConn(conn *pgxpool.Conn) *pgx.Conn { return conn.Hijack() }

type Releaser interface{ Release() }

func ReleaseThroughInterface(conn Releaser) { conn.Release() }
`,
		},
	)
	result := runPGXLifecycleRule(t, root, "pgx-conn-not-released")
	assertRuleRanges(
		t,
		input,
		result,
		"pgx-conn-not-released",
		"connection-not-released",
		[]string{"missingConn", "partialConn", "borrowedConn", "localConn", "promotedConn"},
	)
}

func TestPGXResourceRulesMetadataAndPolicies(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	for _, ruleID := range []string{"pgx-rows-not-closed", "pgx-conn-not-released"} {
		metadata, found := registry.Metadata(ruleID)
		if !found ||
			metadata.DefaultSeverity != rules.SeverityWarn ||
			!reflect.DeepEqual(
				metadata.Presets,
				[]rules.Preset{rules.PresetCorrectness},
			) ||
			metadata.Requirement != rules.RequireControlFlow ||
			!metadata.RequiresEffectFacts ||
			metadata.RunOnGenerated ||
			metadata.RunDespiteTypeErrors ||
			len(metadata.Fixes) != 0 ||
			metadata.MinimumGoVersion != "1.25" {
			t.Fatalf("%s metadata = %#v, found = %v", ruleID, metadata, found)
		}
	}

	for name, input := range
		map[string]string{
			"generated": `// Code generated by test. DO NOT EDIT.
package sample

import (
	"context"

	"github.com/jackc/pgx/v5/pgxpool"
)

func run(ctx context.Context, pool *pgxpool.Pool) {
	conn, _ := pool.Acquire(ctx)
	rows, _ := conn.Query(ctx, "SELECT 1")
	_ = rows
}
`,
			"database-sql-only": `package sample

import (
	"context"
	"database/sql"
)

func run(ctx context.Context, db *sql.DB) {
	conn, _ := db.Conn(ctx)
	_ = conn
}
`,
		} {
		root := pgxLifecycleModule(t, map[string]string{"sample/sample.go": input})
		for _, ruleID := range []string{"pgx-rows-not-closed", "pgx-conn-not-released"} {
			result := runPGXLifecycleRule(t, root, ruleID)
			if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 0 {
				t.Fatalf("%s %s result = %#v", name, ruleID, result)
			}
		}
	}
}

func TestPGXRowsNotClosedFollowsAcquisitionsMadeInBranches(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func branchesUnclosed(ctx context.Context, pool *pgxpool.Pool, first bool) error {
	var rows pgx.Rows
	var err error
	if first {
		rows, err = pool.Query(ctx, "SELECT 1")
	} else {
		rows, err = pool.Query(ctx, "SELECT 2")
	}
	if err != nil { return err }
	_ = rows.Scan()
	return nil
}

func finalBranch(ctx context.Context, pool *pgxpool.Pool, read bool) {
	var rows pgx.Rows
	_ = rows
	converted := pgx.Rows(nil)
	_ = converted
	if read {
		rows, _ = pool.Query(ctx, "SELECT 3")
	}
}
`
	root := pgxLifecycleModule(t, map[string]string{"sample/sample.go": input})
	result := runPGXLifecycleRule(t, root, "pgx-rows-not-closed")
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 3 {
		t.Fatalf("branch acquisition result = %#v", result)
	}
	searchFrom := 0
	for index, diagnostic := range result.Files[0].Diagnostics {
		relative := strings.Index(input[searchFrom:], "rows, ")
		if relative < 0 {
			t.Fatalf("missing acquisition %d", index)
		}
		start := searchFrom + relative
		if diagnostic.Range.Start != start || diagnostic.Range.End != start + len("rows") {
			t.Fatalf("branch acquisition diagnostic[%d] = %#v", index, diagnostic)
		}
		searchFrom = start + 1
	}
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

func TestPGXRowsNotClosedTreatsIteratingHelpersAsOwners(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"

	"example.com/pgxlifecycle/helper"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func scanIDs(rows pgx.Rows) ([]int, error) {
	var ids []int
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil { return nil, err }
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func list(ctx context.Context, pool *pgxpool.Pool) ([]int, error) {
	rows, err := pool.Query(ctx, "SELECT id FROM t")
	if err != nil { return nil, err }
	return scanIDs(rows)
}

func listRemote(ctx context.Context, pool *pgxpool.Pool) ([]int, error) {
	rows, err := pool.Query(ctx, "SELECT id FROM t")
	if err != nil { return nil, err }
	return helper.ScanIDs(rows)
}

func peek(rows pgx.Rows) error { return rows.Err() }

func peeked(ctx context.Context, pool *pgxpool.Pool) error {
	peekedRows, err := pool.Query(ctx, "SELECT id FROM t")
	if err != nil { return err }
	return peek(peekedRows)
}
`
	root := pgxLifecycleModule(
		t,
		map[string]string{
			"sample/sample.go": input,
			"helper/helper.go": `package helper

import "github.com/jackc/pgx/v5"

func ScanIDs(rows pgx.Rows) ([]int, error) {
	var ids []int
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil { return nil, err }
		ids = append(ids, id)
	}
	return ids, rows.Err()
}
`,
		},
	)
	result := runPGXLifecycleRule(t, root, "pgx-rows-not-closed")
	assertRuleRanges(
		t,
		input,
		result,
		"pgx-rows-not-closed",
		"rows-not-closed",
		[]string{"peekedRows"},
	)
}

func TestPGXRowsNotClosedForgetsStoredNextAfterReacquisition(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"

	"github.com/jackc/pgx/v5/pgxpool"
)

func reacquired(ctx context.Context, pool *pgxpool.Pool) error {
	rows, err := pool.Query(ctx, "a")
	if err != nil { return err }
	first := rows.Next()
	rows.Close()
	rows, err = pool.Query(ctx, "b")
	if err != nil { return err }
	if !first { return nil }
	rows.Close()
	return nil
}

func stored(ctx context.Context, pool *pgxpool.Pool) error {
	rows, err := pool.Query(ctx, "a")
	if err != nil { return err }
	more := rows.Next()
	if !more { return nil }
	rows.Close()
	return nil
}
`
	root := pgxLifecycleModule(t, map[string]string{"sample/sample.go": input})
	result := runPGXLifecycleRule(t, root, "pgx-rows-not-closed")
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 1 {
		t.Fatalf("pgx-rows-not-closed result = %#v", result)
	}
	want := strings.Index(input, "rows, err = pool")
	if got := result.Files[0].Diagnostics[0].Range.Start; got != want {
		t.Fatalf("diagnostic start = %d, want %d", got, want)
	}
}

func TestPGXConnNotReleasedSkipsWrappersThatArrangeRelease(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

func acquire(ctx context.Context, p *pgxpool.Pool) (*pgxpool.Conn, func(), error) {
	c, err := p.Acquire(ctx)
	if err != nil { return nil, nil, err }
	return c, c.Release, nil
}

func use(ctx context.Context, p *pgxpool.Pool) error {
	conn, release, err := acquire(ctx, p)
	if err != nil { return err }
	defer release()
	_, err = conn.Exec(ctx, "SELECT 1")
	return err
}

func acquireForTest(t *testing.T, p *pgxpool.Pool) *pgxpool.Conn {
	conn, err := p.Acquire(context.Background())
	if err != nil { t.Fatal(err) }
	t.Cleanup(conn.Release)
	return conn
}

func useInTest(t *testing.T, p *pgxpool.Pool) {
	conn := acquireForTest(t, p)
	_, _ = conn.Exec(context.Background(), "SELECT 1")
}

func plainAcquire(ctx context.Context, p *pgxpool.Pool) (*pgxpool.Conn, error) {
	c, err := p.Acquire(ctx)
	if err != nil { return nil, err }
	return c, nil
}

func usePlain(ctx context.Context, p *pgxpool.Pool) error {
	plainConn, err := plainAcquire(ctx, p)
	if err != nil { return err }
	_, err = plainConn.Exec(ctx, "SELECT 1")
	return err
}
`
	root := pgxLifecycleModule(t, map[string]string{"sample/sample.go": input})
	result := runPGXLifecycleRule(t, root, "pgx-conn-not-released")
	assertRuleRanges(
		t,
		input,
		result,
		"pgx-conn-not-released",
		"connection-not-released",
		[]string{"plainConn"},
	)
}

func TestResourceNotClosedKeepsPartialHelperCloses(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"os"
	"testing"
)

type store struct{ f *os.File }

func openStore() (*store, error) {
	f, err := os.Create("x")
	return &store{f}, err
}

func (s *store) Close() error { return s.f.Close() }

func (s *store) flushOrClose() {
	if err := s.f.Sync(); err != nil { _ = s.Close() }
}

func (s *store) Shutdown() { s.flushOrClose(); _ = s.Close() }

func useStore() error {
	s, err := openStore()
	if err != nil { return err }
	s.Shutdown()
	return nil
}

func flushOrCloseFile(f *os.File) {
	if err := f.Sync(); err != nil { _ = f.Close() }
}

func finish(f *os.File) { flushOrCloseFile(f); _ = f.Close() }

func openTemp(t *testing.T) *os.File {
	f, _ := os.CreateTemp("", "x")
	t.Cleanup(func() { finish(f) })
	return f
}

func useTemp(t *testing.T) {
	f := openTemp(t)
	_, _ = f.WriteString("x")
}

type lease struct{}

func (*lease) Release() {}
func (*lease) Close() error { return nil }

func newLease() *lease { return &lease{} }

type releaseCloser interface {
	Release()
	Close() error
}

func finishLease(l releaseCloser) { l.Release(); _ = l.Close() }

func useLease() {
	l := newLease()
	finishLease(l)
}

func leaked() {
	leakedFile, _ := os.Create("y")
	_, _ = leakedFile.WriteString("y")
}
`
	root := pgxLifecycleModule(t, map[string]string{"sample/sample.go": input})
	result := runPGXLifecycleRule(t, root, "resource-not-closed")
	if len(result.Files) != 1 {
		t.Fatalf("resource-not-closed result = %#v", result)
	}
	diagnostics := result.Files[0].Diagnostics
	if len(diagnostics) != 1 ||
		diagnostics[0].Range.Start != strings.Index(input, "leakedFile") {
		t.Fatalf("resource-not-closed diagnostics = %#v", diagnostics)
	}
}

func TestPGXResourceRulesRejectIncompleteContext(t *testing.T) {
	t.Parallel()

	for _, rule := range
		[]rules.Rule{rules.NewPGXRowsNotClosedRule(), rules.NewPGXConnNotReleasedRule()} {
		controlFlow := rule.(rules.ControlFlowRule)
		if findings, err := controlFlow.RunControlFlow(nil); err == nil || findings != nil {
			t.Fatalf(
				"%s RunControlFlow(nil) = %#v, %v",
				rule.Metadata().ID,
				findings,
				err,
			)
		}
	}
}

func TestPGXResourceRulesCoverAddressesEarlyDefersAndClauses(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"
	"log/slog"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func caseRows(ctx context.Context, pool *pgxpool.Pool, kind int) {
	switch kind {
	case 1:
		rows, _ := pool.Query(ctx, "SELECT 1")
		_ = rows.Scan()
	}
}

func commRows(ctx context.Context, pool *pgxpool.Pool, ready chan int) {
	select {
	case <-ready:
		rows, _ := pool.Query(ctx, "SELECT 2")
		_ = rows.Scan()
	}
}

func initRows(ctx context.Context, pool *pgxpool.Pool) {
	if rows, err := pool.Query(ctx, "SELECT 3"); err == nil {
		_ = rows.Scan()
	}
}

func caseConn(ctx context.Context, pool *pgxpool.Pool, kind int) {
	switch kind {
	case 1:
		conn, _ := pool.Acquire(ctx)
		_ = conn
	}
}

func commConn(ctx context.Context, pool *pgxpool.Pool, ready chan int) {
	select {
	case <-ready:
		conn, _ := pool.Acquire(ctx)
		_ = conn
	}
}

func initConn(ctx context.Context, pool *pgxpool.Pool) {
	if conn, err := pool.Acquire(ctx); err == nil {
		_ = conn
	}
}

func loggedRows(ctx context.Context, pool *pgxpool.Pool) {
	rows, _ := pool.Query(ctx, "SELECT 8")
	slog.Info("rows", "rows", &rows)
}

func earlyRestartRows(ctx context.Context, pool *pgxpool.Pool) {
	var rows pgx.Rows
	defer func() { rows.Close() }()
	rows, _ = pool.Query(ctx, "SELECT 9")
	rows, _ = pool.Query(ctx, "SELECT 10")
}

func lateDeferRows(ctx context.Context, pool *pgxpool.Pool) error {
	rows, _ := pool.Query(ctx, "SELECT 11")
	if err := ctx.Err(); err != nil {
		return err
	}
	defer func() { rows.Close() }()
	return nil
}

func shadowedRows(ctx context.Context, pool *pgxpool.Pool) {
	var rows pgx.Rows
	defer func() { rows.Close() }()
	{
		rows, _ := pool.Query(ctx, "SELECT 12")
		_ = rows.Scan()
	}
}

func noCloseRows(ctx context.Context, pool *pgxpool.Pool) {
	var rows pgx.Rows
	defer func() { _ = rows }()
	rows, _ = pool.Query(ctx, "SELECT 13")
}

func closeRows(rows *pgx.Rows) {}

func addressRows(ctx context.Context, pool *pgxpool.Pool) {
	rows, _ := pool.Query(ctx, "SELECT 4")
	defer closeRows(&rows)
}

func aliasRows(ctx context.Context, pool *pgxpool.Pool) *pgx.Rows {
	rows, _ := pool.Query(ctx, "SELECT 5")
	p := &rows
	return p
}

func earlyRows(ctx context.Context, pool *pgxpool.Pool) {
	var rows pgx.Rows
	defer func() {
		if rows != nil {
			rows.Close()
		}
	}()
	rows, _ = pool.Query(ctx, "SELECT 6")
}

func earlyConn(ctx context.Context, pool *pgxpool.Pool) {
	var conn *pgxpool.Conn
	defer func() { conn.Release() }()
	conn, _ = pool.Acquire(ctx)
}

func caseClosed(ctx context.Context, pool *pgxpool.Pool, kind int, ready chan int) {
	switch kind {
	case 1:
		rows, _ := pool.Query(ctx, "SELECT 7")
		rows.Close()
	case 2:
		var conn *pgxpool.Conn
		defer func() { conn.Release() }()
		conn, _ = pool.Acquire(ctx)
	}
	select {
	case <-ready:
		rows, _ := pool.Query(ctx, "SELECT 14")
		rows.Close()
	}
	if rows, err := pool.Query(ctx, "SELECT 15"); err == nil {
		rows.Close()
	}
	if conn, err := pool.Acquire(ctx); err == nil {
		conn.Release()
	}
}
`
	root := pgxLifecycleModule(t, map[string]string{"sample/sample.go": input})
	rows := runPGXLifecycleRule(t, root, "pgx-rows-not-closed")
	want := []string{
		"SELECT 1",
		"SELECT 2",
		"SELECT 3",
		"SELECT 8",
		"SELECT 9",
		"SELECT 11",
		"SELECT 12",
		"SELECT 13",
	}
	if len(rows.Files) != 1 || len(rows.Files[0].Diagnostics) != len(want) {
		t.Fatalf("rows result = %#v", rows)
	}
	for index, diagnostic := range rows.Files[0].Diagnostics {
		line := strings.LastIndex(input[:strings.Index(input, want[index])], "\n")
		start := line + strings.Index(input[line:], "rows")
		if diagnostic.Range.Start != start || diagnostic.Range.End != start + len("rows") {
			t.Fatalf(
				"rows diagnostic[%d] = %#v, want start %d",
				index,
				diagnostic,
				start,
			)
		}
	}
	conns := runPGXLifecycleRule(t, root, "pgx-conn-not-released")
	first := strings.Index(input, "conn, _ := pool.Acquire(ctx)")
	second := first + 1 + strings.Index(input[first + 1:], "conn, _ := pool.Acquire(ctx)")
	third := strings.Index(input, "conn, err := pool.Acquire(ctx); err == nil {\n\t\t_ = conn")
	if len(conns.Files) != 1 || len(conns.Files[0].Diagnostics) != 3 {
		t.Fatalf("conn result = %#v", conns)
	}
	for index, start := range []int{first, second, third} {
		if conns.Files[0].Diagnostics[index].Range.Start != start {
			t.Fatalf(
				"conn diagnostic[%d] = %#v, want start %d",
				index,
				conns.Files[0].Diagnostics[index],
				start,
			)
		}
	}
}

func TestPGXRowsNotClosedCoversEarlierSuccessGuards(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func early(ctx context.Context, pool *pgxpool.Pool, fast bool) error {
	leaked, err := pool.Query(ctx, "SELECT 1")
	if err == nil && fast { return nil }
	if err != nil { return err }
	leaked.Close()
	return nil
}

func closed(ctx context.Context, pool *pgxpool.Pool, fast bool) error {
	shut, err := pool.Query(ctx, "SELECT 2")
	if err == nil && fast {
		shut.Close()
		return nil
	}
	if err != nil { return err }
	shut.Close()
	return nil
}

type wrapped struct{ pgx.Rows }

var errNilRows = errors.New("nil rows")

func guarded(ctx context.Context, pool *pgxpool.Pool) (pgx.Rows, error) {
	rows, err := pool.Query(ctx, "SELECT 4")
	if err == nil && rows == nil {
		return nil, errNilRows
	}
	if err != nil {
		return nil, err
	}
	return wrapped{Rows: rows}, nil
}

var errNotFound = errors.New("not found")

func first(ctx context.Context, pool *pgxpool.Pool) (pgx.Rows, error) {
	found, err := pool.Query(ctx, "SELECT 5")
	if err == nil && !found.Next() {
		return nil, errNotFound
	}
	if err != nil {
		return nil, err
	}
	defer found.Close()
	return nil, nil
}

func late(ctx context.Context, pool *pgxpool.Pool, fast bool) error {
	later, err := pool.Query(ctx, "SELECT 3")
	if err == nil && fast {
		later.Close()
		return nil
	}
	if err != nil { return err }
	return nil
}
`
	root := pgxLifecycleModule(t, map[string]string{"sample/sample.go": input})
	result := runPGXLifecycleRule(t, root, "pgx-rows-not-closed")
	if len(result.Files) != 1 ||
		len(result.Files[0].Diagnostics) != 2 ||
		result.Files[0].Diagnostics[0].Range.Start != strings.Index(input, "leaked, err") ||
		result.Files[0].Diagnostics[1].Range.Start != strings.Index(input, "later, err") {
		t.Fatalf("earlier success guard result = %#v", result)
	}
}
