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

// TestTransactionRulesReadShortCircuitCompletionsAsConditional covers a
// Commit on the right of && or ||, directly or in a helper, which runs
// only on some paths, so the transaction may stay open: it is reported
// as not completed, and a pool statement after it as outside the
// transaction. A Commit on the left runs on every path.
func TestTransactionRulesReadShortCircuitCompletionsAsConditional(t *testing.T) {
	t.Parallel()

	input := `package sample

import "database/sql"

func work() error { return nil }

func finish(tx *sql.Tx, err error) bool { return err == nil && tx.Commit() == nil }

func finishFirst(tx *sql.Tx, err error) bool { return tx.Commit() == nil && err == nil }

func helperCommit(db *sql.DB) bool {
	tx, err := db.Begin()
	if err != nil { return false }
	return finish(tx, work())
}

func helperCommitFirst(db *sql.DB) bool {
	tx, err := db.Begin()
	if err != nil { return false }
	return finishFirst(tx, work())
}

func directCommit(db *sql.DB, ok bool) bool {
	tx, err := db.Begin()
	if err != nil { return false }
	return ok && tx.Commit() == nil
}

func directCommitFirst(db *sql.DB, ok bool) bool {
	tx, err := db.Begin()
	if err != nil { return false }
	return tx.Commit() == nil || ok
}

func statementAfter(db *sql.DB, ok bool) error {
	tx, err := db.Begin()
	if err != nil { return err }
	defer tx.Rollback()
	_ = ok && tx.Commit() == nil
	_, err = db.Exec("after conditional commit")
	return err
}

func statementAfterFirst(db *sql.DB, ok bool) error {
	tx, err := db.Begin()
	if err != nil { return err }
	defer tx.Rollback()
	_ = tx.Commit() == nil && ok
	_, err = db.Exec("after commit")
	return err
}
`
	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/shortcircuittransaction\n\ngo 1.26.0\n",
	)
	writeFixture(t, filepath.Join(root, "sample.go"), input)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	result, err := runFixturePackages(
		context.Background(),
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{
				"sql-transaction-not-completed": rules.SeverityWarn,
				"statement-outside-transaction": rules.SeverityWarn,
			},
			SourceGoVersion: "go1.26",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	at := func(function, text string) int {
		start := strings.Index(input, function)
		return start + strings.Index(input[start:], text)
	}
	want := map[int]string{
		at("func helperCommit(", "tx, err"): "sql-transaction-not-completed",
		at("func directCommit(", "tx, err"): "sql-transaction-not-completed",
		at("func statementAfter(", "db.Exec"): "statement-outside-transaction",
	}
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != len(want) {
		t.Fatalf("short-circuit transaction diagnostics = %#v", result)
	}
	for _, diagnostic := range result.Files[0].Diagnostics {
		if want[diagnostic.Range.Start] != diagnostic.RuleID {
			t.Fatalf("short-circuit transaction diagnostic = %#v", diagnostic)
		}
		delete(want, diagnostic.Range.Start)
	}
	if len(want) != 0 {
		t.Fatalf("missing short-circuit transaction diagnostics = %#v", want)
	}
}
