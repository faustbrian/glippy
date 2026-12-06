package rulecatalog_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

func TestSQLValueInterpolationReportsValuePositions(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type request struct {
	Who, Wanted, Pattern, Limit, Region, Codes, ID string
	Value                                          []byte
}

func quoted(ctx context.Context, conn *pgx.Conn, r request) {
	_, _ = conn.Query(ctx, "SELECT id FROM orders WHERE customer = '"+r.Who+"'")
}

func compared(ctx context.Context, pool *pgxpool.Pool, r request) {
	_, _ = pool.Exec(ctx, "UPDATE orders SET done = true WHERE status = "+r.Wanted)
}

func formatted(db *sql.DB, r request) {
	_, _ = db.Query(fmt.Sprintf("SELECT id FROM users WHERE name LIKE '%s%%' LIMIT %v", r.Pattern, r.Limit))
}

func built(ctx context.Context, tx pgx.Tx, r request) {
	query := "SELECT id FROM points"
	query += " WHERE region <> " + r.Region
	query = query + " AND code IN (" + r.Codes + ")"
	_ = tx.QueryRow(ctx, query)
}

func prepared(ctx context.Context, conn *sql.Conn, r request) {
	_, _ = conn.PrepareContext(ctx, "INSERT INTO t (v) VALUES ("+string(r.Value)+")")
}

func batched(batch *pgx.Batch, r request) {
	batch.Queue("DELETE FROM t WHERE id=" + r.ID)
}

type querier interface {
	Exec(ctx context.Context, sql string, arguments ...any) (int64, error)
}

type store struct{ db querier }

func (s store) QueryRow(ctx context.Context, sql string, arguments ...any) error { return nil }

func wrapped(ctx context.Context, q querier, s store, r request) {
	_, _ = q.Exec(ctx, "-- the customer's orders\nDELETE FROM orders WHERE customer = '"+r.Who+"'")
	_ = s.QueryRow(ctx, "SELECT id FROM t WHERE note = E'it''s "+r.Pattern+"'")
	_, _ = s.db.Exec(ctx, "SELECT $tag$ "+r.Region+" $tag$")
}
`
	result := runSQLValueInterpolation(t, map[string]string{"sample.go": input})
	assertRuleRanges(
		t,
		input,
		result,
		"sql-value-interpolation",
		"sql-value-interpolation",
		[]string{
			"r.Who",
			"r.Wanted",
			"r.Pattern",
			"r.Limit",
			"r.Region",
			"r.Codes",
			"string(r.Value)",
			"r.ID",
			"r.Who",
			"r.Pattern",
			"r.Region",
		},
	)
	for _, diagnostic := range result.Files[0].Diagnostics {
		if diagnostic.Message !=
			"a string value is spliced into the SQL text, so a quote in it changes the statement" ||
			diagnostic.Help !=
				"pass the value as a query parameter, such as $1, instead of building it into the SQL" {
			t.Fatalf("sql-value-interpolation diagnostic = %#v", diagnostic)
		}
	}
}

func TestSQLValueInterpolationIgnoresIdentifiersAndSafeOperands(t *testing.T) {
	t.Parallel()

	result := runSQLValueInterpolation(
		t,
		map[string]string{
			"sample.go": `package sample

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"

	"github.com/jackc/pgx/v5"
)

const table = "orders"

type store struct{ schema string }

func identifiers(ctx context.Context, conn *pgx.Conn, s store, column string, id string) {
	_, _ = conn.Query(ctx, "SELECT "+column+" FROM "+s.schema+".orders WHERE id = $1", id)
	_, _ = conn.Exec(ctx, fmt.Sprintf("CREATE SCHEMA IF NOT EXISTS %[1]s; CREATE TABLE %[1]s.t ()", s.schema))
	_, _ = conn.Exec(ctx, "SELECT * FROM "+table+" WHERE id = '"+table+"'")
}

func numbers(db *sql.DB, limit int, offset int64, name string) {
	_, _ = db.Query(fmt.Sprintf("SELECT id FROM t WHERE n = %d LIMIT %d", limit, limit))
	_, _ = db.Query("SELECT id FROM t LIMIT " + strconv.Itoa(limit) + " OFFSET " + strconv.FormatInt(offset, 10))
	_, _ = db.Query("SELECT id FROM t WHERE name = $1", name)
	_, _ = db.Query("SELECT id FROM t WHERE name = $1 -- " + name)
}

func quotedIdentifier(ctx context.Context, conn *pgx.Conn, name string) {
	_, _ = conn.Exec(ctx, "DROP TABLE "+pgx.Identifier{name}.Sanitize())
}

func notQuery(name string) string {
	return "SELECT id FROM t WHERE name = '" + name + "'"
}

func parameter(ctx context.Context, conn *pgx.Conn, query string) {
	_, _ = conn.Query(ctx, query)
}

func closed(ctx context.Context, conn *pgx.Conn, column string) {
	_, _ = conn.Query(ctx, "SELECT 'a' AS label, "+column+" FROM t")
	_, _ = conn.Query(ctx, "SELECT id FROM t WHERE flag ORDER BY "+column)
}

func quoting(ctx context.Context, conn *pgx.Conn, column string) {
	_, _ = conn.Query(ctx, "-- the customer's orders\nSELECT "+column+" FROM orders")
	_, _ = conn.Query(ctx, "SELECT \"o'brien\", "+column+" FROM t")
	_, _ = conn.Query(ctx, "SELECT E'it\\'s', $$a'b$$, "+column+" FROM t")
	_, _ = conn.Query(ctx, "SELECT \""+column+"\" FROM t")
	_, _ = conn.Query(ctx, "SELECT id FROM t /* "+column+" */")
}
`,
			"sample_test.go": "package sample\n\nimport (\n\t\"context\"\n\n\t\"github.com/jackc/pgx/v5\"\n)\n\nfunc createRole(ctx context.Context, conn *pgx.Conn, password string) {\n\t_, _ = conn.Exec(ctx, \"CREATE ROLE r LOGIN PASSWORD '\"+password+\"'\")\n}\n",
		},
	)
	for _, file := range result.Files {
		if len(file.Diagnostics) != 0 {
			t.Fatalf("sql-value-interpolation near misses = %#v", file.Diagnostics)
		}
	}
}

func runSQLValueInterpolation(t *testing.T, files map[string]string) analysis.PackageResult {
	t.Helper()
	return runSQLValueInterpolationRule(t, "sql-value-interpolation", files)
}

func runSQLValueInterpolationRule(
	t *testing.T,
	ruleID string,
	files map[string]string,
) analysis.PackageResult {
	t.Helper()
	root := queryInLoopModule(t, files)
	addPQStub(t, root)
	if err := os.WriteFile(
		filepath.Join(root, "pgx", "batch_identifier.go"),
		[]byte(
			"package pgx\n\ntype Identifier []string\n\nfunc (Identifier) Sanitize() string { return \"\" }\n",
		),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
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
			Patterns: []string{"."},
			ModuleMode: analysis.ModuleReadonly,
			Tests: true,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.LoadDiagnostics) != 0 || len(result.SourceProblems) != 0 {
		t.Fatalf(
			"package load = diagnostics %#v, source problems %#v",
			result.LoadDiagnostics,
			result.SourceProblems,
		)
	}
	return result
}

func TestMathRandTokenReportsCharacterPicks(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	legacy "math/rand"
	"math/rand/v2"
)

const letters = "abcdefghijklmnopqrstuvwxyz"

var digits = []byte("0123456789")

var runes = [4]rune{'a', 'b', 'c', 'd'}

func token(generator *rand.Rand, n int) string {
	out := make([]byte, n)
	for index := range out {
		out[index] = letters[legacy.Intn(len(letters))]
		out[index] = digits[rand.IntN(len(digits))]
		out[index] = letters[rand.N(len(letters))]
		out[index] = letters[generator.IntN(26)]
		out[index] = letters[legacy.Int()%len(letters)]
		out[index] = byte(runes[int(rand.Uint32N(4))])
	}
	return string(out)
}
`
	result := runSecurityRule(t, "math-rand-token", map[string]string{"sample.go": input})
	assertRuleRanges(
		t,
		input,
		result,
		"math-rand-token",
		"math-rand-character",
		[]string{
			"letters[legacy.Intn(len(letters))]",
			"digits[rand.IntN(len(digits))]",
			"letters[rand.N(len(letters))]",
			"letters[generator.IntN(26)]",
			"letters[legacy.Int()%len(letters)]",
			"runes[int(rand.Uint32N(4))]",
		},
	)
	for _, diagnostic := range result.Files[0].Diagnostics {
		if diagnostic.Message !=
			"a character is picked with math/rand, so the generated string can be predicted" ||
			diagnostic.Help !=
				"build tokens and passwords with crypto/rand, for example crypto/rand.Text" {
			t.Fatalf("math-rand-token diagnostic = %#v", diagnostic)
		}
	}
}

func TestMathRandTokenIgnoresOtherRandomUse(t *testing.T) {
	t.Parallel()

	result := runSecurityRule(
		t,
		"math-rand-token",
		map[string]string{
			"sample.go": `package sample

import (
	crypto "crypto/rand"
	"math/big"
	"math/rand/v2"
	"time"
)

const letters = "abcdefghijklmnopqrstuvwxyz"

func pick(servers []string, weights map[int]int) (string, time.Duration, byte) {
	server := servers[rand.IntN(len(servers))]
	jitter := time.Duration(rand.Int64N(int64(time.Second)))
	position := rand.IntN(len(letters))
	value, _ := crypto.Int(crypto.Reader, big.NewInt(26))
	_ = weights[rand.IntN(3)]
	return server, jitter, letters[position] + letters[value.Int64()]
}
`,
			"sample_test.go": `package sample

import (
	"math/rand/v2"
	"testing"
)

func TestFixture(t *testing.T) {
	_ = letters[rand.IntN(len(letters))]
}
`,
		},
	)
	for _, file := range result.Files {
		if len(file.Diagnostics) != 0 {
			t.Fatalf("math-rand-token near misses = %#v", file.Diagnostics)
		}
	}
}

func TestSQLValueInterpolationAcceptsPlaceholderLists(t *testing.T) {
	t.Parallel()

	result := runSQLValueInterpolation(
		t,
		map[string]string{
			"sample.go": `package sample

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
)

func questions(db *sql.DB, ids []any) {
	_, _ = db.Query("SELECT id FROM t WHERE id IN ("+strings.Repeat("?,", len(ids)-1)+"?)", ids...)
}

func dollars(ctx context.Context, conn *pgx.Conn, ids []any) {
	placeholders := make([]string, 0, len(ids))
	for index := range ids {
		placeholders = append(placeholders, fmt.Sprintf("$%d", index+1))
	}
	_, _ = conn.Query(ctx, fmt.Sprintf("SELECT id FROM t WHERE id IN (%s)", strings.Join(placeholders, ",")), ids...)
}

func concatenated(ctx context.Context, conn *pgx.Conn, ids []any) {
	placeholders := make([]string, len(ids))
	for index := range ids {
		placeholders[index] = "$" + strconv.Itoa(index+1)
	}
	_, _ = conn.Exec(ctx, "DELETE FROM t WHERE id IN ("+strings.Join(placeholders, ", ")+")", ids...)
}
`,
		},
	)
	for _, file := range result.Files {
		if len(file.Diagnostics) != 0 {
			t.Fatalf("placeholder lists = %#v", file.Diagnostics)
		}
	}
}

func TestSQLValueInterpolationReportsUnsafeJoinsOnceAndKeepsLongChains(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"
	"strings"

	"github.com/jackc/pgx/v5"
)

type filter struct{ Names []string; A, B, C, D, E, Name string }

func joined(ctx context.Context, conn *pgx.Conn, f filter) {
	_, _ = conn.Query(ctx, "SELECT id FROM t WHERE name IN ("+strings.Join(f.Names, ",")+")")
}

func reused(ctx context.Context, conn *pgx.Conn, f filter) {
	query := "SELECT id FROM t WHERE name = '" + f.Name + "'"
	_, _ = conn.Query(ctx, query)
	_, _ = conn.Exec(ctx, query)
}

func long(ctx context.Context, conn *pgx.Conn, f filter) {
	_, _ = conn.Query(ctx, "SELECT " + f.A + ", " + f.B + ", " + f.C + ", " + f.D + " FROM t WHERE x = '" + f.E + "'")
}
`
	result := runSQLValueInterpolation(t, map[string]string{"sample.go": input})
	assertRuleRanges(
		t,
		input,
		result,
		"sql-value-interpolation",
		"sql-value-interpolation",
		[]string{"strings.Join(f.Names, \",\")", "f.Name", "f.E"},
	)
}

// addPQStub adds a local github.com/lib/pq module with its quoting
// functions to a query test module.
func addPQStub(t *testing.T, root string) {
	t.Helper()
	module, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	module = append(
		module,
		"\nrequire github.com/lib/pq v0.0.0\n\nreplace github.com/lib/pq => ./pq\n"...,
	)
	for path, content := range
		map[string]string{
			"go.mod": string(module),
			"pq/go.mod": "module github.com/lib/pq\n\ngo 1.25.0\n",
			"pq/quote.go": "package pq\n\nfunc QuoteLiteral(s string) string { return s }\n\nfunc QuoteIdentifier(s string) string { return s }\n",
		} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(root, path)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, path), []byte(content), 0o600);
			err != nil {
			t.Fatal(err)
		}
	}
}

func TestSQLValueInterpolationReportsAcrossFunctionLiterals(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"

	"github.com/jackc/pgx/v5"
)

type person struct{ Name string }

func spawned(ctx context.Context, conn *pgx.Conn, p person) {
	q := "SELECT id FROM t WHERE name = '" + p.Name + "'"
	go func() {
		_, _ = conn.Exec(ctx, q)
	}()
	_, _ = conn.Query(ctx, q)
}
`
	result := runSQLValueInterpolation(t, map[string]string{"sample.go": input})
	assertRuleRanges(
		t,
		input,
		result,
		"sql-value-interpolation",
		"sql-value-interpolation",
		[]string{"p.Name"},
	)
}

func TestSQLValueInterpolationFollowsQueriesCapturedByFunctionLiterals(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"

	"github.com/jackc/pgx/v5"
)

type person struct{ Name, City, Role, Team, Late string }

func captured(ctx context.Context, conn *pgx.Conn, p person, run func(func() error)) {
	q := "SELECT id FROM t WHERE name = '" + p.Name + "'"
	run(func() error {
		_, err := conn.Exec(ctx, q)
		return err
	})
}

func nested(ctx context.Context, conn *pgx.Conn, p person, run func(func() error)) {
	q := "SELECT id FROM t WHERE city = '" + p.City + "'"
	run(func() error {
		run(func() error {
			_, err := conn.Exec(ctx, q)
			return err
		})
		return nil
	})
}

func outerFirst(ctx context.Context, conn *pgx.Conn, p person, run func(func() error)) {
	q := "SELECT id FROM t WHERE role = '" + p.Role + "'"
	_, _ = conn.Query(ctx, q)
	run(func() error {
		_, err := conn.Exec(ctx, q)
		return err
	})
	run(func() error {
		_, err := conn.Exec(ctx, q)
		return err
	})
}

func literalFirst(ctx context.Context, conn *pgx.Conn, p person, run func(func() error)) {
	q := "SELECT id FROM t WHERE team = '" + p.Team + "'"
	run(func() error {
		_, err := conn.Exec(ctx, q)
		return err
	})
	_, _ = conn.Query(ctx, q)
}

const constantQuery = "SELECT id FROM t WHERE name = 'x'"

func capturedConstant(ctx context.Context, conn *pgx.Conn, run func(func() error)) {
	q := constantQuery
	run(func() error {
		_, err := conn.Exec(ctx, q)
		return err
	})
}

func capturedConstantParts(ctx context.Context, conn *pgx.Conn, run func(func() error)) {
	q := "SELECT id FROM t"
	q += " WHERE name = 'x'"
	run(func() error {
		_, err := conn.Exec(ctx, q)
		return err
	})
}

func reassignedLater(ctx context.Context, conn *pgx.Conn, p person, run func(func() error)) {
	q := "SELECT id FROM t WHERE name = $1"
	run(func() error {
		_, err := conn.Exec(ctx, q, p.Name)
		return err
	})
	q = "SELECT id FROM t WHERE name = '" + p.Late + "'"
}

func reassignedInside(ctx context.Context, conn *pgx.Conn, p person, run func(func() error)) {
	q := "SELECT id FROM t"
	run(func() error {
		q = "SELECT id FROM t WHERE name = '" + p.Late + "'"
		_, err := conn.Exec(ctx, q)
		return err
	})
}
`
	result := runSQLValueInterpolation(t, map[string]string{"sample.go": input})
	assertRuleRanges(
		t,
		input,
		result,
		"sql-value-interpolation",
		"sql-value-interpolation",
		[]string{"p.Name", "p.City", "p.Role", "p.Team"},
	)
}

func TestSQLValueInterpolationFollowsCapturedDeclarationForms(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"

	"github.com/jackc/pgx/v5"
)

type person struct{ Name, City, Role string }

func two() (string, string) { return "", "" }

var (
	shared *pgx.Conn
	sharedQuery = "SELECT id FROM t"
	_ = shared.QueryRow(context.Background(), sharedQuery)
)

var load = func(ctx context.Context, conn *pgx.Conn, p person) {
	_, _ = conn.Exec(ctx, "SELECT id FROM t WHERE name = '"+p.Name+"'")
}

func declared(ctx context.Context, conn *pgx.Conn, p person, run func(func() error)) {
	var q string
	q = "SELECT id FROM t WHERE city = '" + p.City + "'"
	var r = "SELECT id FROM t WHERE role = '" + p.Role + "'"
	run(func() error {
		_, err := conn.Exec(ctx, q)
		_, err = conn.Exec(ctx, r)
		return err
	})
}

func opaque(ctx context.Context, conn *pgx.Conn, run func(func() error)) {
	var q, r = two()
	s, t := two()
	run(func() error {
		_, err := conn.Exec(ctx, q)
		_, err = conn.Exec(ctx, r)
		_, err = conn.Exec(ctx, s)
		_, err = conn.Exec(ctx, t)
		return err
	})
}

func ranged(ctx context.Context, conn *pgx.Conn, queries []string, run func(func() error)) {
	for _, q := range queries {
		run(func() error {
			_, err := conn.Exec(ctx, q)
			return err
		})
	}
}
`
	result := runSQLValueInterpolation(t, map[string]string{"sample.go": input})
	assertRuleRanges(
		t,
		input,
		result,
		"sql-value-interpolation",
		"sql-value-interpolation",
		[]string{"p.Name", "p.City", "p.Role"},
	)
}

func TestSQLValueInterpolationReadsCapturedPlaceholderLists(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
)

type group struct{}

func (group) Go(run func() error) { _ = run() }

func batch(ctx context.Context, conn *pgx.Conn, g group, ids []any) {
	ph := make([]string, 0, len(ids))
	for i := range ids {
		ph = append(ph, "$"+strconv.Itoa(i+1))
	}
	q := "SELECT id FROM t WHERE id IN (" + strings.Join(ph, ",") + ")"
	g.Go(func() error {
		_, err := conn.Exec(ctx, q, ids...)
		return err
	})
}

func parameter(ctx context.Context, conn *pgx.Conn, g group, names []string) {
	g.Go(func() error {
		_, err := conn.Exec(ctx, "SELECT id FROM t WHERE name IN ("+strings.Join(names, ",")+")")
		return err
	})
}

func untyped(ctx context.Context, conn *pgx.Conn) {
	_, _ = conn.Exec(ctx, "SELECT id FROM t WHERE name IN ("+strings.Join(nil, ",")+")")
}
`
	result := runSQLValueInterpolation(t, map[string]string{"sample.go": input})
	assertRuleRanges(
		t,
		input,
		result,
		"sql-value-interpolation",
		"sql-value-interpolation",
		[]string{"strings.Join(names, \",\")", "strings.Join(nil, \",\")"},
	)
}

func TestSQLValueInterpolationFollowsNestedAndDeferredLiterals(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"

	"github.com/jackc/pgx/v5"
)

type person struct{ Name, City string }

func nestedDeclaration(ctx context.Context, conn *pgx.Conn, p person, run func(func() error)) {
	run(func() error {
		q := "SELECT id FROM t WHERE name = '" + p.Name + "'"
		run(func() error {
			_, err := conn.Exec(ctx, q)
			return err
		})
		return nil
	})
}

func deferred(ctx context.Context, conn *pgx.Conn, p person) {
	q := "SELECT id FROM t WHERE city = '" + p.City + "'"
	defer func() {
		_, _ = conn.Exec(ctx, q)
	}()
}
`
	result := runSQLValueInterpolation(t, map[string]string{"sample.go": input})
	assertRuleRanges(
		t,
		input,
		result,
		"sql-value-interpolation",
		"sql-value-interpolation",
		[]string{"p.Name", "p.City"},
	)
}

func TestSQLValueInterpolationReportsLiteralParameterLists(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"
	"strings"

	"github.com/jackc/pgx/v5"
)

func parameterList(ctx context.Context, conn *pgx.Conn, names []string) {
	exec := func(ph []string) {
		ph = append(ph, "$1")
		_, _ = conn.Exec(ctx, "SELECT id FROM t WHERE a IN ("+strings.Join(ph, ",")+")")
	}
	exec(names)
}

func resultList(ctx context.Context, conn *pgx.Conn) {
	build := func() (ph []string) {
		ph = append(ph, "$1")
		_, _ = conn.Exec(ctx, "SELECT id FROM t WHERE b IN ("+strings.Join(ph, ",")+")")
		return
	}
	_ = build()
}

func outerParameterList(ctx context.Context, conn *pgx.Conn, run func(func())) {
	exec := func(ph []string) {
		ph = append(ph, "$1")
		run(func() {
			_, _ = conn.Exec(ctx, "SELECT id FROM t WHERE c IN ("+strings.Join(ph, ",")+")")
		})
	}
	exec(nil)
}
`
	result := runSQLValueInterpolation(t, map[string]string{"sample.go": input})
	assertRuleRanges(
		t,
		input,
		result,
		"sql-value-interpolation",
		"sql-value-interpolation",
		[]string{
			"strings.Join(ph, \",\")",
			"strings.Join(ph, \",\")",
			"strings.Join(ph, \",\")",
		},
	)
}
