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
		"module example.com/pgxlifecycle\n\ngo 1.25.0\n\nrequire (\n\tgithub.com/jackc/pgx/v4 v4.0.0\n\tgithub.com/jackc/pgx/v5 v5.0.0\n\tgithub.com/jmoiron/sqlx v1.0.0\n)\n\nreplace github.com/jackc/pgx/v5 => ./pgx\n\nreplace github.com/jackc/pgx/v4 => ./pgxv4\n\nreplace github.com/jmoiron/sqlx => ./sqlx\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "sqlx", "go.mod"),
		"module github.com/jmoiron/sqlx\n\ngo 1.25.0\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "sqlx", "sqlx.go"),
		"package sqlx\n\nimport (\n\t\"context\"\n\t\"database/sql\"\n)\n\ntype DB struct{ *sql.DB }\n\n" +
			"func Open(string, string) (*DB, error) { return nil, nil }\n" +
			"func MustOpen(string, string) *DB { return nil }\n" +
			"func Connect(string, string) (*DB, error) { return nil, nil }\n" +
			"func ConnectContext(context.Context, string, string) (*DB, error) { return nil, nil }\n" +
			"func MustConnect(string, string) *DB { return nil }\n" +
			"func NewDb(db *sql.DB, _ string) *DB { return &DB{db} }\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "pgxv4", "go.mod"),
		"module github.com/jackc/pgx/v4\n\ngo 1.25.0\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "pgxv4", "pgx.go"),
		"package pgx\n\ntype ConnConfig struct{}\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "pgxv4", "pgxpool", "pool.go"),
		"package pgxpool\n\nimport \"context\"\n\ntype Config struct{ MaxConns int32 }\n\ntype Pool struct{}\n\n" +
			"func Connect(context.Context, string) (*Pool, error) { return nil, nil }\n" +
			"func ConnectConfig(context.Context, *Config) (*Pool, error) { return nil, nil }\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "pgxv4", "stdlib", "sql.go"),
		"package stdlib\n\nimport (\n\t\"database/sql\"\n\n\tpgx \"github.com/jackc/pgx/v4\"\n)\n\nfunc OpenDB(pgx.ConnConfig) *sql.DB { return nil }\n",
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

type Batch struct{}

type BatchResults interface{ Close() error }

type Identifier []string

type CopyFromSource interface{ Next() bool }

type ConnConfig struct{}

type Conn struct{}

func (*Conn) Begin(context.Context) (Tx, error) { return nil, nil }

func Connect(context.Context, string) (*Conn, error) { return nil, nil }
func (*Conn) Exec(context.Context, string, ...any) (int64, error) { return 0, nil }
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
func (*Pool) SendBatch(context.Context, *pgx.Batch) pgx.BatchResults { return nil }
func (*Pool) CopyFrom(context.Context, pgx.Identifier, []string, pgx.CopyFromSource) (int64, error) {
	return 0, nil
}

type Conn struct{}

func (*Conn) Begin(context.Context) (pgx.Tx, error) { return nil, nil }
func (*Conn) Exec(context.Context, string, ...any) (int64, error) { return 0, nil }
`,
	)
	writeFixture(
		t,
		filepath.Join(root, "pgx", "stdlib", "sql.go"),
		"package stdlib\n\nimport (\n\t\"database/sql\"\n\n\t\"github.com/jackc/pgx/v5\"\n)\n\nfunc OpenDB(pgx.ConnConfig) *sql.DB { return nil }\n",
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

func batchAndCopy(ctx context.Context, pool *pgxpool.Pool, batch *pgx.Batch, source pgx.CopyFromSource) error {
	tx, err := pool.Begin(ctx)
	if err != nil { return err }
	defer tx.Rollback(ctx)
	_ = pool.SendBatch(ctx, batch).Close()
	_, _ = pool.CopyFrom(ctx, pgx.Identifier{"t"}, nil, source)
	return tx.Commit(ctx)
}

func onConn(ctx context.Context, conn *pgx.Conn, acquired *pgxpool.Conn) error {
	tx, err := conn.Begin(ctx)
	if err != nil { return err }
	defer tx.Rollback(ctx)
	_, _ = conn.Exec(ctx, "SELECT 1")
	other, err := acquired.Begin(ctx)
	if err != nil { return err }
	defer other.Rollback(ctx)
	_, _ = acquired.Exec(ctx, "SELECT 1")
	return tx.Commit(ctx)
}

func handedToHelper(ctx context.Context, pool *pgxpool.Pool) error {
	tx, err := pool.Begin(ctx)
	if err != nil { return err }
	finish(ctx, tx)
	_, err = pool.Exec(ctx, "SELECT 1")
	return err
}

func finish(ctx context.Context, tx pgx.Tx) { _ = tx.Commit(ctx) }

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
			`pool.SendBatch(ctx, batch)`,
			`pool.CopyFrom(ctx, pgx.Identifier{"t"}, nil, source)`,
		},
	)
}

func TestDatabasePoolCapUnsetReportsPoolsWithoutCap(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"
	"database/sql"
	"database/sql/driver"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	pgxv4 "github.com/jackc/pgx/v4"
	poolv4 "github.com/jackc/pgx/v4/pgxpool"
	stdlibv4 "github.com/jackc/pgx/v4/stdlib"
	"github.com/jmoiron/sqlx"
)

func sqlxUncapped(ctx context.Context, dsn string, raw *sql.DB) {
	opened, _ := sqlx.Open("pgx", dsn)
	_ = opened
	must := sqlx.MustOpen("pgx", dsn)
	_ = must
	contextual, _ := sqlx.ConnectContext(ctx, "pgx", dsn)
	_ = contextual
	wrapped := sqlx.NewDb(raw, "pgx")
	_ = wrapped
}

type wrapper struct{ raw *sql.DB }

func (s *wrapper) sqlxWrapped() *sqlx.DB {
	return sqlx.NewDb(s.raw, "pgx")
}

func sqlxCapped(dsn string) *sqlx.DB {
	db := sqlx.MustConnect("pgx", dsn)
	db.DB.SetMaxOpenConns(10)
	other, _ := sqlx.Connect("pgx", dsn)
	other.SetMaxOpenConns(10)
	return db
}

func v4Uncapped(ctx context.Context, dsn string, config pgxv4.ConnConfig) {
	_, _ = poolv4.Connect(ctx, dsn)
	_ = stdlibv4.OpenDB(config)
}

func v4Capped(ctx context.Context, config *poolv4.Config) {
	config.MaxConns = 8
	_, _ = poolv4.ConnectConfig(ctx, config)
	_, _ = poolv4.Connect(ctx, "postgres://db?pool_max_conns=8")
}

func openSQL(dsn string) (*sql.DB, error) {
	db, err := sql.Open("pgx", dsn)
	if err != nil { return nil, err }
	return db, nil
}

func returnSQL(dsn string) (*sql.DB, error) {
	return sql.Open("pgx", dsn)
}

func openDB(connector driver.Connector) *sql.DB {
	return sql.OpenDB(connector)
}

func stdlibDB(config pgx.ConnConfig) *sql.DB {
	db := stdlib.OpenDB(config)
	return db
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

type server struct{ db *sql.DB }

func (s *server) cappedField(dsn string) error {
	var err error
	s.db, err = sql.Open("pgx", dsn)
	if err != nil { return err }
	s.db.SetMaxOpenConns(10)
	return nil
}

func (s *server) uncappedField(other *server, dsn string) error {
	var err error
	s.db, err = sql.Open("pgx", "fields")
	if err != nil { return err }
	other.db.SetMaxOpenConns(10)
	return nil
}

func declared(ctx context.Context, dsn string) (*sql.DB, error) {
	var db, err = sql.Open("pgx", dsn)
	if err != nil { return nil, err }
	db.SetMaxOpenConns(4)
	_, _ = pgx.Connect(ctx, dsn)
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
				"database-pool-cap-unset": rules.SeverityWarn,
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
		"database-pool-cap-unset",
		"pool-cap-unset",
		[]string{
			`sqlx.Open("pgx", dsn)`,
			`sqlx.MustOpen("pgx", dsn)`,
			`sqlx.ConnectContext(ctx, "pgx", dsn)`,
			`poolv4.Connect(ctx, dsn)`,
			`stdlibv4.OpenDB(config)`,
			`sql.Open("pgx", dsn)`,
			`sql.Open("pgx", dsn)`,
			`sql.OpenDB(connector)`,
			`stdlib.OpenDB(config)`,
			`pgxpool.New(ctx, dsn)`,
			`pgxpool.NewWithConfig(ctx, config)`,
			`sql.Open("pgx", "fields")`,
		},
	)
}
