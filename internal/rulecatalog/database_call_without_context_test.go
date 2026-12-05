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
// so fixtures can call them without a network dependency.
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

type DB struct{ *sql.DB }

type Tx struct{ *sql.Tx }

func (*DB) Get(any, string, ...any) error { return nil }

func (*DB) GetContext(context.Context, any, string, ...any) error { return nil }

func (*DB) Beginx() (*Tx, error) { return nil, nil }

func (*DB) BeginTxx(context.Context, *sql.TxOptions) (*Tx, error) { return nil, nil }

func (*DB) Rebind(query string) string { return query }

type Queryer interface{}

type QueryerContext interface{}

func Select(Queryer, any, string, ...any) error { return nil }

func SelectContext(context.Context, QueryerContext, any, string, ...any) error { return nil }
`,
	)
	for name, content := range files {
		writeFixture(t, filepath.Join(root, name), content)
	}
	return root
}

func runDatabaseCallWithoutContext(t *testing.T, root string) analysis.PackageResult {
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
			Overrides: map[string]rules.Severity{
				"database-call-without-context": rules.SeverityWarn,
			},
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
	go func() {
		_, _ = pool.Exec(context.Background(), "SELECT 1")
	}()
}

func derived(ctx context.Context, pool *pgxpool.Pool) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	_, _ = pool.Begin(context.Background())
}
`
	root := databaseContextModule(t, map[string]string{"sample/sample.go": input})
	result := runDatabaseCallWithoutContext(t, root)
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
	}
	for index, diagnostic := range result.Files[0].Diagnostics {
		if diagnostic.Message != wantMessages[index] ||
			diagnostic.Help !=
				"pass ctx so the query stops when the caller is canceled" ||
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
	go func() {
		_, _ = pool.Exec(ctx, "SELECT 1")
	}()
}

func derived(ctx context.Context, pool *pgxpool.Pool) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	_, _ = pool.Begin(ctx)
}
`
	if fixed != want {
		t.Fatalf("fixed source =\n%s", fixed)
	}
}

func TestDatabaseCallWithoutContextIgnoresRootContextsWithoutScope(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type client struct{}

func (client) Exec(context.Context, string) error { return nil }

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
`
	root := databaseContextModule(t, map[string]string{"sample/sample.go": input})
	result := runDatabaseCallWithoutContext(t, root)
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 0 {
		t.Fatalf("database-call-without-context negative result = %#v", result.Files)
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

func load(ctx context.Context, db *sql.DB, tx *sql.Tx, stmt *sql.Stmt, x *sqlx.DB) error {
	rows, err := db.Query("SELECT 1")
	if err != nil {
		return err
	}
	defer rows.Close()
	_, _ = db.Exec("SELECT 1", 1)
	_ = tx.QueryRow("SELECT 1")
	_, _ = stmt.Exec()
	_, _ = db.Begin()
	_ = db.Ping()
	_, _ = db.Prepare("SELECT 1")
	_ = x.Get(nil, "SELECT 1")
	_, _ = x.Beginx()
	_, _ = x.Exec("SELECT 1")
	_ = sqlx.Select(x, nil, "SELECT 1")
	return nil
}

func migrate(db *sql.DB) error {
	_, err := db.Exec("CREATE TABLE jobs (id int)")
	return err
}
`
	root := databaseContextModule(t, map[string]string{"sample/sample.go": input})
	result := runDatabaseCallWithoutContext(t, root)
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
			`db.Begin()`,
			`db.Ping()`,
			`db.Prepare("SELECT 1")`,
			`x.Get(nil, "SELECT 1")`,
			`x.Beginx()`,
			`x.Exec("SELECT 1")`,
			`sqlx.Select(x, nil, "SELECT 1")`,
			`db.Exec("CREATE TABLE jobs (id int)")`,
		},
	)
	wantMessages := []string{
		"sql.DB.Query runs with context.Background; use QueryContext",
		"sql.DB.Exec runs with context.Background; use ExecContext",
		"sql.Tx.QueryRow runs with context.Background; use QueryRowContext",
		"sql.Stmt.Exec runs with context.Background; use ExecContext",
		"sql.DB.Begin runs with context.Background; use BeginTx",
		"sql.DB.Ping runs with context.Background; use PingContext",
		"sql.DB.Prepare runs with context.Background; use PrepareContext",
		"sqlx.DB.Get runs with context.Background; use GetContext",
		"sqlx.DB.Beginx runs with context.Background; use BeginTxx",
		"sqlx.DB.Exec runs with context.Background; use ExecContext",
		"sqlx.Select runs with context.Background; use SelectContext",
		"sql.DB.Exec runs with context.Background; use ExecContext",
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
	if diagnostics[len(diagnostics) - 1].Help !=
		"accept a context.Context and pass it to ExecContext" ||
		diagnostics[0].Help != "pass ctx to QueryContext" {
		t.Fatalf(
			"database-call-without-context help = %q, %q",
			diagnostics[0].Help,
			diagnostics[len(diagnostics) - 1].Help,
		)
	}
	fixed := applyAllSuggestedFixes(t, result)
	want := `package sample

import (
	"context"
	"database/sql"

	"github.com/jmoiron/sqlx"
)

func load(ctx context.Context, db *sql.DB, tx *sql.Tx, stmt *sql.Stmt, x *sqlx.DB) error {
	rows, err := db.QueryContext(ctx, "SELECT 1")
	if err != nil {
		return err
	}
	defer rows.Close()
	_, _ = db.ExecContext(ctx, "SELECT 1", 1)
	_ = tx.QueryRowContext(ctx, "SELECT 1")
	_, _ = stmt.ExecContext(ctx)
	_, _ = db.BeginTx(ctx, nil)
	_ = db.PingContext(ctx)
	_, _ = db.PrepareContext(ctx, "SELECT 1")
	_ = x.GetContext(ctx, nil, "SELECT 1")
	_, _ = x.BeginTxx(ctx, nil)
	_, _ = x.ExecContext(ctx, "SELECT 1")
	_ = sqlx.SelectContext(ctx, x, nil, "SELECT 1")
	return nil
}

func migrate(db *sql.DB) error {
	_, err := db.Exec("CREATE TABLE jobs (id int)")
	return err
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

func load(ctx context.Context, db *sql.DB, x *sqlx.DB) {
	_, _ = db.QueryContext(ctx, "SELECT 1")
	_ = db.PingContext(ctx)
	_ = x.Rebind("SELECT ?")
	_ = db.Close()
	db.SetMaxOpenConns(4)
	query := db.Query
	_, _ = query("SELECT 1")
	_ = sqlx.SelectContext(ctx, x, nil, "SELECT 1")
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
	result := runDatabaseCallWithoutContext(t, root)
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
