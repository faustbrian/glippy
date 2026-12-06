package rulecatalog_test

import (
	"context"
	"go/ast"
	"path/filepath"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

const queueSettlementInput = `package sample

import (
	"context"
	"errors"
	"fmt"

	"github.com/faustbrian/go-queue/v2/core"
	"github.com/faustbrian/go-queue/v2/job"
	"github.com/faustbrian/go-queue/v2/valkeystream"
)

type store struct{}

func (store) Save(context.Context) error { return nil }
func (store) Count() int { return 0 }

type other struct{}

func (other) Ack() error { return nil }

func handle(ctx context.Context, task core.TaskMessage) error {
	if message, ok := task.(*job.Message); ok {
		_ = message.Nack()
	}
	return nil
}

func quiet(ctx context.Context, task core.TaskMessage) error { return nil }

type consumer struct{ db store }

func (c consumer) run(ctx context.Context, task core.TaskMessage) error {
	return task.(core.FailureAcknowledger).NackFailure(errors.New("x"))
}

func options(c consumer, run func(context.Context, core.TaskMessage) error) []valkeystream.Option {
	return []valkeystream.Option{
		valkeystream.WithRunFunc(func(ctx context.Context, task core.TaskMessage) error {
			defer task.(*job.Message).Ack()
			return nil
		}),
		valkeystream.WithRunFunc(handle),
		valkeystream.WithRunFunc(c.run),
		valkeystream.WithRunFunc(quiet),
		valkeystream.WithRunFunc(run),
		valkeystream.WithRunFunc(valkeystream.Noop),
		valkeystream.WithRunFunc(func(ctx context.Context, task core.TaskMessage) error {
			go func() { _ = task.(*job.Message).Ack() }()
			return nil
		}),
		valkeystream.WithRunFunc(func(ctx context.Context, task core.TaskMessage) error {
			if err := task.(core.Acknowledger).Ack(); err != nil {
				return err
			}
			return nil
		}),
	}
}

func manual(ctx context.Context, worker core.Worker, db store, o other) error {
	task, err := worker.Request()
	if err != nil {
		return err
	}
	message := task.(*job.Message)
	defer func() {
		_ = message.Ack()
	}()
	defer message.Nack()
	defer func() {
		log := func() { return }
		log()
		message.Nack()
	}()
	defer o.Ack()
	defer func() { _ = db.Save(ctx) }()
	if err := message.Ack(); err != nil {
		return fmt.Errorf("ack: %w", err)
	}
	return db.Save(ctx)
}

func ordered(ctx context.Context, message *job.Message, acknowledger core.Acknowledger, db store, o other) error {
	if err := db.Save(ctx); err != nil {
		_ = message.Nack()
		return err
	}
	if err := message.Ack(); err != nil {
		return errors.Join(err, fmt.Errorf("ack"))
	}
	_ = db.Count()
	if err := acknowledger.Ack(); err != nil {
		return err
	}
	if db.Count() > 0 {
		_ = message.Ack()
	}
	_ = message.Nack()
	return db.Save(ctx)
}

func deferredOutcome(ctx context.Context, message *job.Message, db store) (err error) {
	defer func() {
		if err != nil {
			_ = message.NackFailure(err)
			return
		}
		err = message.Ack()
	}()
	return db.Save(ctx)
}

func earlyReturn(ctx context.Context, message *job.Message, db store) error {
	if len(message.Body) == 0 {
		return message.Ack()
	}
	if err := db.Save(ctx); err != nil {
		return err
	}
	return message.Ack()
}

func nestedAck(ctx context.Context, message *job.Message, db store, ok bool, kind int) error {
	if ok {
		_ = message.Ack()
	}
	switch kind {
	case 1:
		panic("unknown")
	}
	return db.Save(ctx)
}

func conditionAck(ctx context.Context, message *job.Message, db store) error {
	if message.Ack() != nil {
		return nil
	}
	return db.Save(ctx)
}

func persist(context.Context) error { return nil }

func saver() func(context.Context) error { return persist }

func named(ctx context.Context, message *job.Message) error {
	_ = message.Ack()
	return persist(ctx)
}

func produced(ctx context.Context, message *job.Message) error {
	_ = message.Ack()
	return saver()(ctx)
}
`

func queueSettlementModule(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/settlement\n\ngo 1.25.0\n\nrequire github.com/faustbrian/go-queue/v2 v2.0.0\n\nreplace github.com/faustbrian/go-queue/v2 => ./goqueue\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "goqueue", "go.mod"),
		"module github.com/faustbrian/go-queue/v2\n\ngo 1.25.0\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "goqueue", "core", "core.go"),
		`package core

import "context"

type TaskMessage interface{ Payload() []byte }

type Worker interface {
	Run(context.Context, TaskMessage) error
	Request() (TaskMessage, error)
}

type Acknowledger interface {
	AcknowledgementRequired() bool
	Ack() error
	Nack() error
}

type FailureAcknowledger interface{ NackFailure(error) error }
`,
	)
	writeFixture(
		t,
		filepath.Join(root, "goqueue", "job", "job.go"),
		`package job

type Message struct{ Body []byte }

func (m *Message) Payload() []byte { return m.Body }
func (m *Message) AcknowledgementRequired() bool { return true }
func (m *Message) Ack() error { return nil }
func (m *Message) Nack() error { return nil }
func (m *Message) NackFailure(error) error { return nil }
`,
	)
	writeFixture(
		t,
		filepath.Join(root, "goqueue", "valkeystream", "options.go"),
		`package valkeystream

import (
	"context"

	"github.com/faustbrian/go-queue/v2/core"
)

type Option func()

func WithRunFunc(run func(context.Context, core.TaskMessage) error) Option { return nil }

func Noop(context.Context, core.TaskMessage) error { return nil }
`,
	)
	writeFixture(t, filepath.Join(root, "sample.go"), queueSettlementInput)
	writeFixture(
		t,
		filepath.Join(root, "sample_test.go"),
		`package sample

import (
	"context"

	"github.com/faustbrian/go-queue/v2/job"
)

func drive(ctx context.Context, message *job.Message, db store) error {
	defer message.Ack()
	_ = message.Ack()
	return db.Save(ctx)
}
`,
	)
	return root
}

func TestQueueSettlementRulesReportEarlyAndUnconditionalSettlement(t *testing.T) {
	t.Parallel()

	root := queueSettlementModule(t)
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
				"unconditional-message-ack": rules.SeverityWarn,
				"ack-before-effects": rules.SeverityWarn,
			},
			SourceGoVersion: "go1.25",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"./..."},
			ModuleMode: analysis.ModuleReadonly,
			Tests: true,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	testFile := false
	var diagnostics []rules.Diagnostic
	for _, file := range result.Files {
		testFile = testFile || filepath.Base(file.Path) == "sample_test.go"
		if filepath.Base(file.Path) == "sample.go" {
			diagnostics = file.Diagnostics
		} else if len(file.Diagnostics) != 0 {
			t.Fatalf("%s diagnostics = %#v", file.Path, file.Diagnostics)
		}
	}
	if !testFile {
		t.Fatal("the test file was not analyzed")
	}
	want := []struct {
		rule, text, message string
	}{
		{
			"unconditional-message-ack",
			"defer task.(*job.Message).Ack()",
			"this deferred Ack settles the go-queue delivery on every path, including failures",
		},
		{
			"unconditional-message-ack",
			"handle",
			"handle calls Nack, but the queue settles the delivery from its result",
		},
		{
			"unconditional-message-ack",
			"c.run",
			"run calls NackFailure, but the queue settles the delivery from its result",
		},
		{
			"unconditional-message-ack",
			"task.(core.Acknowledger).Ack()",
			"this run function calls Ack, but the queue settles the delivery from its result",
		},
		{
			"unconditional-message-ack",
			"defer func() {\n\t\t_ = message.Ack()\n\t}()",
			"this deferred Ack settles the go-queue delivery on every path, including failures",
		},
		{
			"unconditional-message-ack",
			"defer message.Nack()",
			"this deferred Nack settles the go-queue delivery on every path, including failures",
		},
		{
			"unconditional-message-ack",
			"defer func() {\n\t\tlog := func() { return }\n\t\tlog()\n\t\tmessage.Nack()\n\t}()",
			"this deferred Nack settles the go-queue delivery on every path, including failures",
		},
		{
			"ack-before-effects",
			"message.Ack()",
			"the go-queue delivery is acknowledged before Save, which can fail",
		},
		{
			"ack-before-effects",
			"message.Ack()",
			"the go-queue delivery is acknowledged before Save, which can fail",
		},
		{
			"ack-before-effects",
			"message.Ack()",
			"the go-queue delivery is acknowledged before Save, which can fail",
		},
		{
			"ack-before-effects",
			"message.Ack()",
			"the go-queue delivery is acknowledged before Save, which can fail",
		},
		{
			"ack-before-effects",
			"message.Ack()",
			"the go-queue delivery is acknowledged before persist, which can fail",
		},
		{
			"ack-before-effects",
			"message.Ack()",
			"the go-queue delivery is acknowledged before a later call, which can fail",
		},
	}
	assertSettlementDiagnostics(t, diagnostics, want)
}

func assertSettlementDiagnostics(
	t *testing.T,
	diagnostics []rules.Diagnostic,
	want []struct {
		rule, text, message string
	},
) {
	t.Helper()
	if len(diagnostics) != len(want) {
		t.Fatalf("settlement diagnostics = %#v", diagnostics)
	}
	for index, diagnostic := range diagnostics {
		reported := queueSettlementInput[diagnostic.Range.Start:diagnostic.Range.End]
		if diagnostic.RuleID != want[index].rule ||
			diagnostic.MessageKey != "queue-settlement" ||
			reported != want[index].text ||
			diagnostic.Message != want[index].message {
			t.Fatalf("diagnostic[%d] = %#v covering %q", index, diagnostic, reported)
		}
	}
}

func TestQueueSettlementRulesRejectUnexpectedInput(t *testing.T) {
	t.Parallel()

	for _, rule := range
		[]rules.Rule{
			rules.NewUnconditionalMessageAckRule(),
			rules.NewAckBeforeEffectsRule(),
		} {
		if _, err := rule.(rules.TypesRule).RunTypes(nil, &ast.DeferStmt{}); err == nil {
			t.Fatalf("%s accepted a missing context", rule.Metadata().ID)
		}
	}
}
