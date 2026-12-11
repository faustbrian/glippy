package rulecatalog_test

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

const sqlArgumentsPGX = `package pgx

import "context"

type QueryExecMode int32

const (
	QueryExecModeCacheStatement QueryExecMode = iota + 1
	QueryExecModeCacheDescribe
	QueryExecModeDescribeExec
	QueryExecModeExec
	QueryExecModeSimpleProtocol
)

type QueryResultFormats []int16

type QueryRewriter interface {
	RewriteQuery(context.Context, *Conn, string, []any) (string, []any, error)
}

type NamedArgs map[string]any

func (NamedArgs) RewriteQuery(context.Context, *Conn, string, []any) (string, []any, error) {
	return "", nil, nil
}

type StrictNamedArgs map[string]any

func (StrictNamedArgs) RewriteQuery(context.Context, *Conn, string, []any) (string, []any, error) {
	return "", nil, nil
}

type Row interface{ Scan(...any) error }

type Conn struct{}

func (*Conn) Exec(context.Context, string, ...any) (int64, error) { return 0, nil }
func (*Conn) QueryRow(context.Context, string, ...any) Row { return nil }
func (*Conn) Prepare(context.Context, string, string) error { return nil }

type Batch struct{}

func (*Batch) Queue(string, ...any) {}
`

const sqlArgumentsPGXV4 = `package pgx

import "context"

type QuerySimpleProtocol bool

type Conn struct{}

func (*Conn) Exec(context.Context, string, ...interface{}) (int64, error) { return 0, nil }
`

func runSQLArgumentRule(t *testing.T, ruleID, input string) analysis.PackageResult {
	t.Helper()
	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/sqlargs\n\ngo 1.25.0\n\nrequire (\n\tgithub.com/jackc/pgx/v5 v5.0.0\n\tgithub.com/jackc/pgx/v4 v4.0.0\n)\n\nreplace github.com/jackc/pgx/v5 => ./pgx\n\nreplace github.com/jackc/pgx/v4 => ./pgxv4\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "pgx", "go.mod"),
		"module github.com/jackc/pgx/v5\n\ngo 1.25.0\n",
	)
	writeFixture(t, filepath.Join(root, "pgx", "pgx.go"), sqlArgumentsPGX)
	writeFixture(
		t,
		filepath.Join(root, "pgxv4", "go.mod"),
		"module github.com/jackc/pgx/v4\n\ngo 1.25.0\n",
	)
	writeFixture(t, filepath.Join(root, "pgxv4", "pgx.go"), sqlArgumentsPGXV4)
	writeFixture(
		t,
		filepath.Join(root, "plaindb", "plaindb.go"),
		"package plaindb\n\nimport \"context\"\n\ntype DB struct{}\n\nfunc (DB) Exec(context.Context, string, ...any) error { return nil }\n",
	)
	writeFixture(t, filepath.Join(root, "sample", "sample.go"), input)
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
	if len(result.LoadDiagnostics) != 0 {
		t.Fatalf("fixture did not load: %#v", result.LoadDiagnostics)
	}
	return result
}

const sqlArgumentsFixture = `package sample

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/jackc/pgx/v5"
	pgxv4 "github.com/jackc/pgx/v4"

	"example.com/sqlargs/plaindb"
)

const update = "UPDATE t SET a = $1, b = $2 WHERE id = $3"

type plain struct{}

func (plain) Exec() {}
func (plain) Query(int, ...any) {}

type rewriter struct{}

func (rewriter) RewriteQuery(context.Context, *pgx.Conn, string, []any) (string, []any, error) {
	return "", nil, nil
}

func modeFor() pgx.QueryExecMode { return pgx.QueryExecModeCacheStatement }

type store interface {
	Exec(context.Context, string, ...any) (int64, error)
}

func positional(ctx context.Context, conn *pgx.Conn, db *sql.DB, s store, batch *pgx.Batch, old *pgxv4.Conn, a, b, id int) {
	_, _ = conn.Exec(ctx, update, a, b)
	_, _ = conn.Exec(ctx, "DELETE FROM t", id)
	_, _ = db.ExecContext(ctx, "UPDATE t SET a = $2 WHERE id = $1", id)
	_, _ = s.Exec(ctx, "SELECT $1::int, $2::int", a)
	batch.Queue("INSERT INTO t VALUES ($1, $2)", a)
	_ = conn.QueryRow(ctx, "SELECT * FROM t WHERE a = @a AND b = @b", pgx.NamedArgs{"a": a, "c": b})
	_ = conn.QueryRow(ctx, "SELECT 1 WHERE a = @a", pgx.StrictNamedArgs{"a": a, "b": b})
	_ = conn.QueryRow(ctx, "SELECT 1 WHERE a = @a AND b = @B", pgx.NamedArgs{"a": a, "b": b})
	_, _ = conn.Exec(ctx, "UPDATE t SET a = $1", pgx.QueryExecModeExec, a, b)
	_, _ = old.Exec(ctx, "UPDATE t SET a = $1 WHERE id = $2", a)
	_, _ = conn.Exec(ctx, "DELETE FROM a WHERE id = $1; DELETE FROM b WHERE id = $1", id)
	_, _ = db.Exec("UPDATE a SET v = 1; UPDATE b SET v = $1", id)
	_, _ = conn.Exec(ctx, "DELETE FROM a WHERE id = @id; DELETE FROM b", pgx.NamedArgs{"id": id})
	_, _ = conn.Exec(ctx, "DELETE FROM a WHERE id = $1; DELETE FROM b", pgx.QueryExecModeExec, id)
	_, _ = conn.Exec(ctx, "DELETE FROM a; DELETE FROM b WHERE id = $1", id)
	_ = conn.QueryRow(ctx, "SELECT 1 WHERE a = @a AND b=@b", pgx.NamedArgs{"a": a})
	_, _ = conn.Exec(ctx, "UPDATE t SET a = $1", pgx.QueryResultFormats{1}, a)
	batch.Queue("SELECT $1", pgx.QueryExecModeExec, a)
	_, _ = s.Exec(ctx, "DELETE FROM t WHERE id = @id", pgx.NamedArgs{"ID": id})
	_, _ = s.Exec(ctx, "DELETE FROM a WHERE id = $1; DELETE FROM b", id)
	_, _ = conn.Exec(ctx, "DELETE FROM a WHERE id = $1; DELETE FROM b", pgx.QueryExecModeSimpleProtocol, pgx.QueryExecModeExec, id)
}

func matching(ctx context.Context, conn *pgx.Conn, db *sql.DB, s store, pd plaindb.DB, batch *pgx.Batch, old *pgxv4.Conn, args []any, named pgx.NamedArgs, option any, key string, flag bool, a, b, id int) {
	_, _ = conn.Exec(ctx, update, a, b, id)
	_, _ = conn.Exec(ctx, "UPDATE t SET a = $1 WHERE b = $1", a)
	_, _ = conn.Exec(ctx, "DELETE FROM t")
	_, _ = conn.Exec(ctx, update, args...)
	_, _ = conn.Exec(ctx, "UPDATE t SET a = $1", pgx.QueryExecModeCacheStatement, a)
	_ = conn.QueryRow(ctx, "SELECT $1", pgx.QueryResultFormats{1}, a)
	_, _ = conn.Exec(ctx, "SELECT '$9', \"$8\" -- $7\n /* $6 */ , $$ $5 $$, $tag$ $4 ; $tag$ WHERE x = $1", a)
	_ = conn.QueryRow(ctx, "SELECT * FROM t WHERE a = @a AND b = @b AND c @> d", pgx.NamedArgs{"a": a, "b": b, "extra": id})
	_ = conn.QueryRow(ctx, "SELECT * FROM t WHERE a = @a", named)
	_ = conn.QueryRow(ctx, "SELECT * FROM t WHERE a = @a", pgx.NamedArgs{key: a})
	_ = conn.QueryRow(ctx, "SELECT * FROM t WHERE a = @a AND b = $1", pgx.NamedArgs{"b": a})
	_ = conn.QueryRow(ctx, "SELECT f($$ @b $$) WHERE a = @a", pgx.NamedArgs{"a": a})
	_ = conn.QueryRow(ctx, "SELECT 1 WHERE a = @a", pgx.StrictNamedArgs{"a": a})
	_ = conn.QueryRow(ctx, "SELECT 1 WHERE a = @a", rewriter{}, a, b)
	_ = conn.QueryRow(ctx, "SELECT 1 WHERE a = $1", option, a, b)
	_, _ = db.Exec("UPDATE t SET a = ? WHERE id = ?", a, id)
	_, _ = db.Exec("UPDATE t SET a = $1 WHERE id = $2", sql.Named("a", a), id)
	_, _ = db.Exec("UPDATE t SET a = $1 WHERE id = $2", pgx.NamedArgs{"a": a})
	_, _ = s.Exec(ctx, "UPDATE t SET a = 1", a)
	batch.Queue("INSERT INTO t VALUES ($1, $2)", a, b)
	_, _ = conn.Exec(ctx, "DELETE FROM a; DELETE FROM b")
	_, _ = conn.Exec(ctx, "DELETE FROM a WHERE id = $1;", id)
	_, _ = conn.Exec(ctx, "DELETE FROM a WHERE id = $1; DELETE FROM b WHERE id = $1", pgx.QueryExecModeSimpleProtocol, id)
	_, _ = conn.Exec(ctx, "DELETE FROM a; DELETE FROM b", pgx.NamedArgs{})
	_, _ = db.Exec("UPDATE a SET v = 1; UPDATE b SET v = ?", id)
	_, _ = old.Exec(ctx, "DELETE FROM a WHERE id = $1; DELETE FROM b", pgxv4.QuerySimpleProtocol(true), id)
	_, _ = old.Exec(ctx, "UPDATE t SET a = $1", pgxv4.QuerySimpleProtocol(false), a)
	_, _ = old.Exec(ctx, "DELETE FROM a WHERE id = $1; DELETE FROM b", pgxv4.QuerySimpleProtocol(flag), id)
	_, _ = conn.Exec(ctx, "CREATE FUNCTION f() RETURNS int AS $$ SELECT 1; SELECT 2 $$ LANGUAGE sql")
	_, _ = conn.Exec(ctx, "SELECT 'unterminated WHERE a = $1", a, b)
	_, _ = conn.Exec(ctx, "SELECT $99999999999999999999", a)
	_ = conn.Prepare(ctx, "name", "SELECT $1")
	fmt.Printf("SELECT $1, $2", a)
	query := "SELECT $1"
	_, _ = conn.Exec(ctx, query, a, b)
	plain{}.Exec()
	plain{}.Query(1, a)
	mode := pgx.QueryExecModeCacheStatement
	_, _ = conn.Exec(ctx, "SELECT a FROM t WHERE x = $1", mode, a)
	_, _ = conn.Exec(ctx, "SELECT $1", modeFor(), a)
	_, _ = conn.Exec(ctx, "DELETE FROM a WHERE id = $1; DELETE FROM b", mode, id)
	_, _ = conn.Exec(ctx, "SELECT 1", pgx.QueryExecModeExec)
	_ = conn.QueryRow(ctx, "getUser", 42)
	batch.Queue("getUser", a)
	_ = conn.QueryRow(ctx, "SELECT 1 WHERE id=@id", pgx.StrictNamedArgs{"id": id})
	_ = conn.QueryRow(ctx, "SELECT 1 WHERE a<@b", pgx.StrictNamedArgs{"b": b})
	_, _ = conn.Exec(ctx, "PREPARE p AS SELECT $1")
	_, _ = conn.Exec(ctx, "EXPLAIN (GENERIC_PLAN) SELECT * FROM t WHERE id = $1")
	_, _ = conn.Exec(ctx, "DELETE FROM a WHERE id = @id; DELETE FROM b WHERE id = @id", pgx.NamedArgs{"id": id}, pgx.QueryExecModeSimpleProtocol)
	_ = pd.Exec(ctx, "DELETE FROM a WHERE id = $1; DELETE FROM b", id)
	_ = pd.Exec(ctx, "UPDATE t SET a = $1 WHERE id = $2", a)
}
`

func TestSQLPlaceholderMismatchReportsArgumentCounts(t *testing.T) {
	t.Parallel()

	result := runSQLArgumentRule(t, "sql-placeholder-mismatch", sqlArgumentsFixture)
	assertRuleRanges(
		t,
		sqlArgumentsFixture,
		result,
		"sql-placeholder-mismatch",
		"placeholder-mismatch",
		[]string{
			"conn.Exec(ctx, update, a, b)",
			`conn.Exec(ctx, "DELETE FROM t", id)`,
			`db.ExecContext(ctx, "UPDATE t SET a = $2 WHERE id = $1", id)`,
			`batch.Queue("INSERT INTO t VALUES ($1, $2)", a)`,
			`conn.QueryRow(ctx, "SELECT * FROM t WHERE a = @a AND b = @b", pgx.NamedArgs{"a": a, "c": b})`,
			`conn.QueryRow(ctx, "SELECT 1 WHERE a = @a", pgx.StrictNamedArgs{"a": a, "b": b})`,
			`conn.QueryRow(ctx, "SELECT 1 WHERE a = @a AND b = @B", pgx.NamedArgs{"a": a, "b": b})`,
			`conn.Exec(ctx, "UPDATE t SET a = $1", pgx.QueryExecModeExec, a, b)`,
			`old.Exec(ctx, "UPDATE t SET a = $1 WHERE id = $2", a)`,
			`conn.QueryRow(ctx, "SELECT 1 WHERE a = @a AND b=@b", pgx.NamedArgs{"a": a})`,
			`conn.Exec(ctx, "UPDATE t SET a = $1", pgx.QueryResultFormats{1}, a)`,
			`batch.Queue("SELECT $1", pgx.QueryExecModeExec, a)`,
			`s.Exec(ctx, "DELETE FROM t WHERE id = @id", pgx.NamedArgs{"ID": id})`,
		},
	)
	messages := []string{
		"query uses placeholders up to $3 but 2 arguments are passed",
		"query has no placeholders but 1 arguments are passed",
	}
	for index, message := range messages {
		if got := result.Files[0].Diagnostics[index].Message; got != message {
			t.Fatalf("message[%d] = %q, want %q", index, got, message)
		}
	}
	named := map[int]string{
		4: "pgx.NamedArgs has no key for @b, so pgx binds NULL",
		5: "pgx.StrictNamedArgs keys do not match the query's @names: missing none, unused @b",
		6: "pgx.NamedArgs has no key for @B, so pgx binds NULL",
		9: "pgx.NamedArgs has no key for @b, so pgx binds NULL",
	}
	for index, message := range named {
		if got := result.Files[0].Diagnostics[index].Message; got != message {
			t.Fatalf("message[%d] = %q, want %q", index, got, message)
		}
	}
}

func TestSQLMultiStatementArgumentsReportsArgumentsWithSeveralStatements(t *testing.T) {
	t.Parallel()

	result := runSQLArgumentRule(t, "sql-multi-statement-arguments", sqlArgumentsFixture)
	assertRuleRanges(
		t,
		sqlArgumentsFixture,
		result,
		"sql-multi-statement-arguments",
		"multi-statement-arguments",
		[]string{
			`conn.Exec(ctx, "DELETE FROM a WHERE id = $1; DELETE FROM b WHERE id = $1", id)`,
			`conn.Exec(ctx, "DELETE FROM a WHERE id = @id; DELETE FROM b", pgx.NamedArgs{"id": id})`,
			`conn.Exec(ctx, "DELETE FROM a WHERE id = $1; DELETE FROM b", pgx.QueryExecModeExec, id)`,
			`conn.Exec(ctx, "DELETE FROM a; DELETE FROM b WHERE id = $1", id)`,
			`s.Exec(ctx, "DELETE FROM a WHERE id = $1; DELETE FROM b", id)`,
			`conn.Exec(ctx, "DELETE FROM a WHERE id = $1; DELETE FROM b", pgx.QueryExecModeSimpleProtocol, pgx.QueryExecModeExec, id)`,
		},
	)
	want := "query with 2 statements is sent with arguments, which the extended protocol rejects"
	if got := result.Files[0].Diagnostics[0].Message; got != want {
		t.Fatalf("message = %q, want %q", got, want)
	}
}

func TestSQLArgumentRulesRejectMissingTypeInformation(t *testing.T) {
	t.Parallel()

	for _, rule := range
		[]rules.Rule{
			rules.NewSQLPlaceholderMismatchRule(),
			rules.NewSQLMultiStatementArgumentsRule(),
		} {
		findings, err := rule.(rules.TypesRule).RunTypes(nil, nil)
		if err == nil || findings != nil {
			t.Fatalf(
				"%s RunTypes(nil, nil) = %#v, %v",
				rule.Metadata().ID,
				findings,
				err,
			)
		}
	}
}

// TestSQLMultiStatementArgumentsFindsWrappersThatUsePGXInBodies covers a
// wrapper package that uses pgx only inside a function body, so its
// exported API never mentions pgx: the go command still lists the import,
// so the call through the wrapper is reported whether the wrapper is type
// checked from source as a root or read from export data as a dependency.
func TestSQLMultiStatementArgumentsFindsWrappersThatUsePGXInBodies(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/sqlargs\n\ngo 1.25.0\n\nrequire github.com/jackc/pgx/v5 v5.0.0\n\nreplace github.com/jackc/pgx/v5 => ./pgx\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "pgx", "go.mod"),
		"module github.com/jackc/pgx/v5\n\ngo 1.25.0\n",
	)
	writeFixture(t, filepath.Join(root, "pgx", "pgx.go"), sqlArgumentsPGX)
	writeFixture(
		t,
		filepath.Join(root, "pgdb", "pgdb.go"),
		`package pgdb

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// DB runs statements.
type DB struct{ conn any }

// Exec runs a statement. Its loop keeps it from being inlined, so export
// data holds no body that mentions pgx.
func (db DB) Exec(ctx context.Context, query string, arguments ...any) error {
	var err error
	for attempt := 0; attempt < 3; attempt++ {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		if _, err = db.conn.(*pgx.Conn).Exec(ctx, query, arguments...); err == nil {
			return nil
		}
	}
	return err
}
`,
	)
	const sample = `package sample

import (
	"context"

	"example.com/sqlargs/pgdb"
)

func run(ctx context.Context, db pgdb.DB, id int) error {
	return db.Exec(ctx, "DELETE FROM a WHERE id = $1; DELETE FROM b", id)
}
`
	writeFixture(t, filepath.Join(root, "sample", "sample.go"), sample)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	for _, pattern := range []string{"./...", "./sample/..."} {
		result, err := runFixturePackages(
			context.Background(),
			registry,
			analysis.RunOptions{
				Presets: []rules.Preset{},
				Overrides: map[string]rules.Severity{
					"sql-multi-statement-arguments": rules.SeverityWarn,
				},
				SourceGoVersion: "go1.25",
			},
			analysis.PackageLoadOptions{
				Dir: root,
				Patterns: []string{pattern},
				ModuleMode: analysis.ModuleReadonly,
			},
		)
		if err != nil {
			t.Fatal(err)
		}
		reported := 0
		for _, file := range result.Files {
			if filepath.Base(file.Path) == "sample.go" {
				reported += len(file.Diagnostics)
			}
		}
		if reported != 1 {
			t.Fatalf(
				"with patterns %s the wrapper call was reported %d times, want once",
				pattern,
				reported,
			)
		}
	}
}
