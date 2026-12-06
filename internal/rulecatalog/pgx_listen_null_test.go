package rulecatalog_test

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

func runPGXContractRule(t *testing.T, ruleID, input string) analysis.PackageResult {
	t.Helper()
	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/pgxcontract\n\ngo 1.25.0\n\nrequire github.com/jackc/pgx/v5 v5.0.0\n\nreplace github.com/jackc/pgx/v5 => ./pgx\n",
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

type Pool struct{}

func (*Pool) Exec(context.Context, string, ...any) (int64, error) { return 0, nil }
func (*Pool) Acquire(context.Context) (*Conn, error) { return nil, nil }

type Conn struct{}

func (*Conn) Exec(context.Context, string, ...any) (int64, error) { return 0, nil }
func (*Conn) Conn() *pgx.Conn { return nil }
func (*Conn) Release() {}
`,
	)
	writeFixture(
		t,
		filepath.Join(root, "pgx", "pgtype", "pgtype.go"),
		`package pgtype

import "time"

type Text struct {
	String string
	Valid bool
}

type Int8 struct {
	Int64 int64
	Valid bool
}

type Timestamptz struct {
	Time time.Time
	Valid bool
}

type Point struct{ X, Y float64 }
`,
	)
	writeFixture(t, filepath.Join(root, "sample", "sample.go"), input)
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

func TestPGXListenOnPoolReportsPooledListen(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"
	"database/sql"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const listenJobs = "LISTEN jobs"

type embedded struct{ *pgxpool.Pool }

func subscribe(ctx context.Context, pool *pgxpool.Pool, db *sql.DB, wrapped embedded, conn *pgx.Conn) error {
	_, _ = pool.Exec(ctx, listenJobs)
	_, _ = db.ExecContext(ctx, "  unlisten *")
	_, _ = wrapped.Exec(ctx, "-- subscribe\nLISTEN jobs")
	_, _ = conn.Exec(ctx, listenJobs)
	acquired, err := pool.Acquire(ctx)
	if err != nil { return err }
	defer acquired.Release()
	_, _ = acquired.Exec(ctx, listenJobs)
	_, _ = pool.Exec(ctx, "NOTIFY jobs")
	_, _ = pool.Exec(ctx, "SELECT 'LISTEN jobs' /* LISTEN */")
	_, _ = pool.Exec(ctx, "SET search_path = app; listen jobs")
	_, _ = db.Query("LISTEN jobs")
	_, _ = db.Prepare("LISTEN jobs")
	_, _ = pool.Exec(ctx, "")
	query := "LISTEN jobs"
	_, _ = pool.Exec(ctx, query)
	_ = db.Ping()
	return nil
}
`
	result := runPGXContractRule(t, "pgx-listen-on-pool", input)
	assertRuleRanges(
		t,
		input,
		result,
		"pgx-listen-on-pool",
		"listen-on-pool",
		[]string{
			"pool.Exec(ctx, listenJobs)",
			`db.ExecContext(ctx, "  unlisten *")`,
			`wrapped.Exec(ctx, "-- subscribe\nLISTEN jobs")`,
			`pool.Exec(ctx, "SET search_path = app; listen jobs")`,
			`db.Query("LISTEN jobs")`,
		},
	)
	for index, diagnostic := range result.Files[0].Diagnostics {
		want := "LISTEN through a pool subscribes a connection nothing reads from"
		if index == 1 {
			want = "UNLISTEN through a pool unsubscribes whichever idle connection runs it, not the listening one"
		}
		if diagnostic.Message != want {
			t.Fatalf("pgx-listen-on-pool diagnostic[%d] = %#v", index, diagnostic)
		}
	}
}

func TestPGTypeNullUncheckedReportsUncheckedReads(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"fmt"

	"github.com/jackc/pgx/v5/pgtype"
)

type row struct {
	Name pgtype.Text
	Count pgtype.Int8
	At pgtype.Timestamptz
	Where pgtype.Point
}

func unchecked(r row, scan func(...any) error) string {
	_ = r.Count.Int64 + 1
	_ = r.At.Time.Year()
	return r.Name.String
}

func checked(r row) string {
	if !r.Name.Valid {
		return ""
	}
	return r.Name.String
}

func checkedPointer(r *row) int64 {
	if r.Count.Valid {
		return r.Count.Int64
	}
	return 0
}

func lookup() (pgtype.Text, bool) { return pgtype.Text{}, false }

func built(name string) string {
	found, ok := lookup()
	_, _ = found.Valid, ok
	value := pgtype.Text{String: name, Valid: true}
	var other = &pgtype.Text{String: name, Valid: true}
	return value.String + other.String
}

func written(r *row, scan func(...any) error) {
	r.Name.String = "x"
	r.Count.Int64++
	_ = scan(&r.Name.String)
}

func validText(value pgtype.Text) bool { return value.Valid }

func validated(v row) string {
	if !validText(v.Name) {
		return ""
	}
	return v.Name.String
}

func notNullable(r row) float64 {
	return r.Where.X
}

func dynamic(rows []row) string {
	return rows[0].Name.String
}

func checkedAfter(late row) string {
	value := late.Name.String
	if late.Name.Valid {
		return value
	}
	return fmt.Sprint(late.Name.Valid)
}

func literal(captured row) func() string {
	return func() string { return captured.Name.String }
}
`
	result := runPGXContractRule(t, "pgtype-null-unchecked", input)
	assertRuleRanges(
		t,
		input,
		result,
		"pgtype-null-unchecked",
		"pgtype-null-unchecked",
		[]string{
			"r.Count.Int64",
			"r.At.Time",
			"r.Name.String",
			"late.Name.String",
			"captured.Name.String",
		},
	)
}
