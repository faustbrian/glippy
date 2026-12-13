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

// TestUseAfterEndRulesIgnoreReboundHelperParameters covers the rules that
// add a report after a helper ends a value. A helper that reassigns its
// parameter before ending it may end another value, so its caller stays
// silent, while a helper that ends its own parameter still reports.
func TestUseAfterEndRulesIgnoreReboundHelperParameters(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "go.mod"), "module example.com/rebound\n\ngo 1.26.0\n")
	writeFixture(
		t,
		filepath.Join(root, "helper", "helper.go"),
		`package helper

import (
	"database/sql"
	"io"
)

func Close(closer io.Closer) { _ = closer.Close() }
func CloseOther(closer io.Closer, other io.Closer) {
	closer = other
	_ = closer.Close()
}

func Rollback(transaction *sql.Tx) { _ = transaction.Rollback() }
func RollbackOther(transaction *sql.Tx, other *sql.Tx) {
	transaction = other
	_ = transaction.Rollback()
}

func CloseBody(body io.ReadCloser) { _ = body.Close() }
func CloseBodyOther(body io.ReadCloser, other io.ReadCloser) {
	body = other
	_ = body.Close()
}
`,
	)
	path := filepath.Join(root, "sample.go")
	sample := `package sample

import (
	"database/sql"
	"io"
	"net/http"
	"os"

	"example.com/rebound/helper"
)

func closed() error {
	file, err := os.Open("input")
	if err != nil { return err }
	helper.Close(file)
	_, err = file.Read(nil) // want resource-used-after-close
	return err
}

func closedOther(other io.Closer) error {
	file, err := os.Open("input")
	if err != nil { return err }
	helper.CloseOther(file, other)
	_, err = file.Read(nil)
	if err != nil { return err }
	return file.Close()
}

func rolledBack(database *sql.DB) error {
	transaction, err := database.Begin()
	if err != nil { return err }
	helper.Rollback(transaction)
	_, err = transaction.Exec("SELECT 1") // want sql-transaction-used-after-completion
	return err
}

func rolledBackOther(database *sql.DB, other *sql.Tx) error {
	transaction, err := database.Begin()
	if err != nil { return err }
	helper.RollbackOther(transaction, other)
	_, err = transaction.Exec("SELECT 1")
	if err != nil { return err }
	return transaction.Commit()
}

func closedBody() error {
	response, err := http.Get("https://example.test")
	if err != nil { return err }
	helper.CloseBody(response.Body)
	_, err = io.ReadAll(response.Body) // want http-response-body-used-after-close
	return err
}

func closedOtherBody(other io.ReadCloser) error {
	response, err := http.Get("https://example.test")
	if err != nil { return err }
	helper.CloseBodyOther(response.Body, other)
	_, err = io.ReadAll(response.Body)
	if err != nil { return err }
	return response.Body.Close()
}
`
	writeFixture(t, path, sample)
	want := make(map[string][]int)
	for index, line := range strings.Split(sample, "\n") {
		if _, rule, found := strings.Cut(line, "// want "); found {
			want[rule] = append(want[rule], index + 1)
		}
	}

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	overrides := map[string]rules.Severity{
		"resource-not-closed": rules.SeverityWarn,
		"sql-transaction-not-completed": rules.SeverityWarn,
		"http-response-body-not-closed": rules.SeverityWarn,
	}
	for rule := range want {
		overrides[rule] = rules.SeverityWarn
	}
	result, err := runFixturePackages(
		context.Background(),
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: overrides,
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
	if len(result.Files) != 1 || result.Files[0].Path != path {
		t.Fatalf("rebound helper source ownership = %#v", result.Files)
	}
	physical, found := result.Sources.Lookup(path)
	if !found {
		t.Fatal("analyzed source is missing")
	}
	got := make(map[string][]int)
	for _, diagnostic := range result.Files[0].Diagnostics {
		position, valid := physical.Position(diagnostic.Range.Start)
		if !valid {
			t.Fatalf("diagnostic has invalid range: %#v", diagnostic)
		}
		got[diagnostic.RuleID] = append(got[diagnostic.RuleID], position.Line)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("rebound helper diagnostics = %#v, want %#v", got, want)
	}
}
