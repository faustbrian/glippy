package rulecatalog_test

import (
	"strings"
	"context"
	"path/filepath"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

// networkTransactionModule writes a module with stub pgx v5, sqlx and gRPC
// packages so fixtures can use them without a network dependency.
func networkTransactionModule(t *testing.T, input string) string {
	t.Helper()
	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/networktransaction\n\ngo 1.25.0\n\nrequire (\n\tgithub.com/jackc/pgx/v5 v5.0.0\n\tgithub.com/jmoiron/sqlx v1.0.0\n\tgoogle.golang.org/grpc v1.0.0\n)\n\nreplace github.com/jackc/pgx/v5 => ./pgx\n\nreplace github.com/jmoiron/sqlx => ./sqlx\n\nreplace google.golang.org/grpc => ./grpc\n",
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

type Tx interface {
	Exec(context.Context, string, ...any) (int64, error)
	CopyFrom(context.Context, []string, [][]any) (int64, error)
	SendBatch(context.Context, *Batch) BatchResults
	Commit(context.Context) error
	Rollback(context.Context) error
}

type Conn struct{}

func (*Conn) Begin(context.Context) (Tx, error) { return nil, nil }

func BeginFunc(context.Context, *Conn, func(Tx) error) error { return nil }

type TxOptions struct{}

type Batch struct{}

type BatchResults interface {
	Close() error
}

func BeginTxFunc(context.Context, *Conn, TxOptions, func(Tx) error) error { return nil }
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

func (*Pool) Begin(context.Context) (pgx.Tx, error) { return nil, nil }

func (*Pool) Exec(context.Context, string, ...any) (int64, error) { return 0, nil }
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

type Conn struct{ *sql.Conn }

type Tx struct{ *sql.Tx }

func (*DB) Beginx() (*Tx, error) { return nil, nil }

func (*DB) BeginTxx(context.Context, *sql.TxOptions) (*Tx, error) { return nil, nil }

func (*Conn) BeginTxx(context.Context, *sql.TxOptions) (*Tx, error) { return nil, nil }

func (tx *Tx) Unsafe() *Tx { return tx }

func (*DB) MustBegin() *Tx { return nil }

func (*DB) MustBeginTx(context.Context, *sql.TxOptions) *Tx { return nil }

func (*DB) Get(any, string, ...any) error { return nil }

func (*Tx) Get(any, string, ...any) error { return nil }

func (*Tx) Select(any, string, ...any) error { return nil }

func (*Tx) Rebind(query string) string { return query }

// Queryer is implemented by *sqlx.DB, *sqlx.Tx and *sql.Tx.
type Queryer interface {
	Query(string, ...any) (*sql.Rows, error)
}

func Get(Queryer, any, string, ...any) error { return nil }

func Rebind(int, string) string { return "" }
`,
	)
	writeFixture(
		t,
		filepath.Join(root, "grpc", "go.mod"),
		"module google.golang.org/grpc\n\ngo 1.25.0\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "grpc", "grpc.go"),
		`package grpc

import "context"

type CallOption interface{}

type ClientConn struct{}

func (*ClientConn) Invoke(context.Context, string, any, any, ...CallOption) error { return nil }

type StreamDesc struct{}

type ClientStream interface{}

func (*ClientConn) NewStream(context.Context, *StreamDesc, string, ...CallOption) (ClientStream, error) { return nil, nil }
`,
	)
	writeFixture(t, filepath.Join(root, "sample", "sample.go"), input)
	return root
}

func runNetworkCallInTransaction(t *testing.T, root string) analysis.PackageResult {
	t.Helper()
	return runTransactionRule(t, root, "network-call-in-transaction")
}

// runTransactionRule runs one rule over the sample package of a module that
// networkTransactionModule wrote.
func runTransactionRule(t *testing.T, root, ruleID string) analysis.PackageResult {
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
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func TestNetworkCallInTransactionReportsCallsWhileOpen(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"
	"database/sql"
	"net"
	"net/http"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jmoiron/sqlx"
	"google.golang.org/grpc"
)

type OrdersClient interface {
	Create(ctx context.Context, in *string, opts ...grpc.CallOption) (*string, error)
}

func pgxOrder(ctx context.Context, pool *pgxpool.Pool, client *http.Client, request *http.Request) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, "INSERT INTO orders DEFAULT VALUES"); err != nil {
		return err
	}
	response, err := client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	return tx.Commit(ctx)
}

func sqlOrder(ctx context.Context, db *sql.DB, conn *grpc.ClientConn) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err := conn.Invoke(ctx, "/orders.Orders/Create", nil, nil); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}

func sqlxOrder(ctx context.Context, db *sqlx.DB, orders OrdersClient) error {
	tx, err := db.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := orders.Create(ctx, nil); err != nil {
		return err
	}
	return tx.Commit()
}

func borrowed(tx pgx.Tx) error {
	_, err := http.Get("https://example.com")
	return err
}

func conditional(ctx context.Context, pool *pgxpool.Pool, early bool) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	if early {
		if err := tx.Commit(ctx); err != nil {
			return err
		}
	}
	_, err = net.Dial("tcp", "example.com:80")
	return err
}

func callback(ctx context.Context, conn *pgx.Conn) error {
	return pgx.BeginFunc(ctx, conn, func(tx pgx.Tx) error {
		_, err := http.Post("https://example.com", "text/plain", nil)
		return err
	})
}
`
	root := networkTransactionModule(t, input)
	result := runNetworkCallInTransaction(t, root)
	assertRuleRanges(
		t,
		input,
		result,
		"network-call-in-transaction",
		"network-call-in-transaction",
		[]string{
			"client.Do(request)",
			`conn.Invoke(ctx, "/orders.Orders/Create", nil, nil)`,
			"orders.Create(ctx, nil)",
			`http.Get("https://example.com")`,
			`net.Dial("tcp", "example.com:80")`,
			`http.Post("https://example.com", "text/plain", nil)`,
		},
	)
	wantMessages := []string{
		`http.Client.Do is called while transaction "tx" may be open`,
		`grpc.ClientConn.Invoke is called while transaction "tx" may be open`,
		`sample.OrdersClient.Create is called while transaction "tx" may be open`,
		`http.Get is called while transaction "tx" may be open`,
		`net.Dial is called while transaction "tx" may be open`,
		`http.Post is called while transaction "tx" may be open`,
	}
	wantOrigins := []string{
		"transaction begun here",
		"transaction begun here",
		"transaction begun here",
		"transaction received here",
		"transaction begun here",
		"transaction received here",
	}
	for index, diagnostic := range result.Files[0].Diagnostics {
		if diagnostic.Message != wantMessages[index] ||
			len(diagnostic.Related) != 1 ||
			diagnostic.Related[0].Message != wantOrigins[index] ||
			len(diagnostic.Fixes) != 0 {
			t.Fatalf(
				"network-call-in-transaction diagnostic[%d] = %#v",
				index,
				diagnostic,
			)
		}
	}
}

func TestNetworkCallInTransactionIgnoresCallsOutsideTransactions(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"
	"database/sql"
	"net/http"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type client struct{}

func (client) Do(*http.Request) error { return nil }

func afterCommit(ctx context.Context, pool *pgxpool.Pool, request *http.Request) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return err
	}
	return response.Body.Close()
}

func beforeBegin(ctx context.Context, db *sql.DB) error {
	response, err := http.Get("https://example.com")
	if err != nil {
		return err
	}
	_ = response.Body.Close()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	return tx.Commit()
}

func goroutineAfterCommit(ctx context.Context, pool *pgxpool.Pool) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	go func() { _, _ = http.Get("https://example.com") }()
	return nil
}

func goroutineWhileOpen(ctx context.Context, pool *pgxpool.Pool) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	go func() { _, _ = http.Get("https://example.com") }()
	return tx.Commit(ctx)
}

func otherFunction(ctx context.Context, pool *pgxpool.Pool) error {
	return notify()
}

func notify() error {
	_, err := http.Get("https://example.com")
	return err
}

func lookalike(ctx context.Context, pool *pgxpool.Pool, other client) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	_ = other.Do(nil)
	return tx.Commit(ctx)
}

func blank(_ pgx.Tx) error {
	_, err := http.Get("https://example.com")
	return err
}

func unguarded(ctx context.Context, pool *pgxpool.Pool) error {
	tx, _ := pool.Begin(ctx)
	_, err := http.Get("https://example.com")
	_ = tx.Commit(ctx)
	return err
}

func reassigned(ctx context.Context, pool *pgxpool.Pool) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	_ = tx.Commit(ctx)
	tx = nil
	_, err = http.Get("https://example.com")
	return err
}
`
	root := networkTransactionModule(t, input)
	result := runNetworkCallInTransaction(t, root)
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 0 {
		t.Fatalf("network-call-in-transaction negative result = %#v", result.Files)
	}
}

func TestNetworkCallInTransactionReportsClientShapes(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"
	"net"
	"net/http"

	"github.com/jackc/pgx/v5"
	"google.golang.org/grpc"
)

type doer interface {
	Do(*http.Request) (*http.Response, error)
}

type wrapped struct{ *http.Client }

type transport struct{}

func (transport) RoundTrip(*http.Request) (*http.Response, error) { return nil, nil }

func shapes(ctx context.Context, tx pgx.Tx, client doer, outer wrapped, request *http.Request, conn *grpc.ClientConn, dialer *net.Dialer) {
	_, _ = http.DefaultClient.Do(request)
	_, _ = client.Do(request)
	_, _ = outer.Do(request)
	_, _ = transport{}.RoundTrip(request)
	_, _ = http.DefaultTransport.RoundTrip(request)
	_, _ = conn.NewStream(ctx, nil, "/orders.Orders/Watch")
	_, _ = dialer.DialContext(ctx, "tcp", "example.com:80")
}

func loop(ctx context.Context, conn *pgx.Conn, ids []string) error {
	for _, id := range ids {
		tx, err := conn.Begin(ctx)
		if err != nil {
			return err
		}
		if id == "" {
			_ = tx.Rollback(ctx)
			continue
		}
		_, _ = http.Get("https://example.com/" + id)
		if err := tx.Commit(ctx); err != nil {
			return err
		}
	}
	return nil
}
`
	root := networkTransactionModule(t, input)
	result := runNetworkCallInTransaction(t, root)
	assertRuleRanges(
		t,
		input,
		result,
		"network-call-in-transaction",
		"network-call-in-transaction",
		[]string{
			"http.DefaultClient.Do(request)",
			"client.Do(request)",
			"outer.Do(request)",
			"transport{}.RoundTrip(request)",
			"http.DefaultTransport.RoundTrip(request)",
			`conn.NewStream(ctx, nil, "/orders.Orders/Watch")`,
			`dialer.DialContext(ctx, "tcp", "example.com:80")`,
			`http.Get("https://example.com/" + id)`,
		},
	)
	wantNames := []string{
		"http.Client.Do",
		"sample.doer.Do",
		"http.Client.Do",
		"sample.transport.RoundTrip",
		"http.RoundTripper.RoundTrip",
		"grpc.ClientConn.NewStream",
		"net.Dialer.DialContext",
		"http.Get",
	}
	for index, diagnostic := range result.Files[0].Diagnostics {
		if diagnostic.Message !=
			wantNames[index] + ` is called while transaction "tx" may be open` {
			t.Fatalf(
				"network-call-in-transaction diagnostic[%d] = %#v",
				index,
				diagnostic,
			)
		}
	}
}

func TestNetworkCallInTransactionFollowsCompletionHelpers(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"
	"database/sql"
	"net/http"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5"
)

func commit(ctx context.Context, tx pgx.Tx) error { return tx.Commit(ctx) }

func finish(tx *sql.Tx) error { return tx.Commit() }

func pgxHelper(ctx context.Context, pool *pgxpool.Pool) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	if err := commit(ctx, tx); err != nil {
		return err
	}
	_, err = http.Get("https://example.com")
	return err
}

func sqlHelper(ctx context.Context, db *sql.DB) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err := finish(tx); err != nil {
		return err
	}
	_, err = http.Get("https://example.com")
	return err
}

func maybeCommit(ctx context.Context, tx pgx.Tx, ok bool) error {
	if ok {
		return tx.Commit(ctx)
	}
	return nil
}

func partial(ctx context.Context, pool *pgxpool.Pool, ok bool) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	if err := maybeCommit(ctx, tx, ok); err != nil {
		return err
	}
	_, err = http.Get("https://example.com/partial")
	return err
}
`
	root := networkTransactionModule(t, input)
	result := runNetworkCallInTransaction(t, root)
	assertRuleRanges(
		t,
		input,
		result,
		"network-call-in-transaction",
		"network-call-in-transaction",
		[]string{`http.Get("https://example.com/partial")`},
	)
}

// TestTransactionRulesAgreeOnTransactionBegins pins that
// network-call-in-transaction and sql-transaction-not-completed recognize
// the same calls as beginning a transaction: each function below begins
// one, never completes it, and calls the network.
func TestTransactionRulesAgreeOnTransactionBegins(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"
	"database/sql"
	"net/http"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jmoiron/sqlx"
)

func BeginWork(ctx context.Context, pool *pgxpool.Pool) (pgx.Tx, error) { return pool.Begin(ctx) }

func beginSQL(db *sql.DB) (*sql.Tx, error) { return db.Begin() }

// Tx is a local type named like a transaction.
type Tx struct{}

func localTx(tx Tx) error {
	_, _ = http.Get("https://example.com")
	_ = tx
	return nil
}

func pgxPool(ctx context.Context, pool *pgxpool.Pool) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	_, _ = http.Get("https://example.com")
	_, err = tx.Exec(ctx, "select 1")
	return err
}

func pgxWrapper(ctx context.Context, pool *pgxpool.Pool) error {
	tx, err := BeginWork(ctx, pool)
	if err != nil {
		return err
	}
	_, _ = http.Get("https://example.com")
	_, err = tx.Exec(ctx, "select 1")
	return err
}

func databaseSQL(ctx context.Context, db *sql.DB) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	_, _ = http.Get("https://example.com")
	_, err = tx.Exec("select 1")
	return err
}

func sqlxDB(ctx context.Context, db *sqlx.DB) error {
	tx, err := db.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	_, _ = http.Get("https://example.com")
	_, err = tx.Exec("select 1")
	return err
}

func sqlxConn(ctx context.Context, conn *sqlx.Conn) error {
	tx, err := conn.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	_, _ = http.Get("https://example.com")
	_, err = tx.Exec("select 1")
	return err
}

func sqlWrapper(db *sql.DB) error {
	tx, err := beginSQL(db)
	if err != nil {
		return err
	}
	_, _ = http.Get("https://example.com")
	_, err = tx.Exec("select 1")
	return err
}
`
	root := networkTransactionModule(t, input)
	functions := func(ruleID string) []string {
		result := runTransactionRule(t, root, ruleID)
		names := make([]string, 0)
		for _, file := range result.Files {
			for _, diagnostic := range file.Diagnostics {
				if diagnostic.RuleID != ruleID {
					continue
				}
				declaration := strings.LastIndex(
					input[:diagnostic.Range.Start],
					"\nfunc ",
				)
				name := input[declaration + len("\nfunc "):]
				names = append(names, name[:strings.Index(name, "(")])
			}
		}
		return names
	}
	// Both rules share databaseBeginCall, so both track sqlx transactions.
	for ruleID, want := range
		map[string][]string{
			"network-call-in-transaction": {
				"pgxPool",
				"pgxWrapper",
				"databaseSQL",
				"sqlxDB",
				"sqlxConn",
			},
			"sql-transaction-not-completed": {
				"pgxPool",
				"pgxWrapper",
				"databaseSQL",
				"sqlxDB",
				"sqlxConn",
			},
		} {
		if got := functions(ruleID); strings.Join(got, ",") != strings.Join(want, ",") {
			t.Fatalf("%s transactions = %v, want %v", ruleID, got, want)
		}
	}
}

// TestSQLXTransactionsCompleteThroughTheirEmbeddedTx pins how sqlx
// transactions are completed: every transaction rule sees Commit and
// Rollback directly and through tx.Tx, and a transaction handed on through
// tx.Tx or Unsafe is no longer the function's to complete.
func TestSQLXTransactionsCompleteThroughTheirEmbeddedTx(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"
	"database/sql"
	"net/http"

	"github.com/jmoiron/sqlx"
)

func finish(tx *sql.Tx) error { return tx.Commit() }

func committed(ctx context.Context, db *sqlx.DB) error {
	tx, err := db.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := tx.Commit(); err != nil {
		return err
	}
	_, err = http.Get("https://example.com/after-commit")
	return err
}

func embeddedCommit(db *sqlx.DB) error {
	tx, err := db.Beginx()
	if err != nil {
		return err
	}
	if err := tx.Tx.Commit(); err != nil {
		return err
	}
	_, err = http.Get("https://example.com/after-embedded-commit")
	return err
}

func handedOn(db *sqlx.DB) (*sql.Tx, error) {
	tx, err := db.Beginx()
	if err != nil {
		return nil, err
	}
	return tx.Tx, nil
}

func deferredEmbedded(db *sqlx.DB) error {
	tx, err := db.Beginx()
	if err != nil {
		return err
	}
	defer tx.Tx.Rollback()
	return nil
}

func returnedCommit(db *sqlx.DB) error {
	tx, err := db.Beginx()
	if err != nil {
		return err
	}
	return tx.Tx.Commit()
}

func helper(db *sqlx.DB) error {
	tx, err := db.Beginx()
	if err != nil {
		return err
	}
	return finish(tx.Tx)
}

func unsafe(db *sqlx.DB) error {
	tx, err := db.Beginx()
	if err != nil {
		return err
	}
	utx := tx.Unsafe()
	defer utx.Rollback()
	return nil
}

type holder struct{ other *sql.Tx }

func open(db *sqlx.DB, h holder) error {
	tx, err := db.Beginx()
	if err != nil {
		return err
	}
	_ = h.other.Rollback()
	_, err = http.Get("https://example.com/open")
	_ = tx
	return err
}
`
	root := networkTransactionModule(t, input)
	if got := diagnosticFunctions(t, input, root, "sql-transaction-not-completed");
		strings.Join(got, ",") != "open" {
		t.Fatalf("sql-transaction-not-completed functions = %v, want [open]", got)
	}
	for _, ruleID := range
		[]string{"statement-outside-transaction", "sql-transaction-used-after-completion"} {
		result := runTransactionRule(t, root, ruleID)
		for _, file := range result.Files {
			if len(file.Diagnostics) != 0 {
				t.Fatalf(
					"%s reported sqlx transactions: %#v",
					ruleID,
					file.Diagnostics,
				)
			}
		}
	}
	assertRuleRanges(
		t,
		input,
		runNetworkCallInTransaction(t, root),
		"network-call-in-transaction",
		"network-call-in-transaction",
		[]string{`http.Get("https://example.com/open")`},
	)
}
