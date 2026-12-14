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

// TestResourceNotClosedReadsShortCircuitClosesAsConditional covers a
// close on the right of && or || in a plain expression, which runs only
// when the left operand does not decide the result. go/cfg splits these
// operators only in a condition, so the obligation walk and the helper
// summaries must each read such a close as conditional, while a close on
// the left still runs on every path. A helper that passes its value to an
// unknown callee on either side has no summary, so the value is handed
// off. A right operand behind its own value's nil guard, value == nil ||
// or value != nil &&, runs whenever the value is not nil.
func TestResourceNotClosedReadsShortCircuitClosesAsConditional(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/shortcircuit\n\ngo 1.26.0\n",
	)
	input := `package sample

import (
	"errors"
	"os"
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

func (c *Client) Shutdown() bool { return c.Close() == nil }

var kept *os.File

func closeFile(file *os.File) bool { return file.Close() == nil }

func keepFile(file *os.File) bool {
	kept = file
	return true
}

func closeWhen(file *os.File, flag bool) bool { return flag && file.Close() == nil }

func closeUnless(file *os.File, flag bool) bool { return flag || file.Close() == nil }

func closeThen(file *os.File, flag bool) bool { return file.Close() == nil && flag }

func keepWhen(file *os.File, flag bool) bool { return flag && keepFile(file) }

func passWhen(file *os.File, flag bool, fn func(*os.File) bool) bool { return flag && fn(file) }

func passThen(file *os.File, flag bool, fn func(*os.File) bool) bool { return fn(file) || flag }

func closeGuarded(file *os.File) bool { return file != nil && file.Close() == nil }

func use(bool) {}

func andClose(flag bool) {
	andFile, err := os.Open("input")
	if err != nil { return }
	_ = flag && andFile.Close() == nil
}

func orClose(flag bool) {
	orFile, err := os.Open("input")
	if err != nil { return }
	_ = flag || orFile.Close() == nil
}

func leftClose(flag bool) {
	leftFile, err := os.Open("input")
	if err != nil { return }
	_ = leftFile.Close() == nil && flag
}

func nestedClose(flag, other bool) {
	nestedFile, err := os.Open("input")
	if err != nil { return }
	_ = (flag || other) && nestedFile.Close() == nil
}

func argumentClose(flag bool) {
	argumentFile, err := os.Open("input")
	if err != nil { return }
	use(flag && argumentFile.Close() == nil)
}

func returnClose(flag bool) bool {
	returnFile, err := os.Open("input")
	if err != nil { return false }
	return flag && returnFile.Close() == nil
}

func helperClose(flag bool) {
	helperFile, err := os.Open("input")
	if err != nil { return }
	_ = flag && closeFile(helperFile)
}

func helperLeftClose(flag bool) {
	helperLeftFile, err := os.Open("input")
	if err != nil { return }
	_ = closeFile(helperLeftFile) || flag
}

func keptHandOff(flag bool) {
	keptFile, err := os.Open("input")
	if err != nil { return }
	_ = flag && keepFile(keptFile)
}

func whenSummary(flag bool) {
	whenFile, err := os.Open("input")
	if err != nil { return }
	_ = closeWhen(whenFile, flag)
}

func unlessSummary(flag bool) {
	unlessFile, err := os.Open("input")
	if err != nil { return }
	_ = closeUnless(unlessFile, flag)
}

func thenSummary(flag bool) {
	thenFile, err := os.Open("input")
	if err != nil { return }
	_ = closeThen(thenFile, flag)
}

func keepWhenSummary(flag bool) {
	keepWhenFile, err := os.Open("input")
	if err != nil { return }
	_ = keepWhen(keepWhenFile, flag)
}

func opaqueSummaries(flag bool, fn func(*os.File) bool) {
	whenOpaque, err := os.Open("input")
	if err != nil { return }
	_ = passWhen(whenOpaque, flag, fn)
	thenOpaque, err := os.Open("input")
	if err != nil { return }
	_ = passThen(thenOpaque, flag, fn)
}

func receiverSummary(flag bool) {
	shutdownClient, err := NewClient(false)
	if err != nil { return }
	_ = flag && shutdownClient.Shutdown()
}

func receiverLeftSummary(flag bool) {
	leftClient, err := NewClient(false)
	if err != nil { return }
	_ = leftClient.Shutdown() || flag
}

func nilGuardClose() {
	guardFile, err := os.Open("input")
	if err != nil { return }
	_ = guardFile == nil || guardFile.Close() == nil
}

func nilGuardReturn() bool {
	guardReturnFile, err := os.Open("input")
	if err != nil { return false }
	return guardReturnFile != nil && guardReturnFile.Close() == nil
}

func nilGuardHelper() {
	guardHelperFile, err := os.Open("input")
	if err != nil { return }
	_ = closeGuarded(guardHelperFile)
}

func otherGuard(other *os.File) {
	otherFile, err := os.Open("input")
	if err != nil { return }
	_ = other == nil || otherFile.Close() == nil
}

func invertedGuard() {
	invertedFile, err := os.Open("input")
	if err != nil { return }
	_ = invertedFile != nil || invertedFile.Close() == nil
}

func comparedGuard() {
	comparedFile, err := os.Open("input")
	if err != nil { return }
	_ = comparedFile == os.Stdin || comparedFile.Close() == nil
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
		// A close on the right of && or || runs only on some paths.
		strings.Index(input, "andFile, err"): "andFile",
		strings.Index(input, "orFile, err"): "orFile",
		strings.Index(input, "nestedFile, err"): "nestedFile",
		strings.Index(input, "argumentFile, err"): "argumentFile",
		strings.Index(input, "returnFile, err"): "returnFile",
		// A helper or method that closes, called there, closes only on
		// some paths.
		strings.Index(input, "helperFile, err"): "helperFile",
		strings.Index(input, "shutdownClient, err"): "shutdownClient",
		// A helper whose own close is on the right closes only on some
		// paths.
		strings.Index(input, "whenFile, err"): "whenFile",
		strings.Index(input, "unlessFile, err"): "unlessFile",
		// A guard on another value, one that lets only nil through, or a
		// comparison with something other than nil leaves the close
		// conditional.
		strings.Index(input, "otherFile, err"): "otherFile",
		strings.Index(input, "invertedFile, err"): "invertedFile",
		strings.Index(input, "comparedFile, err"): "comparedFile",
	}
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != len(want) {
		t.Fatalf("short-circuit diagnostics = %#v", result)
	}
	for _, diagnostic := range result.Files[0].Diagnostics {
		name, found := want[diagnostic.Range.Start]
		if diagnostic.RuleID != "resource-not-closed" ||
			!found ||
			diagnostic.Range.End != diagnostic.Range.Start + len(name) {
			t.Fatalf("short-circuit diagnostic = %#v", diagnostic)
		}
		delete(want, diagnostic.Range.Start)
	}
	if len(want) != 0 {
		t.Fatalf("missing short-circuit diagnostics = %#v", want)
	}
}

// TestResourceNotClosedKeepsBodyFieldGuardConditional covers a value of a
// type other than an HTTP response with its own Body field. Only the
// response obligation accepts a nil guard on its body, so a guard on this
// field leaves a closing helper on the right of && or || conditional,
// while the value's own nil guard still lets it close.
func TestResourceNotClosedKeepsBodyFieldGuardConditional(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/bodyfield\n\ngo 1.26.0\n",
	)
	input := `package sample

import "os"

type Envelope struct {
	Body *os.File
}

func OpenEnvelope() (*Envelope, error) {
	body, err := os.Open("input")
	if err != nil { return nil, err }
	return &Envelope{Body: body}, nil
}

func (e *Envelope) Close() error { return e.Body.Close() }

func closeEnvelope(envelope *Envelope) bool { return envelope.Close() == nil }

func bodyGuardAnd() {
	bodyAndEnvelope, err := OpenEnvelope()
	if err != nil { return }
	_ = bodyAndEnvelope.Body != nil && closeEnvelope(bodyAndEnvelope)
}

func bodyGuardOr() {
	bodyOrEnvelope, err := OpenEnvelope()
	if err != nil { return }
	_ = bodyOrEnvelope.Body == nil || closeEnvelope(bodyOrEnvelope)
}

func ownGuard() {
	ownEnvelope, err := OpenEnvelope()
	if err != nil { return }
	_ = ownEnvelope != nil && closeEnvelope(ownEnvelope)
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
	want := []string{"bodyAndEnvelope", "bodyOrEnvelope"}
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != len(want) {
		t.Fatalf("body field guard diagnostics = %#v", result)
	}
	for index, name := range want {
		diagnostic := result.Files[0].Diagnostics[index]
		start := strings.Index(input, name + ", err")
		if diagnostic.RuleID != "resource-not-closed" ||
			diagnostic.Range.Start != start ||
			diagnostic.Range.End != start + len(name) {
			t.Fatalf("body field guard diagnostic[%d] = %#v", index, diagnostic)
		}
	}
}
