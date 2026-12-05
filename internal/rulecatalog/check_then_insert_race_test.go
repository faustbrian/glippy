package rulecatalog_test

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

func runCheckThenInsertRace(t *testing.T, input string) analysis.PackageResult {
	t.Helper()
	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/race\n\ngo 1.25.0\n\nrequire github.com/jackc/pgx/v5 v5.0.0\n\nreplace github.com/jackc/pgx/v5 => ./pgx\n",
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

import (
	"context"
	"errors"
)

var ErrNoRows = errors.New("no rows in result set")

type TxIsoLevel string

const Serializable TxIsoLevel = "serializable"

type TxOptions struct{ IsoLevel TxIsoLevel }

type Row interface{ Scan(...any) error }

type Tx interface {
	QueryRow(context.Context, string, ...any) Row
	Exec(context.Context, string, ...any) (int64, error)
}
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
			Overrides: map[string]rules.Severity{
				"check-then-insert-race": rules.SeverityWarn,
			},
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

func TestCheckThenInsertRaceReportsConditionalInserts(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"
	"database/sql"
	"errors"

	"github.com/jackc/pgx/v5"
)

const (
	findBooking = "SELECT id FROM bookings WHERE key = $1"
	insertBooking = "INSERT INTO bookings (key) VALUES ($1)"
)

func book(ctx context.Context, tx pgx.Tx, key string) error {
	var id int
	err := tx.QueryRow(ctx, findBooking, key).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		_, err = tx.Exec(ctx, insertBooking, key)
	}
	return err
}

func charge(ctx context.Context, db *sql.DB, key string) error {
	var id int
	err := db.QueryRowContext(ctx, "select id from public.charges where key = $1 -- lookup", key).Scan(&id)
	if err == sql.ErrNoRows {
		_, err = db.ExecContext(ctx, "INSERT INTO charges (key) VALUES ($1) RETURNING 'on conflict'", key)
		return err
	}
	return err
}

func upsert(ctx context.Context, tx pgx.Tx, key string) error {
	var id int
	err := tx.QueryRow(ctx, findBooking, key).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		_, err = tx.Exec(ctx, "INSERT INTO bookings (key) VALUES ($1) ON CONFLICT (key) DO NOTHING", key)
	}
	return err
}

func otherTable(ctx context.Context, tx pgx.Tx, key string) error {
	var id int
	err := tx.QueryRow(ctx, findBooking, key).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		_, err = tx.Exec(ctx, "INSERT INTO audit (key) VALUES ($1)", key)
	}
	return err
}

func locked(ctx context.Context, tx pgx.Tx, key string) error {
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtext($1))", key); err != nil {
		return err
	}
	var id int
	err := tx.QueryRow(ctx, findBooking, key).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		_, err = tx.Exec(ctx, insertBooking, key)
	}
	return err
}

func serializable(ctx context.Context, tx pgx.Tx, key string) error {
	_ = pgx.TxOptions{IsoLevel: pgx.Serializable}
	var id int
	err := tx.QueryRow(ctx, findBooking, key).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		_, err = tx.Exec(ctx, insertBooking, key)
	}
	return err
}

func unconditional(ctx context.Context, tx pgx.Tx, key string) error {
	var id int
	_ = tx.QueryRow(ctx, findBooking, key).Scan(&id)
	_, err := tx.Exec(ctx, insertBooking, key)
	return err
}

func insertFirst(ctx context.Context, tx pgx.Tx, key string, err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		_, err = tx.Exec(ctx, insertBooking, key)
	}
	var id int
	return tx.QueryRow(ctx, findBooking, key).Scan(&id)
}

func dynamic(ctx context.Context, tx pgx.Tx, query, key string) error {
	var id int
	err := tx.QueryRow(ctx, query, key).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		_, err = tx.Exec(ctx, query, key)
	}
	return err
}

func deferredInsert(ctx context.Context, tx pgx.Tx, key string) error {
	var id int
	err := tx.QueryRow(ctx, findBooking, key).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		run(func() { _, _ = tx.Exec(ctx, insertBooking, key) })
	}
	return err
}

func run(f func()) { f() }

func scannedShapes(ctx context.Context, tx pgx.Tx, key string) error {
	var id int
	err := tx.QueryRow(ctx, "SELECT id FROM app.bookings b WHERE key = $1", key).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		_, err = tx.Exec(ctx, "WITH k AS (SELECT $1::text AS key) INSERT INTO bookings (key) SELECT key FROM k", key)
		_, err = tx.Exec(ctx, "INSERT INTO bookings (key) VALUES ($1) -- ON CONFLICT DO NOTHING", key)
		_, err = tx.Exec(ctx, "INSERT INTO \"Bookings\" (key) VALUES ($1)", key)
	}
	return err
}

func inverted(ctx context.Context, tx pgx.Tx, key string) error {
	var id int
	err := tx.QueryRow(ctx, findBooking, key).Scan(&id)
	if err == nil {
		return nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	if errors.Is(err, pgx.ErrNoRows) {
		_, err = tx.Exec(ctx, "INSERT INTO bookings (key) VALUES ($2)", key)
	}
	return err
}

func foundOnly(ctx context.Context, db *sql.DB, key string) error {
	var id int
	err := db.QueryRowContext(ctx, findBooking, key).Scan(&id)
	if err == sql.ErrNoRows {
		return nil
	}
	if errors.Is(err, sql.ErrNoRows) {}
	_, err = db.ExecContext(ctx, insertBooking, key)
	return err
}

func viaHelper(ctx context.Context, tx pgx.Tx, key string) error {
	var id int
	err := tx.QueryRow(ctx, findBooking, key).Scan(&id)
	if !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	return insertWith(ctx, tx, key)
}

func insertWith(ctx context.Context, tx pgx.Tx, key string) error {
	_, err := tx.Exec(ctx, insertBooking, key)
	return err
}

func oddText(ctx context.Context, tx pgx.Tx, key string) error {
	var id int
	_ = tx.QueryRow(ctx, "SELECT id FROM \"orders\" /* hint */ WHERE note = 'it''s'", key).Scan(&id)
	_ = tx.QueryRow(ctx, "WITH recent AS (SELECT 1) SELECT 1").Scan(&id)
	_ = tx.QueryRow(ctx, "SELECT 1").Scan(&id)
	_ = tx.QueryRow(ctx, "SELECT id FROM (SELECT 1) s").Scan(&id)
	_, _ = tx.Exec(ctx, "", key)
	err := tx.QueryRow(ctx, "SELECT id FROM accounting.ledger WHERE x = 'unterminated", key).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		_, err = tx.Exec(ctx, "UPDATE orders SET key = $1", key)
		_, err = tx.Exec(ctx, "INSERT INTO orders (key) VALUES ($1) /* unterminated", key)
		_, err = tx.Exec(ctx, "INSERT INTO billing.ledger (key) VALUES ($1)", key)
		_, err = tx.Exec(ctx, "INSERT INTO \"unterminated", key)
	}
	return err
}
`
	result := runCheckThenInsertRace(t, input)
	assertRuleRanges(
		t,
		input,
		result,
		"check-then-insert-race",
		"check-then-insert-race",
		[]string{
			"tx.Exec(ctx, insertBooking, key)",
			`db.ExecContext(ctx, "INSERT INTO charges (key) VALUES ($1) RETURNING 'on conflict'", key)`,
			`tx.Exec(ctx, "WITH k AS (SELECT $1::text AS key) INSERT INTO bookings (key) SELECT key FROM k", key)`,
			`tx.Exec(ctx, "INSERT INTO bookings (key) VALUES ($1) -- ON CONFLICT DO NOTHING", key)`,
			`tx.Exec(ctx, "INSERT INTO bookings (key) VALUES ($2)", key)`,
			`tx.Exec(ctx, "INSERT INTO orders (key) VALUES ($1) /* unterminated", key)`,
		},
	)
}
