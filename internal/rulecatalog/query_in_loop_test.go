package rulecatalog_test

import (
	"context"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

// queryInLoopModule writes a module with stub pgx v5 packages so fixtures
// can call pgx without a network dependency.
func queryInLoopModule(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/queryloop\n\ngo 1.25.0\n\nrequire github.com/jackc/pgx/v5 v5.0.0\n\nreplace github.com/jackc/pgx/v5 => ./pgx\n",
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

func (*Conn) QueryRow(context.Context, string, ...any) Row { return nil }

func (*Conn) Exec(context.Context, string, ...any) (int64, error) { return 0, nil }

type Batch struct{}

func (*Batch) Queue(string, ...any) {}

type Tx interface {
	Query(context.Context, string, ...any) (Rows, error)
	QueryRow(context.Context, string, ...any) Row
	Exec(context.Context, string, ...any) (int64, error)
	Commit(context.Context) error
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

type Pool struct{}

func (*Pool) Query(context.Context, string, ...any) (pgx.Rows, error) { return nil, nil }

func (*Pool) QueryRow(context.Context, string, ...any) pgx.Row { return nil }

func (*Pool) Exec(context.Context, string, ...any) (int64, error) { return 0, nil }

func (*Pool) SendBatch(context.Context, *pgx.Batch) error { return nil }

type Conn struct{}

func (*Conn) Exec(context.Context, string, ...any) (int64, error) { return 0, nil }

type Tx struct{}

func (*Tx) QueryRow(context.Context, string, ...any) pgx.Row { return nil }
`,
	)
	for name, content := range files {
		writeFixture(t, filepath.Join(root, name), content)
	}
	return root
}

func runQueryInLoop(t *testing.T, root string, severity rules.Severity) analysis.PackageResult {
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
			Overrides: map[string]rules.Severity{"query-in-loop": severity},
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
	return result
}

func TestQueryInLoopReportsPerIterationQueries(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"
	"database/sql"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func names(ctx context.Context, db *sql.DB, ids []int) {
	for _, id := range ids {
		_ = db.QueryRowContext(ctx, "SELECT name FROM users WHERE id = $1", id)
	}
}

func writes(ctx context.Context, tx *sql.Tx, stmt *sql.Stmt, conn *sql.Conn, count int) {
	for i := 0; i < count; i++ {
		_, _ = tx.ExecContext(ctx, "INSERT INTO t VALUES ($1)", i)
		_, _ = stmt.Exec(i)
		rows, _ := conn.QueryContext(ctx, "SELECT 1")
		_ = rows
	}
}

func rowsLoop(ctx context.Context, db *sql.DB, rows *sql.Rows) {
	for rows.Next() {
		_, _ = db.Exec("UPDATE t SET seen = true")
		_ = db.QueryRow("SELECT 1")
		_, _ = db.Query("SELECT 2")
	}
}

func pgxCalls(ctx context.Context, conn *pgx.Conn, tx pgx.Tx, pool *pgxpool.Pool, keys map[string]int) {
	for key := range keys {
		_, _ = conn.Exec(ctx, "DELETE FROM t WHERE k = $1", key)
		_ = tx.QueryRow(ctx, "SELECT 1")
		_, _ = pool.Query(ctx, "SELECT 2")
	}
}

func nestedUnbounded(ctx context.Context, db *sql.DB, groups [][]int) {
	for _, group := range groups {
		for _, id := range group {
			_, _ = db.ExecContext(ctx, "DELETE FROM t WHERE id = $1", id)
		}
	}
}

func boundedInsideUnbounded(ctx context.Context, db *sql.DB, ids []int) {
	for _, id := range ids {
		for _, table := range []string{"a", "b"} {
			_, _ = db.ExecContext(ctx, "DELETE FROM "+table+" WHERE id = $1", id)
		}
	}
}

type repository struct{ *sql.DB }

func shapes(ctx context.Context, repo repository, conn *pgxpool.Conn, tx *pgxpool.Tx, ids []int, queue []int, count int, each func(func(int) bool)) {
	for len(queue) > 0 {
		queue = queue[1:]
		_, _ = repo.ExecContext(ctx, "DELETE FROM q")
	}
	for i := len(ids) - 1; i >= 0; i-- {
		_, _ = conn.Exec(ctx, "DELETE FROM r WHERE id = $1", ids[i])
	}
	for i := range count {
		_ = tx.QueryRow(ctx, "SELECT $1", i)
	}
	for id := range each {
		func() {
			_, _ = repo.ExecContext(ctx, "SELECT $1", id)
		}()
	}
	for i := 0; i < 3; i++ {
		for _, id := range ids {
			_, _ = repo.ExecContext(ctx, "SELECT $2", i, id)
		}
	}
	for i := 0; i < 1000; i++ {
		_, _ = repo.ExecContext(ctx, "SELECT $3", i)
	}
	for ctx.Err() == nil {
		_, _ = repo.ExecContext(ctx, "SELECT 4")
	}
}

func inClosure(ctx context.Context, db *sql.DB, ids []int) func() {
	return func() {
		for _, id := range ids {
			_, _ = db.ExecContext(ctx, "SELECT $5", id)
		}
	}
}
`
	root := queryInLoopModule(t, map[string]string{"sample/sample.go": input})
	result := runQueryInLoop(t, root, rules.SeverityWarn)
	if len(result.LoadDiagnostics) != 0 || len(result.Files) != 1 {
		t.Fatalf("query-in-loop load = %#v", result)
	}
	want := []string{
		"QueryRowContext(ctx, \"SELECT name FROM users WHERE id = $1\", id)",
		"ExecContext(ctx, \"INSERT INTO t VALUES ($1)\", i)",
		"Exec(i)",
		"QueryContext(ctx, \"SELECT 1\")",
		"Exec(\"UPDATE t SET seen = true\")",
		"QueryRow(\"SELECT 1\")",
		"Query(\"SELECT 2\")",
		"Exec(ctx, \"DELETE FROM t WHERE k = $1\", key)",
		"QueryRow(ctx, \"SELECT 1\")",
		"Query(ctx, \"SELECT 2\")",
		"ExecContext(ctx, \"DELETE FROM t WHERE id = $1\", id)",
		"ExecContext(ctx, \"DELETE FROM \"+table+\" WHERE id = $1\", id)",
		"ExecContext(ctx, \"DELETE FROM q\")",
		"Exec(ctx, \"DELETE FROM r WHERE id = $1\", ids[i])",
		"QueryRow(ctx, \"SELECT $1\", i)",
		"ExecContext(ctx, \"SELECT $1\", id)",
		"ExecContext(ctx, \"SELECT $2\", i, id)",
		"ExecContext(ctx, \"SELECT $3\", i)",
		"ExecContext(ctx, \"SELECT 4\")",
		"ExecContext(ctx, \"SELECT $5\", id)",
	}
	wantMethods := []string{
		"sql.DB.QueryRowContext",
		"sql.Tx.ExecContext",
		"sql.Stmt.Exec",
		"sql.Conn.QueryContext",
		"sql.DB.Exec",
		"sql.DB.QueryRow",
		"sql.DB.Query",
		"pgx.Conn.Exec",
		"pgx.Tx.QueryRow",
		"pgxpool.Pool.Query",
		"sql.DB.ExecContext",
		"sql.DB.ExecContext",
		"sql.DB.ExecContext",
		"pgxpool.Conn.Exec",
		"pgxpool.Tx.QueryRow",
		"sql.DB.ExecContext",
		"sql.DB.ExecContext",
		"sql.DB.ExecContext",
		"sql.DB.ExecContext",
		"sql.DB.ExecContext",
	}
	diagnostics := result.Files[0].Diagnostics
	if len(diagnostics) != len(want) {
		t.Fatalf("query-in-loop result = %#v", result)
	}
	searchFrom := 0
	for index, diagnostic := range diagnostics {
		relative := strings.Index(input[searchFrom:], want[index])
		if relative < 0 {
			t.Fatalf("missing diagnostic text %q", want[index])
		}
		start := searchFrom + relative
		if diagnostic.RuleID != "query-in-loop" ||
			diagnostic.MessageKey != "query-in-loop" ||
			diagnostic.Range.Start != start ||
			diagnostic.Range.End != start + len(want[index]) ||
			diagnostic.Message !=
				wantMethods[index] +
					" runs a database round trip on every loop iteration" ||
			diagnostic.Help !=
				"load or write the whole set in one query, for example with = ANY($1), a multi-row statement, COPY, or pgx.Batch" ||
			len(diagnostic.Fixes) != 0 {
			t.Fatalf("query-in-loop diagnostic[%d] = %#v", index, diagnostic)
		}
		searchFrom = start + len(want[index])
	}
}

func TestQueryInLoopIgnoresBoundedAndOtherShapes(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"
	"database/sql"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var migrations = []string{"CREATE TABLE a (id int)", "CREATE TABLE b (id int)"}

const attempts = 3

type fake struct{}

func (fake) Exec(string) error { return nil }

func once(ctx context.Context, db *sql.DB, ids []int) {
	_, _ = db.QueryContext(ctx, "SELECT name FROM users WHERE id = ANY($1)", ids)
}

func bounded(ctx context.Context, db *sql.DB, tables [2]string, pointer *[2]string) {
	for _, statement := range []string{"SET a = 1", "SET b = 2"} {
		_, _ = db.ExecContext(ctx, statement)
	}
	for _, statement := range migrations {
		_, _ = db.ExecContext(ctx, statement)
	}
	for _, table := range tables {
		_, _ = db.ExecContext(ctx, "TRUNCATE "+table)
	}
	for _, table := range pointer {
		_, _ = db.ExecContext(ctx, "TRUNCATE "+table)
	}
	for attempt := range attempts {
		_, _ = db.ExecContext(ctx, "SELECT $1", attempt)
	}
	for i := 0; i < 3; i++ {
		_, _ = db.ExecContext(ctx, "SELECT $1", i)
	}
	for i := attempts; i > 0; i-- {
		_, _ = db.ExecContext(ctx, "SELECT $1", i)
	}
}

func polling(ctx context.Context, db *sql.DB) {
	for {
		_, _ = db.ExecContext(ctx, "DELETE FROM jobs WHERE done")
		time.Sleep(time.Second)
	}
}

func closures(ctx context.Context, db *sql.DB, ids []int) []func() {
	var later []func()
	for _, id := range ids {
		later = append(later, func() { _, _ = db.ExecContext(ctx, "SELECT $1", id) })
		go func() { _, _ = db.ExecContext(ctx, "SELECT $1", id) }()
		defer func() { _, _ = db.ExecContext(ctx, "SELECT $1", id) }()
	}
	return later
}

type job struct{ id int }

func workers(ctx context.Context, db *sql.DB, jobs <-chan job, ticker *time.Ticker) {
	for item := range jobs {
		_, _ = db.ExecContext(ctx, "UPDATE jobs SET done = true WHERE id = $1", item.id)
	}
	for range ticker.C {
		_, _ = db.ExecContext(ctx, "DELETE FROM sessions WHERE expires < now()")
	}
}

func batched(ctx context.Context, pool *pgxpool.Pool, tx pgx.Tx, ids []int) {
	batch := &pgx.Batch{}
	for _, id := range ids {
		batch.Queue("SELECT $1", id)
	}
	_ = pool.SendBatch(ctx, batch)
	for range ids {
		_ = tx.Commit(ctx)
	}
}

func other(f fake, rows *sql.Rows, ids []int) {
	for _, id := range ids {
		_ = f.Exec("SELECT 1")
		_ = rows.Scan(&id)
	}
}
`
	root := queryInLoopModule(t, map[string]string{"sample/sample.go": input})
	result := runQueryInLoop(t, root, rules.SeverityWarn)
	if len(result.LoadDiagnostics) != 0 ||
		len(result.Files) != 1 ||
		len(result.Files[0].Diagnostics) != 0 {
		t.Fatalf("query-in-loop negative result = %#v", result)
	}
}

func TestQueryInLoopHonorsSuppressionsGeneratedFilesAndTypeErrors(t *testing.T) {
	t.Parallel()

	root := queryInLoopModule(
		t,
		map[string]string{
			"sample/suppressed.go": `package sample

import "database/sql"

func suppressed(db *sql.DB, ids []int) {
	for _, id := range ids {
		//glippy:ignore query-in-loop -- at most five ids by API contract
		_, _ = db.Exec("DELETE FROM t WHERE id = $1", id)
	}
}
`,
			"sample/generated.go": `// Code generated by fixture. DO NOT EDIT.
package sample

import "database/sql"

func generated(db *sql.DB, ids []int) {
	for _, id := range ids {
		_, _ = db.Exec("DELETE FROM t WHERE id = $1", id)
	}
}
`,
			"sample/invalid/invalid.go": `package invalid

import "database/sql"

func invalid(db *sql.DB, ids []int) {
	var broken string = 1
	_ = broken
	for _, id := range ids {
		_, _ = db.Exec("DELETE FROM t WHERE id = $1", id)
	}
}
`,
		},
	)
	result := runQueryInLoop(t, root, rules.SeverityError)
	if len(result.Files) != 3 || len(result.LoadDiagnostics) == 0 {
		t.Fatalf("query-in-loop policy result = %#v", result)
	}
	for _, file := range result.Files {
		switch filepath.Base(file.Path) {
		case "suppressed.go":
			if len(file.Diagnostics) != 0 ||
				len(file.Suppressed) != 1 ||
				file.Suppressed[0].Diagnostic.RuleID != "query-in-loop" ||
				file.Suppressed[0].Diagnostic.Severity != rules.SeverityError {
				t.Fatalf("suppressed query-in-loop result = %#v", file)
			}
		case "generated.go", "invalid.go":
			if len(file.Diagnostics) != 0 || len(file.Suppressed) != 0 {
				t.Fatalf("excluded query-in-loop result = %#v", file)
			}
		default:
			t.Fatalf("unexpected policy file %q", file.Path)
		}
	}
}

func TestQueryInLoopMetadata(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	older, err := registry.ResolveOptions(
		rules.ResolveOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{"query-in-loop": rules.SeverityWarn},
			SourceGoVersion: "go1.24",
		},
	)
	if err != nil || len(older) != 0 {
		t.Fatalf("go1.24 query-in-loop selection = %#v, %v", older, err)
	}
	metadata, found := registry.Metadata("query-in-loop")
	if !found ||
		metadata.DefaultSeverity != rules.SeverityWarn ||
		!reflect.DeepEqual(metadata.Presets, []rules.Preset{rules.PresetNursery}) ||
		metadata.MinimumGoVersion != "1.25" ||
		metadata.Requirement != rules.RequireTypes ||
		!reflect.DeepEqual(
			metadata.NodeInterests,
			[]rules.NodeKind{rules.NodeForStmt, rules.NodeRangeStmt},
		) ||
		!reflect.DeepEqual(
			metadata.Categories,
			[]rules.Category{rules.CategoryPerformance},
		) ||
		metadata.RunOnGenerated ||
		metadata.RunDespiteTypeErrors ||
		len(metadata.Fixes) != 0 {
		t.Fatalf("query-in-loop metadata = %#v, found = %v", metadata, found)
	}
}

func TestQueryInLoopRejectsMissingTypeInformation(t *testing.T) {
	t.Parallel()

	rule := rules.NewQueryInLoopRule().(rules.TypesRule)
	if findings, err := rule.RunTypes(nil, nil); err == nil || findings != nil {
		t.Fatalf("RunTypes(nil, nil) = %#v, %v", findings, err)
	}
}

func BenchmarkQueryInLoopPackageAnalysis(b *testing.B) {
	benchmarkPedanticExpressionRule(
		b,
		"query-in-loop",
		"package sample\nimport \"database/sql\"\nfunc run(db *sql.DB, ids []int) {\n\tfor _, id := range ids {\n\t\t_, _ = db.Exec(\"DELETE FROM t WHERE id = $1\", id)\n\t}\n}\n",
	)
}
