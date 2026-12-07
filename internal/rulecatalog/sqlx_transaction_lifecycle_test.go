package rulecatalog_test

import (
	"strings"
	"testing"
)

// diagnosticFunctions returns, in order, the name of the function that
// contains each ruleID diagnostic in input.
func diagnosticFunctions(t *testing.T, input, root, ruleID string) []string {
	t.Helper()
	result := runTransactionRule(t, root, ruleID)
	names := make([]string, 0)
	for _, file := range result.Files {
		for _, diagnostic := range file.Diagnostics {
			if diagnostic.RuleID != ruleID {
				continue
			}
			declaration := strings.LastIndex(input[:diagnostic.Range.Start], "\nfunc ")
			name := input[declaration + len("\nfunc "):]
			names = append(names, name[:strings.Index(name, "(")])
		}
	}
	return names
}

func TestSQLTransactionNotCompletedFollowsSQLXTransactions(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"
	"database/sql"

	"github.com/jmoiron/sqlx"
)

func finish(tx *sql.Tx) error { return tx.Commit() }

func neverCompleted(db *sqlx.DB) error {
	tx, err := db.Beginx()
	if err != nil {
		return err
	}
	_, err = tx.Exec("select 1")
	return err
}

func neverCompletedContext(ctx context.Context, conn *sqlx.Conn) error {
	tx, err := conn.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	return tx.Get(nil, "select 1")
}

func mustBeginNeverCompleted(db *sqlx.DB) error {
	tx := db.MustBegin()
	return tx.Select(nil, "select 1")
}

func borrowedByPackageFunction(db *sqlx.DB) error {
	tx, err := db.Beginx()
	if err != nil {
		return err
	}
	return sqlx.Get(tx, nil, "select 1")
}

func embeddedBorrowedByPackageFunction(db *sqlx.DB) error {
	tx, err := db.Beginx()
	if err != nil {
		return err
	}
	return sqlx.Get(tx.Tx, nil, "select 1")
}

func committed(db *sqlx.DB) error {
	tx, err := db.Beginx()
	if err != nil {
		return err
	}
	if err := sqlx.Get(tx, nil, "select 1"); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}

func embeddedCommit(db *sqlx.DB) error {
	tx, err := db.Beginx()
	if err != nil {
		return err
	}
	return tx.Tx.Commit()
}

func deferredEmbeddedRollback(db *sqlx.DB) error {
	tx, err := db.Beginx()
	if err != nil {
		return err
	}
	defer tx.Tx.Rollback()
	return tx.Get(nil, "select 1")
}

func embeddedHelper(db *sqlx.DB) error {
	tx, err := db.Beginx()
	if err != nil {
		return err
	}
	return finish(tx.Tx)
}

func embeddedReturned(db *sqlx.DB) (*sql.Tx, error) {
	tx, err := db.Beginx()
	if err != nil {
		return nil, err
	}
	return tx.Tx, nil
}

func embeddedStored(db *sqlx.DB, holder *struct{ tx *sql.Tx }) error {
	tx, err := db.Beginx()
	if err != nil {
		return err
	}
	holder.tx = tx.Tx
	return nil
}

func embeddedMethodValue(db *sqlx.DB) error {
	tx, err := db.Beginx()
	if err != nil {
		return err
	}
	commit := tx.Tx.Commit
	return commit()
}

func unsafeAlias(db *sqlx.DB) error {
	tx, err := db.Beginx()
	if err != nil {
		return err
	}
	unsafe := tx.Unsafe()
	defer unsafe.Rollback()
	return nil
}

func unsafeCommit(db *sqlx.DB) error {
	tx, err := db.Beginx()
	if err != nil {
		return err
	}
	return tx.Unsafe().Commit()
}

func unsafeReassigned(db *sqlx.DB) error {
	tx, err := db.Beginx()
	if err != nil {
		return err
	}
	tx = tx.Unsafe()
	return tx.Commit()
}

func mustBeginCommitted(ctx context.Context, db *sqlx.DB) error {
	tx := db.MustBeginTx(ctx, nil)
	defer tx.Rollback()
	if err := tx.Get(nil, "select 1"); err != nil {
		return err
	}
	return tx.Commit()
}

func embeddedSent(db *sqlx.DB, transactions chan<- *sql.Tx) error {
	tx, err := db.Beginx()
	if err != nil {
		return err
	}
	transactions <- tx.Tx
	return nil
}

func passedAsQueryArgument(db *sqlx.DB) error {
	tx, err := db.Beginx()
	if err != nil {
		return err
	}
	return sqlx.Get(nil, nil, "select ?", 1, tx)
}

func mustBeginUntracked(db *sqlx.DB, holder *struct{ tx *sqlx.Tx }) error {
	_ = db.MustBegin()
	holder.tx = db.MustBegin()
	return nil
}

func mustBeginUnreachable(db *sqlx.DB) error {
	return nil
	tx := db.MustBegin()
	return tx.Get(nil, "select 1")
}

func mustBeginInLoop(db *sqlx.DB, rows []string) error {
	for _, row := range rows {
		tx := db.MustBegin()
		if _, err := tx.Exec(row); err != nil {
			_ = tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}
`
	root := networkTransactionModule(t, input)
	got := diagnosticFunctions(t, input, root, "sql-transaction-not-completed")
	want := []string{
		"neverCompleted",
		"neverCompletedContext",
		"mustBeginNeverCompleted",
		"borrowedByPackageFunction",
		"embeddedBorrowedByPackageFunction",
		// A variadic query argument is not the query interface; the stub
		// sqlx module's effect summary shows Get keeps nothing.
		"passedAsQueryArgument",
	}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("sql-transaction-not-completed functions = %v, want %v", got, want)
	}
}

func TestSQLTransactionUsedAfterCompletionFollowsSQLXTransactions(t *testing.T) {
	t.Parallel()

	// The package imports sqlx but not database/sql, so the rule must not
	// depend on a direct database/sql import.
	input := `package sample

import (
	"context"

	"github.com/jmoiron/sqlx"
)

func promotedExecAfterCommit(db *sqlx.DB) error {
	tx, err := db.Beginx()
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	_, err = tx.Exec("select 1")
	return err
}

func sqlxMethodAfterRollback(ctx context.Context, db *sqlx.DB) error {
	tx, err := db.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	_ = tx.Rollback()
	return tx.Get(nil, "select 1")
}

func methodAfterEmbeddedCommit(db *sqlx.DB) error {
	tx, err := db.Beginx()
	if err != nil {
		return err
	}
	_ = tx.Tx.Commit()
	return tx.Select(nil, "select 1")
}

func packageFunctionAfterCommit(db *sqlx.DB) error {
	tx, err := db.Beginx()
	if err != nil {
		return err
	}
	_ = tx.Commit()
	return sqlx.Get(tx, nil, "select 1")
}

func mustBeginExecAfterCommit(db *sqlx.DB) error {
	tx := db.MustBegin()
	_ = tx.Commit()
	_, err := tx.Exec("select 1")
	return err
}

func unsafeCommitThenExec(db *sqlx.DB) error {
	tx, err := db.Beginx()
	if err != nil {
		return err
	}
	_ = tx.Unsafe().Commit()
	_, err = tx.Exec("select 1")
	return err
}

func queryBeforeCommit(db *sqlx.DB) error {
	tx, err := db.Beginx()
	if err != nil {
		return err
	}
	if err := tx.Get(nil, "select 1"); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}

func localHelpersAfterCommit(db *sqlx.DB) string {
	tx, err := db.Beginx()
	if err != nil {
		return ""
	}
	_ = tx.Commit()
	_ = tx.Unsafe()
	return tx.Rebind("select ?")
}

func mustBeginPerIteration(db *sqlx.DB, rows []string) error {
	for _, row := range rows {
		tx := db.MustBegin()
		if _, err := tx.Exec(row); err != nil {
			_ = tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}
`
	root := networkTransactionModule(t, input)
	got := diagnosticFunctions(t, input, root, "sql-transaction-used-after-completion")
	want := []string{
		"promotedExecAfterCommit",
		"sqlxMethodAfterRollback",
		"methodAfterEmbeddedCommit",
		"packageFunctionAfterCommit",
		"mustBeginExecAfterCommit",
		"unsafeCommitThenExec",
	}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("sql-transaction-used-after-completion functions = %v, want %v", got, want)
	}
}

func TestStatementOutsideTransactionFollowsSQLXTransactions(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"github.com/jmoiron/sqlx"
)

func poolGetWhileOpen(db *sqlx.DB) error {
	tx, err := db.Beginx()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := db.Get(nil, "select 1"); err != nil {
		return err
	}
	return tx.Commit()
}

func promotedPoolExecWhileOpen(db *sqlx.DB) error {
	tx := db.MustBegin()
	defer tx.Rollback()
	if _, err := db.Exec("select 1"); err != nil {
		return err
	}
	return tx.Commit()
}

func transactionStatements(db *sqlx.DB) error {
	tx, err := db.Beginx()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := tx.Get(nil, "select 1"); err != nil {
		return err
	}
	return tx.Commit()
}

func poolAfterEmbeddedCommit(db *sqlx.DB) error {
	tx, err := db.Beginx()
	if err != nil {
		return err
	}
	if err := tx.Tx.Commit(); err != nil {
		return err
	}
	return db.Get(nil, "select 1")
}
`
	root := networkTransactionModule(t, input)
	got := diagnosticFunctions(t, input, root, "statement-outside-transaction")
	want := []string{"poolGetWhileOpen", "promotedPoolExecWhileOpen"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("statement-outside-transaction functions = %v, want %v", got, want)
	}
}
