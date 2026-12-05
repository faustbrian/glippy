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
		[]string{"connRows.Next()", "poolRows.Next()", "txRows.Next()", "sqlRows.Next()"},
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

type wrapper struct{}

func (*wrapper) Begin(context.Context) (pgx.Tx, error) { return nil, nil }

func lookalike(ctx context.Context, db *wrapper) error {
	tx, err := db.Begin(ctx)
	if err != nil { return err }
	_, _ = tx.Exec(ctx, "UPDATE t SET v = 1")
	return nil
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

func scanReturn(ctx context.Context, pool *pgxpool.Pool) ([]int, error) {
	scanRows, err := pool.Query(ctx, "SELECT id FROM t")
	if err != nil { return nil, err }
	var ids []int
	for scanRows.Next() {
		var id int
		if err := scanRows.Scan(&id); err != nil { return nil, err }
		ids = append(ids, id)
	}
	return ids, scanRows.Err()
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
		[]string{"scanRows", "breakRows", "unreadRows", "borrowedRows"},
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

func returned(ctx context.Context, pool *pgxpool.Pool) (*pgxpool.Conn, error) {
	conn, err := pool.Acquire(ctx)
	if err != nil { return nil, err }
	return conn, nil
}

func acquireLocal(context.Context) (*pgxpool.Conn, error) { return nil, nil }

func notAcquire(ctx context.Context) error {
	conn, err := acquireLocal(ctx)
	if err != nil { return err }
	_, err = conn.Exec(ctx, "SELECT 1")
	return err
}

type lookalikePool struct{}
func (*lookalikePool) Acquire(context.Context) (*pgxpool.Conn, error) { return nil, nil }
func unrelated(ctx context.Context, pool *lookalikePool) error {
	conn, err := pool.Acquire(ctx)
	if err != nil { return err }
	_, err = conn.Exec(ctx, "SELECT 1")
	return err
}
`
	root := pgxLifecycleModule(
		t,
		map[string]string{
			"sample/sample.go": input,
			"helper/helper.go": `package helper

import "github.com/jackc/pgx/v5/pgxpool"

func BorrowConn(*pgxpool.Conn) {}

func ReleaseConn(conn *pgxpool.Conn) { conn.Release() }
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
		[]string{"missingConn", "partialConn", "borrowedConn"},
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
