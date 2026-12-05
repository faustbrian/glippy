package rulecatalog_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

func poolConstructorModule(t *testing.T, files map[string]string) string {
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

type Conn struct{}

func (*Conn) Close(context.Context) error { return nil }

func Connect(context.Context, string) (*Conn, error) { return nil, nil }
`,
	)
	writeFixture(
		t,
		filepath.Join(root, "pgx", "pgxpool", "pool.go"),
		`package pgxpool

import "context"

type Config struct{ MaxConns int32 }

type Pool struct{}

func (*Pool) Close() {}

func New(context.Context, string) (*Pool, error) { return nil, nil }
func NewWithConfig(context.Context, *Config) (*Pool, error) { return nil, nil }
`,
	)
	for name, content := range files {
		writeFixture(t, filepath.Join(root, name), content)
	}
	return root
}

func runPoolConstructorRule(
	t *testing.T,
	root, ruleID string,
	patterns ...string,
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
			Patterns: patterns,
			Tests: true,
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.LoadDiagnostics) != 0 {
		t.Fatalf("%s fixture did not load: %#v", ruleID, result.LoadDiagnostics)
	}
	return result
}

func TestDatabasePoolPerRequestReportsLoopsAndHandlers(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"
	"database/sql"
	"net/http"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func handle(w http.ResponseWriter, r *http.Request) {
	pool, err := pgxpool.New(r.Context(), "dsn")
	if err != nil { return }
	defer pool.Close()
	go func() { _, _ = sql.Open("pgx", "nested") }()
	inner := func(w http.ResponseWriter, r *http.Request) { _, _ = pgxpool.New(r.Context(), "inner") }
	_ = inner
}

type poolHolder struct{ pool *pgxpool.Pool }

func samePerIteration(ctx context.Context, ids []int, h *poolHolder) {
	for range ids {
		pgxpool.New(ctx, "statement")
		var declared, _ = pgxpool.New(ctx, "declared")
		declared.Close()
		h.pool, _ = pgxpool.New(ctx, "field")
	}
	for range ids {
		pool, err := pgxpool.New(ctx, "dsn")
		if err != nil { return }
		pool.Close()
	}
	for i := 0; i < len(ids); i++ {
		_, _ = sql.Open("pgx", "discarded")
	}
}

var routes = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
	config := &pgxpool.Config{}
	pool, _ := pgxpool.NewWithConfig(r.Context(), config)
	pool.Close()
})

func perTenant(ctx context.Context, tenants []string) {
	for _, tenant := range tenants {
		pool, err := pgxpool.New(ctx, tenant)
		if err != nil { return }
		pool.Close()
	}
}

func retry(ctx context.Context) (*sql.DB, error) {
	var db *sql.DB
	for attempt := 0; attempt < 3; attempt++ {
		opened, err := sql.Open("pgx", "dsn")
		if err == nil { db = opened; break }
	}
	return db, nil
}

func dsnAssigned(ctx context.Context, ids []int) {
	dsn := "a"
	for range ids {
		dsn = dsn + "b"
		pool, _ := pgxpool.New(ctx, dsn)
		pool.Close()
	}
}

func kept(ctx context.Context, ids []int) []*pgxpool.Pool {
	var pools []*pgxpool.Pool
	var last *pgxpool.Pool
	for range ids {
		pool, _ := pgxpool.New(ctx, "dsn")
		pools = append(pools, pool)
		last, _ = pgxpool.New(ctx, "dsn")
		last.Close()
	}
	return pools
}

func listeners(ctx context.Context, w http.ResponseWriter, r *http.Request) {
	conn, _ := pgx.Connect(r.Context(), "dsn")
	_ = conn.Close(ctx)
}

func startup(ctx context.Context) (*pgxpool.Pool, error) {
	return pgxpool.New(ctx, "dsn")
}

func header(ctx context.Context) {
	for pool, _ := pgxpool.New(ctx, "dsn"); pool != nil; pool = nil {
	}
}

func writerOnly(w http.ResponseWriter) {
	_, _ = pgxpool.New(context.Background(), "dsn")
}
`
	root := poolConstructorModule(t, map[string]string{"sample/sample.go": input})
	result := runPoolConstructorRule(t, root, "database-pool-per-request", "./sample/...")
	assertRuleRanges(
		t,
		input,
		result,
		"database-pool-per-request",
		"pool-per-request",
		[]string{
			`pgxpool.New(r.Context(), "dsn")`,
			`sql.Open("pgx", "nested")`,
			`pgxpool.New(r.Context(), "inner")`,
			`pgxpool.New(ctx, "statement")`,
			`pgxpool.New(ctx, "dsn")`,
			`sql.Open("pgx", "discarded")`,
			`pgxpool.NewWithConfig(r.Context(), config)`,
		},
	)
}

func TestDatabasePoolPerCallReportsOpenAndCloseInOneFunction(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"
	"database/sql"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func count(ctx context.Context, dsn string) error {
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil { return err }
	defer pool.Close()
	return nil
}

func lookup(ctx context.Context, dsn string) error {
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil { return err }
	return conn.Close(ctx)
}

func legacy(dsn string) error {
	db, err := sql.Open("pgx", dsn)
	if err != nil { return err }
	return db.Close()
}

func open(ctx context.Context, dsn string) (*pgxpool.Pool, error) {
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil { return nil, err }
	return pool, nil
}

func openWithPing(dsn string) (*sql.DB, error) {
	db, err := sql.Open("pgx", dsn)
	if err != nil { return nil, err }
	if err := db.Ping(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}

func provide(dsn string) (*sql.DB, func(), error) {
	db, err := sql.Open("pgx", dsn)
	if err != nil { return nil, nil, err }
	cleanup := func() { _ = db.Close() }
	return db, cleanup, nil
}

func named(dsn string) (db *sql.DB, err error) {
	db, err = sql.Open("pgx", dsn)
	if err != nil { _ = db.Close() }
	return
}

type holder struct{ db *sql.DB; cleanup func() }

func stored(dsn string, h *holder, pools chan *sql.DB, all map[string]*sql.DB) {
	first, _ := sql.Open("pgx", dsn)
	h.db = first
	first.Close()
	second, _ := sql.Open("pgx", dsn)
	pools <- second
	second.Close()
	third, _ := sql.Open("pgx", dsn)
	all["x"] = third
	third.Close()
	fourth, _ := sql.Open("pgx", dsn)
	_ = holder{db: fourth}
	fourth.Close()
	fifth, _ := sql.Open("pgx", dsn)
	h.cleanup = func() { fifth.Close() }
	sixth, _ := sql.Open("pgx", "sixth")
	local := func() { sixth.Close() }
	local()
}

func closer(dsn string) func() {
	seventh, _ := sql.Open("pgx", dsn)
	_ = seventh.Ping()
	return func() { seventh.Close() }
}

var DB *sql.DB

func Setup(dsn string) {
	DB, _ = sql.Open("pgx", dsn)
	DB.Close()
}

func init() {
	pool, _ := pgxpool.New(context.Background(), "dsn")
	pool.Close()
}

var cleanup = func(ctx context.Context) {
	pool, _ := pgxpool.New(ctx, "dsn")
	pool.Close()
}

func withCallback(ctx context.Context) {
	run(func() { callbackPool, _ := pgxpool.New(ctx, "callback"); callbackPool.Close() })
}

func run(f func()) { f() }
`
	root := poolConstructorModule(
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
	pool, _ := pgxpool.New(context.Background(), "dsn")
	defer pool.Close()
}
`,
			"cmd/tool/main.go": `package main

import (
	"context"

	"github.com/jackc/pgx/v5/pgxpool"
)

func main() {
	pool, _ := pgxpool.New(context.Background(), "dsn")
	defer pool.Close()
}
`,
		},
	)
	result := runPoolConstructorRule(
		t,
		root,
		"database-pool-per-call",
		"./sample/...",
		"./cmd/...",
	)
	files := make([]analysis.Result, 0, 1)
	for _, file := range result.Files {
		if len(file.Diagnostics) != 0 {
			files = append(files, file)
		}
	}
	result.Files = files
	assertRuleRanges(
		t,
		input,
		result,
		"database-pool-per-call",
		"pool-per-call",
		[]string{
			`pgxpool.New(ctx, dsn)`,
			`pgx.Connect(ctx, dsn)`,
			`sql.Open("pgx", dsn)`,
			`sql.Open("pgx", "sixth")`,
			`pgxpool.New(ctx, "dsn")`,
			`pgxpool.New(ctx, "callback")`,
		},
	)
	if message := result.Files[0].Diagnostics[1].Message;
		!strings.Contains(message, "connection is opened") {
		t.Fatalf("pgx.Connect message = %q", message)
	}
}
