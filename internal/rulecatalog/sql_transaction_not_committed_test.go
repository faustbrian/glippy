package rulecatalog_test

import (
	"context"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

const sqlTransactionNotCommittedFixture = `package sample

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"sort"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jmoiron/sqlx"
)

var errStale = errors.New("stale")

const setTimeout = "SET LOCAL statement_timeout = 1000"

func commitHelper(tx *sql.Tx) error { return tx.Commit() }

func readHelper(tx *sql.Tx) error {
	_, err := tx.Query("select 1")
	return err
}

func publish() error { return nil }

func deferredRollbackNeverCommits(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	defer log.Print("done")
	if _, err := tx.Exec("insert"); err != nil {
		return err
	}
	return nil
}

func returnsExecError(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, err = tx.Exec("insert")
	return err
}

func pgxNeverCommits(ctx context.Context, pool *pgxpool.Pool) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, "insert"); err != nil {
		return err
	}
	if err := publish(); err != nil {
		return fmt.Errorf("publish: %w", err)
	}
	return nil
}

func sqlxNeverCommits(db *sqlx.DB) (int, error) {
	tx, err := db.Beginx()
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec("insert"); err != nil {
		return 0, err
	}
	return 1, nil
}

func mustBeginNeverCommits(db *sqlx.DB) {
	tx := db.MustBegin()
	defer tx.Rollback()
	_, _ = tx.Exec("insert")
}

func embeddedRollbackOnly(db *sqlx.DB) error {
	tx, err := db.Beginx()
	if err != nil {
		return err
	}
	defer tx.Tx.Rollback()
	_, _ = tx.Unsafe().Exec("insert")
	return nil
}

func errorAfterCommit(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec("insert"); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if err := publish(); err != nil {
		return fmt.Errorf("publish: %w", err)
	}
	return nil
}

func sentinelAfterCommit(ctx context.Context, conn *pgx.Conn, stale bool) error {
	tx, err := conn.Begin(ctx)
	if err != nil {
		return err
	}
	_, _ = tx.Exec(ctx, "update")
	err = tx.Commit(ctx)
	if err != nil {
		return err
	}
	if stale {
		return errStale
	}
	return nil
}

func droppedCommit(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	if _, err := tx.Exec("insert"); err != nil {
		_ = tx.Rollback()
		return err
	}
	tx.Commit()
	return nil
}

func blankCommit(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	_, _ = tx.Exec("insert")
	_ = tx.Commit()
	return nil
}

func deferredCommit(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Commit()
	_, err = tx.Exec("insert")
	return err
}

func insertReturning(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var id int
	err = tx.QueryRow("INSERT INTO t DEFAULT VALUES RETURNING id").Scan(&id)
	return err
}

func loopWithoutCommit(db *sql.DB, values []string) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, value := range values {
		if _, err := tx.Exec("insert", value); err != nil {
			return err
		}
	}
	return nil
}

func canonical(ctx context.Context, db *sql.DB) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec("insert"); err != nil {
		return err
	}
	return tx.Commit()
}

func explicitRollback(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	if _, err := tx.Exec("insert"); err != nil && !errors.Is(err, sql.ErrNoRows) {
		tx.Rollback()
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}

func commitFailureLogged(db *sql.DB) {
	tx, err := db.Begin()
	if err != nil {
		return
	}
	defer tx.Rollback()
	if _, err := tx.Exec("insert"); err != nil {
		log.Print(err)
		return
	}
	if err := tx.Commit(); err != nil {
		log.Print(err)
	}
}

func pgxBeginFunc(ctx context.Context, conn *pgx.Conn) error {
	return pgx.BeginFunc(ctx, conn, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, "insert")
		return err
	})
}

func pgxBeginTxFunc(ctx context.Context, conn *pgx.Conn) error {
	return pgx.BeginTxFunc(ctx, conn, pgx.TxOptions{}, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, "insert")
		return err
	})
}

func helperCommits(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec("insert"); err != nil {
		return err
	}
	return commitHelper(tx)
}

func helperCommitsChecked(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	_, _ = tx.Exec("insert")
	if err := commitHelper(tx); err != nil {
		return err
	}
	return nil
}

func returnedToCaller(db *sql.DB) (*sql.Tx, error) {
	tx, err := db.Begin()
	if err != nil {
		return nil, err
	}
	if _, err := tx.Exec("insert"); err != nil {
		_ = tx.Rollback()
		return nil, err
	}
	return tx, nil
}

func storedInField(db *sql.DB, holder *struct{ tx *sql.Tx }) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	_, _ = tx.Exec("insert")
	holder.tx = tx
	return nil
}

func passedToUnknown(db *sql.DB, finish func(*sql.Tx)) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, _ = tx.Exec("insert")
	finish(tx)
	return nil
}

func deferredClosureCommits(db *sql.DB) (err error) {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
			return
		}
		err = tx.Commit()
	}()
	_, err = tx.Exec("insert")
	return err
}

func readOnly(db *sql.DB, wanted bool) (bool, error) {
	tx, err := db.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(setTimeout); err != nil {
		return false, err
	}
	if err := readHelper(tx); err != nil {
		return false, err
	}
	var found bool
	if err := tx.QueryRow("select true").Scan(&found); err != nil {
		return false, err
	}
	return found == wanted, nil
}

func nothingToDo(db *sql.DB, skip bool) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if skip {
		return nil
	}
	if _, err := tx.Exec("insert"); err != nil {
		return err
	}
	return tx.Commit()
}

func rolledBackOnPurpose(db *sql.DB, dryRun bool) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	if _, err := tx.Exec("insert"); err != nil {
		_ = tx.Rollback()
		return err
	}
	if dryRun {
		return tx.Rollback()
	}
	return tx.Commit()
}

func swallowedWriteFailure(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec("insert"); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		return err
	}
	return tx.Commit()
}

func commitErrorReturned(db *sql.DB) (int, error) {
	tx, err := db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	if _, err := tx.Exec("insert"); err != nil {
		return 0, err
	}
	if err = tx.Commit(); err != nil {
		return 0, fmt.Errorf("commit: %w", err)
	}
	return 1, nil
}

func commitInCondition(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	_, _ = tx.Exec("insert")
	if tx.Commit() != nil {
		return errStale
	}
	return nil
}

func sqlxCanonical(db *sqlx.DB) error {
	tx := db.MustBegin()
	defer tx.Rollback()
	_, _ = tx.Exec("insert")
	return tx.Tx.Commit()
}

type failure struct{}

func (failure) Error() string { return "failure" }

func count() (int, error) { return 0, nil }

func ready() bool { return true }

func variableQuery(db *sql.DB, query string, values []string) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	sort.Slice(values, func(i, j int) bool { return values[i] < values[j] })
	if len(values) == 0 {
		return nil
	}
	if _, err := tx.Exec(query); nil != err {
		return err
	}
	return nil
}

func copyWithoutCommit(ctx context.Context, pool *pgxpool.Pool, rows [][]any) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	_, err = tx.CopyFrom(ctx, []string{"id"}, rows)
	if err == nil {
		return nil
	}
	return err
}

func namedResult(db *sql.DB) (err error) {
	tx, err := db.Begin()
	if err != nil {
		return
	}
	defer tx.Rollback()
	_, err = tx.Exec("insert")
	return
}

func tupleReturn(db *sql.DB) (int, error) {
	tx, err := db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	_, _ = tx.Exec("insert")
	return count()
}

func commitErrorReused(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	_, _ = tx.Exec("insert")
	err = tx.Commit()
	if err != nil {
		return err
	}
	err = publish()
	if err != nil {
		return err
	}
	return nil
}

func twoCommitPaths(db *sql.DB, fast bool) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	_, _ = tx.Exec("insert")
	if fast {
		err = tx.Commit()
	} else {
		_ = tx.Commit()
	}
	return errStale
}

func literalAfterCommit(db *sql.DB, kind int) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	_, _ = tx.Exec("insert")
	if err := tx.Commit(); err != nil {
		return err
	}
	switch kind {
	case 1:
		return failure{}
	case 2:
		return &failure{}
	}
	return nil
}

func unprovenAfterCommit(db *sql.DB, hook func() error, failures []error, limit *int, holder *struct{ err error }) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	_, _ = tx.Exec("insert")
	if err := tx.Commit(); err != nil {
		return err
	}
	if limit != nil || !ready() {
		return nil
	}
	if errors.Is(hook(), errStale) {
		return nil
	}
	if holder != nil {
		return holder.err
	}
	if len(failures) > 0 {
		return failures[0]
	}
	return hook()
}

func readThenNotFound(db *sql.DB) (string, error) {
	tx, err := db.Begin()
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	var name string
	scanErr := tx.QueryRow("select name").Scan(&name)
	if err := tx.Commit(); err != nil {
		return "", err
	}
	if errors.Is(scanErr, sql.ErrNoRows) {
		return "", errStale
	}
	return name, scanErr
}

func qualifiedSentinel(db *sql.DB, missing bool) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec("update"); err != nil {
		return err
	}
	if missing {
		return sql.ErrNoRows
	}
	return tx.Commit()
}

func helperFailure(db *sql.DB, values []string) error {
	failure := func() error { return errStale }
	tx, err := db.Begin()
	if err != nil {
		return failure()
	}
	defer tx.Rollback()
	for _, value := range values {
		if _, err := tx.Exec("insert", value); err != nil {
			return failure()
		}
		if value == "" {
			return failure()
		}
	}
	if len(values) > 3 {
		return errors.Join(errStale, failure())
	}
	return tx.Commit()
}

func deferredHelper(db *sql.DB, finish func(*sql.Tx)) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer finish(tx)
	_, _ = tx.Exec("insert")
	return nil
}

func committedInLiteral(db *sql.DB, retry func(func() error) error) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	_, _ = tx.Exec("insert")
	return retry(func() error { return tx.Commit() })
}
`

func TestSQLTransactionNotCommittedReportsUncommittedSuccessAndCommittedFailure(t *testing.T) {
	t.Parallel()

	root := networkTransactionModule(t, sqlTransactionNotCommittedFixture)
	names := diagnosticFunctions(
		t,
		sqlTransactionNotCommittedFixture,
		root,
		"sql-transaction-not-committed",
	)
	expected := []string{
		"deferredRollbackNeverCommits",
		"returnsExecError",
		"pgxNeverCommits",
		"sqlxNeverCommits",
		"mustBeginNeverCommits",
		"embeddedRollbackOnly",
		"errorAfterCommit",
		"sentinelAfterCommit",
		"droppedCommit",
		"blankCommit",
		"deferredCommit",
		"insertReturning",
		"loopWithoutCommit",
		"variableQuery",
		"copyWithoutCommit",
		"namedResult",
		"commitErrorReused",
		"twoCommitPaths",
		"twoCommitPaths",
		"literalAfterCommit",
		"literalAfterCommit",
	}
	if !reflect.DeepEqual(names, expected) {
		t.Fatalf("sql-transaction-not-committed functions = %#v, want %#v", names, expected)
	}
}

func TestSQLTransactionNotCommittedMessages(t *testing.T) {
	t.Parallel()

	root := networkTransactionModule(t, sqlTransactionNotCommittedFixture)
	result := runTransactionRule(t, root, "sql-transaction-not-committed")
	messages := make(map[string]string)
	for _, file := range result.Files {
		for _, diagnostic := range file.Diagnostics {
			text := sqlTransactionNotCommittedFixture[diagnostic.
				Range.
				Start:diagnostic.Range.End]
			messages[text] += diagnostic.Message + "\n"
			if diagnostic.Help == "" || len(diagnostic.Fixes) != 0 {
				t.Fatalf("diagnostic = %#v", diagnostic)
			}
		}
	}
	for text, fragment := range
		map[string]string{
			"return nil": "is not committed before this return",
			"return err": "is not committed before this return",
			"return fmt.Errorf(\"publish: %w\", err)": "is committed before this return reports an error",
			"return errStale": "is committed before this return reports an error",
			"tx.Commit()": "drops the error",
			"}": "is not committed before this return",
		} {
		if !strings.Contains(messages[text], fragment) {
			t.Fatalf("message for %q = %q, want %q", text, messages[text], fragment)
		}
	}
}

func TestSQLTransactionNotCommittedMetadata(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	metadata, found := registry.Metadata("sql-transaction-not-committed")
	if !found ||
		metadata.DefaultSeverity != rules.SeverityWarn ||
		!reflect.DeepEqual(metadata.Presets, []rules.Preset{rules.PresetCorrectness}) ||
		metadata.Requirement != rules.RequireControlFlow ||
		!metadata.RequiresEffectFacts ||
		len(metadata.KnownLimitations) == 0 ||
		metadata.MinimumGoVersion != "1.25" {
		t.Fatalf(
			"sql-transaction-not-committed metadata = %#v, found = %v",
			metadata,
			found,
		)
	}
	completed, found := registry.Metadata("sql-transaction-not-completed")
	if !found {
		t.Fatal("sql-transaction-not-completed is not registered")
	}
	for _, example := range completed.Examples {
		if !strings.Contains(example.Correct, "Commit") {
			t.Fatalf(
				"sql-transaction-not-completed example %q never commits",
				example.Title,
			)
		}
	}
}

func TestSQLTransactionNotCommittedBoundsPathStates(t *testing.T) {
	t.Parallel()

	swallowed := strings.Repeat(
		"\tif err := publish(); err != nil {\n\t\tlog.Print(err)\n\t}\n",
		20,
	)
	longLived := ""
	for index := range 20 {
		longLived += fmt.Sprintf(
			"\tfailure%d := publish()\n\tif failure%d != nil {\n\t\tlog.Print(failure%d)\n\t}\n",
			index,
			index,
			index,
		)
	}
	checked := strings.Repeat(
		"\tif err := publish(); err != nil {\n\t\tlog.Print(err)\n\t}\n",
		70,
	)
	input := "package sample\n\nimport (\n\t\"database/sql\"\n\t\"fmt\"\n\t\"log\"\n)\n\nfunc publish() error { return nil }\n\n" +
		"func manyPaths(db *sql.DB) error {\n\ttx, err := db.Begin()\n\tif err != nil {\n\t\treturn err\n\t}\n\tdefer tx.Rollback()\n\t_, _ = tx.Exec(\"insert\")\n" +
		swallowed +
		"\treturn nil\n}\n\n" +
		"func manyErrors(db *sql.DB) error {\n\ttx, err := db.Begin()\n\tif err != nil {\n\t\treturn err\n\t}\n\tdefer tx.Rollback()\n\t_, _ = tx.Exec(\"insert\")\n\tif err := tx.Commit(); err != nil {\n\t\treturn err\n\t}\n" +
		checked +
		"\treturn fmt.Errorf(\"late\")\n}\n\n" +
		"func manyLongLived(db *sql.DB) error {\n\ttx, err := db.Begin()\n\tif err != nil {\n\t\treturn err\n\t}\n\tdefer tx.Rollback()\n\t_, _ = tx.Exec(\"insert\")\n\ttx.Commit()\n" +
		longLived +
		"\treturn nil\n}\n"
	root := networkTransactionModule(t, input)
	names := diagnosticFunctions(t, input, root, "sql-transaction-not-committed")
	if !reflect.DeepEqual(names, []string{"manyPaths", "manyErrors", "manyLongLived"}) {
		t.Fatalf("sql-transaction-not-committed functions = %#v", names)
	}
}

const sqlTransactionNotCommittedReviewFixture = `package sample

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var errStale = errors.New("stale")

func publish() error { return nil }

func wrappedFailure(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.Exec("insert"); err != nil {
		err = fmt.Errorf("save: %w", err)
		return err
	}
	return tx.Commit()
}

func sentinelReassigned(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.Exec("insert"); err != nil {
		err = errStale
		return err
	}
	return tx.Commit()
}

func namedBareFailure(db *sql.DB) (err error) {
	tx, err := db.Begin()
	if err != nil {
		return
	}
	defer tx.Rollback()
	if _, err = tx.Exec("insert"); err != nil {
		err = fmt.Errorf("save: %w", err)
		return
	}
	return tx.Commit()
}

func tenantScoped(db *sql.DB, tenant string) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec("SET LOCAL app.tenant = '" + tenant + "'"); err != nil {
		return err
	}
	if _, err := tx.Exec(fmt.Sprintf("SELECT set_config('app.tenant', %q, true)", tenant)); err != nil {
		return err
	}
	return nil
}

func dynamicUpdate(db *sql.DB, value string) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec("UPDATE t SET a = " + value); err != nil {
		return err
	}
	return nil
}

func dynamicFormat(db *sql.DB, table string) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(fmt.Sprintf("DELETE FROM %s", table)); err != nil {
		return err
	}
	return nil
}

func failureRecorded(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	procErr := publish()
	if procErr != nil {
		if _, err := tx.Exec("insert failure"); err != nil {
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
		return procErr
	}
	if _, err := tx.Exec("insert"); err != nil {
		return err
	}
	return tx.Commit()
}

func failureAfterRecordedCommit(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	procErr := publish()
	if procErr != nil {
		if _, err := tx.Exec("insert failure"); err != nil {
			_ = tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
		return fmt.Errorf("process: %w", procErr)
	}
	return tx.Rollback()
}

func lateFailureAfterCommit(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	procErr := publish()
	_, _ = tx.Exec("insert")
	if err := tx.Commit(); err != nil {
		return err
	}
	if procErr != nil {
		return fmt.Errorf("process: %w", procErr)
	}
	return errors.New("late")
}

func errorSwitch(db *sql.DB, kind string) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, err = tx.Exec("insert")
	switch kind {
	case "skip":
		return err
	}
	return tx.Commit()
}

func seedForTest(tb testing.TB, db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, _ = tx.Exec("insert")
	return nil
}

func batchWithoutCommit(ctx context.Context, pool *pgxpool.Pool) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	results := tx.SendBatch(ctx, &pgx.Batch{})
	if err := results.Close(); err != nil {
		return err
	}
	return nil
}

func switchedError(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, err = tx.Exec("insert")
	switch err {
	case nil:
	default:
		return err
	}
	return tx.Commit()
}

func switchedNil(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, err = tx.Exec("insert")
	switch err {
	case errStale:
		return err
	case nil:
		return err
	}
	return tx.Commit()
}

func noRollbackAtAll(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	_, _ = tx.Exec("insert")
	return nil
}
`

func TestSQLTransactionNotCommittedReviewShapes(t *testing.T) {
	t.Parallel()

	root := networkTransactionModule(t, sqlTransactionNotCommittedReviewFixture)
	names := diagnosticFunctions(
		t,
		sqlTransactionNotCommittedReviewFixture,
		root,
		"sql-transaction-not-committed",
	)
	expected := []string{
		"dynamicUpdate",
		"dynamicFormat",
		"lateFailureAfterCommit",
		"lateFailureAfterCommit",
		"errorSwitch",
		"batchWithoutCommit",
		"switchedNil",
	}
	if !reflect.DeepEqual(names, expected) {
		t.Fatalf("sql-transaction-not-committed functions = %#v, want %#v", names, expected)
	}
}

func TestSQLTransactionNotCommittedSkipsTestFiles(t *testing.T) {
	t.Parallel()

	shape := "\ttx, err := s.db.Begin()\n\tif err != nil {\n\t\treturn err\n\t}\n\tdefer tx.Rollback()\n\t_, _ = tx.Exec(\"insert\")\n\treturn nil\n}\n"
	root := networkTransactionModule(
		t,
		"package sample\n\nimport \"database/sql\"\n\ntype store struct{ db *sql.DB }\n\nfunc (s store) save() error {\n" +
			shape,
	)
	writeFixture(
		t,
		filepath.Join(root, "sample", "sample_test.go"),
		"package sample\n\nfunc (s store) seed() error {\n" + shape,
	)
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
				"sql-transaction-not-committed": rules.SeverityWarn,
			},
			SourceGoVersion: "go1.25",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"./sample/..."},
			Tests: true,
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	paths := make([]string, 0)
	for _, file := range result.Files {
		for range file.Diagnostics {
			paths = append(paths, filepath.Base(file.Path))
		}
	}
	if !reflect.DeepEqual(paths, []string{"sample.go"}) {
		t.Fatalf("sql-transaction-not-committed files = %#v", paths)
	}
}
