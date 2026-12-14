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

func TestResourceNotClosedReportsUnreleasedLocalClosers(t *testing.T) {
	t.Parallel()

	input := `package sample

import "os"

type customCommand struct{}

func (*customCommand) StdoutPipe() (*os.File, error) {
	return os.Open("input")
}

func bad() error {
	file, err := os.Open("input")
	if err != nil { return err }
	_ = file.Name()
	return nil
}

func badFallthrough() {
	file, _ := os.Open("input")
	_ = file.Name()
}

func badCustomPipe(command *customCommand) error {
	file, err := command.StdoutPipe()
	if err != nil { return err }
	_ = file.Name()
	return nil
}

func goodDefer() error {
	file, err := os.Open("input")
	if err != nil { return err }
	defer file.Close()
	return nil
}

func goodExplicit() error {
	file, err := os.Open("input")
	if err != nil { return err }
	return file.Close()
}

func partialClose(closeFile bool) error {
	file, err := os.Open("input")
	if err != nil { return err }
	if closeFile { return file.Close() }
	return nil
}

func completedBranches(closeFile bool) error {
	file, err := os.Open("input")
	if err != nil { return err }
	if closeFile { return file.Close() }
	consume(file)
	return nil
}

func overwritten() error {
	file, err := os.Open("input")
	if err != nil { return err }
	file, err = os.Open("replacement")
	if err != nil { return err }
	defer file.Close()
	return nil
}

func transfer() (*os.File, error) {
	file, err := os.Open("input")
	if err != nil { return nil, err }
	return file, nil
}

func pass() error {
	file, err := os.Open("input")
	if err != nil { return err }
	consume(file)
	return nil
}

func nilResult() error {
	file, err := os.Open("input")
	if err != nil { return err }
	if file == nil { return nil }
	return file.Close()
}

func reversedNilResult() error {
	file, err := os.Open("input")
	if err != nil { return err }
	if nil == file { return nil }
	return file.Close()
}

func nilResultUnreleased() error {
	file, err := os.Open("input")
	if err != nil { return err }
	if file == nil { return nil }
	_ = file.Name()
	return nil
}

func nonNilResult() error {
	file, err := os.Open("input")
	if err != nil { return err }
	if file != nil { return file.Close() }
	return nil
}

func explicitElseResult() error {
	file, err := os.Open("input")
	if err != nil { return err }
	if file != nil { return file.Close() } else { return nil }
}

func nonNilResultUnreleased() error {
	file, err := os.Open("input")
	if err != nil { return err }
	if file != nil { _ = file.Name() }
	return nil
}

func consume(*os.File) {}
`
	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/resourcenotclosed\n\ngo 1.25.0\n",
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
				"resource-not-closed": rules.SeverityWarn,
			},
			SourceGoVersion: "go1.25",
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
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 9 {
		t.Fatalf("resource-not-closed result = %#v", result)
	}
	expected := []struct {
		function string
		acquisition string
	}{
		{function: "func bad()", acquisition: "file, err := os.Open"},
		{function: "func badFallthrough()", acquisition: "file, _ := os.Open"},
		{function: "func badCustomPipe(", acquisition: "file, err := command.StdoutPipe"},
		{function: "func partialClose(", acquisition: "file, err := os.Open"},
		{function: "func completedBranches(", acquisition: "file, err := os.Open"},
		{function: "func overwritten()", acquisition: "file, err := os.Open"},
		{function: "func pass()", acquisition: "file, err := os.Open"},
		{function: "func nilResultUnreleased()", acquisition: "file, err := os.Open"},
		{function: "func nonNilResultUnreleased()", acquisition: "file, err := os.Open"},
	}
	expectedStarts := make(map[int]bool, len(expected))
	for index, location := range expected {
		functionStart := strings.Index(input, location.function)
		if functionStart < 0 {
			t.Fatalf("missing function %d", index)
		}
		relative := strings.Index(input[functionStart:], location.acquisition)
		if relative < 0 {
			t.Fatalf("missing acquisition %d", index)
		}
		expectedStarts[functionStart + relative] = true
	}
	for index, diagnostic := range result.Files[0].Diagnostics {
		start := diagnostic.Range.Start
		if diagnostic.RuleID != "resource-not-closed" ||
			diagnostic.Range.End != start + len("file") ||
			!expectedStarts[start] ||
			!strings.Contains(diagnostic.Message, "not closed") ||
			len(diagnostic.Fixes) != 0 {
			t.Fatalf("resource-not-closed diagnostic %d = %#v", index, diagnostic)
		}
		delete(expectedStarts, start)
	}
	if len(expectedStarts) != 0 {
		t.Fatalf("missing resource-not-closed ranges = %#v", expectedStarts)
	}
}

func TestResourceNotClosedReportsDatabaseSQLRowsAndStatements(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"
	"database/sql"
)

func rowsNotClosed(ctx context.Context, db *sql.DB) error {
	rows, err := db.QueryContext(ctx, "SELECT 1")
	if err != nil {
		return err
	}
	for rows.Next() {
		var n int
		if err := rows.Scan(&n); err != nil {
			return err
		}
	}
	return rows.Err()
}

func statementNotClosed(ctx context.Context, db *sql.DB) error {
	stmt, err := db.PrepareContext(ctx, "SELECT 1")
	if err != nil {
		return err
	}
	_, err = stmt.ExecContext(ctx)
	return err
}

func closed(ctx context.Context, db *sql.DB) error {
	rows, err := db.QueryContext(ctx, "SELECT 1")
	if err != nil {
		return err
	}
	defer rows.Close()
	return rows.Err()
}
`
	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "go.mod"), "module example.com/sample\n\ngo 1.25.0\n")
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
				"resource-not-closed": rules.SeverityWarn,
			},
			SourceGoVersion: "go1.25",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if err != nil || len(result.Files) != 1 {
		t.Fatalf("resource-not-closed result = %#v, %v", result, err)
	}
	diagnostics := result.Files[0].Diagnostics
	rows := strings.Index(input, "rows, err := db.QueryContext")
	stmt := strings.Index(input, "stmt, err := db.PrepareContext")
	if len(diagnostics) != 2 ||
		diagnostics[0].Range.Start != rows ||
		diagnostics[1].Range.Start != stmt {
		t.Fatalf("resource-not-closed diagnostics = %#v", diagnostics)
	}
}

func TestResourceNotClosedAcceptsDogfoodOwnershipPatterns(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/resourceownership\n\ngo 1.26.0\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "sample.go"),
		`package sample

import (
	"io"
	"os"
	"os/exec"
	"testing"
)

func methodDefer(root *os.Root) error {
	file, err := root.Open("input")
	if os.IsNotExist(err) { return err }
	if err != nil { return err }
	defer file.Close()
	_, err = file.Stat()
	return err
}

func cleanupCapture(t *testing.T) {
	store, err := os.OpenRoot(".")
	if err != nil { t.Fatal(err) }
	t.Cleanup(func() { _ = store.Close() })
}

func rejectedConstruction(t *testing.T) {
	store, err := os.OpenRoot("missing")
	if store != nil || err == nil { t.Fatal("constructor unexpectedly succeeded") }
}

func returnSuccessfulLoop(root *os.Root) (string, *os.File, error) {
	for range 10 {
		file, err := root.Open("input")
		if err == nil { return "input", file, nil }
		if !os.IsNotExist(err) { return "", nil, err }
	}
	return "", nil, os.ErrNotExist
}

func pipeTransfer() error {
	command := exec.Command("true")
	output, err := command.StdoutPipe()
	if err != nil { return err }
	if err := consume(output); err != nil { _ = output.Close(); return err }
	return command.Wait()
}

func commandOwnedPipe() error {
	command := exec.Command("true")
	output, err := command.StdoutPipe()
	if err != nil { return err }
	if err := command.Start(); err != nil { return err }
	extractErr := consume(output)
	if extractErr != nil { _ = output.Close() }
	waitErr := command.Wait()
	if extractErr != nil { return extractErr }
	return waitErr
}

func consume(io.Reader) error { return nil }
`,
	)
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
				"resource-not-closed": rules.SeverityWarn,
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
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 0 {
		t.Fatalf("resource-not-closed dogfood patterns = %#v", result)
	}
}

func TestResourceNotClosedUsesGuaranteedCleanupManagedResults(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/cleanupmanaged\n\ngo 1.26.0\n",
	)
	input := `package sample

import (
	"os"
	"testing"
)

func directManaged(t *testing.T) *os.File {
	file, _ := os.Open("input")
	_ = file.Name()
	t.Cleanup(func() { _ = file.Close() })
	return file
}

func helperManaged(t *testing.T) *os.File {
	file, _ := os.Open("input")
	t.Cleanup(func() { closeFile(file) })
	return file
}

func closeFile(file *os.File) { _ = file.Close() }

func observationOnly(t *testing.T) *os.File {
	file, _ := os.Open("input")
	t.Cleanup(func() { _ = file.Name() })
	return file
}

func conditionallyManaged(t *testing.T, closeFile bool) *os.File {
	file, _ := os.Open("input")
	t.Cleanup(func() {
		if closeFile { _ = file.Close() }
	})
	return file
}

func nilGuardedManaged(t *testing.T) *os.File {
	file, _ := os.Open("input")
	t.Cleanup(func() {
		if file != nil { _ = file.Close() }
	})
	return file
}

func nilReturnManaged(t *testing.T) *os.File {
	file, _ := os.Open("input")
	t.Cleanup(func() {
		if file == nil { return }
		_ = file.Close()
	})
	return file
}

func conditionallyRegistered(t *testing.T, register bool) *os.File {
	file, _ := os.Open("input")
	if register { t.Cleanup(func() { _ = file.Close() }) }
	return file
}

func asynchronouslyManaged(t *testing.T) *os.File {
	file, _ := os.Open("input")
	t.Cleanup(func() { go file.Close() })
	return file
}

func nestedOnly(t *testing.T) *os.File {
	file, _ := os.Open("input")
	t.Cleanup(func() { _ = func() error { return file.Close() } })
	return file
}

func replacedAfterRegistration(t *testing.T) *os.File {
	file, _ := os.Open("input")
	t.Cleanup(func() { _ = file.Close() })
	file, _ = os.Open("replacement")
	return file
}

func aliasedBeforeCleanup(t *testing.T) *os.File {
	file, _ := os.Open("input")
	alias := file
	_ = alias
	t.Cleanup(func() { _ = file.Close() })
	return file
}

func replacedDuringCleanup(t *testing.T) *os.File {
	file, _ := os.Open("input")
	t.Cleanup(func() {
		file, _ = os.Open("replacement")
		_ = file.Close()
	})
	return file
}

func replaceFile(file **os.File) { *file, _ = os.Open("replacement") }

func escapedDuringCleanup(t *testing.T) *os.File {
	file, _ := os.Open("input")
	t.Cleanup(func() {
		replaceFile(&file)
		_ = file.Close()
	})
	return file
}

func copiedTestHandle(t testing.T) *os.File {
	file, _ := os.Open("input")
	t.Cleanup(func() { _ = file.Close() })
	return file
}

func use(t *testing.T) {
	direct := directManaged(t)
	_ = direct.Name()
	helper := helperManaged(t)
	_ = helper.Name()
	observed := observationOnly(t)
	_ = observed.Name()
	conditional := conditionallyManaged(t, false)
	_ = conditional.Name()
	nilGuarded := nilGuardedManaged(t)
	_ = nilGuarded.Name()
	nilReturn := nilReturnManaged(t)
	_ = nilReturn.Name()
	registered := conditionallyRegistered(t, false)
	_ = registered.Name()
	asynchronous := asynchronouslyManaged(t)
	_ = asynchronous.Name()
	nested := nestedOnly(t)
	_ = nested.Name()
	replaced := replacedAfterRegistration(t)
	_ = replaced.Name()
	aliased := aliasedBeforeCleanup(t)
	_ = aliased.Name()
	callbackReplaced := replacedDuringCleanup(t)
	_ = callbackReplaced.Name()
	callbackEscaped := escapedDuringCleanup(t)
	_ = callbackEscaped.Name()
	copied := copiedTestHandle(*t)
	_ = copied.Name()
}
`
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
				"resource-not-closed": rules.SeverityWarn,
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
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 10 {
		t.Fatalf("cleanup-managed result diagnostics = %#v", result)
	}
	// A path on which the callback's value is proven nil needs no close,
	// so nilGuarded and nilReturn stay silent, while a close under any
	// other condition still reports conditional (DEVELOP-7561).
	want := map[int]string{
		strings.Index(input, "observed := observationOnly"): "observed",
		strings.Index(input, "conditional := conditionallyManaged"): "conditional",
		strings.Index(input, "registered := conditionallyRegistered"): "registered",
		strings.Index(input, "asynchronous := asynchronouslyManaged"): "asynchronous",
		strings.Index(input, "nested := nestedOnly"): "nested",
		strings.Index(input, "replaced := replacedAfterRegistration"): "replaced",
		strings.Index(input, "aliased := aliasedBeforeCleanup"): "aliased",
		strings.Index(
			input,
			"callbackReplaced := replacedDuringCleanup",
		): "callbackReplaced",
		strings.Index(input, "callbackEscaped := escapedDuringCleanup"): "callbackEscaped",
		strings.Index(input, "copied := copiedTestHandle"): "copied",
	}
	for _, diagnostic := range result.Files[0].Diagnostics {
		name, found := want[diagnostic.Range.Start]
		if !found || diagnostic.Range.End != diagnostic.Range.Start + len(name) {
			t.Fatalf("cleanup-managed result diagnostic = %#v", diagnostic)
		}
		delete(want, diagnostic.Range.Start)
	}
	if len(want) != 0 {
		t.Fatalf("missing cleanup-managed result diagnostics = %#v", want)
	}
}

func TestResourceNotClosedUsesImportedCleanupManagedResults(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/importedcleanup\n\ngo 1.26.0\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "helper", "helper.go"),
		`package helper

import (
	"os"
	"testing"
)

func Open(t *testing.T) *os.File {
	file, _ := os.Open("input")
	t.Cleanup(func() { closeFile(file) })
	return file
}

func closeFile(file *os.File) { _ = file.Close() }

type Resource struct{}

func (*Resource) Close() error { return nil }

func (resource *Resource) Shutdown() error { return resource.Close() }

func OpenViaReceiver(t *testing.T) *Resource {
	resource := &Resource{}
	t.Cleanup(func() { _ = resource.Shutdown() })
	return resource
}

func DelegatedOpen(t *testing.T) *os.File { return Open(t) }

func OpenTuple(t *testing.T) (*Resource, error) {
	resource := &Resource{}
	t.Cleanup(func() { _ = resource.Close() })
	return resource, nil
}

func DelegatedOpenTuple(t *testing.T) (*Resource, error) { return OpenTuple(t) }
`,
	)
	writeFixture(
		t,
		filepath.Join(root, "sample.go"),
		`package sample

import (
	"testing"

	"example.com/importedcleanup/helper"
)

func use(t *testing.T) {
	file := helper.Open(t)
	_ = file.Name()
	resource := helper.OpenViaReceiver(t)
	_ = resource
	delegated := helper.DelegatedOpen(t)
	_ = delegated.Name()
	tuple, _ := helper.DelegatedOpenTuple(t)
	_ = tuple
}
`,
	)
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
				"resource-not-closed": rules.SeverityWarn,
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
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 0 {
		t.Fatalf("imported cleanup-managed result diagnostics = %#v", result)
	}
}

func TestResourceNotClosedUsesDelegatedCleanupManagedResults(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/delegatedcleanup\n\ngo 1.26.0\n",
	)
	input := `package sample

import "testing"

type resource struct{}

func (*resource) Close() error { return nil }

func directManaged(t *testing.T) *resource {
	value := &resource{}
	t.Cleanup(func() { _ = value.Close() })
	return value
}

func directManagedTuple(t *testing.T) (*resource, error) {
	value := &resource{}
	t.Cleanup(func() { _ = value.Close() })
	return value, nil
}

func delegatedManaged(t *testing.T) *resource { return directManaged(t) }
func delegatedTwice(t *testing.T) *resource { return delegatedManaged(t) }
func delegatedTuple(t *testing.T) (*resource, error) { return directManagedTuple(t) }

func recursiveDelegated(t *testing.T, recurse bool) *resource {
	if recurse { return recursiveDelegated(t, false) }
	return directManaged(t)
}

func dynamicDelegated(t *testing.T) *resource {
	operation := directManaged
	return operation(t)
}

func mixedDelegated(t *testing.T, managed bool) *resource {
	if managed { return directManaged(t) }
	return &resource{}
}

func use(t *testing.T) {
	managed := delegatedTwice(t)
	_ = managed
	tuple, _ := delegatedTuple(t)
	_ = tuple
	recursive := recursiveDelegated(t, false)
	_ = recursive
	dynamic := dynamicDelegated(t)
	_ = dynamic
	mixed := mixedDelegated(t, false)
	_ = mixed
}
`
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
				"resource-not-closed": rules.SeverityWarn,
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
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 3 {
		t.Fatalf("delegated cleanup-managed result diagnostics = %#v", result)
	}
	want := map[int]string{
		strings.Index(input, "recursive := recursiveDelegated"): "recursive",
		strings.Index(input, "dynamic := dynamicDelegated"): "dynamic",
		strings.Index(input, "mixed := mixedDelegated"): "mixed",
	}
	for _, diagnostic := range result.Files[0].Diagnostics {
		name, found := want[diagnostic.Range.Start]
		if !found || diagnostic.Range.End != diagnostic.Range.Start + len(name) {
			t.Fatalf("delegated cleanup-managed result diagnostic = %#v", diagnostic)
		}
		delete(want, diagnostic.Range.Start)
	}
	if len(want) != 0 {
		t.Fatalf("missing delegated cleanup-managed diagnostics = %#v", want)
	}
}

func TestResourceNotClosedAcceptsNilGuardedCleanupManagedResults(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/nilguardedcleanup\n\ngo 1.26.0\n",
	)
	input := `package sample

import (
	"errors"
	"testing"
)

type pool struct{}

func (*pool) Close() error { return nil }

type Client struct {
	pool *pool
	origin string
	timeout int
}

func NewClient(fail bool) (*Client, error) {
	if fail { return nil, errors.New("unavailable") }
	return &Client{pool: &pool{}}, nil
}

func NewPartialClient(fail bool) (*Client, error) {
	if fail { return &Client{pool: &pool{}}, errors.New("partial") }
	return &Client{pool: &pool{}}, nil
}

var handshakeFails bool

func NewHandshakeClient(fail bool) (client *Client, err error) {
	defer func() {
		if err == nil && handshakeFails { err = errors.New("handshake") }
	}()
	if fail { return nil, errors.New("unavailable") }
	return &Client{pool: &pool{}}, nil
}

func (c *Client) Close() error { return c.pool.Close() }

func (c *Client) Ping() error { return nil }

func (c Client) WithOrigin(origin string) (*Client, error) {
	peer := c
	peer.origin = origin
	return &peer, nil
}

func (c *Client) WithTimeout(timeout int) (*Client, error) {
	peer := *c
	peer.timeout = timeout
	return &peer, nil
}

func (c Client) WithFreshPool() *Client {
	peer := c
	peer.pool = &pool{}
	return &peer
}

func NewOnly() *Client { return &Client{pool: &pool{}} }

type Holder struct{ Client *Client }

func NewHolder() Holder { return Holder{Client: NewOnly()} }

func managedOnly(t *testing.T) *Client {
	native := NewOnly()
	t.Cleanup(func() { _ = native.Close() })
	return native
}

func (c *Client) Fresh() *Client {
	fresh := Client{pool: &pool{}}
	return &fresh
}

func dial() (Client, error) { return Client{pool: &pool{}}, nil }

func (c *Client) DialedValue() *Client {
	peer, _ := dial()
	return &peer
}

func (_ Client) Blank() *Client {
	peer := Client{pool: &pool{}}
	return &peer
}

type Box[T any] struct {
	pool *pool
	label string
}

func (b *Box[T]) Close() error { return b.pool.Close() }

func (b *Box[T]) Labeled(label string) *Box[T] {
	peer := *b
	peer.label = label
	return &peer
}

var global = NewOnly()

func pin(client **Client) {}

func copies(c *Client, box *Box[int]) {
	original, err := NewClient(false)
	if err != nil { return }
	copied, _ := original.WithTimeout(5)
	_ = copied.Ping()
	value, err := NewClient(false)
	if err != nil { return }
	viaValue, _ := value.WithOrigin("https://origin.example")
	_ = viaValue.Ping()
	kept, err := NewClient(false)
	if err != nil { return }
	kept, _ = kept.WithTimeout(5)
	_ = kept.Ping()
	closed, err := NewClient(false)
	if err != nil { return }
	closed, _ = closed.WithTimeout(5)
	defer closed.Close()
	source, err := NewClient(false)
	if err != nil { return }
	handed, _ := source.WithTimeout(5)
	defer handed.Close()
	expression, err := NewClient(false)
	if err != nil { return }
	viaExpression, _ := (*Client).WithTimeout(expression, 5)
	_ = viaExpression.Ping()
	first, err := NewClient(false)
	if err != nil { return }
	second, _ := first.WithTimeout(1)
	third, _ := second.WithTimeout(2)
	_ = third.Ping()
	receiverClosed, err := NewClient(false)
	if err != nil { return }
	defer receiverClosed.Close()
	// Closing the original discharges its copy.
	loose, _ := receiverClosed.WithTimeout(5)
	_ = loose.Ping()
	chained, _ := NewOnly().WithTimeout(5)
	_ = chained.Ping()
	chainedExpression, _ := (*Client).WithTimeout(NewOnly(), 5)
	_ = chainedExpression.Ping()
	parameter, _ := c.WithTimeout(5)
	_ = parameter.Ping()
	held, _ := NewHolder().Client.WithTimeout(5)
	_ = held.Ping()
	dereferenced, _ := (*NewOnly()).WithOrigin("https://origin.example")
	_ = dereferenced.Ping()
	alias, err := NewClient(false)
	if err != nil { return }
	alt := alias
	aliased, _ := alt.WithTimeout(5)
	_ = aliased.Ping()
	field := NewHolder().Client
	fielded, _ := field.WithTimeout(5)
	_ = fielded.Ping()
	var resource any = global
	asserted := resource.(*Client)
	viaAssertion, _ := asserted.WithTimeout(5)
	_ = viaAssertion.Ping()
	left, right := NewOnly(), 1
	parallel, _ := left.WithTimeout(right)
	_ = parallel.Ping()
	labeled := box.Labeled("copy")
	_ = labeled
	fromGlobal, _ := global.WithTimeout(5)
	_ = fromGlobal.Ping()
	for _, ranged := range []*Client{NewOnly()} {
		viaRange, _ := ranged.WithTimeout(5)
		_ = viaRange.Ping()
	}
	for range 2 {
		looped, err := NewClient(false)
		if err != nil { return }
		again, _ := looped.WithTimeout(5)
		_ = again.Ping()
	}
	fresh := c.Fresh()
	_ = fresh.Ping()
	dialed := c.DialedValue()
	_ = dialed.Ping()
	blank := c.Blank()
	_ = blank.Ping()
}

func newTestClient(t *testing.T, fail bool) (*Client, error) {
	native, err := NewClient(fail)
	if native != nil {
		t.Cleanup(func() { _ = native.Close() })
	}
	return native, err
}

func nilEarlyReturn(t *testing.T, fail bool) (*Client, error) {
	native, err := NewClient(fail)
	if native == nil { return nil, err }
	t.Cleanup(func() { _ = native.Close() })
	return native, nil
}

func errorGuarded(t *testing.T, fail bool) (*Client, error) {
	native, err := NewClient(fail)
	if err == nil {
		t.Cleanup(func() { _ = native.Close() })
	}
	return native, err
}

func partialErrorGuarded(t *testing.T, fail bool) (*Client, error) {
	native, err := NewPartialClient(fail)
	if err == nil {
		t.Cleanup(func() { _ = native.Close() })
	}
	return native, err
}

func deferredErrorGuarded(t *testing.T, fail bool) (*Client, error) {
	native, err := NewHandshakeClient(fail)
	if err == nil {
		t.Cleanup(func() { _ = native.Close() })
	}
	return native, err
}

func unrelatedGuard(t *testing.T, register bool) (*Client, error) {
	native, err := NewClient(false)
	if register {
		t.Cleanup(func() { _ = native.Close() })
	}
	return native, err
}

func use(t *testing.T) {
	direct, err := newTestClient(t, false)
	if err != nil { t.Fatal(err) }
	_ = direct.Ping()
	rebound, err := newTestClient(t, false)
	if err != nil { t.Fatal(err) }
	rebound, err = rebound.WithOrigin("https://origin.example")
	if err != nil { t.Fatal(err) }
	_ = rebound.Ping()
	derived, err := newTestClient(t, false)
	if err != nil { t.Fatal(err) }
	derived, err = derived.WithTimeout(5)
	if err != nil { t.Fatal(err) }
	_ = derived.Ping()
	shared, _ := newTestClient(t, false)
	repooled := shared.WithFreshPool()
	_ = repooled.Ping()
	early, _ := nilEarlyReturn(t, false)
	_ = early.Ping()
	guarded, _ := errorGuarded(t, false)
	_ = guarded.Ping()
	partial, _ := partialErrorGuarded(t, false)
	_ = partial.Ping()
	deferred, _ := deferredErrorGuarded(t, false)
	_ = deferred.Ping()
	unrelated, _ := unrelatedGuard(t, false)
	_ = unrelated.Ping()
	// An inline managed receiver is not a variable, so its copy is owned.
	inline, _ := managedOnly(t).WithTimeout(5)
	_ = inline.Ping()
	captured, _ := newTestClient(t, false)
	t.Run("copy", func(t *testing.T) {
		inner, _ := captured.WithTimeout(5)
		_ = inner.Ping()
	})
	outer, err := NewClient(false)
	if err != nil { t.Fatal(err) }
	t.Run("owned", func(t *testing.T) {
		viaClosure, _ := outer.WithTimeout(5)
		_ = viaClosure.Ping()
	})
	replaced, _ := newTestClient(t, false)
	replaced = NewOnly()
	viaReplaced, _ := replaced.WithTimeout(5)
	_ = viaReplaced.Ping()
	addressed, _ := newTestClient(t, false)
	pin(&addressed)
	viaAddress, _ := addressed.WithTimeout(5)
	_ = viaAddress.Ping()
	rangedOver, _ := newTestClient(t, false)
	for _, rangedOver = range []*Client{NewOnly()} {
	}
	viaRangeAssign, _ := rangedOver.WithTimeout(5)
	_ = viaRangeAssign.Ping()
}
`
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
				"resource-not-closed": rules.SeverityWarn,
				"resource-used-after-close": rules.SeverityWarn,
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
	want := map[int]string{
		// An unclosed original's obligation moves to its copy.
		strings.Index(input, "copied, _ := original"): "copied",
		strings.Index(input, "viaValue, _ := value"): "viaValue",
		strings.Index(input, "kept, _ = kept"): "kept",
		strings.Index(input, "viaExpression, _ :="): "viaExpression",
		strings.Index(input, "third, _ :="): "third",
		strings.Index(input, "chained, _ :="): "chained",
		strings.Index(input, "chainedExpression, _ :="): "chainedExpression",
		strings.Index(input, "held, _ :="): "held",
		strings.Index(input, "parameter, _ :="): "parameter",
		strings.Index(input, "labeled :="): "labeled",
		strings.Index(input, "viaRange, _ :="): "viaRange",
		strings.Index(input, "viaClosure, _ :="): "viaClosure",
		strings.Index(input, "viaReplaced, _ :="): "viaReplaced",
		strings.Index(input, "viaAddress, _ :="): "viaAddress",
		strings.Index(input, "viaRangeAssign, _ :="): "viaRangeAssign",
		strings.Index(input, "aliased, _ :="): "aliased",
		strings.Index(input, "fielded, _ :="): "fielded",
		strings.Index(input, "viaAssertion, _ :="): "viaAssertion",
		strings.Index(input, "parallel, _ :="): "parallel",
		strings.Index(input, "dereferenced, _ :="): "dereferenced",
		strings.Index(input, "inline, _ :="): "inline",
		strings.Index(input, "again, _ :="): "again",
		strings.Index(input, "fresh := c.Fresh"): "fresh",
		strings.Index(input, "dialed := c.DialedValue"): "dialed",
		strings.Index(input, "blank := c.Blank"): "blank",
		strings.Index(input, "repooled := shared.WithFreshPool"): "repooled",
		strings.Index(input, "partial, _ := partialErrorGuarded"): "partial",
		strings.Index(input, "deferred, _ := deferredErrorGuarded"): "deferred",
		strings.Index(input, "unrelated, _ := unrelatedGuard"): "unrelated",
	}
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != len(want) {
		t.Fatalf("nil-guarded cleanup-managed result diagnostics = %#v", result)
	}
	for _, diagnostic := range result.Files[0].Diagnostics {
		name, found := want[diagnostic.Range.Start]
		if diagnostic.RuleID != "resource-not-closed" ||
			!found ||
			diagnostic.Range.End != diagnostic.Range.Start + len(name) {
			t.Fatalf("nil-guarded cleanup-managed result diagnostic = %#v", diagnostic)
		}
		delete(want, diagnostic.Range.Start)
	}
	if len(want) != 0 {
		t.Fatalf("missing nil-guarded cleanup-managed diagnostics = %#v", want)
	}
}

func TestResourceNotClosedDischargesReceiverCopyGroups(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/receivercopygroups\n\ngo 1.26.0\n",
	)
	input := `package sample

import "errors"

type pool struct{}

func (*pool) Close() error { return nil }

type Client struct {
	pool *pool
	timeout int
	name string
}

func NewClient(fail bool) (*Client, error) {
	if fail { return nil, errors.New("unavailable") }
	return &Client{pool: &pool{}}, nil
}

func (c *Client) Close() error { return c.pool.Close() }

func (c *Client) Ping() error { return nil }

func (c *Client) WithTimeout(timeout int) *Client {
	peer := *c
	peer.timeout = timeout
	return &peer
}

func (c *Client) WithName(name string) *Client {
	peer := *c
	peer.name = name
	return &peer
}

func (c Client) WithFreshPool() *Client {
	peer := c
	peer.pool = &pool{}
	return &peer
}

func (c *Client) Split() (*Client, *Client) {
	peer := *c
	return &peer, &Client{pool: &pool{}}
}

func (c *Client) Derive(fail bool) (*Client, error) {
	if fail { return nil, errors.New("derive") }
	peer := *c
	return &peer, nil
}

func closeClient(c *Client) { _ = c.Close() }

func pin(client **Client) {}

func deferredOriginal() {
	c, err := NewClient(false)
	if err != nil { return }
	defer c.Close()
	deferredCopy := c.WithTimeout(5)
	_ = deferredCopy.Ping()
}

func deferredClosureOriginal() {
	c, err := NewClient(false)
	if err != nil { return }
	defer func() { _ = c.Close() }()
	closureCopy := c.WithTimeout(5)
	_ = closureCopy.Ping()
}

func closedOriginal() {
	c, err := NewClient(false)
	if err != nil { return }
	explicitCopy := c.WithTimeout(5)
	_ = explicitCopy.Ping()
	_ = c.Close()
}

func helperClosedOriginal() {
	c, err := NewClient(false)
	if err != nil { return }
	helperCopy := c.WithTimeout(5)
	_ = helperCopy.Ping()
	closeClient(c)
}

func closedCopy() {
	c, err := NewClient(false)
	if err != nil { return }
	copied := c.WithTimeout(5)
	defer copied.Close()
}

func closedCopyOfCopy() {
	c, err := NewClient(false)
	if err != nil { return }
	first := c.WithTimeout(5)
	second := first.WithName("x")
	defer second.Close()
	_ = first.Ping()
}

func closedMiddle() {
	c, err := NewClient(false)
	if err != nil { return }
	middle := c.WithTimeout(5)
	last := middle.WithName("x")
	_ = last.Ping()
	_ = middle.Close()
}

func closedSibling() {
	c, err := NewClient(false)
	if err != nil { return }
	left := c.WithTimeout(1)
	right := c.WithName("x")
	_ = right.Ping()
	_ = left.Close()
}

func closedBeforeSiblingCopy() {
	c, err := NewClient(false)
	if err != nil { return }
	earlier := c.WithTimeout(1)
	defer earlier.Close()
	later := c.WithName("x")
	_ = later.Ping()
}

func nothingClosed() {
	c, err := NewClient(false)
	if err != nil { return }
	firstLeak := c.WithTimeout(5)
	secondLeak := firstLeak.WithName("x")
	_ = secondLeak.Ping()
}

func siblingsLeak() {
	c, err := NewClient(false)
	if err != nil { return }
	leftLeak := c.WithTimeout(1)
	rightLeak := c.WithName("x")
	_ = leftLeak.Ping()
	_ = rightLeak.Ping()
}

func branchClosed(closeIt bool) {
	c, err := NewClient(false)
	if err != nil { return }
	branchCopy := c.WithTimeout(5)
	_ = branchCopy.Ping()
	if closeIt { _ = c.Close() }
}

func branchDeferred(closeIt bool) {
	c, err := NewClient(false)
	if err != nil { return }
	if closeIt { defer c.Close() }
	branchDeferredCopy := c.WithTimeout(5)
	_ = branchDeferredCopy.Ping()
}

func freshPool() {
	c, err := NewClient(false)
	if err != nil { return }
	defer c.Close()
	repooled := c.WithFreshPool()
	_ = repooled.Ping()
}

func deferredBeforeBranch(flag bool) {
	c, err := NewClient(false)
	if err != nil { return }
	defer c.Close()
	if flag { _ = c.Ping() }
	branchedCopy := c.WithTimeout(5)
	_ = branchedCopy.Ping()
}

func entryCopy(c *Client) {
	entryLeak := c.WithTimeout(5)
	_ = entryLeak.Ping()
}

func handedOff() {
	c, err := NewClient(false)
	if err != nil { return }
	handedCopy := c.WithTimeout(5)
	_ = handedCopy.Ping()
	pin(&c)
}

func splitCopy() {
	c, err := NewClient(false)
	if err != nil { return }
	defer c.Close()
	same, separate := c.Split()
	_ = same.Ping()
	_ = separate.Ping()
}

func reboundCopy() {
	c, err := NewClient(false)
	if err != nil { return }
	rebound := c.WithTimeout(1)
	_ = rebound.Close()
	rebound = c.WithTimeout(2)
	_ = rebound.Ping()
}

func blankCopy() {
	c, err := NewClient(false)
	if err != nil { return }
	blankKept := c.WithTimeout(1)
	_ = c.WithName("x")
	_ = (&Client{pool: &pool{}}).Close()
	_ = blankKept.Ping()
}

func reboundToCopy() {
	src, err := NewClient(false)
	if err != nil { return }
	defer src.Close()
	overwritten, err := NewClient(false)
	if err != nil { return }
	_ = overwritten.Ping()
	overwritten = src.WithTimeout(5)
	defer overwritten.Close()
}

func sourceRebound() {
	origin, err := NewClient(false)
	if err != nil { return }
	defer origin.Close()
	origin, err = NewClient(false)
	if err != nil { return }
	derived := origin.WithTimeout(5)
	_ = derived.Ping()
}

func selfRebound() {
	c, err := NewClient(false)
	if err != nil { return }
	c = c.WithTimeout(1)
	selfCopy := c.WithName("x")
	_ = selfCopy.Ping()
	_ = c.Close()
}

func declaredThenCopied() {
	c, err := NewClient(false)
	if err != nil { return }
	defer c.Close()
	var held, heldErr = NewClient(false)
	if heldErr != nil { return }
	_ = held.Ping()
	held = c.WithTimeout(5)
	defer held.Close()
}

func rangeRebound(clients []*Client) {
	c, err := NewClient(false)
	if err != nil { return }
	defer c.Close()
	for _, c = range clients {
		rangedCopy := c.WithTimeout(5)
		_ = rangedCopy.Ping()
	}
}

func addressedSource() {
	c, err := NewClient(false)
	if err != nil { return }
	defer c.Close()
	pin(&c)
	addressedCopy := c.WithTimeout(5)
	_ = addressedCopy.Ping()
}

func reopened() {
	twice, err := NewClient(false)
	if err != nil { return }
	_ = twice.Ping()
	twice, err = NewClient(false)
	if err != nil { return }
	_ = twice.Ping()
}

func failingCopyClosed() error {
	failOrigin, err := NewClient(false)
	if err != nil { return err }
	failCopy, err := failOrigin.Derive(true)
	if err != nil {
		_ = failCopy.Close()
		return err
	}
	return failCopy.Close()
}

func paramRebound(p *Client) {
	defer p.Close()
	p, _ = NewClient(false)
	paramCopy := p.WithTimeout(5)
	_ = paramCopy.Ping()
}

func (c *Client) ReceiverRebound() {
	defer c.Close()
	c, _ = NewClient(false)
	receiverCopy := c.WithTimeout(5)
	_ = receiverCopy.Ping()
}

func namedResultRebound() (c *Client, err error) {
	defer c.Close()
	c, err = NewClient(false)
	if err != nil { return nil, err }
	resultCopy := c.WithTimeout(5)
	_ = resultCopy.Ping()
	return nil, nil
}

func storedCloser() {
	c, err := NewClient(false)
	if err != nil { return }
	closeLater := func() { _ = c.Close() }
	_ = closeLater
	storedCopy := c.WithTimeout(5)
	_ = storedCopy.Ping()
}

func calledCloser() {
	c, err := NewClient(false)
	if err != nil { return }
	calledCopy := c.WithTimeout(5)
	_ = calledCopy.Ping()
	func() { _ = c.Close() }()
}

func unrelatedClosed() {
	other, err := NewClient(false)
	if err != nil { return }
	defer other.Close()
	c, err := NewClient(false)
	if err != nil { return }
	unrelatedCopy := c.WithTimeout(5)
	_ = unrelatedCopy.Ping()
}
`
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
				"resource-not-closed": rules.SeverityWarn,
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
	want := map[int]string{
		// An unclosed group reports once, at its last copy.
		strings.Index(input, "secondLeak := firstLeak"): "secondLeak",
		// Sibling copies of one original report once, at the first.
		strings.Index(input, "leftLeak := c"): "leftLeak",
		strings.Index(input, "branchCopy := c"): "branchCopy",
		strings.Index(input, "branchDeferredCopy := c"): "branchDeferredCopy",
		strings.Index(input, "entryLeak := c"): "entryLeak",
		// Handing the original off closes nothing.
		strings.Index(input, "handedCopy := c"): "handedCopy",
		// A copy that replaces the pool is not in the original's group.
		strings.Index(input, "repooled := c"): "repooled",
		strings.Index(input, "unrelatedCopy := c"): "unrelatedCopy",
		// A variable bound to anything but a copy of itself more than once
		// joins no group.
		strings.Index(input, "overwritten, err := NewClient"): "overwritten",
		strings.Index(input, "derived := origin"): "derived",
		// Report-once applies to groups only, so each binding of a
		// variable rebound to fresh acquisitions reports.
		strings.Index(input, "twice, err := NewClient"): "twice",
		strings.Index(input, "twice, err = NewClient"): "twice",
		// A copy that is nil on its failing branch closes nothing there.
		strings.Index(input, "failOrigin, err :="): "failOrigin",
		// A parameter counts as one binding.
		strings.Index(input, "paramCopy := p"): "paramCopy",
		strings.Index(input, "receiverCopy := c"): "receiverCopy",
		strings.Index(input, "resultCopy := c"): "resultCopy",
		// A stored literal that closes the original has not run.
		strings.Index(input, "storedCopy := c"): "storedCopy",
		strings.Index(input, "held, heldErr = NewClient"): "held",
		strings.Index(input, "rangedCopy := c"): "rangedCopy",
		strings.Index(input, "addressedCopy := c"): "addressedCopy",
		// Closing an earlier binding does not discharge a later one.
		strings.Index(input, "rebound = c.WithTimeout(2)"): "rebound",
		// A blank copy joins no group, and closing another value is not
		// closing a member.
		strings.Index(input, "blankKept := c"): "blankKept",
		// Only the copied result joins the group.
		strings.Index(input, "separate := c"): "separate",
	}
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != len(want) {
		t.Fatalf("receiver-copy group diagnostics = %#v", result)
	}
	for _, diagnostic := range result.Files[0].Diagnostics {
		name, found := want[diagnostic.Range.Start]
		if diagnostic.RuleID != "resource-not-closed" ||
			!found ||
			diagnostic.Range.End != diagnostic.Range.Start + len(name) {
			t.Fatalf("receiver-copy group diagnostic = %#v", diagnostic)
		}
		delete(want, diagnostic.Range.Start)
	}
	if len(want) != 0 {
		t.Fatalf("missing receiver-copy group diagnostics = %#v", want)
	}
}

func TestResourceNotClosedDischargesReceiverCopyGroupsThroughClosures(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/receivercopyclosures\n\ngo 1.26.0\n",
	)
	input := `package sample

import (
	"errors"
	"testing"
)

type pool struct{}

func (*pool) Close() error { return nil }

type Client struct {
	pool *pool
	timeout int
}

func NewClient(fail bool) (*Client, error) {
	if fail { return nil, errors.New("unavailable") }
	return &Client{pool: &pool{}}, nil
}

func (c *Client) Close() error { return c.pool.Close() }

func (c *Client) Ping() error { return nil }

func (c *Client) WithTimeout(timeout int) *Client {
	peer := *c
	peer.timeout = timeout
	return &peer
}

type tester interface{ testing.TB }

type fakeT struct{}

func (fakeT) Cleanup(func()) {}

func register(func()) {}

func cleanupOriginal(t *testing.T) {
	c, err := NewClient(false)
	if err != nil { return }
	t.Cleanup(func() { _ = c.Close() })
	cleanupCopy := c.WithTimeout(5)
	_ = cleanupCopy.Ping()
}

func cleanupAfterCopy(tb testing.TB) {
	c, err := NewClient(false)
	if err != nil { return }
	afterCopy := c.WithTimeout(5)
	_ = afterCopy.Ping()
	tb.Cleanup(func() { _ = c.Close() })
}

func cleanupClosesCopy(b *testing.B) {
	c, err := NewClient(false)
	if err != nil { return }
	closedByCleanup := c.WithTimeout(1)
	siblingCopy := c.WithTimeout(2)
	b.Cleanup(func() { _ = closedByCleanup.Close() })
	_ = siblingCopy.Ping()
}

func cleanupFuzz(f *testing.F) {
	c, err := NewClient(false)
	if err != nil { return }
	f.Cleanup(func() {
		if c != nil { _ = c.Close() }
	})
	fuzzCopy := c.WithTimeout(5)
	_ = fuzzCopy.Ping()
}

func cleanupUnlessKept(t *testing.T, keep bool) {
	c, err := NewClient(false)
	if err != nil { return }
	t.Cleanup(func() {
		if !keep { _ = c.Close() }
	})
	keptCopy := c.WithTimeout(5)
	_ = keptCopy.Ping()
}

type Service struct{ client *Client }

func deferredOnFailure() (service *Service, err error) {
	c, err := NewClient(false)
	if err != nil { return nil, err }
	defer func() {
		if err != nil { _ = c.Close() }
	}()
	failureCopy := c.WithTimeout(5)
	if err = failureCopy.Ping(); err != nil { return nil, err }
	return &Service{client: c}, nil
}

func cleanupBound(t *testing.T) {
	c, err := NewClient(false)
	if err != nil { return }
	closer := func() { _ = c.Close() }
	t.Cleanup(closer)
	boundCleanupCopy := c.WithTimeout(5)
	_ = boundCleanupCopy.Ping()
}

func deferredBound() {
	c, err := NewClient(false)
	if err != nil { return }
	closer := func() { _ = c.Close() }
	defer closer()
	deferredBoundCopy := c.WithTimeout(5)
	_ = deferredBoundCopy.Ping()
}

func deferredBoundAfterCopy() {
	c, err := NewClient(false)
	if err != nil { return }
	closer := func() { _ = c.Close() }
	laterDeferredCopy := c.WithTimeout(5)
	_ = laterDeferredCopy.Ping()
	defer closer()
}

func calledBound() {
	c, err := NewClient(false)
	if err != nil { return }
	calledBoundCopy := c.WithTimeout(5)
	var closer = func() { _ = c.Close() }
	_ = calledBoundCopy.Ping()
	closer()
}

func launchedBound() {
	c, err := NewClient(false)
	if err != nil { return }
	launchedCopy := c.WithTimeout(5)
	closer := func() { _ = c.Close() }
	_ = launchedCopy.Ping()
	go closer()
}

func nestedBound() {
	c, err := NewClient(false)
	if err != nil { return }
	inner := func() { _ = c.Close() }
	outer := func() { inner() }
	defer outer()
	nestedCopy := c.WithTimeout(5)
	_ = nestedCopy.Ping()
}

func capturedBound() {
	c, err := NewClient(false)
	if err != nil { return }
	closer := func() { _ = c.Close() }
	capturedCopy := c.WithTimeout(5)
	_ = capturedCopy.Ping()
	func() { defer closer() }()
}

func storedBound() {
	c, err := NewClient(false)
	if err != nil { return }
	closer := func() { _ = c.Close() }
	storedBoundCopy := c.WithTimeout(5)
	_ = storedBoundCopy.Ping()
	_ = closer
}

func handedBound() {
	c, err := NewClient(false)
	if err != nil { return }
	closer := func() { _ = c.Close() }
	register(closer)
	handedBoundCopy := c.WithTimeout(5)
	_ = handedBoundCopy.Ping()
}

func conditionalBound(flag bool) {
	c, err := NewClient(false)
	if err != nil { return }
	closer := func() { _ = c.Close() }
	conditionalCopy := c.WithTimeout(5)
	_ = conditionalCopy.Ping()
	if flag { closer() }
}

func reboundBound() {
	c, err := NewClient(false)
	if err != nil { return }
	closer := func() {}
	closer = func() { _ = c.Close() }
	reboundBoundCopy := c.WithTimeout(5)
	_ = reboundBoundCopy.Ping()
	defer closer()
}

func addressedBound() {
	c, err := NewClient(false)
	if err != nil { return }
	closer := func() { _ = c.Close() }
	pointer := &closer
	*pointer = func() {}
	addressedBoundCopy := c.WithTimeout(5)
	_ = addressedBoundCopy.Ping()
	defer closer()
}

func aliasedBound() {
	c, err := NewClient(false)
	if err != nil { return }
	closer := func() { _ = c.Close() }
	alias := closer
	aliasedBoundCopy := c.WithTimeout(5)
	_ = aliasedBoundCopy.Ping()
	defer alias()
}

func unclosedBound() {
	c, err := NewClient(false)
	if err != nil { return }
	pinger := func() { _ = c.Ping() }
	defer pinger()
	pingedCopy := c.WithTimeout(5)
	_ = pingedCopy.Ping()
}

func conditionalCleanup(t *testing.T, flag bool) {
	c, err := NewClient(false)
	if err != nil { return }
	if flag { t.Cleanup(func() { _ = c.Close() }) }
	conditionalCleanupCopy := c.WithTimeout(5)
	_ = conditionalCleanupCopy.Ping()
}

func embeddedCleanup(tb tester) {
	c, err := NewClient(false)
	if err != nil { return }
	tb.Cleanup(func() { _ = c.Close() })
	embeddedCopy := c.WithTimeout(5)
	_ = embeddedCopy.Ping()
}

func fakeCleanup() {
	c, err := NewClient(false)
	if err != nil { return }
	var fake fakeT
	fake.Cleanup(func() { _ = c.Close() })
	fakeCopy := c.WithTimeout(5)
	_ = fakeCopy.Ping()
}

func loopedBound(xs []int) {
	c, err := NewClient(false)
	if err != nil { return }
	closer := func() { _ = c.Close() }
	loopedCopy := c.WithTimeout(5)
	_ = loopedCopy.Ping()
	for range xs { defer closer() }
}

func launchedCleanup(t *testing.T) {
	c, err := NewClient(false)
	if err != nil { return }
	go func() { t.Cleanup(func() { _ = c.Close() }) }()
	launchedCleanupCopy := c.WithTimeout(5)
	_ = launchedCleanupCopy.Ping()
}

func launchedBoundCleanup(t *testing.T) {
	c, err := NewClient(false)
	if err != nil { return }
	register := func() { t.Cleanup(func() { _ = c.Close() }) }
	go register()
	launchedBoundCleanupCopy := c.WithTimeout(5)
	_ = launchedBoundCleanupCopy.Ping()
}

func launchedNestedCleanup(t *testing.T) {
	c, err := NewClient(false)
	if err != nil { return }
	register := func() { t.Cleanup(func() { _ = c.Close() }) }
	go func() { register() }()
	launchedNestedCopy := c.WithTimeout(5)
	_ = launchedNestedCopy.Ping()
}

func mixedCleanup(t *testing.T, flag bool) {
	c, err := NewClient(false)
	if err != nil { return }
	register := func() { t.Cleanup(func() { _ = c.Close() }) }
	mixedCopy := c.WithTimeout(5)
	_ = mixedCopy.Ping()
	if flag {
		go register()
		return
	}
	register()
}

func addedLiteral(f *testing.F) {
	c, err := NewClient(false)
	if err != nil { return }
	f.Add(func() { _ = c.Close() })
	addedCopy := c.WithTimeout(5)
	_ = addedCopy.Ping()
}

func otherCleanupArgument(t *testing.T) {
	c, err := NewClient(false)
	if err != nil { return }
	t.Cleanup(func() {})
	register(func() { _ = c.Close() })
	otherArgumentCopy := c.WithTimeout(5)
	_ = otherArgumentCopy.Ping()
}
`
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
				"resource-not-closed": rules.SeverityWarn,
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
	want := map[int]string{
		// A literal that is stored, or handed to a callee that is not an
		// exact testing Cleanup, has not run.
		strings.Index(input, "storedBoundCopy := c"): "storedBoundCopy",
		strings.Index(input, "handedBoundCopy := c"): "handedBoundCopy",
		strings.Index(input, "otherArgumentCopy := c"): "otherArgumentCopy",
		// A call or registration under a condition leaves the other path
		// open, while a condition inside a literal that runs is taken as
		// deliberate, so fuzzCopy, keptCopy and failureCopy stay silent
		// (DEVELOP-7561).
		strings.Index(input, "conditionalCopy := c"): "conditionalCopy",
		strings.Index(input, "conditionalCleanupCopy := c"): "conditionalCleanupCopy",
		// A local rebound, address-taken or aliased before the call may
		// run another function.
		strings.Index(input, "reboundBoundCopy := c"): "reboundBoundCopy",
		strings.Index(input, "addressedBoundCopy := c"): "addressedBoundCopy",
		strings.Index(input, "aliasedBoundCopy := c"): "aliasedBoundCopy",
		// A called literal that does not close a member discharges
		// nothing.
		strings.Index(input, "pingedCopy := c"): "pingedCopy",
		// Cleanup on anything but an exact testing type may never run.
		strings.Index(input, "embeddedCopy := c"): "embeddedCopy",
		strings.Index(input, "fakeCopy := c"): "fakeCopy",
		// A loop may run its deferred call no times.
		strings.Index(input, "loopedCopy := c"): "loopedCopy",
		// A Cleanup registered by a goroutine may come too late to run.
		strings.Index(input, "launchedCleanupCopy := c"): "launchedCleanupCopy",
		strings.Index(input, "launchedBoundCleanupCopy := c"): "launchedBoundCleanupCopy",
		strings.Index(input, "launchedNestedCopy := c"): "launchedNestedCopy",
		strings.Index(input, "mixedCopy := c"): "mixedCopy",
		// Another testing method may never call its argument.
		strings.Index(input, "addedCopy := c"): "addedCopy",
	}
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != len(want) {
		t.Fatalf("receiver-copy closure diagnostics = %#v", result)
	}
	for _, diagnostic := range result.Files[0].Diagnostics {
		name, found := want[diagnostic.Range.Start]
		if diagnostic.RuleID != "resource-not-closed" ||
			!found ||
			diagnostic.Range.End != diagnostic.Range.Start + len(name) {
			t.Fatalf("receiver-copy closure diagnostic = %#v", diagnostic)
		}
		delete(want, diagnostic.Range.Start)
	}
	if len(want) != 0 {
		t.Fatalf("missing receiver-copy closure diagnostics = %#v", want)
	}
}

func TestResourceNotClosedAcceptsNilGuardedCleanupAcrossPackages(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/crosscleanup\n\ngo 1.26.0\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "client", "client.go"),
		`package client

import "errors"

type Client struct{}

func (*Client) Close() error { return nil }

var handshakeFails bool

func New(fail bool) (*Client, error) {
	if fail { return nil, errors.New("unavailable") }
	return &Client{}, nil
}

func NewChecked(fail bool) (client *Client, err error) {
	defer func() {
		if err == nil && handshakeFails { err = errors.New("handshake") }
	}()
	if fail { return nil, errors.New("unavailable") }
	return &Client{}, nil
}
`,
	)
	writeFixture(
		t,
		filepath.Join(root, "helper", "helper.go"),
		`package helper

import (
	"testing"

	"example.com/crosscleanup/client"
)

func NonNil(t *testing.T) (*client.Client, error) {
	value, err := client.New(false)
	if value != nil { t.Cleanup(func() { _ = value.Close() }) }
	return value, err
}

func ErrorGuarded(t *testing.T) (*client.Client, error) {
	value, err := client.New(false)
	if err == nil { t.Cleanup(func() { _ = value.Close() }) }
	return value, err
}

func Checked(t *testing.T) (*client.Client, error) {
	value, err := client.NewChecked(false)
	if err == nil { t.Cleanup(func() { _ = value.Close() }) }
	return value, err
}
`,
	)
	input := `package caller

import (
	"testing"

	"example.com/crosscleanup/helper"
)

func use(t *testing.T) {
	direct, _ := helper.NonNil(t)
	_ = direct
	guarded, _ := helper.ErrorGuarded(t)
	_ = guarded
	checked, _ := helper.Checked(t)
	_ = checked
}
`
	writeFixture(t, filepath.Join(root, "caller", "caller.go"), input)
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
				"resource-not-closed": rules.SeverityWarn,
			},
			SourceGoVersion: "go1.26",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"./caller"},
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Files) != 1 ||
		len(result.Files[0].Diagnostics) != 1 ||
		result.Files[0].Diagnostics[0].Range.Start !=
			strings.Index(input, "checked, _ := helper.Checked") {
		t.Fatalf("cross-package nil-guarded cleanup diagnostics = %#v", result)
	}
}

func TestResourceNotClosedAcceptsCleanupOverGuardedErrorPropagation(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/guardedcleanup\n\ngo 1.26.0\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "client", "client.go"),
		`package client

import "os"

type Client struct{ file *os.File }

func (c *Client) Close() error { return c.file.Close() }

var wrap = func(err error) error { return err }

func Open(name string) (*Client, error) {
	file, err := os.Open(name)
	if err != nil { return nil, err }
	return &Client{file: file}, nil
}

func OpenPartial(name string) (*Client, error) {
	file, err := os.Open(name)
	if err != nil { return &Client{file: file}, err }
	return &Client{file: file}, nil
}

func OpenWrapped(name string) (*Client, error) {
	file, err := os.Open(name)
	if err != nil {
		err = wrap(err)
		return nil, err
	}
	return &Client{file: file}, nil
}
`,
	)
	writeFixture(
		t,
		filepath.Join(root, "helper", "helper.go"),
		`package helper

import (
	"testing"

	"example.com/guardedcleanup/client"
)

func Open(t *testing.T) (*client.Client, error) {
	value, err := client.Open("name")
	if err == nil { t.Cleanup(func() { _ = value.Close() }) }
	return value, err
}

func Partial(t *testing.T) (*client.Client, error) {
	value, err := client.OpenPartial("name")
	if err == nil { t.Cleanup(func() { _ = value.Close() }) }
	return value, err
}

func Wrapped(t *testing.T) (*client.Client, error) {
	value, err := client.OpenWrapped("name")
	if err == nil { t.Cleanup(func() { _ = value.Close() }) }
	return value, err
}
`,
	)
	input := `package caller

import (
	"testing"

	"example.com/guardedcleanup/helper"
)

func use(t *testing.T) {
	opened, _ := helper.Open(t)
	_ = opened
	partial, _ := helper.Partial(t)
	_ = partial
	wrapped, _ := helper.Wrapped(t)
	_ = wrapped
}
`
	writeFixture(t, filepath.Join(root, "caller", "caller.go"), input)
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
				"resource-not-closed": rules.SeverityWarn,
			},
			SourceGoVersion: "go1.26",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"./caller"},
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 2 {
		t.Fatalf("guarded propagation cleanup diagnostics = %#v", result)
	}
	want := map[int]string{
		strings.Index(input, "partial, _ := helper.Partial"): "partial",
		strings.Index(input, "wrapped, _ := helper.Wrapped"): "wrapped",
	}
	for _, diagnostic := range result.Files[0].Diagnostics {
		name, found := want[diagnostic.Range.Start]
		if diagnostic.RuleID != "resource-not-closed" ||
			!found ||
			diagnostic.Range.End != diagnostic.Range.Start + len(name) {
			t.Fatalf("guarded propagation cleanup diagnostic = %#v", diagnostic)
		}
		delete(want, diagnostic.Range.Start)
	}
}

func TestResourceNotClosedRequiresGuaranteedReceiverCleanupEffects(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/receivereffects\n\ngo 1.26.0\n",
	)
	input := `package sample

import (
	"context"
	"testing"
)

type resource struct{}

func (*resource) Close() error { return nil }

type innerResource struct{}

func (*innerResource) Close() error { return nil }

func (value *innerResource) Shutdown(context.Context) error { return value.Close() }

type promotedResource struct{ *innerResource }

func (*promotedResource) Close() error { return nil }

func (value *resource) Shutdown(context.Context) error { return value.Close() }

func (value *resource) DelegatedShutdown(ctx context.Context) error {
	return value.Shutdown(ctx)
}

func closeThroughReceiver(value *resource) {
	_ = value.Shutdown(context.Background())
}

func (value *resource) ConditionalShutdown(closeNow bool) {
	if closeNow { _ = value.Close() }
}

func (value *resource) AsynchronousShutdown() { go value.Close() }

func (value *resource) AliasedShutdown() {
	alias := value
	_ = alias.Close()
}

func (value *resource) ReassignedShutdown() {
	value = &resource{}
	_ = value.Close()
}

func replaceResource(value **resource) { *value = &resource{} }

func (value *resource) EscapedShutdown() {
	replaceResource(&value)
	_ = value.Close()
}

func (*resource) Observe() {}

func (value *resource) EarlyReturnShutdown(skip bool) {
	if skip { return }
	_ = value.Close()
}

type dynamicResource interface {
	Close() error
	Shutdown(context.Context) error
}

func directManaged(t *testing.T) *resource {
	value := &resource{}
	t.Cleanup(func() { _ = value.Shutdown(context.Background()) })
	return value
}

func delegatedManaged(t *testing.T) *resource {
	value := &resource{}
	t.Cleanup(func() { _ = value.DelegatedShutdown(context.Background()) })
	return value
}

func methodExpressionManaged(t *testing.T) *resource {
	value := &resource{}
	t.Cleanup(func() { _ = (*resource).Shutdown(value, context.Background()) })
	return value
}

func parameterDelegatedManaged(t *testing.T) *resource {
	value := &resource{}
	t.Cleanup(func() { closeThroughReceiver(value) })
	return value
}

func conditionalUnmanaged(t *testing.T) *resource {
	value := &resource{}
	t.Cleanup(func() { value.ConditionalShutdown(false) })
	return value
}

func asynchronousUnmanaged(t *testing.T) *resource {
	value := &resource{}
	t.Cleanup(func() { value.AsynchronousShutdown() })
	return value
}

func aliasedUnmanaged(t *testing.T) *resource {
	value := &resource{}
	t.Cleanup(func() { value.AliasedShutdown() })
	return value
}

func reassignedUnmanaged(t *testing.T) *resource {
	value := &resource{}
	t.Cleanup(func() { value.ReassignedShutdown() })
	return value
}

func escapedUnmanaged(t *testing.T) *resource {
	value := &resource{}
	t.Cleanup(func() { value.EscapedShutdown() })
	return value
}

func observedUnmanaged(t *testing.T) *resource {
	value := &resource{}
	t.Cleanup(func() { value.Observe() })
	return value
}

func earlyReturnUnmanaged(t *testing.T) *resource {
	value := &resource{}
	t.Cleanup(func() { value.EarlyReturnShutdown(true) })
	return value
}

func dynamicUnmanaged(t *testing.T) dynamicResource {
	var value dynamicResource = &resource{}
	t.Cleanup(func() { _ = value.Shutdown(context.Background()) })
	return value
}

func promotedUnmanaged(t *testing.T) *promotedResource {
	value := &promotedResource{innerResource: &innerResource{}}
	t.Cleanup(func() { _ = value.Shutdown(context.Background()) })
	return value
}

func use(t *testing.T) {
	direct := directManaged(t)
	_ = direct
	delegated := delegatedManaged(t)
	_ = delegated
	methodExpression := methodExpressionManaged(t)
	_ = methodExpression
	parameterDelegated := parameterDelegatedManaged(t)
	_ = parameterDelegated
	conditional := conditionalUnmanaged(t)
	_ = conditional
	asynchronous := asynchronousUnmanaged(t)
	_ = asynchronous
	aliased := aliasedUnmanaged(t)
	_ = aliased
	reassigned := reassignedUnmanaged(t)
	_ = reassigned
	escaped := escapedUnmanaged(t)
	_ = escaped
	observed := observedUnmanaged(t)
	_ = observed
	earlyReturn := earlyReturnUnmanaged(t)
	_ = earlyReturn
	dynamic := dynamicUnmanaged(t)
	_ = dynamic
	promoted := promotedUnmanaged(t)
	_ = promoted
}
`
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
				"resource-not-closed": rules.SeverityWarn,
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
	// A cleanup that closes the receiver in a goroutine or through an alias
	// hands it off, which manages it. One that reassigns the receiver or
	// takes its address before using it may close another value, which
	// does not.
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 7 {
		t.Fatalf("receiver cleanup diagnostics = %#v", result)
	}
	want := map[int]string{
		strings.Index(input, "reassigned := reassignedUnmanaged"): "reassigned",
		strings.Index(input, "escaped := escapedUnmanaged"): "escaped",
		strings.Index(input, "conditional := conditionalUnmanaged"): "conditional",
		strings.Index(input, "observed := observedUnmanaged"): "observed",
		strings.Index(input, "earlyReturn := earlyReturnUnmanaged"): "earlyReturn",
		strings.Index(input, "dynamic := dynamicUnmanaged"): "dynamic",
		strings.Index(input, "promoted := promotedUnmanaged"): "promoted",
	}
	for _, diagnostic := range result.Files[0].Diagnostics {
		name, found := want[diagnostic.Range.Start]
		if !found || diagnostic.Range.End != diagnostic.Range.Start + len(name) {
			t.Fatalf("receiver cleanup diagnostic = %#v", diagnostic)
		}
		delete(want, diagnostic.Range.Start)
	}
	if len(want) != 0 {
		t.Fatalf("missing receiver cleanup diagnostics = %#v", want)
	}
}

func TestResourceNotClosedCleanupHandOffMustKeepTheValue(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/cleanuphandoff\n\ngo 1.26.0\n",
	)
	input := `package sample

import "testing"

type resource struct{ next *resource }

func (*resource) Close() error { return nil }

func (*resource) Name() string { return "" }

func (*resource) Ping() {}

var (
	sink = make(chan *resource, 1)
	stored *resource
	fallback = &resource{}
)

func keep(value *resource) { stored = value }

func replace(value **resource) { *value = &resource{} }

func release(value **resource) { _ = (*value).Close() }

func keepAddress(value **resource) { keep(*value) }

func releaseCopy(value **resource) {
	if current := *value; current != nil {
		_ = current.Close()
	}
}

func keepStored(value **resource) { stored = *value }

func forward(value **resource) { replace(value) }

func (value *resource) Send() { sink <- value }

func (value *resource) Return() *resource { return value }

func (value *resource) Store() { stored = value }

func (value *resource) PassOn() { keep(value) }

func (value *resource) CloseLaterThenForget() {
	go value.Close()
	value = nil
}

func (value *resource) CloseChain() {
	for value != nil {
		next := value.next
		_ = value.Close()
		value = next
	}
}

func (value *resource) StoreAndReplace() {
	value, stored = &resource{}, value
	_ = value.Close()
}

func (value *resource) ForgetThenClose() {
	value = nil
	if value != nil {
		_ = value.Close()
	}
}

func (value *resource) DelegateForget() { value.ForgetThenClose() }

func closeChain(value *resource) {
	for value != nil {
		next := value.next
		_ = value.Close()
		value = next
	}
}

func reassignThenClose(value *resource) {
	value = &resource{}
	_ = value.Close()
}

func replaceThenClose(value *resource) {
	replace(&value)
	_ = value.Close()
}

func (value *resource) Release() { release(&value) }

func (value *resource) DefaultThenClose() {
	if value == nil {
		value = fallback
	}
	_ = value.Close()
}

func defaultThenClose(value *resource) {
	if value == nil {
		value = fallback
	}
	_ = value.Close()
}

func conditionallyReplaceThenClose(value *resource, now bool) {
	if now {
		value = &resource{}
	}
	_ = value.Close()
}

func (value *resource) ConditionallyReplace(now bool) {
	if now {
		value = &resource{}
	}
	_ = value.Close()
}

func (value *resource) ReadThenReplace() {
	_ = value.Name()
	value = &resource{}
	_ = value.Close()
}

func (value *resource) PingThenReset() {
	value.Ping()
	replace(&value)
	_ = value.Close()
}

func (value *resource) Forward() {
	forward(&value)
	_ = value.Close()
}

func (value *resource) KeepAddress() { keepAddress(&value) }

func (value *resource) ReleaseCopy() { releaseCopy(&value) }

func (value *resource) KeepStored() { keepStored(&value) }

func delegateForget(value *resource) { value.ForgetThenClose() }

func delegateReassign(value *resource) { reassignThenClose(value) }

func (value *resource) NestedDefault(now bool) {
	if value == nil {
		if now {
			value = fallback
		} else {
			value = &resource{}
		}
	}
	_ = value.Close()
}

func (value *resource) CloseOrDefault() {
	if value != nil {
		_ = value.Close()
		return
	}
	value = fallback
	_ = value.Close()
}

func (value *resource) DeferThenReplace() {
	defer value.Close()
	value = &resource{}
	value.Ping()
}

func sendManaged(t *testing.T) *resource {
	value := &resource{}
	t.Cleanup(func() { value.Send() })
	return value
}

func returnManaged(t *testing.T) *resource {
	value := &resource{}
	t.Cleanup(func() { _ = value.Return() })
	return value
}

func storeManaged(t *testing.T) *resource {
	value := &resource{}
	t.Cleanup(func() { value.Store() })
	return value
}

func passOnManaged(t *testing.T) *resource {
	value := &resource{}
	t.Cleanup(func() { value.PassOn() })
	return value
}

func closeLaterManaged(t *testing.T) *resource {
	value := &resource{}
	t.Cleanup(func() { value.CloseLaterThenForget() })
	return value
}

func chainManaged(t *testing.T) *resource {
	value := &resource{}
	t.Cleanup(func() { value.CloseChain() })
	return value
}

func chainParameterManaged(t *testing.T) *resource {
	value := &resource{}
	t.Cleanup(func() { closeChain(value) })
	return value
}

func conditionalParameterUnmanaged(t *testing.T) *resource {
	value := &resource{}
	t.Cleanup(func() { conditionallyReplaceThenClose(value, true) })
	return value
}

func defaultManaged(t *testing.T) *resource {
	value := &resource{}
	t.Cleanup(func() { value.DefaultThenClose() })
	return value
}

func defaultParameterManaged(t *testing.T) *resource {
	value := &resource{}
	t.Cleanup(func() { defaultThenClose(value) })
	return value
}

func releasedManaged(t *testing.T) *resource {
	value := &resource{}
	t.Cleanup(func() { value.Release() })
	return value
}

func swapManaged(t *testing.T) *resource {
	value := &resource{}
	t.Cleanup(func() { value.StoreAndReplace() })
	return value
}

func delegatedUnmanaged(t *testing.T) *resource {
	value := &resource{}
	t.Cleanup(func() { value.DelegateForget() })
	return value
}

func forgottenUnmanaged(t *testing.T) *resource {
	value := &resource{}
	t.Cleanup(func() { value.ForgetThenClose() })
	return value
}

func reassignedParameterUnmanaged(t *testing.T) *resource {
	value := &resource{}
	t.Cleanup(func() { reassignThenClose(value) })
	return value
}

func escapedParameterUnmanaged(t *testing.T) *resource {
	value := &resource{}
	t.Cleanup(func() { replaceThenClose(value) })
	return value
}

func conditionalUnmanaged(t *testing.T) *resource {
	value := &resource{}
	t.Cleanup(func() { value.ConditionallyReplace(true) })
	return value
}

func readThenReplaceUnmanaged(t *testing.T) *resource {
	value := &resource{}
	t.Cleanup(func() { value.ReadThenReplace() })
	return value
}

func pingThenResetUnmanaged(t *testing.T) *resource {
	value := &resource{}
	t.Cleanup(func() { value.PingThenReset() })
	return value
}

func delegatedParameterUnmanaged(t *testing.T) *resource {
	value := &resource{}
	t.Cleanup(func() { delegateForget(value) })
	return value
}

func forwardUnmanaged(t *testing.T) *resource {
	value := &resource{}
	t.Cleanup(func() { value.Forward() })
	return value
}

func delegatedArgumentUnmanaged(t *testing.T) *resource {
	value := &resource{}
	t.Cleanup(func() { delegateReassign(value) })
	return value
}

func releasedCopyManaged(t *testing.T) *resource {
	value := &resource{}
	t.Cleanup(func() { value.ReleaseCopy() })
	return value
}

func keptStoredManaged(t *testing.T) *resource {
	value := &resource{}
	t.Cleanup(func() { value.KeepStored() })
	return value
}

func keptAddressManaged(t *testing.T) *resource {
	value := &resource{}
	t.Cleanup(func() { value.KeepAddress() })
	return value
}

func nestedDefaultManaged(t *testing.T) *resource {
	value := &resource{}
	t.Cleanup(func() { value.NestedDefault(true) })
	return value
}

func closeOrDefaultManaged(t *testing.T) *resource {
	value := &resource{}
	t.Cleanup(func() { value.CloseOrDefault() })
	return value
}

func deferManaged(t *testing.T) *resource {
	value := &resource{}
	t.Cleanup(func() { value.DeferThenReplace() })
	return value
}

func use(t *testing.T) {
	sent := sendManaged(t)
	_ = sent
	returned := returnManaged(t)
	_ = returned
	kept := storeManaged(t)
	_ = kept
	passed := passOnManaged(t)
	_ = passed
	later := closeLaterManaged(t)
	_ = later
	chain := chainManaged(t)
	_ = chain
	chainParameter := chainParameterManaged(t)
	_ = chainParameter
	conditionalParameter := conditionalParameterUnmanaged(t)
	_ = conditionalParameter
	defaulted := defaultManaged(t)
	_ = defaulted
	defaultedParameter := defaultParameterManaged(t)
	_ = defaultedParameter
	released := releasedManaged(t)
	_ = released
	swapped := swapManaged(t)
	_ = swapped
	delegated := delegatedUnmanaged(t)
	_ = delegated
	forgotten := forgottenUnmanaged(t)
	_ = forgotten
	reassignedParameter := reassignedParameterUnmanaged(t)
	_ = reassignedParameter
	escapedParameter := escapedParameterUnmanaged(t)
	_ = escapedParameter
	conditionalValue := conditionalUnmanaged(t)
	_ = conditionalValue
	readThenReplaceValue := readThenReplaceUnmanaged(t)
	_ = readThenReplaceValue
	pingThenResetValue := pingThenResetUnmanaged(t)
	_ = pingThenResetValue
	delegatedParameterValue := delegatedParameterUnmanaged(t)
	_ = delegatedParameterValue
	forwardValue := forwardUnmanaged(t)
	_ = forwardValue
	delegatedArgumentValue := delegatedArgumentUnmanaged(t)
	_ = delegatedArgumentValue
	keptAddressValue := keptAddressManaged(t)
	_ = keptAddressValue
	releasedCopy := releasedCopyManaged(t)
	_ = releasedCopy
	keptStored := keptStoredManaged(t)
	_ = keptStored
	nestedDefaultValue := nestedDefaultManaged(t)
	_ = nestedDefaultValue
	closeOrDefaultValue := closeOrDefaultManaged(t)
	_ = closeOrDefaultValue
	deferValue := deferManaged(t)
	_ = deferValue
}
`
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
				"resource-not-closed": rules.SeverityWarn,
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
	// Sending, returning, storing or passing on the value hands it off, as
	// does a goroutine or deferred call that closes it before the method
	// forgets it, a loop that closes it before moving on, storing it while replacing it, or
	// passing its address to a callee that only reads through it, so the
	// cleanup manages it. A nil default keeps the hand-off as well, since
	// only a nil value is lost. A method or function that may replace the
	// value, or hand its address to a callee that may write through it, on
	// some path before it ends the value, or that delegates to one that
	// does, may close another value, so the cleanup does not.
	want := map[int]string{
		strings.Index(
			input,
			"conditionalParameter := conditionalParameterUnmanaged",
		): "conditionalParameter",
		strings.Index(input, "delegated := delegatedUnmanaged"): "delegated",
		strings.Index(input, "forgotten := forgottenUnmanaged"): "forgotten",
		strings.Index(
			input,
			"reassignedParameter := reassignedParameterUnmanaged",
		): "reassignedParameter",
		strings.Index(
			input,
			"escapedParameter := escapedParameterUnmanaged",
		): "escapedParameter",
		strings.Index(
			input,
			"conditionalValue := conditionalUnmanaged",
		): "conditionalValue",
		strings.Index(
			input,
			"readThenReplaceValue := readThenReplaceUnmanaged",
		): "readThenReplaceValue",
		strings.Index(
			input,
			"pingThenResetValue := pingThenResetUnmanaged",
		): "pingThenResetValue",
		strings.Index(
			input,
			"delegatedParameterValue := delegatedParameterUnmanaged",
		): "delegatedParameterValue",
		strings.Index(input, "forwardValue := forwardUnmanaged"): "forwardValue",
		strings.Index(
			input,
			"delegatedArgumentValue := delegatedArgumentUnmanaged",
		): "delegatedArgumentValue",
	}
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != len(want) {
		t.Fatalf("cleanup hand-off diagnostics = %#v", result)
	}
	for _, diagnostic := range result.Files[0].Diagnostics {
		name, found := want[diagnostic.Range.Start]
		if !found || diagnostic.Range.End != diagnostic.Range.Start + len(name) {
			t.Fatalf("cleanup hand-off diagnostic = %#v", diagnostic)
		}
		delete(want, diagnostic.Range.Start)
	}
	if len(want) != 0 {
		t.Fatalf("missing cleanup hand-off diagnostics = %#v", want)
	}
}

// TestResourceNotClosedCleanupReadsAddressFactsAcrossPackages covers an
// address passed to a callee in another package: one that only closes
// the value through the pointer manages it, one that writes through it
// does not.
func TestResourceNotClosedCleanupReadsAddressFactsAcrossPackages(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/cleanupaddress\n\ngo 1.26.0\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "lib", "lib.go"),
		`package lib

type Resource struct{}

func (*Resource) Close() error { return nil }

func Release(value **Resource) { _ = (*value).Close() }

func Reset(value **Resource) { *value = &Resource{} }
`,
	)
	input := `package sample

import (
	"testing"

	"example.com/cleanupaddress/lib"
)

func release(value *lib.Resource) { lib.Release(&value) }

func reset(value *lib.Resource) {
	lib.Reset(&value)
	_ = value.Close()
}

func releasedManaged(t *testing.T) *lib.Resource {
	value := &lib.Resource{}
	t.Cleanup(func() { release(value) })
	return value
}

func resetUnmanaged(t *testing.T) *lib.Resource {
	value := &lib.Resource{}
	t.Cleanup(func() { reset(value) })
	return value
}

func use(t *testing.T) {
	released := releasedManaged(t)
	_ = released
	reset := resetUnmanaged(t)
	_ = reset
}
`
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
				"resource-not-closed": rules.SeverityWarn,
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
	start := strings.Index(input, "reset := resetUnmanaged")
	if len(result.Files) != 1 ||
		len(result.Files[0].Diagnostics) != 1 ||
		result.Files[0].Diagnostics[0].Range.Start != start ||
		result.Files[0].Diagnostics[0].Range.End != start + len("reset") {
		t.Fatalf("cross-package address diagnostics = %#v", result)
	}
}

// TestResourceNotClosedCleanupFollowsPeeksThroughAddresses covers an
// address passed to a callee that only compares the value it points to
// or lends it to a borrowing call, in the same and another package. The
// rebound walk continues past such a call, so a later replacement keeps
// the cleanup from managing the value, while a callee that closes or
// keeps the value through the pointer still ends the walk.
func TestResourceNotClosedCleanupFollowsPeeksThroughAddresses(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/cleanuppeek\n\ngo 1.26.0\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "lib", "lib.go"),
		`package lib

type Resource struct{}

func (*Resource) Close() error { return nil }

func (*Resource) Ping() {}

func Peek(value **Resource) bool { return *value == nil }

func Release(value **Resource) { _ = (*value).Close() }
`,
	)
	input := `package sample

import (
	"testing"

	"example.com/cleanuppeek/lib"
)

var (
	fallback = &lib.Resource{}
	stored *lib.Resource
)

func peek(value **lib.Resource) { _ = *value == nil }

func pingThrough(value **lib.Resource) { (*value).Ping() }

func keepThrough(value **lib.Resource) { stored = *value }

func peekThenSwap(value *lib.Resource) {
	peek(&value)
	value = fallback
	_ = value.Close()
}

func pingThenSwap(value *lib.Resource) {
	pingThrough(&value)
	value = fallback
	_ = value.Close()
}

func importedPeekThenSwap(value *lib.Resource) {
	if lib.Peek(&value) {
		return
	}
	value = fallback
	_ = value.Close()
}

func peekThenClose(value *lib.Resource) {
	peek(&value)
	_ = value.Close()
}

func importedReleaseThenSwap(value *lib.Resource) {
	lib.Release(&value)
	value = fallback
}

func keepThenSwap(value *lib.Resource) {
	keepThrough(&value)
	value = fallback
	_ = value.Close()
}

func peekedUnmanaged(t *testing.T) *lib.Resource {
	value := &lib.Resource{}
	t.Cleanup(func() { peekThenSwap(value) })
	return value
}

func pingedUnmanaged(t *testing.T) *lib.Resource {
	value := &lib.Resource{}
	t.Cleanup(func() { pingThenSwap(value) })
	return value
}

func importedPeekUnmanaged(t *testing.T) *lib.Resource {
	value := &lib.Resource{}
	t.Cleanup(func() { importedPeekThenSwap(value) })
	return value
}

func peekedClosedManaged(t *testing.T) *lib.Resource {
	value := &lib.Resource{}
	t.Cleanup(func() { peekThenClose(value) })
	return value
}

func importedReleaseManaged(t *testing.T) *lib.Resource {
	value := &lib.Resource{}
	t.Cleanup(func() { importedReleaseThenSwap(value) })
	return value
}

func keptManaged(t *testing.T) *lib.Resource {
	value := &lib.Resource{}
	t.Cleanup(func() { keepThenSwap(value) })
	return value
}

func use(t *testing.T) {
	peeked := peekedUnmanaged(t)
	_ = peeked
	pinged := pingedUnmanaged(t)
	_ = pinged
	importedPeek := importedPeekUnmanaged(t)
	_ = importedPeek
	peekedClosed := peekedClosedManaged(t)
	_ = peekedClosed
	importedRelease := importedReleaseManaged(t)
	_ = importedRelease
	kept := keptManaged(t)
	_ = kept
}
`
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
				"resource-not-closed": rules.SeverityWarn,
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
	want := map[int]string{
		strings.Index(input, "peeked := peekedUnmanaged"): "peeked",
		strings.Index(input, "pinged := pingedUnmanaged"): "pinged",
		strings.Index(input, "importedPeek := importedPeekUnmanaged"): "importedPeek",
	}
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != len(want) {
		t.Fatalf("cleanup peek diagnostics = %#v", result)
	}
	for _, diagnostic := range result.Files[0].Diagnostics {
		name, found := want[diagnostic.Range.Start]
		if !found || diagnostic.Range.End != diagnostic.Range.Start + len(name) {
			t.Fatalf("cleanup peek diagnostic = %#v", diagnostic)
		}
		delete(want, diagnostic.Range.Start)
	}
	if len(want) != 0 {
		t.Fatalf("missing cleanup peek diagnostics = %#v", want)
	}
}

func TestResourceNotClosedUsesGuaranteedDirectReceiverEffects(t *testing.T) {
	t.Parallel()

	input := `package sample

type resource struct{}

func open() (*resource, error) { return &resource{}, nil }
func (*resource) Close() error { return nil }
func (value *resource) Shutdown() error { return value.Close() }
func (value *resource) MaybeShutdown(closeNow bool) error {
	if closeNow { return value.Close() }
	return nil
}

type dynamicResource interface {
	Close() error
	Shutdown() error
}

type innerResource struct{}
func (*innerResource) Shutdown() error { return nil }
type promotedResource struct{ *innerResource }
func (*promotedResource) Close() error { return nil }
func openPromoted() (*promotedResource, error) {
	return &promotedResource{innerResource: &innerResource{}}, nil
}

func direct() error {
	value, err := open()
	if err != nil { return err }
	return value.Shutdown()
}

func methodExpression() error {
	value, err := open()
	if err != nil { return err }
	return (*resource).Shutdown(value)
}

func conditional(closeNow bool) error {
	value, err := open()
	if err != nil { return err }
	return value.MaybeShutdown(closeNow)
}

func dynamic() error {
	var value dynamicResource
	var err error
	value, err = open()
	if err != nil { return err }
	return value.Shutdown()
}

func promoted() error {
	value, err := openPromoted()
	if err != nil { return err }
	return value.Shutdown()
}
`
	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/directreceivereffects\n\ngo 1.26.0\n",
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
				"resource-not-closed": rules.SeverityWarn,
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
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 3 {
		t.Fatalf("direct receiver effect diagnostics = %#v", result)
	}
	want := map[int]string{
		strings.Index(
			input,
			"value, err := open()\n\tif err != nil { return err }\n\treturn value.MaybeShutdown",
		): "value",
		strings.Index(
			input,
			"value, err = open()\n\tif err != nil { return err }\n\treturn value.Shutdown",
		): "value",
		strings.Index(input, "value, err := openPromoted()"): "value",
	}
	for _, diagnostic := range result.Files[0].Diagnostics {
		name, found := want[diagnostic.Range.Start]
		if !found || diagnostic.Range.End != diagnostic.Range.Start + len(name) {
			t.Fatalf("direct receiver effect diagnostic = %#v", diagnostic)
		}
		delete(want, diagnostic.Range.Start)
	}
	if len(want) != 0 {
		t.Fatalf("missing direct receiver effect diagnostics = %#v", want)
	}
}

func TestResourceNotClosedUsesReachableWorkspaceModuleReceiverEffects(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	app := filepath.Join(root, "app")
	helper := filepath.Join(root, "helper")
	writeFixture(
		t,
		filepath.Join(root, "go.work"),
		"go 1.26.0\n\nuse (\n\t./app\n\t./helper\n)\n",
	)
	writeFixture(
		t,
		filepath.Join(app, "go.mod"),
		"module example.com/app\n\ngo 1.26.0\n\nrequire example.com/helper v0.0.0\n",
	)
	writeFixture(t, filepath.Join(helper, "go.mod"), "module example.com/helper\n\ngo 1.26.0\n")
	writeFixture(
		t,
		filepath.Join(helper, "helper.go"),
		`package helper

type Resource struct{}

func (*Resource) Close() error { return nil }

func (resource *Resource) Shutdown() error { return resource.Close() }
`,
	)
	writeFixture(
		t,
		filepath.Join(app, "sample.go"),
		`package app

import (
	"testing"

	"example.com/helper"
)

func open(t *testing.T) *helper.Resource {
	resource := &helper.Resource{}
	t.Cleanup(func() { _ = resource.Shutdown() })
	return resource
}

func use(t *testing.T) {
	resource := open(t)
	_ = resource
}
`,
	)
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
				"resource-not-closed": rules.SeverityWarn,
			},
			SourceGoVersion: "go1.26",
		},
		analysis.PackageLoadOptions{
			Dir: app,
			Patterns: []string{"."},
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 0 {
		t.Fatalf("workspace receiver cleanup diagnostics = %#v", result)
	}
}

func TestResourceNotClosedExcludesSourceProvenNoOpClosers(t *testing.T) {
	t.Parallel()

	input := `package sample

type returnNilCloser struct{}

func (*returnNilCloser) Close() error { return nil }
func openReturnNilCloser() *returnNilCloser { return &returnNilCloser{} }

type inertFieldCloser struct { closeErr error }

func (closer *inertFieldCloser) Close() error { return closer.closeErr }
func openInertFieldCloser() *inertFieldCloser { return &inertFieldCloser{} }

var packageCloseErr error

type packageValueCloser struct{}

func (*packageValueCloser) Close() error { return packageCloseErr }
func openPackageValueCloser() *packageValueCloser { return &packageValueCloser{} }

type mutatingCloser struct { closed bool }

func (closer *mutatingCloser) Close() error { closer.closed = true; return nil }
func openMutatingCloser() *mutatingCloser { return &mutatingCloser{} }

type nestedCloser struct { closer interface { Close() error } }

func (closer *nestedCloser) Close() error { return closer.closer.Close() }
func openNestedCloser() *nestedCloser { return &nestedCloser{} }

var globallyClosed bool

type globalCloser struct{}

func (*globalCloser) Close() error { globallyClosed = true; return nil }
func openGlobalCloser() *globalCloser { return &globalCloser{} }

type helperCloser struct{}

func closeHelper() error { return nil }
func (*helperCloser) Close() error { return closeHelper() }
func openHelperCloser() *helperCloser { return &helperCloser{} }

func returnNil() error {
	closer := openReturnNilCloser()
	_ = closer
	return nil
}

func inertField() error {
	closer := openInertFieldCloser()
	_ = closer
	return nil
}

func packageValue() error {
	closer := openPackageValueCloser()
	_ = closer
	return nil
}

func mutating() error {
	closer := openMutatingCloser()
	_ = closer
	return nil
}

func nested() error {
	closer := openNestedCloser()
	_ = closer
	return nil
}

func global() error {
	closer := openGlobalCloser()
	_ = closer
	return nil
}

func helper() error {
	closer := openHelperCloser()
	_ = closer
	return nil
}
`
	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/inertclosers\n\ngo 1.26.0\n",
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
				"resource-not-closed": rules.SeverityWarn,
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
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 6 {
		t.Fatalf("no-op closer diagnostics = %#v", result)
	}
	want := map[int]struct{}{
		strings.Index(input, "closer := openReturnNilCloser()"): {},
		strings.Index(input, "closer := openPackageValueCloser()"): {},
		strings.Index(input, "closer := openMutatingCloser()"): {},
		strings.Index(input, "closer := openNestedCloser()"): {},
		strings.Index(input, "closer := openGlobalCloser()"): {},
		strings.Index(input, "closer := openHelperCloser()"): {},
	}
	for _, diagnostic := range result.Files[0].Diagnostics {
		if _, found := want[diagnostic.Range.Start];
			!found || diagnostic.Range.End != diagnostic.Range.Start + len("closer") {
			t.Fatalf("no-op closer diagnostic = %#v", diagnostic)
		}
		delete(want, diagnostic.Range.Start)
	}
	if len(want) != 0 {
		t.Fatalf("missing stateful closer diagnostics = %#v", want)
	}
}

func TestResourceNotClosedMetadata(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	metadata, found := registry.Metadata("resource-not-closed")
	if !found ||
		metadata.DefaultSeverity != rules.SeverityWarn ||
		!reflect.DeepEqual(metadata.Presets, []rules.Preset{rules.PresetSuspicious}) ||
		metadata.Requirement != rules.RequireControlFlow ||
		len(metadata.NodeInterests) != 0 ||
		len(metadata.Fixes) != 0 {
		t.Fatalf("resource-not-closed metadata = %#v, found = %v", metadata, found)
	}
}

func TestResourceNotClosedDelegatesSpecializedWriterLifecycles(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/resourcewriterownership\n\ngo 1.26.0\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "sample.go"),
		`package sample

import (
	"archive/tar"
	"compress/gzip"
	"io"
	"io/fs"
	"mime/multipart"
)

func archive(output io.Writer, input fs.FS) error {
	writer := tar.NewWriter(output)
	if err := writer.AddFS(input); err != nil {
		return err
	}
	return nil
}

func encode(output io.Writer) error {
	writer := gzip.NewWriter(output)
	if _, err := writer.Write([]byte("payload")); err != nil {
		return err
	}
	return nil
}

func encodeLevel(output io.Writer) error {
	writer, err := gzip.NewWriterLevel(output, gzip.BestSpeed)
	if err != nil {
		return err
	}
	if _, err := writer.Write([]byte("payload")); err != nil {
		return err
	}
	return nil
}

func validateBoundary(output io.Writer) error {
	writer := multipart.NewWriter(output)
	return writer.SetBoundary("fixture-boundary")
}
`,
	)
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
				"resource-not-closed": rules.SeverityWarn,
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
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 0 {
		t.Fatalf("generic writer lifecycle diagnostics = %#v", result)
	}
}

func TestResourceNotClosedTransfersConstructorCallbackCaptures(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/resourceconstructorcapture\n\ngo 1.26.0\n",
	)
	input := `package sample

type resource struct{}
type callbacks struct{ run func() }
type callbackList []func()

func (*resource) Close() error { return nil }
func open(any) (*resource, error) { return &resource{}, nil }
func retain(any) {}

func captured() error {
	var value *resource
	value, err := open(func() { _ = value.Close() })
	if err != nil {
		return err
	}
	return nil
}

func unrelatedCapture() error {
	other := &resource{}
	value, err := open(func() { _ = other.Close() })
	if err != nil {
		return err
	}
	_ = value
	return nil
}

func indirectCapture() error {
	var value *resource
	hooks := callbacks{run: func() { _ = value.Close() }}
	value, err := open(hooks)
	if err != nil {
		return err
	}
	return nil
}

func replacedCapture() error {
	var value *resource
	hooks := callbacks{run: func() { _ = value.Close() }}
	hooks = callbacks{}
	value, err := open(hooks)
	if err != nil {
		return err
	}
	_ = value
	return nil
}

func conditionalCapture(enabled bool) error {
	var value *resource
	hooks := callbacks{}
	if enabled {
		hooks = callbacks{run: func() { _ = value.Close() }}
	}
	value, err := open(hooks)
	if err != nil {
		return err
	}
	_ = value
	return nil
}

func fieldReplacedCapture() error {
	var value *resource
	hooks := callbacks{run: func() { _ = value.Close() }}
	hooks.run = func() {}
	value, err := open(hooks)
	if err != nil {
		return err
	}
	_ = value
	return nil
}

func nestedFieldReplacedCapture(enabled bool) error {
	var value *resource
	hooks := callbacks{run: func() { _ = value.Close() }}
	if enabled {
		hooks.run = func() {}
		value, err := open(hooks)
		if err != nil {
			return err
		}
		_ = value
	}
	return nil
}

func indexedReplacedCapture() error {
	var value *resource
	hooks := callbackList{func() { _ = value.Close() }}
	hooks[0] = func() {}
	value, err := open(hooks)
	if err != nil {
		return err
	}
	_ = value
	return nil
}

func observedStableCapture() error {
	var value *resource
	hooks := callbacks{run: func() { _ = value.Close() }}
	_ = hooks.run
	value, err := open(hooks)
	if err != nil {
		return err
	}
	return nil
}

func escapedCapture() error {
	var value *resource
	hooks := callbacks{run: func() { _ = value.Close() }}
	retain(&hooks)
	value, err := open(hooks)
	if err != nil {
		return err
	}
	_ = value
	return nil
}

func callExposedCapture() error {
	var value *resource
	hooks := callbacks{run: func() { _ = value.Close() }}
	retain(hooks)
	value, err := open(hooks)
	if err != nil {
		return err
	}
	_ = value
	return nil
}

func addressedFieldCapture() error {
	var value *resource
	hooks := callbacks{run: func() { _ = value.Close() }}
	callback := &hooks.run
	_ = callback
	value, err := open(hooks)
	if err != nil {
		return err
	}
	_ = value
	return nil
}
`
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
				"resource-not-closed": rules.SeverityWarn,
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
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 9 {
		t.Fatalf("constructor callback capture diagnostics = %#v", result)
	}
	wantOffsets := make(map[int]struct{})
	for _, function := range
		[]string{
			"unrelatedCapture",
			"replacedCapture",
			"conditionalCapture",
			"fieldReplacedCapture",
			"nestedFieldReplacedCapture",
			"indexedReplacedCapture",
			"escapedCapture",
			"callExposedCapture",
			"addressedFieldCapture",
		} {
		functionOffset := strings.Index(input, "func " + function)
		if functionOffset < 0 {
			t.Fatalf("missing fixture function %q", function)
		}
		valueOffset := strings.Index(input[functionOffset:], "value, err := open")
		if valueOffset < 0 {
			t.Fatalf("missing acquisition in fixture function %q", function)
		}
		wantOffsets[functionOffset + valueOffset] = struct{}{}
	}
	for _, diagnostic := range result.Files[0].Diagnostics {
		if diagnostic.RuleID != "resource-not-closed" {
			t.Fatalf("constructor callback diagnostic = %#v", diagnostic)
		}
		if _, expected := wantOffsets[diagnostic.Range.Start]; !expected {
			t.Fatalf("unexpected constructor callback diagnostic = %#v", diagnostic)
		}
		delete(wantOffsets, diagnostic.Range.Start)
	}
	if len(wantOffsets) != 0 {
		t.Fatalf("missing constructor callback diagnostic offsets = %#v", wantOffsets)
	}
}

func BenchmarkResourceNotClosedPackageAnalysis(b *testing.B) {
	root := b.TempDir()
	writeFixture(
		b,
		filepath.Join(root, "go.mod"),
		"module example.com/resourcenotclosedbenchmark\n\ngo 1.25.0\n",
	)
	writeFixture(
		b,
		filepath.Join(root, "sample.go"),
		"package sample\nimport \"os\"\nfunc run() error { file, err := os.Open(\"input\"); if err != nil { return err }; _ = file.Name(); return nil }\n",
	)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		b.Fatal(err)
	}
	benchmarkPackageRuns(
		b,
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{
				"resource-not-closed": rules.SeverityWarn,
			},
			SourceGoVersion: "go1.25",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			ModuleMode: analysis.ModuleReadonly,
		},
		1,
	)
}

func BenchmarkDelegatedCleanupManagedResultPackageAnalysis(b *testing.B) {
	root := b.TempDir()
	writeFixture(
		b,
		filepath.Join(root, "go.mod"),
		"module example.com/delegatedcleanupbenchmark\n\ngo 1.26.0\n",
	)
	var input strings.Builder
	input.WriteString(
		"package sample\nimport \"testing\"\ntype Resource struct{}\n" +
			"func (*Resource) Close() error { return nil }\n",
	)
	for index := range 100 {
		fmt.Fprintf(
			&input,
			"func base%d(t testing.TB) *Resource { value := &Resource{}; t.Cleanup(func() { _ = value.Close() }); return value }; func delegate%d(t testing.TB) *Resource { return base%d(t) }; func run%d(t *testing.T) { value := delegate%d(t); _ = value }\n",
			index,
			index,
			index,
			index,
			index,
		)
	}
	writeFixture(b, filepath.Join(root, "sample.go"), input.String())
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		b.Fatal(err)
	}
	benchmarkPackageRuns(
		b,
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{
				"resource-not-closed": rules.SeverityWarn,
			},
			SourceGoVersion: "go1.26",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			ModuleMode: analysis.ModuleReadonly,
		},
		0,
	)
}

func TestResourceNotClosedTracksInitializedLocalDeclarations(t *testing.T) {
	t.Parallel()

	input := `package sample

import "os"

func missing() error {
	var file, err = os.Open("input")
	if err != nil { return err }
	_ = file.Name()
	return nil
}

func grouped() error {
	var (
		groupedFile, err = os.Open("input")
	)
	if err != nil { return err }
	_ = groupedFile.Name()
	return nil
}

func closed() error {
	var file, err = os.Open("input")
	if err != nil { return err }
	defer file.Close()
	return nil
}

func openOne() *os.File { return nil }

func unsupportedParallel() {
	var first, second = openOne(), openOne()
	_, _ = first, second
}

func unsupportedMultipleSpecifications() {
	var (
		first = openOne()
		second = openOne()
	)
	_, _ = first, second
}
`
	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/resourcedeclaration\n\ngo 1.25.0\n",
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
				"resource-not-closed": rules.SeverityWarn,
			},
			SourceGoVersion: "go1.25",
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
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 2 {
		t.Fatalf("initialized declaration result = %#v", result)
	}
	identifiers := []string{"file, err", "groupedFile, err"}
	for index, identifier := range identifiers {
		diagnostic := result.Files[0].Diagnostics[index]
		start := strings.Index(input, identifier)
		name := strings.SplitN(identifier, ",", 2)[0]
		if diagnostic.RuleID != "resource-not-closed" ||
			diagnostic.Range.Start != start ||
			diagnostic.Range.End != start + len(name) {
			t.Fatalf("initialized declaration diagnostic %d = %#v", index, diagnostic)
		}
	}
}

func TestResourceNotClosedReportsHelpersDeferredCodeCanChange(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/deferredcleanup\n\ngo 1.26.0\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "report", "report.go"),
		"package report\n\nfunc Recover() { _ = recover() }\n",
	)
	input := `package sample

import (
	"errors"
	"sync"
	"testing"

	"example.com/deferredcleanup/report"
)

type Client struct{}

func (*Client) Close() error { return nil }
func (*Client) Ping() error { return nil }

func NewClient(fail bool) (*Client, error) {
	if fail { return nil, errors.New("unavailable") }
	return &Client{}, nil
}

func NewRecoveringClient(fail bool) (*Client, error) {
	defer func() { _ = recover() }()
	if fail { return nil, errors.New("unavailable") }
	return &Client{}, nil
}

func recoveringGuarded(t *testing.T) (*Client, error) {
	native, err := NewRecoveringClient(false)
	if err == nil { t.Cleanup(func() { _ = native.Close() }) }
	return native, err
}

func handler() { _ = recover() }

// A recovered step panic returns the client beside the error, so a
// caller that registers the cleanup only for a nil error leaks it.
func NewHandledClient() (client *Client, err error) {
	defer handler()
	client = &Client{}
	err = errors.New("unavailable")
	step(true)
	return nil, errors.New("unavailable")
}

func NewReportedClient() (client *Client, err error) {
	defer report.Recover()
	client = &Client{}
	err = errors.New("unavailable")
	step(true)
	return nil, errors.New("unavailable")
}

var mu sync.Mutex

func NewUnlockedClient() (client *Client, err error) {
	mu.Lock()
	defer mu.Unlock()
	client = &Client{}
	err = errors.New("unavailable")
	step(true)
	return nil, errors.New("unavailable")
}

func handledGuarded(t *testing.T) (*Client, error) {
	native, err := NewHandledClient()
	if err == nil { t.Cleanup(func() { _ = native.Close() }) }
	return native, err
}

func reportedGuarded(t *testing.T) (*Client, error) {
	native, err := NewReportedClient()
	if err == nil { t.Cleanup(func() { _ = native.Close() }) }
	return native, err
}

func unlockedGuarded(t *testing.T) (*Client, error) {
	native, err := NewUnlockedClient()
	if err == nil { t.Cleanup(func() { _ = native.Close() }) }
	return native, err
}

type Clients []*Client

func NewClients() Clients { return Clients{&Client{}} }
func (Clients) Close() error { return nil }
func (clients *Clients) swap() { *clients = NewClients() }
func (clients Clients) peek() int { return len(clients) }

func step(explode bool) {
	if explode { panic("step") }
}

func recoveredNamed(t *testing.T, explode bool) (client *Client) {
	defer func() { _ = recover() }()
	client = &Client{}
	step(explode)
	native, _ := NewClient(false)
	t.Cleanup(func() { _ = native.Close() })
	return native
}

func recoveredUnwritten(t *testing.T) (client *Client) {
	defer func() { _ = recover() }()
	native, _ := NewClient(false)
	t.Cleanup(func() { _ = native.Close() })
	return native
}

func recoveredGuard(t *testing.T) (*Client, error) {
	defer func() { _ = recover() }()
	native, err := NewClient(false)
	if err == nil { t.Cleanup(func() { _ = native.Close() }) }
	return native, err
}

func swapped(t *testing.T) (clients Clients) {
	defer clients.swap()
	native := NewClients()
	t.Cleanup(func() { _ = native.Close() })
	return native
}

func peeked(t *testing.T) (clients Clients) {
	defer clients.peek()
	native := NewClients()
	t.Cleanup(func() { _ = native.Close() })
	return native
}

func use(t *testing.T) {
	named := recoveredNamed(t, false)
	_ = named.Ping()
	unwritten := recoveredUnwritten(t)
	_ = unwritten.Ping()
	guarded, _ := recoveredGuard(t)
	_ = guarded.Ping()
	recovering, _ := recoveringGuarded(t)
	_ = recovering.Ping()
	swappedClients := swapped(t)
	_ = swappedClients.peek()
	peekedClients := peeked(t)
	_ = peekedClients.peek()
	handled, _ := handledGuarded(t)
	_ = handled.Ping()
	reported, _ := reportedGuarded(t)
	_ = reported.Ping()
	unlocked, _ := unlockedGuarded(t)
	_ = unlocked.Ping()
}
`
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
				"resource-not-closed": rules.SeverityWarn,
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
	if len(result.Files) != 1 {
		t.Fatalf("deferred cleanup-managed result = %#v", result)
	}
	want := map[int]string{
		strings.Index(input, "named := recoveredNamed"): "named",
		strings.Index(input, "swappedClients := swapped"): "swappedClients",
		strings.Index(input, "handled, _ :="): "handled",
		strings.Index(input, "reported, _ :="): "reported",
	}
	for _, diagnostic := range result.Files[0].Diagnostics {
		name, found := want[diagnostic.Range.Start]
		if diagnostic.RuleID != "resource-not-closed" ||
			!found ||
			diagnostic.Range.End != diagnostic.Range.Start + len(name) {
			t.Fatalf("deferred cleanup-managed diagnostic = %#v", diagnostic)
		}
		delete(want, diagnostic.Range.Start)
	}
	if len(want) != 0 {
		t.Fatalf("missing deferred cleanup-managed diagnostics = %#v", want)
	}
}

func TestResourceNotClosedReportsHelpersNamedRecoverHandlersCanChange(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/namedrecover\n\ngo 1.26.0\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "recovery", "recovery.go"),
		`package recovery

func Recover() { _ = recover() }
func Factory() func() { return func() { _ = recover() } }
`,
	)
	input := `package sample

import (
	"errors"
	"testing"

	"example.com/namedrecover/recovery"
)

type Client struct{}

func (*Client) Close() error { return nil }
func (*Client) Ping() error { return nil }

func NewClient(fail bool) (*Client, error) {
	if fail { return nil, errors.New("unavailable") }
	return &Client{}, nil
}

func handler() { _ = recover() }
func cleanup() {}
func factory() func() { return func() { _ = recover() } }
func indirect() func() { return recovery.Factory() }

func literal() func() {
	h := func() { _ = recover() }
	return h
}

func reboundLocal(recovering bool) func() {
	h := cleanup
	if recovering { h = handler }
	return h
}

func step(explode bool) {
	if explode { panic("step") }
}

func local(t *testing.T, explode bool) (client *Client) {
	defer handler()
	client = &Client{}
	step(explode)
	native, _ := NewClient(false)
	t.Cleanup(func() { _ = native.Close() })
	return native
}

func imported(t *testing.T, explode bool) (client *Client) {
	defer recovery.Recover()
	client = &Client{}
	step(explode)
	native, _ := NewClient(false)
	t.Cleanup(func() { _ = native.Close() })
	return native
}

func produced(t *testing.T, explode bool) (client *Client) {
	defer factory()()
	client = &Client{}
	step(explode)
	native, _ := NewClient(false)
	t.Cleanup(func() { _ = native.Close() })
	return native
}

func cleaned(t *testing.T, explode bool) (client *Client) {
	defer cleanup()
	client = &Client{}
	step(explode)
	native, _ := NewClient(false)
	t.Cleanup(func() { _ = native.Close() })
	return native
}

func delegated(t *testing.T, explode bool) (client *Client) {
	defer indirect()()
	client = &Client{}
	step(explode)
	native, _ := NewClient(false)
	t.Cleanup(func() { _ = native.Close() })
	return native
}

func literalHeld(t *testing.T, explode bool) (client *Client) {
	defer literal()()
	client = &Client{}
	step(explode)
	native, _ := NewClient(false)
	t.Cleanup(func() { _ = native.Close() })
	return native
}

func held(t *testing.T, explode bool) (client *Client) {
	h := handler
	defer h()
	client = &Client{}
	step(explode)
	native, _ := NewClient(false)
	t.Cleanup(func() { _ = native.Close() })
	return native
}

func reboundFactory(t *testing.T, explode bool) (client *Client) {
	defer reboundLocal(explode)()
	client = &Client{}
	step(explode)
	native, _ := NewClient(false)
	t.Cleanup(func() { _ = native.Close() })
	return native
}

func rebound(t *testing.T, explode bool) (client *Client) {
	h := cleanup
	if explode { h = handler }
	defer h()
	client = &Client{}
	step(explode)
	native, _ := NewClient(false)
	t.Cleanup(func() { _ = native.Close() })
	return native
}

func use(t *testing.T) {
	localClient := local(t, false)
	_ = localClient.Ping()
	importedClient := imported(t, false)
	_ = importedClient.Ping()
	producedClient := produced(t, false)
	_ = producedClient.Ping()
	cleanedClient := cleaned(t, false)
	_ = cleanedClient.Ping()
	delegatedClient := delegated(t, false)
	_ = delegatedClient.Ping()
	literalClient := literalHeld(t, false)
	_ = literalClient.Ping()
	heldClient := held(t, false)
	_ = heldClient.Ping()
	reboundClient := rebound(t, false)
	_ = reboundClient.Ping()
	reboundFactoryClient := reboundFactory(t, false)
	_ = reboundFactoryClient.Ping()
}
`
	writeFixture(t, filepath.Join(root, "sample.go"), input)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	want := []int{
		strings.Index(input, "localClient :="),
		strings.Index(input, "importedClient :="),
		strings.Index(input, "producedClient :="),
		strings.Index(input, "delegatedClient :="),
		strings.Index(input, "literalClient :="),
		strings.Index(input, "heldClient :="),
	}
	for name, session := range
		map[string]*analysis.PackageSession{
			"cold": nil,
			"session": analysis.NewPackageSession(),
		} {
		result, err := runFixturePackages(
			context.Background(),
			registry,
			analysis.RunOptions{
				Presets: []rules.Preset{},
				Overrides: map[string]rules.Severity{
					"resource-not-closed": rules.SeverityWarn,
				},
				SourceGoVersion: "go1.26",
				PackageSession: session,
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
		var got []int
		for _, file := range result.Files {
			for _, diagnostic := range file.Diagnostics {
				if diagnostic.RuleID != "resource-not-closed" {
					t.Fatalf(
						"%s named recover handler diagnostic = %#v",
						name,
						diagnostic,
					)
				}
				got = append(got, diagnostic.Range.Start)
			}
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf(
				"%s named recover handler diagnostics = %v, want %v",
				name,
				got,
				want,
			)
		}
	}
}

func TestResourceNotClosedKeepsOriginalsThroughUnboundCopies(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/unboundcopies\n\ngo 1.26.0\n",
	)
	input := `package sample

import (
	"errors"
	"fmt"
)

type pool struct{}

func (*pool) Close() error { return nil }

type Client struct {
	pool *pool
	name string
	timeout int
	hook func() error
}

func NewClient() (*Client, error) { return &Client{pool: &pool{}}, nil }

func (c *Client) Close() error { return c.pool.Close() }

func (c *Client) Ping() error { return nil }

func (c *Client) WithName(name string) *Client {
	peer := *c
	peer.name = name
	return &peer
}

func (c *Client) WithTimeout(timeout int) (*Client, error) {
	if timeout < 0 { return nil, errors.New("negative timeout") }
	peer := *c
	peer.timeout = timeout
	return &peer, nil
}

func validate(timeout int) error {
	if timeout < 0 { return errors.New("negative timeout") }
	return nil
}

func (c *Client) WithRetry(timeout int) (*Client, error) {
	peer := *c
	peer.timeout = timeout
	return &peer, validate(timeout)
}

func borrow(client *Client) error { return client.Ping() }

func own(client *Client) error { return client.Close() }

var retained []*Client

func keep(client *Client) { retained = append(retained, client) }

var dynamic func(*Client)

func inline() error {
	inlineUse, err := NewClient()
	if err != nil { return err }
	return inlineUse.WithName("x").Ping()
}

func chainedInline() error {
	chained, err := NewClient()
	if err != nil { return err }
	return chained.WithName("a").WithName("b").Ping()
}

func borrowed() error {
	lent, err := NewClient()
	if err != nil { return err }
	return borrow(lent.WithName("x"))
}

func formatted() error {
	printed, err := NewClient()
	if err != nil { return err }
	fmt.Println(printed.WithName("x"))
	return nil
}

func discarded() error {
	dropped, err := NewClient()
	if err != nil { return err }
	_, _ = dropped.WithTimeout(5)
	return nil
}

func unused() error {
	ignored, err := NewClient()
	if err != nil { return err }
	ignored.WithName("x")
	return nil
}

func blanked() error {
	assigned, err := NewClient()
	if err != nil { return err }
	_ = assigned.WithName("x")
	return nil
}

func declared() error {
	specified, err := NewClient()
	if err != nil { return err }
	var _ = specified.WithName("x")
	return nil
}

func parallel() error {
	paired, err := NewClient()
	if err != nil { return err }
	_, count := paired.WithName("x"), 1
	return validate(count)
}

func failing() error {
	failed, err := NewClient()
	if err != nil { return err }
	copied, err := failed.WithTimeout(5)
	if err != nil { return err }
	return copied.Close()
}

func rebinding() error {
	rebound, err := NewClient()
	if err != nil { return err }
	rebound, err = rebound.WithTimeout(5)
	if err != nil { return err }
	return rebound.Close()
}

func failingDeclared() error {
	declaredFail, err := NewClient()
	if err != nil { return err }
	var copied, copyErr = declaredFail.WithTimeout(5)
	if copyErr != nil { return copyErr }
	return copied.Close()
}

func failingSuccessBranch() error {
	successOnly, err := NewClient()
	if err != nil { return err }
	successCopy, err := successOnly.WithTimeout(5)
	if err == nil { return successCopy.Close() }
	return err
}

func failingInline() error {
	scoped, err := NewClient()
	if err != nil { return err }
	if copied, err := scoped.WithTimeout(5); err != nil {
		return err
	} else {
		return copied.Close()
	}
}

func failingClosed() error {
	released, err := NewClient()
	if err != nil { return err }
	copied, err := released.WithTimeout(5)
	if err != nil {
		_ = released.Close()
		return err
	}
	return copied.Close()
}

func failingUnproven() error {
	retried, err := NewClient()
	if err != nil { return err }
	copied, err := retried.WithRetry(5)
	if err != nil { return err }
	return copied.Close()
}

func failingDiscarded() error {
	blankFail, err := NewClient()
	if err != nil { return err }
	_, err = blankFail.WithTimeout(5)
	if err != nil {
		_ = blankFail.Close()
		return err
	}
	return nil
}

func failingBeside() error {
	other, err := NewClient()
	if err != nil { return err }
	defer other.Close()
	bystander, err := NewClient()
	if err != nil { return err }
	copied, err := other.WithTimeout(5)
	if err != nil {
		_ = bystander.Close()
		return err
	}
	return copied.Close()
}

func failingOverwrite() error {
	source, err := NewClient()
	if err != nil { return err }
	defer source.Close()
	replaced, err := NewClient()
	if err != nil { return err }
	replaced, err = source.WithTimeout(5)
	if err != nil {
		_ = replaced.Close()
		return err
	}
	return replaced.Close()
}

func failingWithReceiverArgument() error {
	mixed, err := NewClient()
	if err != nil { return err }
	copied, err := mixed.WithTimeout(len(mixed.name))
	if err != nil { return err }
	return copied.Close()
}

func failingUnguarded() error {
	unguarded, err := NewClient()
	if err != nil { return err }
	copied, err := unguarded.WithTimeout(5)
	_ = err
	for copied.Ping() != nil {
	}
	return copied.Close()
}

func owned() error {
	handed, err := NewClient()
	if err != nil { return err }
	return own(handed.WithName("x"))
}

func ownedChain() error {
	chainHanded, err := NewClient()
	if err != nil { return err }
	return own(chainHanded.WithName("a").WithName("b"))
}

func kept() error {
	stored, err := NewClient()
	if err != nil { return err }
	keep(stored.WithName("x"))
	return nil
}

func unknown() error {
	opaque, err := NewClient()
	if err != nil { return err }
	dynamic((opaque.WithName("x")))
	return nil
}

func hooked() error {
	dynamicReceiver, err := NewClient()
	if err != nil { return err }
	return dynamicReceiver.WithName("x").hook()
}

func closedInline() error {
	copyClosed, err := NewClient()
	if err != nil { return err }
	return copyClosed.WithName("x").Close()
}

func methodValue() error {
	bound, err := NewClient()
	if err != nil { return err }
	ping := bound.WithName("x").Ping
	return ping()
}

func returned() (*Client, error) {
	escaped, err := NewClient()
	if err != nil { return nil, err }
	return escaped.WithName("x"), nil
}

func closedAfterInline() error {
	closedAfter, err := NewClient()
	if err != nil { return err }
	_ = closedAfter.WithName("x").Ping()
	return closedAfter.Close()
}
`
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
				"resource-not-closed": rules.SeverityWarn,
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
	want := make(map[int]string)
	for _, name := range
		[]string{
			"inlineUse",
			"chained",
			"lent",
			"printed",
			"dropped",
			"ignored",
			"assigned",
			"specified",
			"paired",
			"blankFail",
			"bystander",
			"replaced",
			"failed",
			"rebound",
			"scoped",
			"declaredFail",
			"successOnly",
		} {
		want[strings.Index(input, name + ", err := NewClient")] = name
	}
	// An err == nil guard starts successCopy's obligation on the nil-error
	// edge, so it does not report; successOnly shares its alias group.
	diagnostics := 0
	for _, file := range result.Files {
		for _, diagnostic := range file.Diagnostics {
			diagnostics++
			name, found := want[diagnostic.Range.Start]
			if diagnostic.RuleID != "resource-not-closed" ||
				!found ||
				diagnostic.Range.End != diagnostic.Range.Start + len(name) {
				t.Errorf("unbound copy diagnostic = %#v", diagnostic)
				continue
			}
			delete(want, diagnostic.Range.Start)
		}
	}
	if len(want) != 0 {
		t.Fatalf("missing unbound copy diagnostics = %#v (of %d)", want, diagnostics)
	}
}

func TestResourceNotClosedStartsObligationOnNilErrorEdge(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/nilerroredge\n\ngo 1.26.0\n",
	)
	input := `package sample

import (
	"errors"
	"os"
)

type Conn struct{}

func (*Conn) Close() error { return nil }

func (*Conn) Ping() error { return nil }

func dial(address string) (*Conn, error) {
	if address == "" { return nil, errors.New("empty address") }
	return &Conn{}, nil
}

func check(address string) error {
	if address == "" { return errors.New("empty address") }
	return nil
}

func dialUnproven(address string) (*Conn, error) { return &Conn{}, check(address) }

func log(error) {}

func standard(path string) {
	file, err := os.Open(path)
	if err == nil { defer file.Close() }
}

func created(path string) {
	output, err := os.Create(path)
	if err == nil { defer output.Close() }
}

func opened(path string) {
	appended, err := os.OpenFile(path, os.O_APPEND, 0)
	if err == nil { defer appended.Close() }
}

func looped(paths []string) {
	for _, path := range paths {
		each, err := os.Open(path)
		if err != nil { continue }
		_ = each.Close()
	}
}

func compound(path string, ok bool) {
	joined, err := os.Open(path)
	if err == nil && ok { defer joined.Close() }
}

func standardReversed(path string) error {
	reversed, err := os.Open(path)
	if nil != err {
		log(err)
	} else {
		defer reversed.Close()
	}
	return err
}

func standardUnclosed(path string) {
	leaked, err := os.Open(path)
	if err == nil { _, _ = leaked.Stat() }
}

func local(address string) {
	conn, err := dial(address)
	if err == nil { defer conn.Close() }
}

func declared(address string) {
	var spec, err = dial(address)
	if err == nil { defer spec.Close() }
}

func otherError(address string, other error) error {
	foreign, err := dial(address)
	if other == nil { defer foreign.Close() }
	return err
}

func afterUse(address string) {
	used, err := dial(address)
	_ = used.Ping()
	if err == nil { defer used.Close() }
}

func unproven(address string) {
	guessed, err := dialUnproven(address)
	if err == nil { defer guessed.Close() }
}

func elseReturn(address string) error {
	branched, err := dial(address)
	if err == nil {
		return branched.Close()
	} else {
		return err
	}
}

func nested(address string, verbose bool) {
	inner, err := dial(address)
	if err == nil {
		if verbose { _ = inner.Ping() }
		defer inner.Close()
	}
}

func nestedPartial(address string, verbose bool) {
	partial, err := dial(address)
	if err == nil {
		if verbose { defer partial.Close() }
	}
}
`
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
				"resource-not-closed": rules.SeverityWarn,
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
	want := make(map[int]string)
	for _, name := range []string{"leaked", "foreign", "used", "guessed", "partial", "joined"} {
		want[strings.Index(input, name + ", err :=")] = name
	}
	for _, file := range result.Files {
		for _, diagnostic := range file.Diagnostics {
			name, found := want[diagnostic.Range.Start]
			if diagnostic.RuleID != "resource-not-closed" ||
				!found ||
				diagnostic.Range.End != diagnostic.Range.Start + len(name) {
				t.Errorf(
					"nil error edge diagnostic = %#v at %q",
					diagnostic,
					input[diagnostic.
						Range.
						Start:min(diagnostic.Range.End, len(input))],
				)
				continue
			}
			delete(want, diagnostic.Range.Start)
		}
	}
	if len(want) != 0 {
		t.Fatalf("missing nil error edge diagnostics = %#v", want)
	}
}

func TestResourceNotClosedReadsReceiverCopiesInHelperSummaries(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/helpercopies\n\ngo 1.26.0\n",
	)
	input := `package sample

type pool struct{}

func (*pool) Close() error { return nil }

type Client struct {
	pool *pool
	name string
}

func NewClient() (*Client, error) { return &Client{pool: &pool{}}, nil }

func (c *Client) Close() error { return c.pool.Close() }

func (c *Client) Ping() error { return nil }

func (c *Client) WithName(name string) *Client {
	peer := *c
	peer.name = name
	return &peer
}

func (c *Client) PingNamed() error { return c.WithName("x").Ping() }

func ping(c *Client) error { return c.WithName("x").Ping() }

func closeNamed(c *Client) error { return c.WithName("x").Close() }

func named(c *Client) *Client { return c.WithName("x") }

func own(c *Client) error { return c.Close() }

func ownNamed(c *Client) error { return own(c.WithName("x")) }

func pinged() error {
	helped, err := NewClient()
	if err != nil { return err }
	return ping(helped)
}

func pingedNamed() error {
	method, err := NewClient()
	if err != nil { return err }
	return method.PingNamed()
}

func closedInline() error {
	closedCopy, err := NewClient()
	if err != nil { return err }
	return closeNamed(closedCopy)
}

func returnedCopy() error {
	returned, err := NewClient()
	if err != nil { return err }
	copied := named(returned)
	return copied.Close()
}

func ownedCopy() error {
	owned, err := NewClient()
	if err != nil { return err }
	return ownNamed(owned)
}
`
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
				"resource-not-closed": rules.SeverityWarn,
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
	want := make(map[int]string)
	for _, name := range []string{"helped", "method"} {
		want[strings.Index(input, name + ", err := NewClient")] = name
	}
	for _, file := range result.Files {
		for _, diagnostic := range file.Diagnostics {
			name, found := want[diagnostic.Range.Start]
			if diagnostic.RuleID != "resource-not-closed" ||
				!found ||
				diagnostic.Range.End != diagnostic.Range.Start + len(name) {
				t.Errorf("helper copy diagnostic = %#v", diagnostic)
				continue
			}
			delete(want, diagnostic.Range.Start)
		}
	}
	if len(want) != 0 {
		t.Fatalf("missing helper copy diagnostics = %#v", want)
	}
}

func TestResourceNotClosedReportsHelpersRecoveredWritesChange(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/recoveredwrites\n\ngo 1.26.0\n",
	)
	input := `package sample

import "testing"

type Client struct{}

func (*Client) Close() error { return nil }

type Session struct{ client *Client }

func (Session) Close() error { return nil }
func (Session) Ping() error { return nil }

type Sessions [1]*Client

func (Sessions) Close() error { return nil }
func (Sessions) Ping() error { return nil }

type Handle int

func (Handle) Close() error { return nil }
func (Handle) Ping() error { return nil }

func fieldWritten(t *testing.T) (session Session) {
	defer func() { _ = recover() }()
	session.client = &Client{}
	native := Session{}
	t.Cleanup(func() { _ = native.Close() })
	return native
}

func indexWritten(t *testing.T) (sessions Sessions) {
	defer func() { _ = recover() }()
	sessions[0] = &Client{}
	native := Sessions{}
	t.Cleanup(func() { _ = native.Close() })
	return native
}

func incremented(t *testing.T) (handle Handle) {
	defer func() { _ = recover() }()
	handle++
	native := Handle(0)
	t.Cleanup(func() { _ = native.Close() })
	return native
}

func fieldRead(t *testing.T) (session Session) {
	defer func() { _ = recover() }()
	_ = session.client
	native := Session{}
	t.Cleanup(func() { _ = native.Close() })
	return native
}

func use(t *testing.T) {
	written := fieldWritten(t)
	_ = written.Ping()
	indexed := indexWritten(t)
	_ = indexed.Ping()
	counted := incremented(t)
	_ = counted.Ping()
	read := fieldRead(t)
	_ = read.Ping()
}
`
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
				"resource-not-closed": rules.SeverityWarn,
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
	if len(result.Files) != 1 {
		t.Fatalf("recovered write result = %#v", result)
	}
	want := map[int]string{
		strings.Index(input, "written := fieldWritten"): "written",
		strings.Index(input, "indexed := indexWritten"): "indexed",
		strings.Index(input, "counted := incremented"): "counted",
	}
	for _, diagnostic := range result.Files[0].Diagnostics {
		name, found := want[diagnostic.Range.Start]
		if diagnostic.RuleID != "resource-not-closed" ||
			!found ||
			diagnostic.Range.End != diagnostic.Range.Start + len(name) {
			t.Fatalf("recovered write diagnostic = %#v", diagnostic)
		}
		delete(want, diagnostic.Range.Start)
	}
	if len(want) != 0 {
		t.Fatalf("missing recovered write diagnostics = %#v", want)
	}
}

func TestResourceNotClosedReadsNamedResultCopiesAsHandOffs(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/namedcopies\n\ngo 1.26.0\n",
	)
	input := `package sample

type pool struct{}

func (*pool) Close() error { return nil }

type Client struct {
	pool *pool
	name string
}

func NewClient() (*Client, error) { return &Client{pool: &pool{}}, nil }

func (c *Client) Close() error { return c.pool.Close() }

func (c *Client) Snap() (out Client) {
	out = *c
	return
}

func (c *Client) SnapExplicit() (out Client) {
	out = *c
	return out
}

func (c *Client) SnapIf(keep bool) (out Client) {
	out = *c
	if keep { return }
	return Client{}
}

func (c *Client) Check(skip bool) (out Client, size int) {
	if skip { return }
	out = *c
	size = len(out.name)
	return Client{}, size
}

func (c *Client) Verify() int {
	peer := *c
	_, size := peer.Check(false)
	return size
}

func drain(c *Client) int {
	var peer Client
	defer func() { peer.Close() }()
	peer = *c
	return len(peer.name)
}

func release(c *Client) error {
	var peer Client
	alias := &peer
	peer = *c
	return alias.Close()
}

func retire(c *Client) (out Client, err error) {
	alias := &out
	out = *c
	err = alias.Close()
	return Client{}, err
}

func (c *Client) Peek() (size int) {
	peer := *c
	size = len(peer.name)
	return
}

func naked() error {
	snapped, err := NewClient()
	if err != nil { return err }
	copied := snapped.Snap()
	return copied.Close()
}

func explicit() error {
	returned, err := NewClient()
	if err != nil { return err }
	copied := returned.SnapExplicit()
	return copied.Close()
}

func sometimes() error {
	kept, err := NewClient()
	if err != nil { return err }
	copied := kept.SnapIf(true)
	return copied.Close()
}

func checked() (int, error) {
	early, err := NewClient()
	if err != nil { return 0, err }
	_, size := early.Check(false)
	return size, nil
}

func verified() (int, error) {
	verifiedEarly, err := NewClient()
	if err != nil { return 0, err }
	return verifiedEarly.Verify(), nil
}

func drained() (int, error) {
	deferred, err := NewClient()
	if err != nil { return 0, err }
	return drain(deferred), nil
}

func released() error {
	pointed, err := NewClient()
	if err != nil { return err }
	return release(pointed)
}

func retired() error {
	resulted, err := NewClient()
	if err != nil { return err }
	_, err = retire(resulted)
	return err
}

func peeked() (int, error) {
	borrowed, err := NewClient()
	if err != nil { return 0, err }
	return borrowed.Peek(), nil
}
`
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
				"resource-not-closed": rules.SeverityWarn,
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
	want := make(map[int]string)
	for _, name := range []string{"early", "verifiedEarly", "borrowed"} {
		want[strings.Index(input, name + ", err := NewClient")] = name
	}
	for _, file := range result.Files {
		for _, diagnostic := range file.Diagnostics {
			name, found := want[diagnostic.Range.Start]
			if diagnostic.RuleID != "resource-not-closed" ||
				!found ||
				diagnostic.Range.End != diagnostic.Range.Start + len(name) {
				t.Errorf("named result copy diagnostic = %#v", diagnostic)
				continue
			}
			delete(want, diagnostic.Range.Start)
		}
	}
	if len(want) != 0 {
		t.Fatalf("missing named result copy diagnostics = %#v", want)
	}
}

// TestResourceNotClosedReadsRangeElementCopiesAsHandOffs covers helpers
// that copy a range element into a variable declared outside the loop. A
// copy that a naked or explicit return hands back after the loop hands the
// element off, so a caller that closes the returned copy is silent, while
// a copy that every return replaces or that is only read leaves the
// caller's obligation open.
func TestResourceNotClosedReadsRangeElementCopiesAsHandOffs(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/rangedcopies\n\ngo 1.26.0\n",
	)
	input := `package sample

type pool struct{}

func (*pool) Close() error { return nil }

type Client struct {
	pool *pool
	name string
}

func NewClient() (*Client, error) { return &Client{pool: &pool{}}, nil }

func (c *Client) Close() error { return c.pool.Close() }

func pick(clients ...*Client) (out Client) {
	for _, current := range clients { out = *current }
	return
}

func pickExplicit(clients ...*Client) (out Client) {
	for _, current := range clients { out = *current }
	return out
}

func pickIf(keep bool, clients ...*Client) (out Client) {
	for _, current := range clients { out = *current }
	if keep { return }
	return Client{}
}

func last(clients ...*Client) Client {
	var kept Client
	for _, current := range clients { kept = *current }
	return kept
}

func pickReplaced(clients ...*Client) (out Client) {
	for _, current := range clients { out = *current }
	return Client{}
}

func measure(clients ...*Client) (out Client, size int) {
	for _, current := range clients { out = *current }
	size = len(out.name)
	return Client{}, size
}

func resetSize(clients ...*Client) int {
	kept := Client{}
	for _, current := range clients { kept = *current }
	return len(kept.name)
}

func emptySize(clients ...*Client) (Client, int) {
	var kept Client
	if len(clients) == 0 { return kept, 0 }
	for _, current := range clients { kept = *current }
	return Client{}, len(kept.name)
}

func lastSize(clients ...*Client) int {
	var kept Client
	for _, current := range clients { kept = *current }
	return len(kept.name)
}

func naked() error {
	picked, err := NewClient()
	if err != nil { return err }
	copied := pick(picked)
	return copied.Close()
}

func explicit() error {
	returned, err := NewClient()
	if err != nil { return err }
	copied := pickExplicit(returned)
	return copied.Close()
}

func sometimes() error {
	kept, err := NewClient()
	if err != nil { return err }
	copied := pickIf(true, kept)
	return copied.Close()
}

func local() error {
	held, err := NewClient()
	if err != nil { return err }
	copied := last(held)
	return copied.Close()
}

func replaced() error {
	dropped, err := NewClient()
	if err != nil { return err }
	other := pickReplaced(dropped)
	return other.Close()
}

func measured() (int, error) {
	measuredOnly, err := NewClient()
	if err != nil { return 0, err }
	_, size := measure(measuredOnly)
	return size, nil
}

func reset() (int, error) {
	resetOnly, err := NewClient()
	if err != nil { return 0, err }
	return resetSize(resetOnly), nil
}

func empty() (int, error) {
	emptyOnly, err := NewClient()
	if err != nil { return 0, err }
	_, size := emptySize(emptyOnly)
	return size, nil
}

func sized() (int, error) {
	borrowed, err := NewClient()
	if err != nil { return 0, err }
	return lastSize(borrowed), nil
}
`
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
				"resource-not-closed": rules.SeverityWarn,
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
	want := make(map[int]string)
	for _, name := range
		[]string{"dropped", "measuredOnly", "resetOnly", "emptyOnly", "borrowed"} {
		want[strings.Index(input, name + ", err := NewClient")] = name
	}
	for _, file := range result.Files {
		for _, diagnostic := range file.Diagnostics {
			name, found := want[diagnostic.Range.Start]
			if diagnostic.RuleID != "resource-not-closed" ||
				!found ||
				diagnostic.Range.End != diagnostic.Range.Start + len(name) {
				t.Errorf("range element copy diagnostic = %#v", diagnostic)
				continue
			}
			delete(want, diagnostic.Range.Start)
		}
	}
	if len(want) != 0 {
		t.Fatalf("missing range element copy diagnostics = %#v", want)
	}
}

// resourceNotClosedNames runs resource-not-closed over one sample file
// and returns the names it reports, in source order.
func resourceNotClosedNames(t *testing.T, input string) []string {
	t.Helper()
	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/standardmodels\n\ngo 1.26.0\n",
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
				"resource-not-closed": rules.SeverityWarn,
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
	names := make([]string, 0)
	for _, file := range result.Files {
		for _, diagnostic := range file.Diagnostics {
			if diagnostic.RuleID != "resource-not-closed" {
				t.Fatalf("unexpected diagnostic = %#v", diagnostic)
			}
			names = append(names, input[diagnostic.Range.Start:diagnostic.Range.End])
		}
	}
	return names
}

func TestResourceNotClosedReadsStandardNilErrorModels(t *testing.T) {
	t.Parallel()

	// The standard models prove os.Open, os.Create and os.OpenFile nil
	// beside every error. net.Dial, sql.Open and DB.QueryContext do not
	// document their value beside an error, so a close only under
	// err == nil keeps the obligation on the failing branch.
	input := `package sample

import (
	"context"
	"database/sql"
	"net"
	"os"
)

func standard(path string) {
	file, err := os.Open(path)
	if err == nil { defer file.Close() }
	output, err := os.Create(path)
	if err == nil { defer output.Close() }
	appended, err := os.OpenFile(path, os.O_APPEND, 0)
	if err == nil { defer appended.Close() }
}

func dial(address string) {
	conn, err := net.Dial("tcp", address)
	if err == nil { defer conn.Close() }
}

func connect(ctx context.Context) {
	db, err := sql.Open("driver", "source")
	if err == nil { defer db.Close() }
	pool, err := sql.Open("driver", "source")
	if err != nil { return }
	defer pool.Close()
	rows, err := pool.QueryContext(ctx, "select 1")
	if err == nil { defer rows.Close() }
}
`
	got := resourceNotClosedNames(t, input)
	want := []string{"conn", "db", "rows"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("standard model diagnostics = %#v, want %#v", got, want)
	}
}

func TestResourceNotClosedCoversEarlierSuccessGuards(t *testing.T) {
	t.Parallel()

	// A returning guard before the err != nil guard whose body may run
	// while the error is nil carries the obligation into that body, unless
	// its condition uses the resource other than in resource != nil. Any
	// other earlier returning guard is still skipped.
	input := `package sample

import (
	"errors"
	"io/fs"
	"os"
)

type Conn struct{}

func (*Conn) Close() error { return nil }

func check(address string) error {
	if address == "" { return errors.New("empty address") }
	return nil
}

func dialUnproven(address string) (*Conn, error) { return &Conn{}, check(address) }

func quick(path string, fast bool) error {
	early, err := os.Open(path)
	if err == nil && fast { return nil }
	if err != nil { return err }
	return early.Close()
}

func success(path string) error {
	direct, err := os.Open(path)
	if nil == err { return nil }
	if err != nil { return err }
	return direct.Close()
}

func nested(path string, fast bool, slow bool) error {
	deep, err := os.Open(path)
	if fast && (slow && err == nil) { return nil }
	if err != nil { return err }
	return deep.Close()
}

func closed(path string, fast bool) error {
	shut, err := os.Open(path)
	if err == nil && fast { return shut.Close() }
	if err != nil { return err }
	return shut.Close()
}

func after(path string, fast bool) error {
	later, err := os.Open(path)
	if err == nil && fast { return later.Close() }
	if err != nil { return err }
	return nil
}

func nilValue(path string) error {
	guarded, err := os.Open(path)
	if err == nil && guarded == nil { return errors.New("nil file") }
	if err != nil { return err }
	return guarded.Close()
}

func nilValueReversed(path string) error {
	flipped, err := os.Open(path)
	if nil == flipped && err == nil { return errors.New("nil file") }
	if err != nil { return err }
	return flipped.Close()
}

func presentValue(path string) error {
	present, err := os.Open(path)
	if err == nil && present != nil { return nil }
	if err != nil { return err }
	return present.Close()
}

func unproven(address string, fast bool) error {
	guessed, err := dialUnproven(address)
	if err == nil && fast { return guessed.Close() }
	if err != nil { return err }
	return guessed.Close()
}

func missing(path string) error {
	absent, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) { return nil }
	if err != nil { return err }
	return absent.Close()
}

func failing(path string, fast bool) error {
	failed, err := os.Open(path)
	if err != nil && fast { return err }
	if err != nil { return err }
	return failed.Close()
}

func negated(path string) error {
	inverted, err := os.Open(path)
	if !(err != nil) { return nil }
	if err != nil { return err }
	return inverted.Close()
}

func notEither(path string, fast bool) error {
	refused, err := os.Open(path)
	if !(fast || err == nil) { return err }
	if err != nil { return err }
	return refused.Close()
}

func reversedEither(path string, fast bool) error {
	swapped, err := os.Open(path)
	if fast || nil == err { return swapped.Close() }
	if err != nil { return err }
	return swapped.Close()
}

func statted(path string) error {
	checked, err := os.Open(path)
	if err == nil && checked.Name() == "" { return nil }
	if err != nil { return err }
	return checked.Close()
}

func negatedPresence(path string) error {
	absentOnly, err := os.Open(path)
	if err == nil && !(absentOnly != nil) { return errors.New("nil file") }
	if err != nil { return err }
	return absentOnly.Close()
}

func comparedPresence(path string) error {
	falseOnly, err := os.Open(path)
	if err == nil && (falseOnly != nil) == false { return errors.New("nil file") }
	if err != nil { return err }
	return falseOnly.Close()
}

func mixedError(path string, fast bool) error {
	contrary, err := os.Open(path)
	if err != nil && (fast || err == nil) { return err }
	if err != nil { return err }
	return contrary.Close()
}

func notExistOrNil(path string, fast bool) error {
	sentinel, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) && (fast || err == nil) { return nil }
	if err != nil { return err }
	return sentinel.Close()
}

func either(path string, fast bool) error {
	loose, err := os.Open(path)
	if err == nil || fast { return nil }
	if err != nil { return err }
	return loose.Close()
}
`
	got := resourceNotClosedNames(t, input)
	want := []string{"early", "direct", "deep", "later", "present", "inverted", "loose"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("earlier guard diagnostics = %#v, want %#v", got, want)
	}
}
