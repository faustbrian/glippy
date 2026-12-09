package rulecatalog_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/contracts"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

const valueConsumeResource = `package sample

import (
	"database/sql"
	"mime/multipart"
	"os"
)

type resource struct{ name string }

func open() (*resource, error) { return &resource{}, nil }
func (*resource) Close() error { return nil }
func (*resource) Peek() string { return "" }
func consume(*resource) {}
func closeIt(value *resource) { _ = value.Close() }
func (r *resource) Shutdown() { _ = r.Close() }

type batch struct{ items []string; submitted bool }

func newBatch() batch { return batch{} }
func (b *batch) Add(item string) { b.items = append(b.items, item) }
func (b *batch) Submit() error { b.submitted = true; return nil }

type lease struct{ held bool }

func (l *lease) Release() { l.held = false }
func (l *lease) Renew() {}

type ticket struct{}

func (ticket) Redeem() {}
func (ticket) Show() {}

var keep *resource
var _ = sql.ErrNoRows
var _ = os.Args
var _ = multipart.ErrMessageTooLarge
`

func TestValueUsedAfterConsumeReportsUsesOfConsumedValues(t *testing.T) {
	t.Parallel()

	input := valueConsumeResource +
		`
func methodAfterClose() {
	value, _ := open()
	_ = value.Close()
	_ = value.Peek()
}

func fieldAfterClose() string {
	value, _ := open()
	_ = value.Close()
	return value.name
}

func argumentAfterClose() {
	value, _ := open()
	_ = value.Close()
	consume(value)
}

func returnAfterClose() *resource {
	value, _ := open()
	_ = value.Close()
	return value
}

func parameterAfterHelperClose(value *resource) {
	closeIt(value)
	keep = value
}

func afterReceiverEffect() {
	value, _ := open()
	value.Shutdown()
	_ = value.Peek()
}

func afterInferredSubmit() {
	pending := newBatch()
	pending.Add("a")
	_ = pending.Submit()
	pending.Add("b")
}

func afterConfiguredRedeem() {
	var pass ticket
	pass.Redeem()
	pass.Show()
}

func bothBranches(left bool) {
	value, _ := open()
	if left {
		_ = value.Close()
	} else {
		_ = value.Close()
	}
	_ = value.Peek()
}
`
	result := runValueUsedAfterConsume(
		t,
		"sample.go",
		input,
		map[string]rules.OptionValue{
			"consuming-methods": rules.StringsOption(
				[]string{"example.com/valueconsume.ticket.Redeem"},
			),
		},
	)
	want := []struct {
		use string
		after string
		consumed string
	}{
		{use: "value", after: "_ = value.Peek()", consumed: "value.Close()"},
		{use: "value", after: "return value.name", consumed: "value.Close()"},
		{use: "value", after: "consume(value)", consumed: "value.Close()"},
		{use: "value", after: "return value\n", consumed: "value.Close()"},
		{use: "value", after: "keep = value", consumed: "closeIt(value)"},
		{
			use: "value",
			after: "_ = value.Peek()\n}\n\nfunc afterInferred",
			consumed: "value.Shutdown()",
		},
		{use: "pending", after: `pending.Add("b")`, consumed: "pending.Submit()"},
		{use: "pass", after: "pass.Show()", consumed: "pass.Redeem()"},
		{use: "value", after: "_ = value.Peek()\n}\n", consumed: ""},
	}
	diagnostics := result.Files[0].Diagnostics
	if len(diagnostics) != len(want) {
		t.Fatalf("value-used-after-consume diagnostics = %#v", diagnostics)
	}
	cursor := strings.Index(input, "func methodAfterClose")
	for index, expected := range want {
		offset := cursor + strings.Index(input[cursor:], expected.after)
		start := offset + strings.Index(input[offset:], expected.use)
		diagnostic := diagnostics[index]
		if diagnostic.RuleID != "value-used-after-consume" ||
			diagnostic.Range.Start != start ||
			diagnostic.Range.End != start + len(expected.use) ||
			diagnostic.Message !=
				`"` + expected.use + `" is used after a call consumed it` {
			t.Fatalf("diagnostic[%d] = %#v, want start %d", index, diagnostic, start)
		}
		cursor = offset + len(expected.after)
		if expected.consumed == "" {
			if len(diagnostic.Related) != 0 {
				t.Fatalf("diagnostic[%d] related = %#v", index, diagnostic.Related)
			}
			continue
		}
		consumedAt := strings.LastIndex(input[:start], expected.consumed)
		if len(diagnostic.Related) != 1 ||
			diagnostic.Related[0].Message != "consumed here" ||
			diagnostic.Related[0].Range.Start != consumedAt {
			t.Fatalf("diagnostic[%d] related = %#v", index, diagnostic.Related)
		}
	}
}

func TestValueUsedAfterConsumeIgnoresValidUses(t *testing.T) {
	t.Parallel()

	input := valueConsumeResource +
		`
func useBeforeClose() {
	value, _ := open()
	_ = value.Peek()
	_ = value.Close()
}

func deferredClose() {
	value, _ := open()
	defer value.Close()
	_ = value.Peek()
}

func oneBranch(left bool) {
	value, _ := open()
	if left {
		_ = value.Close()
	}
	_ = value.Peek()
}

func nilCheckAndRepeatedClose() {
	value, _ := open()
	_ = value.Close()
	if value != nil {
		_ = value.Close()
	}
}

func reacquired() {
	value, _ := open()
	_ = value.Close()
	value, _ = open()
	_ = value.Peek()
}

func perIteration(count int) {
	for range count {
		value, _ := open()
		_ = value.Peek()
		_ = value.Close()
	}
}

func closedInGoroutine() {
	value, _ := open()
	go func() { _ = value.Close() }()
	_ = value.Peek()
}

func lenientReleaseAndUnconfiguredTicket() {
	var hold lease
	hold.Release()
	hold.Renew()
	var pass ticket
	pass.Redeem()
	pass.Show()
}

func standardObservers(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil { return "", err }
	_ = file.Close()
	var rows *sql.Rows
	_ = rows.Close()
	var form *multipart.Writer
	_ = form.Close()
	var named namedResource
	_ = named.Close()
	return file.Name() + form.FormDataContentType() + named.Name(), rows.Err()
}

type namedResource struct{ started bool }

func (*namedResource) Close() error { return nil }
func (*namedResource) Name() string { return "" }
func (r *namedResource) Start() { r.started = true }

type starter struct{ consumed bool }

func (s *starter) Start() { s.consumed = true }
func (*starter) Run() {}

func startOnce(value *starter) {
	value.Start()
	value.Run()
}

func closure() func() {
	return func() {
		value, _ := open()
		_ = value.Close()
	}
}
`
	result := runValueUsedAfterConsume(t, "sample.go", input, nil)
	if diagnostics := result.Files[0].Diagnostics; len(diagnostics) != 0 {
		t.Fatalf("value-used-after-consume diagnostics = %#v", diagnostics)
	}
}

func TestValueUsedAfterConsumeSkipsTestsUnlessIncluded(t *testing.T) {
	t.Parallel()

	input := valueConsumeResource +
		`
func closedBehavior() {
	value, _ := open()
	_ = value.Close()
	_ = value.Peek()
}
`
	skipped := runValueUsedAfterConsume(t, "sample_test.go", input, nil)
	if diagnostics := skipped.Files[0].Diagnostics; len(diagnostics) != 0 {
		t.Fatalf("test file diagnostics = %#v", diagnostics)
	}
	included := runValueUsedAfterConsume(
		t,
		"sample_test.go",
		input,
		map[string]rules.OptionValue{"include-tests": rules.BooleanOption(true)},
	)
	if diagnostics := included.Files[0].Diagnostics; len(diagnostics) != 1 {
		t.Fatalf("included test file diagnostics = %#v", diagnostics)
	}
}

func TestValueUsedAfterConsumeMetadata(t *testing.T) {
	t.Parallel()

	rule := rules.NewValueUsedAfterConsumeRule()
	metadata := rule.Metadata()
	if metadata.ID != "value-used-after-consume" ||
		len(metadata.Presets) != 1 ||
		metadata.Presets[0] != rules.PresetRestriction ||
		len(metadata.Options) != 2 ||
		metadata.Options[0].Name != "include-tests" ||
		metadata.Options[1].Name != "consuming-methods" ||
		metadata.Requirement != rules.RequireControlFlow {
		t.Fatalf("value-used-after-consume metadata = %#v", metadata)
	}
	runner, _ := rule.(interface {
		RunControlFlow(*rules.ControlFlowContext) ([]rules.Finding, error)
	})
	if _, err := runner.RunControlFlow(nil); err == nil {
		t.Fatal("RunControlFlow(nil) succeeded")
	}
}

func runValueUsedAfterConsume(
	t testing.TB,
	name string,
	input string,
	options map[string]rules.OptionValue,
) analysis.PackageResult {
	t.Helper()
	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/valueconsume\n\ngo 1.25.0\n",
	)
	writeFixture(t, filepath.Join(root, name), input)
	if name != "sample.go" {
		writeFixture(t, filepath.Join(root, "sample.go"), "package sample\n")
	}
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	runOptions := analysis.RunOptions{
		Presets: []rules.Preset{},
		Overrides: map[string]rules.Severity{
			"value-used-after-consume": rules.SeverityWarn,
		},
		SourceGoVersion: "go1.25",
	}
	if options != nil {
		runOptions.RuleOptions = map[string]rules.OptionSet{
			"value-used-after-consume": rules.NewOptionSet(options),
		}
	}
	result, err := runFixturePackages(
		context.Background(),
		registry,
		runOptions,
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			ModuleMode: analysis.ModuleReadonly,
			Contracts: contracts.Set{},
			Tests: name != "sample.go",
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range result.Files {
		if filepath.Base(file.Path) == name {
			result.Files = []analysis.Result{file}
			return result
		}
	}
	t.Fatalf("value-used-after-consume result = %#v", result)
	return result
}
