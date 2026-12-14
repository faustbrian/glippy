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

// TestResourceNotClosedReadsShortCircuitGroupClosesAsConditional covers
// a close on the right of && or || in a plain expression in the
// receiver-copy group walk and in a test cleanup callback: it neither
// discharges a group nor manages a cleanup result, while a close on the
// left, behind the member's own nil guard, or on either side inside a
// function literal that runs, as a close under a condition there, still
// counts, and a cleanup that may hand the value off still manages it.
func TestResourceNotClosedReadsShortCircuitGroupClosesAsConditional(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/shortcircuitgroups\n\ngo 1.26.0\n",
	)
	input := `package sample

import (
	"errors"
	"os"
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

var kept *os.File

func closeFile(file *os.File) bool { return file.Close() == nil }

func keepFile(file *os.File) bool {
	kept = file
	return true
}

func closeClient(c *Client) bool { return c.Close() == nil }

func boundCloser(flag bool) {
	c, err := NewClient(false)
	if err != nil { return }
	closeIt := func() bool { return c.Close() == nil }
	_ = flag && closeIt()
	closerCopy := c.WithTimeout(5)
	_ = closerCopy.Ping()
}

func boundCloserOr(flag bool) {
	c, err := NewClient(false)
	if err != nil { return }
	closeIt := func() bool { return c.Close() == nil }
	_ = flag || closeIt()
	orCloserCopy := c.WithTimeout(5)
	_ = orCloserCopy.Ping()
}

func boundCloserLeft(flag bool) {
	c, err := NewClient(false)
	if err != nil { return }
	closeIt := func() bool { return c.Close() == nil }
	_ = closeIt() && flag
	leftCloserCopy := c.WithTimeout(5)
	_ = leftCloserCopy.Ping()
}

func directGroup(flag bool) {
	c, err := NewClient(false)
	if err != nil { return }
	_ = flag && c.Close() == nil
	directCopy := c.WithTimeout(5)
	_ = directCopy.Ping()
}

func summaryGroup(flag bool) {
	c, err := NewClient(false)
	if err != nil { return }
	_ = flag && closeClient(c)
	summaryCopy := c.WithTimeout(5)
	_ = summaryCopy.Ping()
}

func summaryGroupLeft(flag bool) {
	c, err := NewClient(false)
	if err != nil { return }
	_ = closeClient(c) || flag
	summaryLeftCopy := c.WithTimeout(5)
	_ = summaryLeftCopy.Ping()
}

func laterGroup(flag bool) {
	c, err := NewClient(false)
	if err != nil { return }
	laterCopy := c.WithTimeout(5)
	_ = laterCopy.Ping()
	_ = flag && c.Close() == nil
}

func openWhen(t *testing.T, flag bool) *os.File {
	file, _ := os.Open("input")
	t.Cleanup(func() { _ = flag && file.Close() == nil })
	return file
}

func openLeft(t *testing.T, flag bool) *os.File {
	file, _ := os.Open("input")
	t.Cleanup(func() { _ = file.Close() == nil || flag })
	return file
}

func openHelper(t *testing.T, flag bool) *os.File {
	file, _ := os.Open("input")
	t.Cleanup(func() { _ = flag && closeFile(file) })
	return file
}

func openKept(t *testing.T, flag bool) *os.File {
	file, _ := os.Open("input")
	t.Cleanup(func() { _ = flag && keepFile(file) })
	return file
}

func cleanupResults(t *testing.T, flag bool) {
	whenManaged := openWhen(t, flag)
	_ = whenManaged.Name()
	leftManaged := openLeft(t, flag)
	_ = leftManaged.Name()
	helperManaged := openHelper(t, flag)
	_ = helperManaged.Name()
	keptManaged := openKept(t, flag)
	_ = keptManaged.Name()
}

func literalGroup(flag bool) {
	c, err := NewClient(false)
	if err != nil { return }
	defer func() { _ = flag && c.Close() == nil }()
	literalCopy := c.WithTimeout(5)
	_ = literalCopy.Ping()
}

func guardedGroup() {
	c, err := NewClient(false)
	if err != nil { return }
	_ = c == nil || c.Close() == nil
	guardCopy := c.WithTimeout(5)
	_ = guardCopy.Ping()
}

func openGuarded(t *testing.T) *os.File {
	file, _ := os.Open("input")
	t.Cleanup(func() { _ = file != nil && file.Close() == nil })
	return file
}

func guardedCleanup(t *testing.T) {
	guardManaged := openGuarded(t)
	_ = guardManaged.Name()
}

func laterGroupLeft(flag bool) {
	c, err := NewClient(false)
	if err != nil { return }
	laterLeftCopy := c.WithTimeout(5)
	_ = laterLeftCopy.Ping()
	_ = c.Close() == nil || flag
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
		// A receiver-copy group is not discharged by such a close.
		strings.Index(input, "closerCopy := c"): "closerCopy",
		strings.Index(input, "orCloserCopy := c"): "orCloserCopy",
		strings.Index(input, "directCopy := c"): "directCopy",
		strings.Index(input, "summaryCopy := c"): "summaryCopy",
		strings.Index(input, "laterCopy := c"): "laterCopy",
		// A test cleanup that closes only on some paths does not manage
		// the result.
		strings.Index(input, "whenManaged :="): "whenManaged",
		strings.Index(input, "helperManaged :="): "helperManaged",
	}
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != len(want) {
		t.Fatalf("short-circuit group diagnostics = %#v", result)
	}
	for _, diagnostic := range result.Files[0].Diagnostics {
		name, found := want[diagnostic.Range.Start]
		if diagnostic.RuleID != "resource-not-closed" ||
			!found ||
			diagnostic.Range.End != diagnostic.Range.Start + len(name) {
			t.Fatalf("short-circuit group diagnostic = %#v", diagnostic)
		}
		delete(want, diagnostic.Range.Start)
	}
	if len(want) != 0 {
		t.Fatalf("missing short-circuit group diagnostics = %#v", want)
	}
}
