package rulecatalog_test

import (
	"reflect"
	"strings"
	"testing"
)

// pgxCollectStub adds the pgx v5 row collection functions to the stub pgx
// package that the SQL rule harness writes.
const pgxCollectStub = `package pgx

type CollectableRow interface{ Scan(...any) error }

type RowToFunc[T any] func(row CollectableRow) (T, error)

func CollectRows[T any](rows Rows, fn RowToFunc[T]) ([]T, error) { return nil, nil }

func CollectOneRow[T any](rows Rows, fn RowToFunc[T]) (T, error) {
	var zero T
	return zero, nil
}

func CollectExactlyOneRow[T any](rows Rows, fn RowToFunc[T]) (T, error) {
	var zero T
	return zero, nil
}

func AppendRows[T any, S ~[]T](slice S, rows Rows, fn RowToFunc[T]) (S, error) { return slice, nil }

func ForEachRow(rows Rows, scans []any, fn func() error) (int64, error) { return 0, nil }

func RowToStructByPos[T any](row CollectableRow) (T, error) {
	var zero T
	return zero, nil
}

func RowToAddrOfStructByPos[T any](row CollectableRow) (*T, error) { return nil, nil }

func RowTo[T any](row CollectableRow) (T, error) {
	var zero T
	return zero, nil
}

func RowToAddrOf[T any](row CollectableRow) (*T, error) { return nil, nil }

func RowToStructByName[T any](row CollectableRow) (T, error) {
	var zero T
	return zero, nil
}
`

func TestSelectStarByPositionReportsPositionalReads(t *testing.T) {
	t.Parallel()

	got, diagnostics := sqlRuleDiagnostics(
		t,
		"select-star-by-position",
		map[string]string{
			"pgx/collect.go": pgxCollectStub,
			"sample/queries.sql.go": sqlcJobsStarFixture,
			"sample/sample.go": `package sample

import (
	"context"
	"database/sql"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const allUsers = "SELECT * FROM users"

type user struct{ ID, Name string }

type WorkRows struct{}

func (*WorkRows) Scan(...any) error { return nil }

type Work struct{}

func (Work) Query(ctx context.Context, sql string, args ...any) (*WorkRows, error) { return nil, nil }

func positives(ctx context.Context, db *sql.DB, conn *pgx.Conn, pool *pgxpool.Pool, w Work, out []*int) {
	var a, b string
	_ = conn.QueryRow(ctx, "SELECT * FROM users WHERE id = $1", 1).Scan(&a, &b)
	rows, _ := db.QueryContext(ctx, "SELECT u.* FROM users u JOIN teams t ON t.id = u.team_id")
	for rows.Next() {
		_ = rows.Scan(&a)
	}
	collected, _ := conn.Query(ctx, allUsers)
	_, _ = pgx.CollectRows(collected, pgx.RowToStructByPos[user])
	one, _ := conn.Query(ctx, "SELECT * FROM users LIMIT 1")
	_, _ = pgx.CollectOneRow(one, pgx.RowToAddrOfStructByPos[user])
	var exact, _ = pool.Query(ctx, "SELECT * FROM counts")
	_, _ = pgx.CollectExactlyOneRow(exact, pgx.RowTo[int])
	appended, _ := pool.Query(ctx, "SELECT * FROM numbers")
	_, _ = pgx.AppendRows[*int, []*int](out, appended, pgx.RowToAddrOf[int])
	each, _ := conn.Query(ctx, "SELECT * FROM events")
	_, _ = pgx.ForEachRow(each, []any{&a}, func() error { return nil })
	_ = conn.QueryRow(ctx, "INSERT INTO t (a) VALUES ($1) RETURNING *", 1).Scan(&a)
	_ = conn.QueryRow(ctx, "(SELECT * FROM t) LIMIT 1").Scan(&a)
	wrapped, _ := w.Query(ctx, "SELECT * FROM jobs")
	_ = wrapped.Scan(&a)
	reused, _ := db.QueryContext(ctx, "SELECT * FROM members")
	_ = reused.Close()
	reused, _ = db.QueryContext(ctx, "SELECT * FROM teams")
	_ = reused.Scan(&a)
	_ = conn.QueryRow(ctx, "WITH active AS (SELECT id FROM a) SELECT u.* FROM users u JOIN active x ON x.id = u.id").Scan(&a)
	_ = conn.QueryRow(ctx, "SELECT * FROM users u JOIN LATERAL (SELECT 1) z ON true").Scan(&a)
	_ = conn.QueryRow(ctx, "SELECT * FROM (users u JOIN teams t ON true)").Scan(&a)
	_ = conn.QueryRow(ctx, "SELECT * FROM ONLY users").Scan(&a)
	_ = conn.QueryRow(ctx, "SELECT * FROM unnest($1::int[]) n, users").Scan(&a)
	_ = conn.QueryRow(ctx, "SELECT * FROM ROWS FROM (unnest($1::int[])) r, users").Scan(&a)
	_ = conn.QueryRow(ctx, "SELECT u.* FROM (users u JOIN teams t ON true)").Scan(&a)
	_ = conn.QueryRow(ctx, "WITH users AS (SELECT 1 AS id) SELECT * FROM public.users").Scan(&a)
	_ = conn.QueryRow(ctx, "SELECT (u).* FROM users u").Scan(&a)
	func() {
		inner, _ := db.Query("SELECT * FROM inner_table")
		_ = inner.Scan(&a)
	}()
}

var global = (*sql.DB)(nil).QueryRow("SELECT * FROM global")

func nearMisses(ctx context.Context, db *sql.DB, conn *pgx.Conn, table string, err error) (pgx.Rows, error) {
	var a string
	_ = conn.QueryRow(ctx, "SELECT id, name FROM users").Scan(&a, &a)
	byName, _ := conn.Query(ctx, "SELECT * FROM users")
	_, _ = pgx.CollectRows(byName, pgx.RowToStructByName[user])
	custom, _ := conn.Query(ctx, "SELECT * FROM users")
	_, _ = pgx.CollectRows(custom, func(row pgx.CollectableRow) (int, error) { return 0, nil })
	handed, _ := conn.Query(ctx, "SELECT * FROM users")
	consume(handed)
	other, _ := conn.Query(ctx, "SELECT * FROM users")
	_, _ = pgx.ForEachRow(nil, []any{&a}, func() error { return nil })
	_ = other
	_ = conn.QueryRow(ctx, "SELECT count(*) FROM t").Scan(&a)
	_ = conn.QueryRow(ctx, "WITH x AS (SELECT a FROM t) SELECT * FROM x").Scan(&a)
	_ = conn.QueryRow(ctx, "SELECT * FROM (SELECT a FROM t) s").Scan(&a)
	_ = conn.QueryRow(ctx, "SELECT * FROM "+table).Scan(&a)
	_ = conn.QueryRow(ctx, "SELECT * FROM unnest($1::int[])").Scan(&a)
	_ = conn.QueryRow(ctx, "SELECT * FROM generate_series(1, $1) AS g(n)").Scan(&a)
	_ = conn.QueryRow(ctx, "SELECT * FROM ROWS FROM (unnest($1::int[])) WITH ORDINALITY").Scan(&a)
	_ = conn.QueryRow(ctx, "SELECT t.* FROM a CROSS JOIN LATERAL pg_catalog.unnest(a.tags) WITH ORDINALITY AS t").Scan(&a)
	_ = conn.QueryRow(ctx, "WITH active AS (SELECT id FROM a) SELECT x.* FROM users u JOIN active x ON x.id = u.id").Scan(&a)
	_ = conn.QueryRow(ctx, "SELECT \"S\".* FROM users u, (SELECT 1 AS one) \"S\"").Scan(&a)
	_ = conn.QueryRow(ctx, "(WITH x AS (SELECT a FROM t) SELECT * FROM x) LIMIT 1").Scan(&a)
	_ = conn.QueryRow(ctx, "WITH x AS (SELECT 1 AS id), y AS (SELECT 1 AS id) SELECT * FROM (x JOIN y ON true)").Scan(&a)
	_ = conn.QueryRow(ctx, "WITH x AS (SELECT 1 AS id, '{}'::text[] AS tags) SELECT * FROM x JOIN x AS z ON z.tags @> ARRAY[x.id, users]").Scan(&a)
	_ = conn.QueryRow(ctx, "SELECT (s).* FROM (SELECT 1 AS one) s").Scan(&a)
	listed, _ := db.QueryContext(ctx, "SELECT * FROM users")
	_ = listed.Close()
	listed, _ = db.QueryContext(ctx, "SELECT id, name FROM teams")
	for listed.Next() {
		_ = listed.Scan(&a, &a)
	}
	_ = conn.QueryRow(ctx, "SELECT * FROM t WHERE a = 'open").Scan(&a)
	_ = db.QueryRow("SELECT * FROM t").Err()
	_ = db.QueryRow("SELECT * FROM t")
	first, second := db.QueryRow("SELECT * FROM a"), db.QueryRow("SELECT * FROM b")
	_, _ = first, second
	var third, fourth = db.QueryRow("SELECT * FROM a"), db.QueryRow("SELECT * FROM b")
	_, _ = third, fourth
	var holder struct{ row *sql.Row }
	holder.row = db.QueryRow("SELECT * FROM t")
	_ = holder.row.Scan(&a)
	scalar := 3 * 2
	_ = scalar
	fn := consume
	fn(other)
	_ = err.Error()
	_, _ = conn.Exec(ctx, "SELECT * FROM t")
	return conn.Query(ctx, "SELECT * FROM t")
}

func consume(pgx.Rows) {}

func branched(ctx context.Context, db *sql.DB, special bool) *sql.Rows {
	var id int
	rows, _ := db.QueryContext(ctx, "SELECT id FROM t")
	if special {
		rows, _ = db.QueryContext(ctx, "SELECT * FROM users")
		return rows
	}
	for rows.Next() {
		_ = rows.Scan(&id)
	}
	return nil
}
`,
		},
	)
	want := []string{
		`sample.go "SELECT * FROM users WHERE id = $1": SELECT * is read by position with Scan, so a column added, dropped, or reordered by a migration breaks or swaps the scanned values`,
		`sample.go "SELECT u.* FROM users u JOIN teams t ON t.id = u.team_id": SELECT u.* is read by position with Scan, so a column added, dropped, or reordered by a migration breaks or swaps the scanned values`,
		`sample.go allUsers: SELECT * is read by position with pgx.RowToStructByPos, so a column added, dropped, or reordered by a migration breaks or swaps the scanned values`,
		`sample.go "SELECT * FROM users LIMIT 1": SELECT * is read by position with pgx.RowToAddrOfStructByPos, so a column added, dropped, or reordered by a migration breaks or swaps the scanned values`,
		`sample.go "SELECT * FROM counts": SELECT * is read by position with pgx.RowTo, so a column added, dropped, or reordered by a migration breaks or swaps the scanned values`,
		`sample.go "SELECT * FROM numbers": SELECT * is read by position with pgx.RowToAddrOf, so a column added, dropped, or reordered by a migration breaks or swaps the scanned values`,
		`sample.go "SELECT * FROM events": SELECT * is read by position with pgx.ForEachRow, so a column added, dropped, or reordered by a migration breaks or swaps the scanned values`,
		`sample.go "INSERT INTO t (a) VALUES ($1) RETURNING *": RETURNING * is read by position with Scan, so a column added, dropped, or reordered by a migration breaks or swaps the scanned values`,
		`sample.go "(SELECT * FROM t) LIMIT 1": SELECT * is read by position with Scan, so a column added, dropped, or reordered by a migration breaks or swaps the scanned values`,
		`sample.go "SELECT * FROM jobs": SELECT * is read by position with Scan, so a column added, dropped, or reordered by a migration breaks or swaps the scanned values`,
		`sample.go "SELECT * FROM teams": SELECT * is read by position with Scan, so a column added, dropped, or reordered by a migration breaks or swaps the scanned values`,
		`sample.go "WITH active AS (SELECT id FROM a) SELECT u.* FROM users u JOIN active x ON x.id = u.id": SELECT u.* is read by position with Scan, so a column added, dropped, or reordered by a migration breaks or swaps the scanned values`,
		`sample.go "SELECT * FROM users u JOIN LATERAL (SELECT 1) z ON true": SELECT * is read by position with Scan, so a column added, dropped, or reordered by a migration breaks or swaps the scanned values`,
		`sample.go "SELECT * FROM (users u JOIN teams t ON true)": SELECT * is read by position with Scan, so a column added, dropped, or reordered by a migration breaks or swaps the scanned values`,
		`sample.go "SELECT * FROM ONLY users": SELECT * is read by position with Scan, so a column added, dropped, or reordered by a migration breaks or swaps the scanned values`,
		`sample.go "SELECT * FROM unnest($1::int[]) n, users": SELECT * is read by position with Scan, so a column added, dropped, or reordered by a migration breaks or swaps the scanned values`,
		`sample.go "SELECT * FROM ROWS FROM (unnest($1::int[])) r, users": SELECT * is read by position with Scan, so a column added, dropped, or reordered by a migration breaks or swaps the scanned values`,
		`sample.go "SELECT u.* FROM (users u JOIN teams t ON true)": SELECT u.* is read by position with Scan, so a column added, dropped, or reordered by a migration breaks or swaps the scanned values`,
		`sample.go "WITH users AS (SELECT 1 AS id) SELECT * FROM public.users": SELECT * is read by position with Scan, so a column added, dropped, or reordered by a migration breaks or swaps the scanned values`,
		`sample.go "SELECT (u).* FROM users u": SELECT (u).* is read by position with Scan, so a column added, dropped, or reordered by a migration breaks or swaps the scanned values`,
		`sample.go "SELECT * FROM inner_table": SELECT * is read by position with Scan, so a column added, dropped, or reordered by a migration breaks or swaps the scanned values`,
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf(
			"select-star-by-position findings =\n%s\nwant\n%s",
			strings.Join(got, "\n"),
			strings.Join(want, "\n"),
		)
	}
	if diagnostics[0].Help !=
		"list the columns the code reads, or map rows by name with pgx.RowToStructByName" {
		t.Fatalf("help = %q", diagnostics[0].Help)
	}
}

// sqlcJobsStarFixture is sqlc output: sqlc expands * in its constants, and
// its call sites in generated files are not query sources.
const sqlcJobsStarFixture = "// Code generated by sqlc. DO NOT EDIT.\n// source: jobs.sql\n\n" +
	`package sample

import "context"

type DBTX interface {
	QueryRow(context.Context, string, ...interface{}) interface{ Scan(...any) error }
}

const getJob = ` +
	"`-- name: GetJob :one\nSELECT id, state FROM jobs WHERE id = $1\n`" +
	`

type Queries struct{ db DBTX }

func (q *Queries) GetJob(ctx context.Context, id int64) (string, error) {
	var state string
	err := q.db.QueryRow(ctx, getJob, id).Scan(&id, &state)
	_ = q.db.QueryRow(ctx, "SELECT * FROM jobs").Scan(&state)
	return state, err
}
`
