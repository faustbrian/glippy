package rulecatalog_test

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

// poolUsageModule writes a module with stub pgx v5 pool APIs for the pool
// usage rules.
func poolUsageModule(t *testing.T, files map[string]string) string {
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
	Next() bool
}

type Row interface{ Scan(...any) error }

type TxOptions struct{}

type Tx interface {
	Commit(context.Context) error
	Rollback(context.Context) error
	Exec(context.Context, string, ...any) (int64, error)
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

type Config struct{ MaxConns int32 }

func ParseConfig(string) (*Config, error) { return nil, nil }
func New(context.Context, string) (*Pool, error) { return nil, nil }
func NewWithConfig(context.Context, *Config) (*Pool, error) { return nil, nil }

type Pool struct{}

func (*Pool) Begin(context.Context) (pgx.Tx, error) { return nil, nil }
func (*Pool) BeginTx(context.Context, pgx.TxOptions) (pgx.Tx, error) { return nil, nil }
func (*Pool) Exec(context.Context, string, ...any) (int64, error) { return 0, nil }
func (*Pool) Query(context.Context, string, ...any) (pgx.Rows, error) { return nil, nil }
func (*Pool) QueryRow(context.Context, string, ...any) pgx.Row { return nil }
func (*Pool) Ping(context.Context) error { return nil }
func (*Pool) Close() {}
`,
	)
	for name, content := range files {
		writeFixture(t, filepath.Join(root, name), content)
	}
	return root
}

func TestStatementOutsideTransactionReportsPoolStatements(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"
	"database/sql"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type store struct{ pool *pgxpool.Pool }

func audit(ctx context.Context, pool *pgxpool.Pool) error {
	tx, err := pool.Begin(ctx)
	if err != nil { return err }
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, "UPDATE t SET v = 1"); err != nil { return err }
	if _, err := pool.Exec(ctx, "INSERT INTO audit DEFAULT VALUES"); err != nil { return err }
	return tx.Commit(ctx)
}

func (s *store) read(ctx context.Context) error {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil { return err }
	var id int
	if err := s.pool.QueryRow(ctx, "SELECT id FROM t").Scan(&id); err != nil {
		_ = tx.Rollback(ctx)
		return err
	}
	return tx.Commit(ctx)
}

func sqlDB(ctx context.Context, db *sql.DB) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil { return err }
	defer tx.Rollback()
	_, err = db.ExecContext(ctx, "UPDATE t SET v = 1")
	return err
}

func twoOpen(ctx context.Context, pool *pgxpool.Pool, ids []int) error {
	first, err := pool.Begin(ctx)
	if err != nil { return err }
	defer first.Rollback(ctx)
	second, err := pool.Begin(ctx)
	if err != nil { return err }
	defer second.Rollback(ctx)
	for range ids {
		_, _ = pool.Exec(ctx, "DELETE FROM t")
	}
	if err := second.Commit(ctx); err != nil { return err }
	return first.Commit(ctx)
}

func afterCommit(ctx context.Context, pool *pgxpool.Pool) error {
	tx, err := pool.Begin(ctx)
	if err != nil { return err }
	if err := tx.Commit(ctx); err != nil { return err }
	_, err = pool.Exec(ctx, "INSERT INTO audit DEFAULT VALUES")
	return err
}

func afterRollback(ctx context.Context, pool *pgxpool.Pool, fail bool) error {
	tx, err := pool.Begin(ctx)
	if err != nil { return err }
	if fail {
		_ = tx.Rollback(ctx)
		_, err = pool.Exec(ctx, "INSERT INTO failures DEFAULT VALUES")
		return err
	}
	return tx.Commit(ctx)
}

func otherPool(ctx context.Context, pool, other *pgxpool.Pool) error {
	tx, err := pool.Begin(ctx)
	if err != nil { return err }
	defer tx.Rollback(ctx)
	_, _ = other.Exec(ctx, "SELECT 1")
	return tx.Commit(ctx)
}

func ping(ctx context.Context, pool *pgxpool.Pool) error {
	tx, err := pool.Begin(ctx)
	if err != nil { return err }
	defer tx.Rollback(ctx)
	_ = pool.Ping(ctx)
	go pool.Exec(ctx, "SELECT 1")
	defer pool.Exec(ctx, "SELECT 1")
	func() { _, _ = pool.Exec(ctx, "SELECT 1") }()
	return tx.Commit(ctx)
}

func transferred(ctx context.Context, pool *pgxpool.Pool) (pgx.Tx, error) {
	tx, err := pool.Begin(ctx)
	if err != nil { return nil, err }
	return tx, nil
}

func indexed(ctx context.Context, pools []*pgxpool.Pool) error {
	tx, err := pools[0].Begin(ctx)
	if err != nil { return err }
	defer tx.Rollback(ctx)
	_, _ = pools[0].Exec(ctx, "SELECT 1")
	return tx.Commit(ctx)
}
`
	root := poolUsageModule(t, map[string]string{"sample/sample.go": input})
	result := runPGXLifecycleRule(t, root, "statement-outside-transaction")
	assertRuleRanges(
		t,
		input,
		result,
		"statement-outside-transaction",
		"statement-outside-transaction",
		[]string{
			`pool.Exec(ctx, "INSERT INTO audit DEFAULT VALUES")`,
			`s.pool.QueryRow(ctx, "SELECT id FROM t")`,
			`db.ExecContext(ctx, "UPDATE t SET v = 1")`,
			`pool.Exec(ctx, "DELETE FROM t")`,
		},
	)
}

func TestDatabasePoolUncappedReportsPoolsWithoutCap(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"
	"database/sql"

	"github.com/jackc/pgx/v5/pgxpool"
)

func openSQL(dsn string) (*sql.DB, error) {
	db, err := sql.Open("pgx", dsn)
	if err != nil { return nil, err }
	return db, nil
}

func returnSQL(dsn string) (*sql.DB, error) {
	return sql.Open("pgx", dsn)
}

func newPool(ctx context.Context, dsn string) (*pgxpool.Pool, error) {
	return pgxpool.New(ctx, dsn)
}

func configured(ctx context.Context, dsn string) (*pgxpool.Pool, error) {
	config, err := pgxpool.ParseConfig(dsn)
	if err != nil { return nil, err }
	return pgxpool.NewWithConfig(ctx, config)
}

func cappedSQL(dsn string) (*sql.DB, error) {
	db, err := sql.Open("pgx", dsn)
	if err != nil { return nil, err }
	db.SetMaxOpenConns(10)
	return db, nil
}

func cappedConstant(ctx context.Context) (*pgxpool.Pool, error) {
	return pgxpool.New(ctx, "postgres://db/app?pool_max_conns=10")
}

func cappedConfig(ctx context.Context, dsn string) (*pgxpool.Pool, error) {
	config, err := pgxpool.ParseConfig(dsn)
	if err != nil { return nil, err }
	config.MaxConns = 10
	return pgxpool.NewWithConfig(ctx, config)
}

func unrelated(ctx context.Context) {
	_ = context.Background()
	open := func(string) {}
	open("x")
}
`
	root := poolUsageModule(
		t,
		map[string]string{
			"sample/sample.go": input,
			"sample/sample_test.go": `package sample

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestPool(t *testing.T) {
	pool, _ := pgxpool.New(context.Background(), "postgres://test")
	defer pool.Close()
}
`,
		},
	)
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
				"database-pool-uncapped": rules.SeverityWarn,
			},
			SourceGoVersion: "go1.25",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"./sample/..."},
			Tests: true,
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Files) != 2 || len(result.Files[1].Diagnostics) != 0 {
		t.Fatalf("test file result = %#v", result.Files)
	}
	result.Files = result.Files[:1]
	assertRuleRanges(
		t,
		input,
		result,
		"database-pool-uncapped",
		"pool-uncapped",
		[]string{
			`sql.Open("pgx", dsn)`,
			`sql.Open("pgx", dsn)`,
			`pgxpool.New(ctx, dsn)`,
			`pgxpool.NewWithConfig(ctx, config)`,
		},
	)
}
