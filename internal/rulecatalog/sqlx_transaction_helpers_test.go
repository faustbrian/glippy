package rulecatalog_test

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestSQLXTransactionHelpersCompleteThroughViews pins that a helper which
// completes an *sqlx.Tx parameter through tx.Tx or tx.Unsafe() guarantees
// completion for its caller.
func TestSQLXTransactionHelpersCompleteThroughViews(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"database/sql"
	"net/http"

	"github.com/jmoiron/sqlx"
)

func finish(tx *sql.Tx) error { return tx.Commit() }

func finishx(tx *sqlx.Tx) error { return tx.Tx.Commit() }

func abortx(tx *sqlx.Tx) error { return tx.Unsafe().Rollback() }

func deferx(tx *sqlx.Tx) error {
	defer tx.Tx.Rollback()
	return tx.Get(nil, "select 1")
}

func viaFinish(db *sqlx.DB) error {
	tx, err := db.Beginx()
	if err != nil {
		return err
	}
	defer abortx(tx)
	if err := tx.Get(nil, "select 1"); err != nil {
		return err
	}
	return finishx(tx)
}

func viaAbort(db *sqlx.DB) error {
	tx, err := db.Beginx()
	if err != nil {
		return err
	}
	return abortx(tx)
}

func viaDefer(db *sqlx.DB) error {
	tx, err := db.Beginx()
	if err != nil {
		return err
	}
	return deferx(tx)
}

func poolAfterHelper(db *sqlx.DB) error {
	tx, err := db.Beginx()
	if err != nil {
		return err
	}
	if err := finishx(tx); err != nil {
		return err
	}
	return db.Get(nil, "select 1")
}

func deferredHelperThenStatement(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer finish(tx)
	_, err = tx.Exec("select 1")
	return err
}

func networkAfterUnsafeCommit(db *sqlx.DB) error {
	tx, err := db.Beginx()
	if err != nil {
		return err
	}
	if err := tx.Unsafe().Commit(); err != nil {
		return err
	}
	_, err = http.Get("https://example.com/after-unsafe-commit")
	return err
}

func networkAfterEmbeddedHelper(db *sqlx.DB) error {
	tx, err := db.Beginx()
	if err != nil {
		return err
	}
	if err := finish(tx.Tx); err != nil {
		return err
	}
	_, err = http.Get("https://example.com/after-helper")
	return err
}
`
	root := networkTransactionModule(t, input)
	for _, ruleID := range
		[]string{
			"sql-transaction-not-completed",
			"statement-outside-transaction",
			"sql-transaction-used-after-completion",
			"network-call-in-transaction",
		} {
		if got := diagnosticFunctions(t, input, root, ruleID); len(got) != 0 {
			t.Errorf("%s functions = %v, want none", ruleID, got)
		}
	}
}

func TestSQLTransactionNotCompletedFollowsMustBeginEndingABlock(t *testing.T) {
	t.Parallel()

	input := `package sample

import "github.com/jmoiron/sqlx"

func mustBeginLast(db *sqlx.DB, begin bool) error {
	var tx *sqlx.Tx
	if begin {
		tx = db.MustBegin()
	}
	if tx != nil {
		return tx.Get(nil, "select 1")
	}
	return nil
}
`
	root := networkTransactionModule(t, input)
	got := diagnosticFunctions(t, input, root, "sql-transaction-not-completed")
	if strings.Join(got, ",") != "mustBeginLast" {
		t.Fatalf("sql-transaction-not-completed functions = %v, want [mustBeginLast]", got)
	}
}

// TestSQLTransactionRulesIgnoreLookalikeSQLX pins that the rules match the
// sqlx import path, not a package that is only named sqlx.
func TestSQLTransactionRulesIgnoreLookalikeSQLX(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"database/sql"

	"example.com/networktransaction/fake/sqlx"
)

func controlNeverCompleted(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	_, err = tx.Exec("select 1")
	return err
}

func neverCompleted(db *sqlx.DB) error {
	tx, err := db.Beginx()
	if err != nil {
		return err
	}
	return tx.Get(nil, "select 1")
}

func mustBeginNeverCompleted(db *sqlx.DB) error {
	tx := db.MustBegin()
	return tx.Get(nil, "select 1")
}

func usedAfterCommit(db *sqlx.DB) error {
	tx, err := db.Beginx()
	if err != nil {
		return err
	}
	_ = tx.Tx.Commit()
	return sqlx.Get(tx, nil, "select 1")
}

func poolWhileOpen(db *sqlx.DB) error {
	tx, err := db.Beginx()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := db.Get(nil, "select 1"); err != nil {
		return err
	}
	return tx.Unsafe().Commit()
}
`
	root := networkTransactionModule(t, input)
	writeFixture(
		t,
		filepath.Join(root, "fake", "sqlx", "sqlx.go"),
		`package sqlx

import "database/sql"

type DB struct{ *sql.DB }

type Tx struct{ *sql.Tx }

func (*DB) Beginx() (*Tx, error) { return nil, nil }

func (*DB) MustBegin() *Tx { return nil }

func (*DB) Get(any, string, ...any) error { return nil }

func (*Tx) Get(any, string, ...any) error { return nil }

func (tx *Tx) Unsafe() *Tx { return tx }

type Queryer interface {
	Query(string, ...any) (*sql.Rows, error)
}

func Get(Queryer, any, string, ...any) error { return nil }
`,
	)
	for _, ruleID := range
		[]string{
			"sql-transaction-not-completed",
			"statement-outside-transaction",
			"sql-transaction-used-after-completion",
		} {
		want := []string(nil)
		if ruleID == "sql-transaction-not-completed" {
			want = []string{"controlNeverCompleted"}
		}
		if got := diagnosticFunctions(t, input, root, ruleID); !slices.Equal(got, want) {
			t.Errorf("%s functions = %v, want %v", ruleID, got, want)
		}
	}
}
