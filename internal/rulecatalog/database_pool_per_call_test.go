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
	"fmt"
	"net/http"
	"sync"
	"sync/atomic"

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

func connect(ctx context.Context, dsn string) (*sql.DB, error) {
	for attempt := 0; attempt < 5; attempt++ {
		db, err := sql.Open("pgx", "retried")
		if err != nil { return nil, err }
		if err := db.PingContext(ctx); err != nil { _ = db.Close(); continue }
		return db, nil
	}
	return nil, nil
}

func keepFirst(ctx context.Context) *sql.DB {
	var db *sql.DB
	for attempt := 0; attempt < 5; attempt++ {
		opened, _ := sql.Open("pgx", "kept")
		if err := opened.PingContext(ctx); err != nil { _ = opened.Close(); continue }
		db = opened
		break
	}
	return db
}

type picker struct{}

func (picker) Next() string { return "" }

func varying(ctx context.Context, ids []int, p picker, fixed []byte, dsns []string) {
	for range ids {
		next, _ := pgxpool.New(ctx, p.Next())
		next.Close()
		formatted, _ := pgxpool.New(ctx, fmt.Sprint("dsn"))
		formatted.Close()
		converted, _ := pgxpool.New(ctx, string(fixed))
		converted.Close()
		last, _ := pgxpool.New(ctx, dsns[len(dsns) - 1])
		last.Close()
		background, _ := pgxpool.New(context.Background(), "background")
		background.Close()
		pair, other := sql.OpenDB(nil), 1
		_, _ = pair, other
		use(sql.OpenDB(nil))
	}
}

func use(*sql.DB) {}

var (
	once sync.Once
	global *pgxpool.Pool
	globalDB *sql.DB
)

type server struct{ pool *pgxpool.Pool }

func (s *server) lazy(w http.ResponseWriter, r *http.Request) {
	once.Do(func() { global, _ = pgxpool.New(context.Background(), "once") })
	get := sync.OnceValue(func() *sql.DB { db, _ := sql.Open("pgx", "value"); return db })
	_ = get
	if s.pool == nil { s.pool, _ = pgxpool.New(r.Context(), "field") }
	if globalDB == nil { globalDB, _ = sql.Open("pgx", "global") }
	var group sync.WaitGroup
	group.Go(func() { _, _ = sql.Open("pgx", "group") })
	apply := func(f func()) { f() }
	apply(func() { _, _ = sql.Open("pgx", "applied") })
	pools := make([]*sql.DB, 1)
	pools[0], _ = sql.Open("pgx", "indexed")
	sql.OpenDB(nil)
	work := func() {
		for i := 0; i < 3; i++ { db, _ := sql.Open("pgx", "work"); db.Close() }
	}
	work()
	if s.pool == nil {
		local, err := pgxpool.New(r.Context(), "local")
		if err != nil { return }
		s.pool = local
	}
	typed := sync.OnceValue[*sql.DB](func() *sql.DB { db, _ := sql.Open("pgx", "typed"); return db })
	pair := sync.OnceValues[*sql.DB, error](func() (*sql.DB, error) { return sql.Open("pgx", "pair") })
	_, _ = typed, pair
	used, _ := pgxpool.New(r.Context(), "used")
	defer used.Close()
	_ = pingPool(r.Context(), used)
}

type registrar interface{ Register(*pgxpool.Pool) error }

type service struct {
	pool atomic.Pointer[pgxpool.Pool]
	current *pgxpool.Pool
	registry registrar
}

func pingPool(context.Context, *pgxpool.Pool) error { return nil }

func (s *service) setPool(p *pgxpool.Pool) { s.current = p }

func (s *service) serve(p *pgxpool.Pool) { s.current = p }

func (s *service) reconnect(ctx context.Context) error {
	for {
		stored, err := pgxpool.New(ctx, "stored")
		if err != nil { continue }
		if err := pingPool(ctx, stored); err != nil { stored.Close(); continue }
		s.pool.Store(stored)
		return nil
	}
}

func (s *service) reconnectSetter(ctx context.Context) {
	for {
		set, _ := pgxpool.New(ctx, "set")
		if err := pingPool(ctx, set); err != nil { set.Close(); continue }
		s.setPool(set)
		break
	}
}

func (s *service) reconnectRegistry(ctx context.Context) {
	for {
		registered, _ := pgxpool.New(ctx, "registered")
		if err := s.registry.Register(registered); err != nil { registered.Close(); continue }
		break
	}
}

type repo struct{ pool *pgxpool.Pool }

func newRepo(pool *pgxpool.Pool) *repo { return &repo{pool: pool} }

func (r *repo) ping(context.Context) error { return nil }

type repoService struct {
	repo *repo
	registry registrar
}

func (s *repoService) reconnectRepo(ctx context.Context) {
	for {
		pool, err := pgxpool.New(ctx, "repo")
		if err != nil { continue }
		created := newRepo(pool)
		if err := created.ping(ctx); err == nil { s.repo = created; break }
		pool.Close()
	}
}

func (s *repoService) reconnectRegistered(ctx context.Context) {
	for {
		pool, _ := pgxpool.New(ctx, "registered-break")
		if err := s.registry.Register(pool); err == nil { break }
		pool.Close()
	}
}

func (s *service) reconnectServe(ctx context.Context) {
	for {
		served, _ := pgxpool.New(ctx, "served")
		if err := pingPool(ctx, served); err != nil { served.Close(); continue }
		go s.serve(served)
		break
	}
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
			`pgxpool.New(ctx, "declared")`,
			`pgxpool.New(ctx, "dsn")`,
			`sql.Open("pgx", "discarded")`,
			`pgxpool.NewWithConfig(r.Context(), config)`,
			`pgxpool.New(ctx, string(fixed))`,
			`pgxpool.New(ctx, dsns[len(dsns) - 1])`,
			`pgxpool.New(context.Background(), "background")`,
			`sql.Open("pgx", "group")`,
			`sql.Open("pgx", "applied")`,
			`sql.Open("pgx", "indexed")`,
			`sql.OpenDB(nil)`,
			`sql.Open("pgx", "work")`,
			`pgxpool.New(r.Context(), "used")`,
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

func TestDatabasePoolPerCallFollowsEscapesAndConstructors(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"
	"database/sql"
	"net/http"
	"sync/atomic"

	pgxv4 "github.com/jackc/pgx/v4"
	stdlibv4 "github.com/jackc/pgx/v4/stdlib"
	"github.com/jmoiron/sqlx"
)

type Repo struct{ db *sql.DB }

func newRepo(db *sql.DB) *Repo { return &Repo{db: db} }

func NewRepo(dsn string) (*Repo, error) {
	db, err := sql.Open("pgx", dsn)
	if err != nil { return nil, err }
	if err := db.Ping(); err != nil { _ = db.Close(); return nil, err }
	return newRepo(db), nil
}

type registry struct{ pools []*sql.DB }

func (r *registry) add(dsn string) {
	db, _ := sql.Open("pgx", dsn)
	if db == nil { db.Close() }
	r.pools = append(r.pools, db)
}

func wrap(dsn string) (*sqlx.DB, error) {
	db, err := sql.Open("pgx", dsn)
	if err != nil { _ = db.Close(); return nil, err }
	return sqlx.NewDb(db, "pgx"), nil
}

var shared *sql.DB

func publish(dsn string) {
	db, _ := sql.Open("pgx", dsn)
	if db == nil { db.Close() }
	shared = db
}

func countWith(ctx context.Context, db *sql.DB) (int, error) { return 0, nil }

func checkPool(db *sql.DB) error { return nil }

func record(*sql.DB) {}

func openRepo(db *sql.DB) (*Repo, error) { return newRepo(db), nil }

func reopened(dsn string) (*Repo, error) {
	db, _ := sql.Open("pgx", dsn)
	if db == nil { db.Close() }
	return openRepo(db)
}

func borrow(ctx context.Context, dsn string) (int, error) {
	db, err := sql.Open("pgx", "borrowed")
	if err != nil { return 0, err }
	defer db.Close()
	record(db)
	if err := checkPool(db); err != nil { return 0, err }
	return countWith(ctx, db)
}

func wrapped(ctx context.Context, dsn string) (int, error) {
	db, err := sql.Open("pgx", "wrapped")
	if err != nil { return 0, err }
	defer func() { _ = db.Close() }()
	defer record(nil)
	return countWith(ctx, newRepo(db).db)
}

func borrowOnce(ctx context.Context) {
	db, _ := sql.Open("pgx", "once")
	_, _ = countWith(ctx, db)
	_ = checkPool(db)
	db.Close()
}

type auditor interface{ Audit(*sql.DB) }

func auditedThenClosed(a auditor) {
	db, _ := sql.Open("pgx", "audited")
	a.Audit(db)
	first, second := 1, 2
	_, _ = first, second
	func() {}()
	_ = db.Close()
}

func auditedEarlyReturn(a auditor, skip bool) {
	db, _ := sql.Open("pgx", "early")
	a.Audit(db)
	if skip { return }
	db.Close()
}

func pingPool(db *sql.DB) error { return db.Ping() }

func borrowChecked() error {
	db, _ := sql.Open("pgx", "checked")
	if err := pingPool(db); err != nil { _ = db.Close(); return err }
	return db.Close()
}

func keepFirst(ctx context.Context) *sql.DB {
	var kept *sql.DB
	for attempt := 0; attempt < 5; attempt++ {
		opened, _ := sql.Open("pgx", "kept")
		if err := opened.PingContext(ctx); err != nil { _ = opened.Close(); continue }
		kept = opened
		break
	}
	return kept
}

type registrar interface{ Register(*sql.DB) error }

type service struct {
	pool atomic.Pointer[sql.DB]
	current *sql.DB
	registry registrar
	raw *sql.DB
}

func (s *service) setPool(db *sql.DB) { s.current = db }

func (s *service) serve(db *sql.DB) { s.current = db }

func (s *service) storeAtomic(dsn string) error {
	db, err := sql.Open("pgx", dsn)
	if err != nil { return err }
	if err := db.Ping(); err != nil { _ = db.Close(); return err }
	s.pool.Store(db)
	return nil
}

func (s *service) storeSetter(dsn string) error {
	db, err := sql.Open("pgx", dsn)
	if err != nil { return err }
	if err := db.Ping(); err != nil { _ = db.Close(); return err }
	s.setPool(db)
	return nil
}

func (s *service) storeRegistry(dsn string) error {
	db, err := sql.Open("pgx", dsn)
	if err != nil { return err }
	if err := s.registry.Register(db); err != nil { _ = db.Close(); return err }
	return nil
}

func (s *service) startServe(dsn string) {
	db, _ := sql.Open("pgx", dsn)
	defer db.Close()
	go s.serve(db)
}

func (s *service) handle(w http.ResponseWriter, r *http.Request) {
	db := sqlx.NewDb(s.raw, "pgx")
	defer db.Close()
}

type store struct{ db *sql.DB }

type database interface{ Ping() error }

func newStore(db database) (*store, error) { return &store{}, db.Ping() }

func openStore(dsn string) (*store, func() error, error) {
	db, _ := sql.Open("pgx", dsn)
	created, err := newStore(db)
	if err != nil { _ = db.Close(); return nil, nil, err }
	return created, db.Close, nil
}

func constructors(ctx context.Context, dsn string, config pgxv4.ConnConfig) {
	must := sqlx.MustOpen("pgx", dsn)
	defer must.Close()
	contextual, _ := sqlx.ConnectContext(ctx, "pgx", dsn)
	defer contextual.Close()
	v4 := stdlibv4.OpenDB(config)
	defer v4.Close()
}
`
	root := poolUsageModule(t, map[string]string{"sample/sample.go": input})
	result := runPoolConstructorRule(t, root, "database-pool-per-call", "./sample/...")
	assertRuleRanges(
		t,
		input,
		result,
		"database-pool-per-call",
		"pool-per-call",
		[]string{
			`sql.Open("pgx", "borrowed")`,
			`sql.Open("pgx", "wrapped")`,
			`sql.Open("pgx", "once")`,
			`sql.Open("pgx", "audited")`,
			`sql.Open("pgx", "checked")`,
			`sqlx.MustOpen("pgx", dsn)`,
			`sqlx.ConnectContext(ctx, "pgx", dsn)`,
			`stdlibv4.OpenDB(config)`,
		},
	)
}

func TestDatabasePoolRulesRejectIncompleteContexts(t *testing.T) {
	t.Parallel()

	for _, rule := range
		[]rules.Rule{
			rules.NewDatabasePoolPerRequestRule(),
			rules.NewDatabasePoolPerCallRule(),
		} {
		findings, err := rule.(rules.ControlFlowRule).RunControlFlow(nil)
		if err == nil || findings != nil {
			t.Fatalf(
				"%s RunControlFlow(nil) = %#v, %v",
				rule.Metadata().ID,
				findings,
				err,
			)
		}
	}
}

func TestDatabasePoolPerRequestSkipsWrappedPools(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"database/sql"
	"net/http"

	"github.com/jmoiron/sqlx"
)

type server struct{ raw *sql.DB }

func (s *server) handle(w http.ResponseWriter, r *http.Request) {
	db := sqlx.NewDb(s.raw, "pgx")
	_ = db
	nested := sqlx.NewDb(sql.OpenDB(nil), "pgx")
	_ = nested
}
`
	root := poolUsageModule(t, map[string]string{"sample/sample.go": input})
	result := runPoolConstructorRule(t, root, "database-pool-per-request", "./sample/...")
	assertRuleRanges(
		t,
		input,
		result,
		"database-pool-per-request",
		"pool-per-request",
		[]string{`sql.OpenDB(nil)`},
	)
}
