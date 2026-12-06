package rulecatalog_test

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

// databaseContextModule writes a module with stub pgx v5 and sqlx packages
// so fixtures can call them without a network dependency. The sqlx stub
// keeps the real Queryer and QueryerContext shapes.
func databaseContextModule(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/databasecontext\n\ngo 1.25.0\n\nrequire (\n\tgithub.com/jackc/pgx/v5 v5.0.0\n\tgithub.com/jmoiron/sqlx v1.0.0\n)\n\nreplace github.com/jackc/pgx/v5 => ./pgx\n\nreplace github.com/jmoiron/sqlx => ./sqlx\n",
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

type Rows interface{ Close() }

type Row interface{ Scan(...any) error }

type Conn struct{}

func (*Conn) Query(context.Context, string, ...any) (Rows, error) { return nil, nil }

func (*Conn) Exec(context.Context, string, ...any) (int64, error) { return 0, nil }

func (*Conn) Close(context.Context) error { return nil }

func (*Conn) IsClosed() bool { return false }

type Tx interface {
	Exec(context.Context, string, ...any) (int64, error)
	Commit(context.Context) error
	Rollback(context.Context) error
}

func BeginFunc(context.Context, *Conn, func(Tx) error) error { return nil }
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

func (*Pool) Exec(context.Context, string, ...any) (int64, error) { return 0, nil }

func (*Pool) QueryRow(context.Context, string, ...any) pgx.Row { return nil }

func (*Pool) Begin(context.Context) (pgx.Tx, error) { return nil, nil }
`,
	)
	writeFixture(
		t,
		filepath.Join(root, "sqlx", "go.mod"),
		"module github.com/jmoiron/sqlx\n\ngo 1.25.0\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "sqlx", "sqlx.go"),
		`package sqlx

import (
	"context"
	"database/sql"
)

type Rows struct{ *sql.Rows }

type Row struct{}

type Queryer interface {
	Query(query string, args ...any) (*sql.Rows, error)
	Queryx(query string, args ...any) (*Rows, error)
	QueryRowx(query string, args ...any) *Row
}

type QueryerContext interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryxContext(ctx context.Context, query string, args ...any) (*Rows, error)
	QueryRowxContext(ctx context.Context, query string, args ...any) *Row
}

type DB struct{ *sql.DB }

type Tx struct{ *sql.Tx }

func (*DB) Get(dest any, query string, args ...any) error { return nil }

func (*DB) GetContext(ctx context.Context, dest any, query string, args ...any) error { return nil }

func (*DB) Queryx(query string, args ...any) (*Rows, error) { return nil, nil }

func (*DB) QueryxContext(ctx context.Context, query string, args ...any) (*Rows, error) { return nil, nil }

func (*DB) QueryRowx(query string, args ...any) *Row { return nil }

func (*DB) QueryRowxContext(ctx context.Context, query string, args ...any) *Row { return nil }

func (*DB) NamedExec(query string, arg any) (sql.Result, error) { return nil, nil }

func (*DB) NamedExecContext(ctx context.Context, query string, arg any) (sql.Result, error) { return nil, nil }

func (*DB) MustExec(query string, args ...any) sql.Result { return nil }

func (*DB) MustExecContext(ctx context.Context, query string, args ...any) sql.Result { return nil }

func (*DB) Beginx() (*Tx, error) { return nil, nil }

func (*DB) BeginTxx(ctx context.Context, opts *sql.TxOptions) (*Tx, error) { return nil, nil }

func (*DB) MustBegin() *Tx { return nil }

func (*DB) MustBeginTx(ctx context.Context, opts *sql.TxOptions) *Tx { return nil }

func (*DB) Rebind(query string) string { return query }

func Get(q Queryer, dest any, query string, args ...any) error { return nil }

func GetContext(ctx context.Context, q QueryerContext, dest any, query string, args ...any) error { return nil }

func Select(q Queryer, dest any, query string, args ...any) error { return nil }

func SelectContext(ctx context.Context, q QueryerContext, dest any, query string, args ...any) error { return nil }
`,
	)
	for name, content := range files {
		writeFixture(t, filepath.Join(root, name), content)
	}
	return root
}

func runDatabaseCallWithoutContext(
	t *testing.T,
	root string,
	ruleID string,
) analysis.PackageResult {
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
			Tests: true,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func TestDatabaseCallWithoutContextReportsRootContextsInPgxCalls(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"
	"database/sql"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func load(ctx context.Context, pool *pgxpool.Pool, conn *pgx.Conn, tx pgx.Tx, db *sql.DB) {
	_, _ = pool.Exec(context.Background(), "DELETE FROM jobs")
	_ = pool.QueryRow(context.TODO(), "SELECT 1")
	_, _ = conn.Query((context.Background()), "SELECT 1")
	_, _ = tx.Exec(context.Background(), "SELECT 1")
	_ = pgx.BeginFunc(context.Background(), conn, nil)
	_, _ = db.ExecContext(context.Background(), "SELECT 1")
	run := func() { _, _ = pool.Exec(context.Background(), "SELECT 1") }
	run()
}

func derived(ctx context.Context, pool *pgxpool.Pool) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	_, _ = pool.Begin(context.Background())
}

func handle(writer http.ResponseWriter, request *http.Request, pool *pgxpool.Pool) {
	_, _ = pool.Exec(context.Background(), "SELECT 1")
}

func job(pool *pgxpool.Pool) {
	bounded, cancel := context.WithTimeout(base(), time.Second)
	defer cancel()
	_, _ = pool.Exec(bounded, "SELECT 1")
	_, _ = pool.Exec(context.Background(), "SELECT 2")
}

func base() context.Context { return nil }
`
	root := databaseContextModule(t, map[string]string{"sample/sample.go": input})
	result := runDatabaseCallWithoutContext(t, root, "database-call-without-context")
	assertRuleRanges(
		t,
		input,
		result,
		"database-call-without-context",
		"database-call-root-context",
		[]string{
			"context.Background()",
			"context.TODO()",
			"context.Background()",
			"context.Background()",
			"context.Background()",
			"context.Background()",
			"context.Background()",
			"context.Background()",
			"context.Background()",
			"context.Background()",
		},
	)
	wantMessages := []string{
		"pgxpool.Pool.Exec gets context.Background() although ctx is in scope",
		"pgxpool.Pool.QueryRow gets context.TODO() although ctx is in scope",
		"pgx.Conn.Query gets context.Background() although ctx is in scope",
		"pgx.Tx.Exec gets context.Background() although ctx is in scope",
		"pgx.BeginFunc gets context.Background() although ctx is in scope",
		"sql.DB.ExecContext gets context.Background() although ctx is in scope",
		"pgxpool.Pool.Exec gets context.Background() although ctx is in scope",
		"pgxpool.Pool.Begin gets context.Background() although ctx is in scope",
		"pgxpool.Pool.Exec gets context.Background() although request.Context() is in scope",
		"pgxpool.Pool.Exec gets context.Background() although bounded is in scope",
	}
	for index, diagnostic := range result.Files[0].Diagnostics {
		if diagnostic.Message != wantMessages[index] ||
			len(diagnostic.Fixes) != 1 ||
			diagnostic.Fixes[0].Name != "pass-scope-context" ||
			diagnostic.Fixes[0].Safety != rules.FixSuggestion {
			t.Fatalf(
				"database-call-without-context diagnostic[%d] = %#v",
				index,
				diagnostic,
			)
		}
	}
	fixed := applyAllSuggestedFixes(t, result)
	want := `package sample

import (
	"context"
	"database/sql"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func load(ctx context.Context, pool *pgxpool.Pool, conn *pgx.Conn, tx pgx.Tx, db *sql.DB) {
	_, _ = pool.Exec(ctx, "DELETE FROM jobs")
	_ = pool.QueryRow(ctx, "SELECT 1")
	_, _ = conn.Query((ctx), "SELECT 1")
	_, _ = tx.Exec(ctx, "SELECT 1")
	_ = pgx.BeginFunc(ctx, conn, nil)
	_, _ = db.ExecContext(ctx, "SELECT 1")
	run := func() {
		_, _ = pool.Exec(ctx, "SELECT 1")
	}
	run()
}

func derived(ctx context.Context, pool *pgxpool.Pool) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	_, _ = pool.Begin(ctx)
}

func handle(writer http.ResponseWriter, request *http.Request, pool *pgxpool.Pool) {
	_, _ = pool.Exec(request.Context(), "SELECT 1")
}

func job(pool *pgxpool.Pool) {
	bounded, cancel := context.WithTimeout(base(), time.Second)
	defer cancel()
	_, _ = pool.Exec(bounded, "SELECT 1")
	_, _ = pool.Exec(bounded, "SELECT 2")
}

func base() context.Context {
	return nil
}
`
	if fixed != want {
		t.Fatalf("fixed source =\n%s", fixed)
	}
}

func TestDatabaseCallWithoutContextWithholdsUnsafeFixes(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

func detached(ctx context.Context, pool *pgxpool.Pool) {
	go func() {
		_, _ = pool.Exec(context.Background(), "SELECT 1")
	}()
}

func cleanup(t *testing.T, ctx context.Context, pool *pgxpool.Pool) {
	t.Cleanup(func() { _, _ = pool.Exec(context.Background(), "SELECT 1") })
}

func two(ctx context.Context, shutdown context.Context, pool *pgxpool.Pool) {
	_, _ = pool.Exec(context.Background(), "SELECT 1")
}
`
	root := databaseContextModule(t, map[string]string{"sample/sample.go": input})
	result := runDatabaseCallWithoutContext(t, root, "database-call-without-context")
	assertRuleRanges(
		t,
		input,
		result,
		"database-call-without-context",
		"database-call-root-context",
		[]string{"context.Background()", "context.Background()", "context.Background()"},
	)
	wantHelp := []string{
		"pass the caller's context, or context.WithoutCancel of it for work that must outlive the caller",
		"pass the caller's context, or context.WithoutCancel of it for work that must outlive the caller",
		"pass the caller's context so the query stops when the caller is canceled",
	}
	for index, diagnostic := range result.Files[0].Diagnostics {
		if len(diagnostic.Fixes) != 0 || diagnostic.Help != wantHelp[index] {
			t.Fatalf(
				"database-call-without-context diagnostic[%d] = %#v",
				index,
				diagnostic,
			)
		}
	}
}

func TestDatabaseCallWithoutContextIgnoresDeferredCleanupAndNoScope(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type client struct{}

func (client) Exec(context.Context, string) error { return nil }

func rollback(ctx context.Context, pool *pgxpool.Pool) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(context.Background())
	defer func() { _ = tx.Rollback(context.Background()) }()
	return tx.Commit(ctx)
}

func closing(ctx context.Context, conn *pgx.Conn) {
	defer conn.Close(context.Background())
}

func noContext(pool *pgxpool.Pool) {
	_, _ = pool.Exec(context.Background(), "SELECT 1")
}

func blank(_ context.Context, pool *pgxpool.Pool) {
	_, _ = pool.Exec(context.Background(), "SELECT 1")
}

func stored(ctx context.Context, pool *pgxpool.Pool) {
	root := context.Background()
	_, _ = pool.Exec(root, "SELECT 1")
	_, _ = pool.Exec(ctx, "SELECT 1")
}

func shadowed(ctx context.Context, pool *pgxpool.Pool) {
	{
		ctx := "label"
		_ = ctx
		_, _ = pool.Exec(context.Background(), "SELECT 1")
	}
}

func lookalike(ctx context.Context, other client, conn *pgx.Conn) {
	_ = other.Exec(context.Background(), "SELECT 1")
	_ = conn.IsClosed()
	closer := conn.Close
	_ = closer(context.Background())
}

func detached(ctx context.Context, pool *pgxpool.Pool) {
	_, _ = pool.Exec(context.WithoutCancel(ctx), "SELECT 1")
}

func later(pool *pgxpool.Pool) {
	_, _ = pool.Exec(context.Background(), "SELECT 1")
	ctx := context.Background()
	_ = ctx
}
`
	testInput := `package sample

import (
	"context"
	"database/sql"
	"testing"
)

func TestLoad(t *testing.T) {
	var db *sql.DB
	_, _ = db.Exec("SELECT 1")
	_, _ = db.ExecContext(context.Background(), "SELECT 1")
}

func helper(ctx context.Context, db *sql.DB) {
	_, _ = db.ExecContext(context.Background(), "SELECT 1")
}
`
	root := databaseContextModule(
		t,
		map[string]string{"sample/sample.go": input, "sample/sample_test.go": testInput},
	)
	result := runDatabaseCallWithoutContext(t, root, "database-call-without-context")
	if len(result.Files) != 2 {
		t.Fatalf("loaded %d files, want the source and test files", len(result.Files))
	}
	for _, file := range result.Files {
		if len(file.Diagnostics) != 0 {
			t.Fatalf(
				"database-call-without-context negative result = %#v",
				file.Diagnostics,
			)
		}
	}
}

func TestDatabaseCallWithoutContextReportsContextFreeSQLCalls(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"
	"database/sql"

	"github.com/jmoiron/sqlx"
)

func load(ctx context.Context, db *sql.DB, tx *sql.Tx, stmt *sql.Stmt, x *sqlx.DB, xtx *sqlx.Tx) error {
	rows, err := db.Query("SELECT 1")
	if err != nil {
		return err
	}
	defer rows.Close()
	_, _ = db.Exec("SELECT 1", 1)
	_ = tx.QueryRow("SELECT 1")
	_, _ = stmt.Exec()
	_ = tx.Stmt(stmt)
	_, _ = db.Begin()
	_ = db.Ping()
	_, _ = db.Prepare("SELECT 1")
	_ = x.Get(nil, "SELECT 1")
	_, _ = x.Beginx()
	_ = x.MustBegin()
	_, _ = x.Exec("SELECT 1")
	_, _ = x.Queryx("SELECT 1")
	_, _ = x.NamedExec("SELECT 1", nil)
	_ = x.MustExec("SELECT 1")
	_, _ = xtx.Exec("SELECT 1")
	_ = sqlx.Select(x, nil, "SELECT 1")
	return nil
}

func queryer(ctx context.Context, q sqlx.Queryer) error {
	return sqlx.Get(q, nil, "SELECT 1")
}
`
	root := databaseContextModule(t, map[string]string{"sample/sample.go": input})
	result := runDatabaseCallWithoutContext(t, root, "database-call-without-context")
	assertRuleRanges(
		t,
		input,
		result,
		"database-call-without-context",
		"database-call-without-context",
		[]string{
			`db.Query("SELECT 1")`,
			`db.Exec("SELECT 1", 1)`,
			`tx.QueryRow("SELECT 1")`,
			`stmt.Exec()`,
			`tx.Stmt(stmt)`,
			`db.Begin()`,
			`db.Ping()`,
			`db.Prepare("SELECT 1")`,
			`x.Get(nil, "SELECT 1")`,
			`x.Beginx()`,
			`x.MustBegin()`,
			`x.Exec("SELECT 1")`,
			`x.Queryx("SELECT 1")`,
			`x.NamedExec("SELECT 1", nil)`,
			`x.MustExec("SELECT 1")`,
			`xtx.Exec("SELECT 1")`,
			`sqlx.Select(x, nil, "SELECT 1")`,
			`sqlx.Get(q, nil, "SELECT 1")`,
		},
	)
	wantMessages := []string{
		"sql.DB.Query runs with context.Background although ctx is in scope; use QueryContext",
		"sql.DB.Exec runs with context.Background although ctx is in scope; use ExecContext",
		"sql.Tx.QueryRow runs with context.Background although ctx is in scope; use QueryRowContext",
		"sql.Stmt.Exec runs with context.Background although ctx is in scope; use ExecContext",
		"sql.Tx.Stmt runs with context.Background although ctx is in scope; use StmtContext",
		"sql.DB.Begin runs with context.Background although ctx is in scope; use BeginTx",
		"sql.DB.Ping runs with context.Background although ctx is in scope; use PingContext",
		"sql.DB.Prepare runs with context.Background although ctx is in scope; use PrepareContext",
		"sqlx.DB.Get runs with context.Background although ctx is in scope; use GetContext",
		"sqlx.DB.Beginx runs with context.Background although ctx is in scope; use BeginTxx",
		"sqlx.DB.MustBegin runs with context.Background although ctx is in scope; use MustBeginTx",
		"sqlx.DB.Exec runs with context.Background although ctx is in scope; use ExecContext",
		"sqlx.DB.Queryx runs with context.Background although ctx is in scope; use QueryxContext",
		"sqlx.DB.NamedExec runs with context.Background although ctx is in scope; use NamedExecContext",
		"sqlx.DB.MustExec runs with context.Background although ctx is in scope; use MustExecContext",
		"sqlx.Tx.Exec runs with context.Background although ctx is in scope; use ExecContext",
		"sqlx.Select runs with context.Background although ctx is in scope; use SelectContext",
		"sqlx.Get runs with context.Background although ctx is in scope; use GetContext",
	}
	diagnostics := result.Files[0].Diagnostics
	for index, diagnostic := range diagnostics {
		withFix := index < len(diagnostics) - 1
		if diagnostic.Message != wantMessages[index] ||
			withFix != (len(diagnostic.Fixes) == 1) ||
			withFix &&
				(diagnostic.Fixes[0].Name != "use-context-variant" ||
					diagnostic.Fixes[0].Safety != rules.FixSuggestion) {
			t.Fatalf(
				"database-call-without-context diagnostic[%d] = %#v",
				index,
				diagnostic,
			)
		}
	}
	fixed := applyAllSuggestedFixes(t, result)
	want := `package sample

import (
	"context"
	"database/sql"

	"github.com/jmoiron/sqlx"
)

func load(
	ctx context.Context,
	db *sql.DB,
	tx *sql.Tx,
	stmt *sql.Stmt,
	x *sqlx.DB,
	xtx *sqlx.Tx,
) error {
	rows, err := db.QueryContext(ctx, "SELECT 1")
	if err != nil {
		return err
	}
	defer rows.Close()
	_, _ = db.ExecContext(ctx, "SELECT 1", 1)
	_ = tx.QueryRowContext(ctx, "SELECT 1")
	_, _ = stmt.ExecContext(ctx)
	_ = tx.StmtContext(ctx, stmt)
	_, _ = db.BeginTx(ctx, nil)
	_ = db.PingContext(ctx)
	_, _ = db.PrepareContext(ctx, "SELECT 1")
	_ = x.GetContext(ctx, nil, "SELECT 1")
	_, _ = x.BeginTxx(ctx, nil)
	_ = x.MustBeginTx(ctx, nil)
	_, _ = x.ExecContext(ctx, "SELECT 1")
	_, _ = x.QueryxContext(ctx, "SELECT 1")
	_, _ = x.NamedExecContext(ctx, "SELECT 1", nil)
	_ = x.MustExecContext(ctx, "SELECT 1")
	_, _ = xtx.ExecContext(ctx, "SELECT 1")
	_ = sqlx.SelectContext(ctx, x, nil, "SELECT 1")
	return nil
}

func queryer(ctx context.Context, q sqlx.Queryer) error {
	return sqlx.Get(q, nil, "SELECT 1")
}
`
	if fixed != want {
		t.Fatalf("fixed source =\n%s", fixed)
	}
}

func TestDatabaseCallWithoutContextIgnoresContextVariantsAndTests(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"
	"database/sql"

	"github.com/jmoiron/sqlx"
)

func load(ctx context.Context, db *sql.DB, x *sqlx.DB, conn *sql.Conn) {
	_, _ = db.QueryContext(ctx, "SELECT 1")
	_ = db.PingContext(ctx)
	_ = x.Rebind("SELECT ?")
	_ = db.Close()
	db.SetMaxOpenConns(4)
	query := db.Query
	_, _ = query("SELECT 1")
	_ = sqlx.SelectContext(ctx, x, nil, "SELECT 1")
	_ = conn.Close()
	_, _ = conn.ExecContext(ctx, "SELECT 1")
	defer db.Exec("SELECT 1")
}

func migrate(db *sql.DB) error {
	_, err := db.Exec("CREATE TABLE jobs (id int)")
	return err
}
`
	root := databaseContextModule(t, map[string]string{"sample/sample.go": input})
	result := runDatabaseCallWithoutContext(t, root, "database-call-without-context")
	for _, file := range result.Files {
		if len(file.Diagnostics) != 0 {
			t.Fatalf(
				"database-call-without-context negative result = %#v",
				file.Diagnostics,
			)
		}
	}
}

func TestDatabaseCallWithoutContextVariantReportsCallsWithoutScope(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"
	"database/sql"

	"github.com/jmoiron/sqlx"
)

func migrate(db *sql.DB, x *sqlx.DB) error {
	_, err := db.Exec("CREATE TABLE jobs (id int)")
	_ = x.Get(nil, "SELECT 1")
	return err
}

func init() {
	var db *sql.DB
	_ = db.Ping()
}

func scoped(ctx context.Context, db *sql.DB) {
	_, _ = db.Exec("SELECT 1")
	_, _ = db.ExecContext(ctx, "SELECT 1")
}
`
	testInput := `package sample

import (
	"database/sql"
	"testing"
)

func TestMigrate(t *testing.T) {
	var db *sql.DB
	_, _ = db.Exec("SELECT 1")
}
`
	root := databaseContextModule(
		t,
		map[string]string{"sample/sample.go": input, "sample/sample_test.go": testInput},
	)
	result := runDatabaseCallWithoutContext(t, root, "database-call-without-context-variant")
	if len(result.Files) != 2 {
		t.Fatalf("loaded %d files, want the source and test files", len(result.Files))
	}
	source := result.Files[0]
	if source.Path[len(source.Path) - len("sample.go"):] != "sample.go" ||
		len(result.Files[1].Diagnostics) != 0 {
		source = result.Files[1]
		if len(result.Files[0].Diagnostics) != 0 {
			t.Fatalf(
				"database-call-without-context-variant test file result = %#v",
				result.Files[0].Diagnostics,
			)
		}
	}
	wantMessages := []string{
		"sql.DB.Exec runs with context.Background; use ExecContext",
		"sqlx.DB.Get runs with context.Background; use GetContext",
		"sql.DB.Ping runs with context.Background; use PingContext",
	}
	if len(source.Diagnostics) != len(wantMessages) {
		t.Fatalf(
			"database-call-without-context-variant diagnostics = %#v",
			source.Diagnostics,
		)
	}
	for index, diagnostic := range source.Diagnostics {
		if diagnostic.Message != wantMessages[index] ||
			diagnostic.MessageKey != "database-call-without-context-variant" ||
			len(diagnostic.Fixes) != 0 {
			t.Fatalf(
				"database-call-without-context-variant diagnostic[%d] = %#v",
				index,
				diagnostic,
			)
		}
	}
}

func TestDatabaseCallWithoutContextResolvesTheNearestContext(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"
	"database/sql"
	"net/http"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func loop(ctx context.Context, pool *pgxpool.Pool, ids []string) {
	for range ids {
		_, _ = pool.Exec(context.Background(), "SELECT 1")
		ctx, cancel := context.WithTimeout(ctx, time.Second)
		_ = ctx
		cancel()
	}
}

func routes(ctx context.Context, pool *pgxpool.Pool) http.HandlerFunc {
	return func(writer http.ResponseWriter, request *http.Request) {
		_, _ = pool.Exec(context.Background(), "SELECT 2")
	}
}

func register(ctx context.Context, pool *pgxpool.Pool) {
	http.HandleFunc("/", func(writer http.ResponseWriter, request *http.Request) {
		_, _ = pool.Exec(context.Background(), "SELECT 3")
	})
}

func detached(ctx context.Context, db *sql.DB) {
	go func() { _, _ = db.Exec("SELECT 4") }()
}

func cleanup(t *testing.T, ctx context.Context, db *sql.DB) {
	t.Cleanup(func() { _ = db.Ping() })
}

func handle(writer http.ResponseWriter, request *http.Request, db *sql.DB) {
	go func() { _, _ = db.Exec("SELECT 5") }()
}

func rollback(ctx context.Context, pool *pgxpool.Pool, conn *pgx.Conn) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "SELECT 6"); err != nil {
		_ = tx.Rollback(context.Background())
		return err
	}
	_ = conn.Close(context.Background())
	return tx.Commit(ctx)
}
`
	root := databaseContextModule(t, map[string]string{"sample/sample.go": input})
	result := runDatabaseCallWithoutContext(t, root, "database-call-without-context")
	crossedHelp := "pass the caller's context, or context.WithoutCancel of it for work that must outlive the caller"
	want := []struct {
		message string
		fix string
		help string
	}{
		{
			"pgxpool.Pool.Exec gets context.Background() although ctx is in scope",
			"ctx",
			"pass ctx so the query stops when the caller is canceled",
		},
		{
			"pgxpool.Pool.Exec gets context.Background() although request.Context() is in scope",
			"request.Context()",
			"pass request.Context() so the query stops when the caller is canceled",
		},
		{
			"pgxpool.Pool.Exec gets context.Background() although request.Context() is in scope",
			"request.Context()",
			"pass request.Context() so the query stops when the caller is canceled",
		},
		{
			"sql.DB.Exec runs with context.Background although ctx is in scope; use ExecContext",
			"",
			crossedHelp + ", to ExecContext",
		},
		{
			"sql.DB.Ping runs with context.Background although ctx is in scope; use PingContext",
			"",
			crossedHelp + ", to PingContext",
		},
		{
			"sql.DB.Exec runs with context.Background although request.Context() is in scope; use ExecContext",
			"",
			crossedHelp + ", to ExecContext",
		},
	}
	diagnostics := result.Files[0].Diagnostics
	if len(diagnostics) != len(want) {
		t.Fatalf("database-call-without-context diagnostics = %#v", diagnostics)
	}
	for index, diagnostic := range diagnostics {
		fix := ""
		if len(diagnostic.Fixes) == 1 {
			edits := diagnostic.Fixes[0].Edits
			fix = edits[len(edits) - 1].NewText
		}
		if diagnostic.Message != want[index].message ||
			fix != want[index].fix ||
			diagnostic.Help != want[index].help {
			t.Fatalf(
				"database-call-without-context diagnostic[%d] = %#v",
				index,
				diagnostic,
			)
		}
	}
}

func TestDatabaseCallWithoutContextComparesScopeDepth(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"
	"database/sql"
	"net/http"
	"time"
)

func handle(writer http.ResponseWriter, r *http.Request, db *sql.DB) {
	timeoutCtx, cancel := context.WithTimeout(r.Context(), time.Second)
	defer cancel()
	_, _ = db.ExecContext(context.Background(), "SELECT 1")
	_ = timeoutCtx
}

func inner(ctx context.Context, db *sql.DB, requests []*http.Request) {
	for _, request := range requests {
		_, _ = db.ExecContext(context.Background(), "SELECT 2")
		_ = request
	}
}
`
	root := databaseContextModule(t, map[string]string{"sample/sample.go": input})
	result := runDatabaseCallWithoutContext(t, root, "database-call-without-context")
	diagnostics := result.Files[0].Diagnostics
	if len(diagnostics) != 2 {
		t.Fatalf("database-call-without-context diagnostics = %#v", diagnostics)
	}
	if len(diagnostics[0].Fixes) != 1 ||
		diagnostics[0].Fixes[0].Edits[0].NewText != "timeoutCtx" {
		t.Fatalf("sibling context fix = %#v", diagnostics[0])
	}
	if len(diagnostics[1].Fixes) != 0 {
		t.Fatalf("nearer request should withhold the fix: %#v", diagnostics[1])
	}
}
