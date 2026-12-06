package rulecatalog_test

import (
	"reflect"
	"testing"
)

func TestMathRandUseReportsEveryCall(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	legacy "math/rand"
	"math/rand/v2"
	"time"
)

func spread(generator *rand.Rand) time.Duration {
	_ = legacy.Intn(10)
	_ = rand.N(time.Second)
	_ = generator.Float64()
	source := rand.NewPCG(1, 2)
	_ = source
	return time.Duration(rand.Int64N(int64(time.Second)))
}
`
	result := runSecurityRule(t, "math-rand-use", map[string]string{"sample.go": input})
	assertRuleRanges(
		t,
		input,
		result,
		"math-rand-use",
		"math-rand-use",
		[]string{
			"legacy.Intn",
			"rand.N",
			"generator.Float64",
			"rand.NewPCG",
			"rand.Int64N",
		},
	)
	want := []string{
		"math/rand",
		"math/rand/v2",
		"math/rand/v2",
		"math/rand/v2",
		"math/rand/v2",
	}
	for index, diagnostic := range result.Files[0].Diagnostics {
		if diagnostic.Message != want[index] + " produces predictable numbers" ||
			diagnostic.Help !=
				"use crypto/rand, or suppress with the reason the numbers may be predictable" {
			t.Fatalf("math-rand-use diagnostic %d = %#v", index, diagnostic)
		}
	}
}

func TestMathRandUseIgnoresCryptoRandAndTests(t *testing.T) {
	t.Parallel()

	result := runSecurityRule(
		t,
		"math-rand-use",
		map[string]string{
			"sample.go": `package sample

import (
	crypto "crypto/rand"
	"math/rand/v2"
)

func token(generator *rand.Rand) string {
	method := generator.IntN
	_ = method
	return crypto.Text()
}
`,
			"sample_test.go": "package sample\n\nimport (\n\t\"math/rand/v2\"\n\t\"testing\"\n)\n\nfunc TestShuffle(t *testing.T) { _ = rand.IntN(3) }\n",
		},
	)
	for _, file := range result.Files {
		if len(file.Diagnostics) != 0 {
			t.Fatalf("math-rand-use near misses = %#v", file.Diagnostics)
		}
	}
}

func TestSQLStringBuildingReportsEveryStringSplice(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"
	"fmt"
	"strconv"

	"github.com/jackc/pgx/v5"
)

type store struct{ Schema, Table, Column, Name string }

func queries(ctx context.Context, conn *pgx.Conn, s store, limit int) {
	_, _ = conn.Query(ctx, "SELECT id FROM "+s.Schema+".orders WHERE id = $1", 1)
	_, _ = conn.Exec(ctx, fmt.Sprintf("DROP TABLE %s", s.Table))
	_, _ = conn.Exec(ctx, fmt.Sprintf("CREATE SCHEMA %[1]s; CREATE TABLE %[1]s.t ()", s.Column))
	_, _ = conn.Query(ctx, "SELECT id FROM t WHERE name = '"+s.Name+"' LIMIT "+strconv.Itoa(limit))
	_, _ = conn.Query(ctx, fmt.Sprintf("SELECT id FROM t LIMIT %d", limit))
	_, _ = conn.Exec(ctx, "DROP TABLE "+pgx.Identifier{"t"}.Sanitize())
}

type querier interface {
	Exec(ctx context.Context, sql string, arguments ...any) (int64, error)
}

func wrapped(ctx context.Context, q querier, s store) {
	_, _ = q.Exec(ctx, "DELETE FROM "+s.Schema+".jobs")
}

func reused(ctx context.Context, conn *pgx.Conn, s store) {
	query := "SELECT id FROM " + s.Table + ".t"
	_, _ = conn.Query(ctx, query)
	_, _ = conn.Exec(ctx, query)
}

type prepared struct{ SQL string }

func whole(ctx context.Context, conn *pgx.Conn, p prepared) {
	_, _ = conn.Exec(ctx, p.SQL)
}
`
	result := runSQLValueInterpolationRule(
		t,
		"sql-string-building",
		map[string]string{"sample.go": input},
	)
	assertRuleRanges(
		t,
		input,
		result,
		"sql-string-building",
		"sql-string-building",
		[]string{
			"s.Schema",
			"s.Table",
			"fmt.Sprintf(\"CREATE SCHEMA %[1]s; CREATE TABLE %[1]s.t ()\", s.Column)",
			"s.Name",
			"s.Schema",
			"s.Table",
			"p.SQL",
		},
	)
	for _, diagnostic := range result.Files[0].Diagnostics {
		if diagnostic.Message != "the SQL text includes a non-constant string" ||
			diagnostic.Help !=
				"pass values as query parameters and keep the SQL constant, or suppress with how the string is checked" {
			t.Fatalf("sql-string-building diagnostic = %#v", diagnostic)
		}
	}
}

func TestSQLStringBuildingIgnoresConstantSQLAndTests(t *testing.T) {
	t.Parallel()

	result := runSQLValueInterpolationRule(
		t,
		"sql-string-building",
		map[string]string{
			"sample.go": `package sample

import (
	"context"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/lib/pq"
)

const table = "orders"

func queries(ctx context.Context, conn *pgx.Conn, name string, n int) {
	_, _ = conn.Query(ctx, "SELECT id FROM "+table+" WHERE name = $1", name)
	query := "SELECT id FROM t"
	query += " WHERE name = $1"
	_, _ = conn.Query(ctx, query, name)
	_, _ = conn.Exec(ctx, "ALTER ROLE r PASSWORD "+pq.QuoteLiteral(name)+" IN SCHEMA "+pq.QuoteIdentifier(name))
	_, _ = conn.Query(ctx, "SELECT id FROM t WHERE id IN ("+strings.Repeat("?,", n)+"?)")
	placeholders := make([]string, 0, n)
	for i := range n {
		placeholders = append(placeholders, "$"+strconv.Itoa(i+1))
	}
	_, _ = conn.Query(ctx, "SELECT id FROM t WHERE id IN ("+strings.Join(placeholders, ",")+")")
}

type pool struct{ conn *pgx.Conn }

func (p pool) Exec(ctx context.Context, sql string, arguments ...any) (int64, error) {
	_, err := p.conn.Exec(ctx, sql, arguments...)
	return 0, err
}
`,
			"sample_test.go": "package sample\n\nimport (\n\t\"context\"\n\n\t\"github.com/jackc/pgx/v5\"\n)\n\nfunc drop(ctx context.Context, conn *pgx.Conn, table string) {\n\t_, _ = conn.Exec(ctx, \"DROP TABLE \"+table)\n}\n",
		},
	)
	for _, file := range result.Files {
		if len(file.Diagnostics) != 0 {
			t.Fatalf("sql-string-building near misses = %#v", file.Diagnostics)
		}
	}
}

func TestSQLStringBuildingChecksRewritingWrappersAndLiterals(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"
	"strings"

	"github.com/jackc/pgx/v5"
)

type store struct{ Column string }

type wrapper struct {
	conn   *pgx.Conn
	schema string
}

func (w wrapper) Query(ctx context.Context, table string, arguments ...any) (pgx.Rows, error) {
	return w.conn.Query(ctx, "SELECT * FROM "+table, arguments...)
}

func (w wrapper) Exec(ctx context.Context, sql string, arguments ...any) (int64, error) {
	sql = strings.ReplaceAll(sql, "{schema}", w.schema)
	_, err := w.conn.Exec(ctx, sql, arguments...)
	return 0, err
}

func (w wrapper) QueryRow(ctx context.Context, sql string, arguments ...any) pgx.Row {
	return w.conn.QueryRow(ctx, "/* app */ "+sql, arguments...)
}

func (w wrapper) QueryContext(ctx context.Context, sql string, arguments ...any) (pgx.Rows, error) {
	for _, sql = range []string{sql} {
	}
	return w.conn.Query(ctx, sql, arguments...)
}

func spawned(ctx context.Context, conn *pgx.Conn, s store) {
	statement := "SELECT id FROM " + s.Column + ".t"
	go func() {
		_, _ = conn.Exec(ctx, statement)
	}()
	_, _ = conn.Query(ctx, statement)
}

`
	result := runSQLValueInterpolationRule(
		t,
		"sql-string-building",
		map[string]string{"sample.go": input},
	)
	got := make([]string, 0)
	for _, diagnostic := range result.Files[0].Diagnostics {
		got = append(got, input[diagnostic.Range.Start:diagnostic.Range.End])
	}
	want := []string{"table", "sql", "sql", "sql", "s.Column", "statement"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("sql-string-building diagnostics = %q, want %q", got, want)
	}
}
