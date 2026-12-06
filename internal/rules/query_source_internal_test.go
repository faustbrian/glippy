package rules

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"reflect"
	"strings"
	"testing"
)

// queryStubs stand in for the standard library and pgx packages so the
// fixtures type-check without loading real modules.
var queryStubs = map[string]string{
	"context": "package context\n\ntype Context interface{}\n",
	"database/sql": `package sql

import "context"

type DB struct{}

func (*DB) Exec(string, ...any) {}
func (*DB) ExecContext(context.Context, string, ...any) {}
func (*DB) QueryContext(context.Context, string, ...any) {}
func (*DB) Prepare(string) {}
func (*DB) Close() {}

type Conn struct{}

func (*Conn) QueryRowContext(context.Context, string, ...any) {}

type Stmt struct{}

func (*Stmt) Exec(...any) {}
`,
	"github.com/jackc/pgx/v5": `package pgx

import "context"

type Conn struct{}

func (*Conn) Exec(context.Context, string, ...any) {}
func (*Conn) Prepare(context.Context, ...any) {}

type Tx interface {
	QueryRow(context.Context, string, ...any)
}

type Batch struct{}

func (*Batch) Queue(string, ...any) {}
`,
	"github.com/gocql/gocql": `package gocql

import "context"

type Session struct{}

func (*Session) Query(stmt string, values ...interface{}) *Query { return nil }

type Query struct{}

type Conn interface {
	Exec(ctx context.Context, stmt string, values ...any) error
}
`,
	"github.com/apache/cassandra-gocql-driver/v2": `package gocql

import "context"

type Session struct{}

func (*Session) Query(stmt string, values ...any) *Query { return nil }

func (*Session) ExecContext(ctx context.Context, stmt string, values ...any) error { return nil }

type Query struct{}
`,
	"github.com/jackc/pgx/v5/pgxpool": `package pgxpool

import "context"

type Pool struct{}

func (*Pool) Query(context.Context, string, ...any) {}
`,
	"example.com/other": "package other\n\nconst Query = \"SELECT 'other'\"\n",
}

type stubImporter struct {
	fileSet *token.FileSet
	packages map[string]*types.Package
}

func (i *stubImporter) Import(path string) (*types.Package, error) {
	if loaded := i.packages[path]; loaded != nil {
		return loaded, nil
	}
	file, err := parser.ParseFile(i.fileSet, path + ".go", queryStubs[path], 0)
	if err != nil {
		return nil, err
	}
	config := types.Config{Importer: i}
	loaded, err := config.Check(path, i.fileSet, []*ast.File{file}, nil)
	if err != nil {
		return nil, err
	}
	i.packages[path] = loaded
	return loaded, nil
}

// checkQueryFixture type-checks one sample file and returns its context.
func checkQueryFixture(t *testing.T, source string) *TypesContext {
	t.Helper()
	fileSet := token.NewFileSet()
	file, err := parser.ParseFile(fileSet, "sample.go", source, parser.ParseComments)
	if err != nil {
		t.Fatal(err)
	}
	info := &types.Info{
		Types: map[ast.Expr]types.TypeAndValue{},
		Defs: map[*ast.Ident]types.Object{},
		Uses: map[*ast.Ident]types.Object{},
		Selections: map[*ast.SelectorExpr]*types.Selection{},
	}
	config := types.Config{
		Importer: &stubImporter{fileSet: fileSet, packages: map[string]*types.Package{}},
	}
	if _, err := config.Check("example.com/sample", fileSet, []*ast.File{file}, info);
		err != nil {
		t.Fatal(err)
	}
	return &TypesContext{syntax: file, fileSet: fileSet, info: info}
}

// collectQuerySources runs querySources over every call and the file, the
// node kinds querySourceNodes names.
func collectQuerySources(ctx *TypesContext) []string {
	var found []string
	record := func(sources []querySource) {
		for _, source := range sources {
			found = append(found, fmt.Sprintf("%s: %q", source.Origin(), source.Text))
		}
	}
	record(querySources(ctx, ctx.Syntax()))
	ast.Inspect(
		ctx.Syntax(),
		func(node ast.Node) bool {
			if call, ok := node.(*ast.CallExpr); ok {
				record(querySources(ctx, call))
			}
			return true
		},
	)
	return found
}

func TestQuerySourcesAtCallSites(t *testing.T) {
	t.Parallel()

	ctx := checkQueryFixture(
		t,
		`package sample

import (
	"context"
	"database/sql"

	"example.com/other"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const listUsers = "SELECT id FROM users"

type query = string

const typed query = "SELECT " + "typed"

type local struct{}

func (local) Exec(string) {}

func use(
	ctx context.Context,
	db *sql.DB,
	conn *sql.Conn,
	pgxConn *pgx.Conn,
	tx pgx.Tx,
	pool *pgxpool.Pool,
	batch *pgx.Batch,
	stmt *sql.Stmt,
	dynamic string,
	err error,
	anonymous interface{ Exec(string) },
	holder struct{ run func(string) },
) {
	db.Exec("DELETE FROM a")
	db.ExecContext(ctx, "UPDATE b SET c = 1")
	db.QueryContext(ctx, (listUsers))
	db.Prepare("SELECT 'prepared'")
	conn.QueryRowContext(ctx, "SELECT " + "1")
	pgxConn.Exec(ctx, "SELECT 2", 1)
	pgxConn.Prepare(ctx, "name", "SELECT 3")
	tx.QueryRow(ctx, other.Query)
	pool.Query(ctx, typed)
	batch.Queue("SELECT 4")

	db.Exec(dynamic)
	db.Exec("SELECT " + dynamic)
	pgxConn.Prepare(ctx)
	pgxConn.Prepare(ctx, "name", 5)
	stmt.Exec("SELECT 'stmt'")
	db.Close()
	local{}.Exec("SELECT 'local'")
	anonymous.Exec("SELECT 'anonymous'")
	holder.run("SELECT 'field'")
	(*sql.DB).Exec(db, "SELECT 'expression'")
	_ = err.Error()
	func() {}()
}
`,
	)
	want := []string{
		`query passed to sql.DB.Exec: "DELETE FROM a"`,
		`query passed to sql.DB.ExecContext: "UPDATE b SET c = 1"`,
		`constant listUsers passed to sql.DB.QueryContext: "SELECT id FROM users"`,
		`query passed to sql.DB.Prepare: "SELECT 'prepared'"`,
		`query passed to sql.Conn.QueryRowContext: "SELECT 1"`,
		`query passed to pgx.Conn.Exec: "SELECT 2"`,
		`query passed to pgx.Conn.Prepare: "SELECT 3"`,
		`constant Query passed to pgx.Tx.QueryRow: "SELECT 'other'"`,
		`constant typed passed to pgxpool.Pool.Query: "SELECT typed"`,
		`query passed to pgx.Batch.Queue: "SELECT 4"`,
	}
	if got := collectQuerySources(ctx); !reflect.DeepEqual(got, want) {
		t.Fatalf(
			"query sources =\n%s\nwant\n%s",
			strings.Join(got, "\n"),
			strings.Join(want, "\n"),
		)
	}
}

func TestQuerySourcesFromSQLCConstants(t *testing.T) {
	t.Parallel()

	ctx := checkQueryFixture(
		t,
		"// Code generated by sqlc. DO NOT EDIT.\n" +
			"// versions:\n//   sqlc v1.31.1\n// source: search.sql\n\npackage sample\n\n" +
			"// trailing comment after the package clause\n\n" +
			`import (
	"context"
	"database/sql"
)

const findThing = ` +
			"`-- name: FindThing :many\nSELECT id FROM things`" +
			`

const (
	countThings, unnamed = "-- name: CountThings :one\nSELECT count(*) FROM things", "-- name:"
	notQuery = "SELECT 1"
	number = 1
)

var variable = "-- name: Variable :exec\nDELETE FROM t"

func run(ctx context.Context, db *sql.DB) {
	db.ExecContext(ctx, findThing)
}
`,
	)
	want := []string{
		"sqlc query FindThing in search.sql: \"-- name: FindThing :many\\nSELECT id FROM things\"",
		"sqlc query CountThings in search.sql: \"-- name: CountThings :one\\nSELECT count(*) FROM things\"",
		`sqlc query unnamed in search.sql: "-- name:"`,
	}
	if got := collectQuerySources(ctx); !reflect.DeepEqual(got, want) {
		t.Fatalf(
			"sqlc sources =\n%s\nwant\n%s",
			strings.Join(got, "\n"),
			strings.Join(want, "\n"),
		)
	}
	sources := querySources(ctx, ctx.Syntax())
	if sources[0].Constant == nil ||
		sources[0].Constant.Name() != "findThing" ||
		sources[0].Method != "" {
		t.Fatalf("sqlc source = %#v", sources[0])
	}
}

func TestQuerySourcesIgnoreOtherFiles(t *testing.T) {
	t.Parallel()

	tests := map[string]string{
		"sqlc without source line": "// Code generated by sqlc. DO NOT EDIT.\n\npackage sample\n\n" +
			"const q = \"-- name: Q :one\\nSELECT 1\"\n",
		"other generator": "// Code generated by stringer. DO NOT EDIT.\n\npackage sample\n\n" +
			"const q = \"-- name: Q :one\\nSELECT 1\"\n",
		"hand written": "package sample\n\nconst q = \"-- name: Q :one\\nSELECT 1\"\n",
	}
	want := map[string][]string{
		"sqlc without source line": {`sqlc query Q: "-- name: Q :one\nSELECT 1"`},
	}
	for name, source := range tests {
		ctx := checkQueryFixture(t, source)
		if got := collectQuerySources(ctx); !reflect.DeepEqual(got, want[name]) {
			t.Errorf("%s: sources = %q, want %q", name, got, want[name])
		}
	}
	if got := querySources(&TypesContext{}, &ast.CallExpr{}); got != nil {
		t.Fatalf("querySources without syntax = %#v", got)
	}
	if got := querySources(&TypesContext{}, &ast.Ident{}); got != nil {
		t.Fatalf("querySources for another node = %#v", got)
	}
	if !reflect.DeepEqual(querySourceNodes, []NodeKind{NodeCallExpr, NodeFile}) {
		t.Fatalf("querySourceNodes = %v", querySourceNodes)
	}
}

func TestQuerySourcesSkipCQLAndTypeParameterWrappers(t *testing.T) {
	t.Parallel()

	ctx := checkQueryFixture(
		t,
		`package sample

import (
	"context"

	cassandra "github.com/apache/cassandra-gocql-driver/v2"
	"github.com/gocql/gocql"
)

type Generic[T any] struct{}

func (Generic[T]) Exec(ctx context.Context, sql string, args ...T) error { return nil }

type Plain struct{}

func (Plain) Exec(ctx context.Context, sql string, args ...any) error { return nil }

func useGeneric[T any](ctx context.Context, generic Generic[T]) {
	generic.Exec(ctx, "SELECT f FROM t")
}

func use(
	ctx context.Context,
	session *gocql.Session,
	conn gocql.Conn,
	modern *cassandra.Session,
	generic Generic[any],
	plain Plain,
) {
	session.Query("SELECT a FROM t LIMIT 10")
	conn.Exec(ctx, "SELECT b FROM t LIMIT 10")
	modern.Query("SELECT c FROM t LIMIT 10")
	modern.ExecContext(ctx, "DELETE FROM t")
	generic.Exec(ctx, "SELECT d FROM t")
	plain.Exec(ctx, "SELECT e FROM t")
}
`,
	)
	want := []string{
		`query passed to sample.Generic.Exec: "SELECT d FROM t"`,
		`query passed to sample.Plain.Exec: "SELECT e FROM t"`,
	}
	if got := collectQuerySources(ctx); !reflect.DeepEqual(got, want) {
		t.Fatalf(
			"sources =\n%s\nwant\n%s",
			strings.Join(got, "\n"),
			strings.Join(want, "\n"),
		)
	}
}

func TestQuerySourcesThroughWrappers(t *testing.T) {
	t.Parallel()

	ctx := checkQueryFixture(
		t,
		`package sample

import (
	"context"

	"github.com/jackc/pgx/v5"
)

type SQL string

type Work struct{ tx pgx.Tx }

func (w *Work) Exec(ctx context.Context, sql string, args ...any) (int64, error) { return 0, nil }

func (w Work) Query(ctx context.Context, sql SQL, args ...interface{}) error { return nil }

type Database interface {
	QueryRow(ctx context.Context, sql string, args ...any) error
	ExecContext(ctx context.Context, sql string, args ...any) error
	Exec(sql string, args ...any) error
}

type Embedding struct{ Database }

type near struct{}

func (near) Exec(ctx context.Context, sql string) {}
func (near) Query(ctx context.Context, sql string, args ...string) {}
func (near) QueryRow(id int, sql string, args ...any) {}
func (near) Run(ctx context.Context, sql string, args ...any) {}
func (near) ExecContext(sql string, args ...any) {}
func (near) QueryContext(ctx context.Context, id int, args ...any) {}
func (near) Exec2(ctx context.Context, sql string, args ...any) {}

func use(
	ctx context.Context,
	w *Work,
	database Database,
	embedding Embedding,
	anonymous interface{ Query(context.Context, string, ...any) },
	n near,
	dynamic string,
) {
	w.Exec(ctx, "DELETE FROM a")
	w.Query(ctx, "SELECT 1")
	database.QueryRow(ctx, "SELECT 2")
	database.ExecContext(ctx, "SELECT 3")
	database.Exec("SELECT 4")
	embedding.Exec("SELECT 5")
	anonymous.Query(ctx, "SELECT 6")

	w.Exec(ctx, dynamic)
	n.Exec(ctx, "SELECT 'not variadic'")
	n.Query(ctx, "SELECT 'string arguments'")
	n.QueryRow(1, "SELECT 'no context'")
	n.Run(ctx, "SELECT 'other name'")
	n.ExecContext("SELECT 'context name without context'")
	n.QueryContext(ctx, 1)
	n.Exec2(ctx, "SELECT 'suffix'")
}
`,
	)
	want := []string{
		`query passed to sample.Work.Exec: "DELETE FROM a"`,
		`query passed to sample.Work.Query: "SELECT 1"`,
		`query passed to sample.Database.QueryRow: "SELECT 2"`,
		`query passed to sample.Database.ExecContext: "SELECT 3"`,
		`query passed to sample.Database.Exec: "SELECT 4"`,
		`query passed to sample.Database.Exec: "SELECT 5"`,
		`query passed to Query: "SELECT 6"`,
	}
	if got := collectQuerySources(ctx); !reflect.DeepEqual(got, want) {
		t.Fatalf(
			"wrapper sources =\n%s\nwant\n%s",
			strings.Join(got, "\n"),
			strings.Join(want, "\n"),
		)
	}
}
