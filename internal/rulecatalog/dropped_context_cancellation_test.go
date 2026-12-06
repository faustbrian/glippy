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

const droppedContextCancellationInput = `package sample

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"
)

var ErrStopped = errors.New("stopped")

func afterDone(ctx context.Context, jobs <-chan int) error {
	select {
	case <-ctx.Done():
		return errors.New("worker stopped")
	case <-jobs:
		return nil
	}
}

func afterErr(ctx context.Context) error {
	if ctx.Err() != nil {
		return fmt.Errorf("stopped after %d", 3)
	}
	if err := ctx.Err(); err != nil {
		return ErrStopped
	}
	if nil != ctx.Err() && true {
		return fmt.Errorf("stopped: %v", ctx.Err())
	}
	return nil
}

func afterCancelledCall(call func() error) (int, error) {
	err := call()
	if errors.Is(err, context.Canceled) {
		return 0, errors.New("canceled")
	}
	if err == context.DeadlineExceeded {
		return 0, ErrStopped
	}
	return 1, nil
}

func nearMisses(ctx context.Context, jobs <-chan int, call func() error, ready bool) error {
	select {
	case <-ctx.Done():
		return fmt.Errorf("worker stopped: %w", ctx.Err())
	case <-jobs:
		return errors.New("job failed")
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	default:
	}
	select {
	case <-ctx.Done():
		return context.Cause(ctx)
	default:
	}
	select {
	case <-ctx.Done():
		return context.Canceled
	default:
	}
	select {
	case <-ctx.Done():
		go func() error { return errors.New("other function") }()
		return nil
	default:
	}
	if ctx.Err() != nil || ready {
		return errors.New("either")
	}
	if ctx.Err() == nil {
		return errors.New("running")
	} else {
		return ErrStopped
	}
	err := call()
	if err != nil {
		return errors.New("failed")
	}
	if ctx.Err() != nil {
		var wrapped error = err
		return wrapped
	}
	return nil
}

func noErrorResult(ctx context.Context) string {
	if ctx.Err() != nil {
		return errors.New("text").Error()
	}
	return ""
}

type worker struct{ lifetime context.Context }

func (w *worker) next(ctx context.Context, jobs <-chan int) error {
	select {
	case <-w.lifetime.Done():
		return ErrStopped
	case <-jobs:
		return nil
	}
	background := context.Background()
	if background.Err() != nil {
		return ErrStopped
	}
	reused, cancel := context.WithCancel(ctx)
	defer cancel()
	reused = w.lifetime
	if reused.Err() != nil {
		return ErrStopped
	}
	return nil
}

func derived(parent context.Context) error {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	if ctx.Err() != nil {
		return ErrStopped
	}
	budget, stop := context.WithTimeout(parent, time.Second)
	defer stop()
	if budget.Err() != nil {
		return ErrStopped
	}
	if errors.Is(budget.Err(), context.DeadlineExceeded) && parent.Err() == nil {
		return ErrStopped
	}
	if errors.Is(budget.Err(), context.DeadlineExceeded) {
		return ErrStopped
	}
	return nil
}

func handle(response http.ResponseWriter, request *http.Request) error {
	if request.Context().Err() != nil {
		return errors.New("gone")
	}
	return nil
}

func chained(ctx context.Context, call func() error, retry bool) error {
	err := call()
	if ctx.Err() == nil && retry && errors.Is(err, context.DeadlineExceeded) {
		return ErrStopped
	}
	if (retry && err != nil) && errors.Is(err, context.Canceled) {
		return errors.New("chained")
	}
	return nil
}

func current() context.Context { return context.Background() }

func load() error { return nil }

func shapes(
	ctx context.Context,
	jobs <-chan int,
	out chan<- int,
	contexts []context.Context,
	format string,
	args []any,
	ready bool,
) error {
	select {
	case job := <-jobs:
		return fmt.Errorf("job %d", job)
	case out <- 1:
		return nil
	case _, open := <-ctx.Done():
		if open {
			return fmt.Errorf(format, args...)
		}
		return fmt.Errorf(format)
	}
	if ctx.Err() != nil {
		return fmt.Errorf("%!")
	}
	if ready && true {
		return errors.New("ready")
	}
	if load() != nil {
		return ErrStopped
	}
	if errors.Is(load(), context.Canceled) {
		return nil
	}
	if errors.Is(current().Err(), context.Canceled) {
		return ErrStopped
	}
	err := load()
	if _ = ready; err != nil {
		return ErrStopped
	}
	if current().Err() != nil {
		return ErrStopped
	}
	var unset context.Context
	if unset.Err() != nil {
		return ErrStopped
	}
	for _, each := range contexts {
		if each.Err() != nil {
			return ErrStopped
		}
	}
	shared, cancel := context.WithCancel(ctx)
	defer cancel()
	pointer := &shared
	_ = pointer
	if shared.Err() != nil {
		return ErrStopped
	}
	c1 := context.WithValue(ctx, "k", 1)
	c2 := context.WithValue(c1, "k", 2)
	c3 := context.WithValue(c2, "k", 3)
	c4 := context.WithValue(c3, "k", 4)
	c5 := context.WithValue(c4, "k", 5)
	c6 := context.WithValue(c5, "k", 6)
	c7 := context.WithValue(c6, "k", 7)
	c8 := context.WithValue(c7, "k", 8)
	c9 := context.WithValue(c8, "k", 9)
	c10 := context.WithValue(c9, "k", 10)
	if c10.Err() != nil {
		return ErrStopped
	}
	if c3.Err() != nil {
		return errors.New("derived")
	}
	return nil
}
`

func TestDroppedContextCancellationReportsNewErrorsOnCancelledPaths(t *testing.T) {
	t.Parallel()

	result := runOnePedanticRule(
		t,
		"dropped-context-cancellation",
		droppedContextCancellationInput,
	)
	want := []struct {
		text, message string
	}{
		{
			`errors.New("worker stopped")`,
			"the context is done here, but errors.New drops ctx.Err()",
		},
		{
			`fmt.Errorf("stopped after %d", 3)`,
			"the context is done here, but fmt.Errorf without %w drops ctx.Err()",
		},
		{"ErrStopped", "the context is done here, but ErrStopped drops ctx.Err()"},
		{
			`fmt.Errorf("stopped: %v", ctx.Err())`,
			"the context is done here, but fmt.Errorf without %w drops ctx.Err()",
		},
		{
			`errors.New("canceled")`,
			"the context is done here, but errors.New drops ctx.Err()",
		},
		{"ErrStopped", "the context is done here, but ErrStopped drops ctx.Err()"},
		{"ErrStopped", "the context is done here, but ErrStopped drops ctx.Err()"},
		{`errors.New("gone")`, "the context is done here, but errors.New drops ctx.Err()"},
		{
			`errors.New("chained")`,
			"the context is done here, but errors.New drops ctx.Err()",
		},
		{
			`errors.New("derived")`,
			"the context is done here, but errors.New drops ctx.Err()",
		},
	}
	diagnostics := result.Files[0].Diagnostics
	if len(diagnostics) != len(want) {
		t.Fatalf("dropped-context-cancellation diagnostics = %#v", diagnostics)
	}
	for index, diagnostic := range diagnostics {
		reported := droppedContextCancellationInput[diagnostic.
			Range.
			Start:diagnostic.Range.End]
		if diagnostic.RuleID != "dropped-context-cancellation" ||
			diagnostic.MessageKey != "dropped-cancellation" ||
			reported != want[index].text ||
			diagnostic.Message != want[index].message ||
			len(diagnostic.Fixes) != 0 {
			t.Fatalf("diagnostic[%d] = %#v covering %q", index, diagnostic, reported)
		}
	}
}

func TestDroppedContextCancellationRejectsUnexpectedInput(t *testing.T) {
	t.Parallel()

	rule := rules.NewDroppedContextCancellationRule().(rules.TypesRule)
	if _, err := rule.RunTypes(nil, &ast.FuncDecl{}); err == nil {
		t.Fatal("dropped-context-cancellation accepted a missing context")
	}
}

func TestDroppedContextCancellationSkipsTestFiles(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "go.mod"), "module example.com/cancel\n\ngo 1.25.0\n")
	writeFixture(t, filepath.Join(root, "sample.go"), "package sample\n")
	writeFixture(
		t,
		filepath.Join(root, "sample_test.go"),
		`package sample

import (
	"context"
	"errors"
)

func fake(ctx context.Context) error {
	if ctx.Err() != nil {
		return errors.New("fake")
	}
	return nil
}
`,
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
				"dropped-context-cancellation": rules.SeverityWarn,
			},
			SourceGoVersion: "go1.25",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			ModuleMode: analysis.ModuleReadonly,
			Tests: true,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Files) < 2 {
		t.Fatalf("files = %#v", result.Files)
	}
	for _, file := range result.Files {
		if len(file.Diagnostics) != 0 {
			t.Fatalf("%s diagnostics = %#v", file.Path, file.Diagnostics)
		}
	}
}
