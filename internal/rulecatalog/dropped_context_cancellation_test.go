package rulecatalog_test

import (
	"go/ast"
	"testing"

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
