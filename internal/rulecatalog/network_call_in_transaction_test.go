package rulecatalog_test

import (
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
	Commit(context.Context) error
	Rollback(context.Context) error
}

type Conn struct{}

func (*Conn) Begin(context.Context) (Tx, error) { return nil, nil }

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

type Tx struct{ *sql.Tx }

func (*DB) BeginTxx(context.Context, *sql.TxOptions) (*Tx, error) { return nil, nil }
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
`,
	)
	writeFixture(t, filepath.Join(root, "sample", "sample.go"), input)
	return root
}

func runNetworkCallInTransaction(t *testing.T, root string) analysis.PackageResult {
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
				"network-call-in-transaction": rules.SeverityWarn,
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
