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
	if (retry && err != nil) && errors.Is(ctx.Err(), context.Canceled) {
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
	result, err := runFixturePackages(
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

const droppedContextCancellationAliasInput = `package sample

import (
	"context"
	"errors"
	"iter"
	"net/http"
	"time"
)

var ErrStopped = errors.New("stopped")

type key struct{}

var current context.Context

type service struct{ lifetime context.Context }

func aliases(ctx context.Context, jobs <-chan int) error {
	c := ctx
	if c.Err() != nil {
		return errors.New("alias")
	}
	first := ctx
	second := first
	select {
	case <-second.Done():
		return errors.New("chain")
	case <-jobs:
	}
	var declared = ctx
	if declared.Err() != nil {
		return errors.New("declared")
	}
	derived, cancel := context.WithCancel(ctx)
	defer cancel()
	copied := derived
	if copied.Err() != nil {
		return errors.New("alias of derived")
	}
	valued := context.WithValue(c, key{}, 1)
	if valued.Err() != nil {
		return errors.New("derived from alias")
	}
	if errors.Is(c.Err(), context.Canceled) {
		return errors.New("alias canceled")
	}
	return nil
}

func requestAlias(response http.ResponseWriter, request *http.Request) error {
	ctx := request.Context()
	if ctx.Err() != nil {
		return errors.New("request alias")
	}
	return nil
}

func valueReassigned(ctx context.Context) error {
	ctx = context.WithValue(ctx, key{}, 1)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	if ctx.Err() != nil {
		return errors.New("reassigned with value")
	}
	return nil
}

func closureParameter() func(context.Context) error {
	return func(inner context.Context) error {
		c := inner
		if c.Err() != nil {
			return errors.New("closure alias")
		}
		return nil
	}
}

func beginStage(ctx context.Context, name string) (context.Context, int) {
	return ctx, len(name)
}

func stagedHandler() func(context.Context) (int, error) {
	return func(ctx context.Context) (int, error) {
		if ctx.Err() != nil {
			return 0, errors.New("rejected before stage")
		}
		ctx, stage := beginStage(ctx, "x")
		_ = ctx
		return stage, nil
	}
}

func budgetWithParent(ctx context.Context) error {
	budget, stop := context.WithTimeout(ctx, time.Second)
	defer stop()
	if budget.Err() != nil && ctx.Err() != nil {
		return errors.New("parent done")
	}
	return nil
}

func (s *service) aliasNearMisses(ctx context.Context, other context.Context) error {
	reassigned := ctx
	reassigned = other
	if reassigned.Err() != nil {
		return ErrStopped
	}
	lifetime := s.lifetime
	if lifetime.Err() != nil {
		return ErrStopped
	}
	background := context.Background()
	if background.Err() != nil {
		return ErrStopped
	}
	detached := context.WithoutCancel(ctx)
	if detached.Err() != nil {
		return ErrStopped
	}
	budget, stop := context.WithTimeout(ctx, time.Second)
	defer stop()
	budgetAlias := budget
	if budgetAlias.Err() != nil {
		return ErrStopped
	}
	caused, stopCause := context.WithTimeoutCause(ctx, time.Second, ErrStopped)
	defer stopCause()
	if caused.Err() != nil {
		return ErrStopped
	}
	pointed := ctx
	pointer := &pointed
	_ = pointer
	if pointed.Err() != nil {
		return ErrStopped
	}
	var late context.Context
	func() { late = ctx }()
	if late.Err() != nil {
		return ErrStopped
	}
	captured := ctx
	check := func() error {
		if captured.Err() != nil {
			return ErrStopped
		}
		inner := ctx
		if inner.Err() != nil {
			return ErrStopped
		}
		return nil
	}
	return check()
}

func (s *service) parameterReassigned(ctx context.Context) error {
	ctx = s.lifetime
	if ctx.Err() != nil {
		return ErrStopped
	}
	return nil
}

func defaulted(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if ctx.Err() != nil {
		return ErrStopped
	}
	return nil
}

func budgetReassigned(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	if ctx.Err() != nil {
		return ErrStopped
	}
	return nil
}

func valueOfAlias(ctx context.Context) error {
	c := ctx
	ctx = context.WithValue(c, key{}, 1)
	if ctx.Err() != nil {
		return errors.New("value of alias")
	}
	return nil
}

func cycle(ctx context.Context, count int) error {
	for range count {
		c := ctx
		ctx = context.WithValue(c, key{}, 1)
		if ctx.Err() != nil {
			return ErrStopped
		}
	}
	return nil
}

func stagedRange(ctx context.Context, stages []string) error {
	for _, name := range stages {
		if ctx.Err() != nil {
			return ErrStopped
		}
		ctx, _ = beginStage(ctx, name)
	}
	return nil
}

func stagedFor(ctx context.Context, count int) error {
	for index := 0; index < count; index++ {
		if ctx.Err() != nil {
			return ErrStopped
		}
		ctx, _ = beginStage(ctx, "x")
	}
	return nil
}

func stagedGoto(ctx context.Context) error {
retry:
	if ctx.Err() != nil {
		return ErrStopped
	}
	ctx, _ = beginStage(ctx, "x")
	goto retry
}

func (s *service) capturedOnce() func(context.Context) error {
	active := s.lifetime
	return func(inner context.Context) error {
		if active.Err() != nil {
			return ErrStopped
		}
		active = inner
		return nil
	}
}

func packageLevel(ctx context.Context) error {
	if current.Err() != nil {
		return ErrStopped
	}
	current = ctx
	return nil
}

func budgetLive(ctx context.Context, call func(context.Context) error) error {
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	err := call(ctx)
	if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
		return ErrStopped
	}
	return nil
}

func defaultedLive(ctx context.Context, call func(context.Context) error) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := call(ctx); errors.Is(err, context.Canceled) && nil == ctx.Err() {
		return ErrStopped
	}
	return nil
}

func labeledContinue(ctx context.Context, rows [][]int) error {
outer:
	for _, row := range rows {
		for range row {
			if ctx.Err() != nil {
				return ErrStopped
			}
			continue outer
		}
		ctx, _ = beginStage(ctx, "x")
	}
	return nil
}

func rangeOverFunc(ctx context.Context, stages iter.Seq[string]) error {
	for name := range stages {
		if ctx.Err() != nil {
			return ErrStopped
		}
		ctx, _ = beginStage(ctx, name)
	}
	return nil
}

func deferredReassignment(ctx context.Context) error {
	defer func() { ctx, _ = beginStage(ctx, "x") }()
	if ctx.Err() != nil {
		return ErrStopped
	}
	return nil
}

type holder struct{ lifetime context.Context }

func (h holder) Context() context.Context { return h.lifetime }

func fromHolder(h holder) error {
	c := h.Context()
	if c.Err() != nil {
		return ErrStopped
	}
	return nil
}

func (s *service) requestOverwritten(response http.ResponseWriter, request *http.Request) error {
	*request = *request.WithContext(s.lifetime)
	if request.Context().Err() != nil {
		return ErrStopped
	}
	return nil
}

type exchange struct{ Request *http.Request }

func (s *service) requestFieldWritten(response http.ResponseWriter, request *http.Request) error {
	held := exchange{Request: request}
	held.Request = request.WithContext(s.lifetime)
	if request.Context().Err() != nil {
		return ErrStopped
	}
	return nil
}

type embedded struct{ *http.Request }

type wrapped struct{ embedded }

func (s *service) embeddedRequest(call wrapped) error {
	call.embedded = embedded{call.WithContext(s.lifetime)}
	if call.Context().Err() != nil {
		return ErrStopped
	}
	return nil
}

func (s *service) requestReassigned(response http.ResponseWriter, request *http.Request) error {
	request = request.WithContext(s.lifetime)
	if request.Context().Err() != nil {
		return ErrStopped
	}
	return nil
}

func otherOperands(ctx context.Context, call func() error, value error) error {
	if errors.Is(ctx.Err(), context.Canceled) && value == nil && call() == nil {
		return errors.New("other operands")
	}
	return nil
}

type incoming = *http.Request

type plainRequest = http.Request

func aliasedRequest(response http.ResponseWriter, request incoming) error {
	if request.Context().Err() != nil {
		return errors.New("aliased request")
	}
	return nil
}

func (s *service) aliasOverwritten(response http.ResponseWriter, request *http.Request) error {
	held := (*plainRequest)(request)
	*held = *request.WithContext(s.lifetime)
	if request.Context().Err() != nil {
		return ErrStopped
	}
	return nil
}

func rangedInto(response http.ResponseWriter, request *http.Request, replacements []http.Request) error {
	for _, *request = range replacements {
	}
	if request.Context().Err() != nil {
		return ErrStopped
	}
	return nil
}
`

func TestDroppedContextCancellationFollowsAliasesOfTheOperationContext(t *testing.T) {
	t.Parallel()

	result := runOnePedanticRule(
		t,
		"dropped-context-cancellation",
		droppedContextCancellationAliasInput,
	)
	want := []string{
		`errors.New("alias")`,
		`errors.New("chain")`,
		`errors.New("declared")`,
		`errors.New("alias of derived")`,
		`errors.New("derived from alias")`,
		`errors.New("alias canceled")`,
		`errors.New("request alias")`,
		`errors.New("reassigned with value")`,
		`errors.New("closure alias")`,
		`errors.New("rejected before stage")`,
		`errors.New("parent done")`,
		`errors.New("value of alias")`,
		`errors.New("other operands")`,
		`errors.New("aliased request")`,
	}
	diagnostics := result.Files[0].Diagnostics
	reported := make([]string, len(diagnostics))
	for index, diagnostic := range diagnostics {
		reported[index] = droppedContextCancellationAliasInput[diagnostic.
			Range.
			Start:diagnostic.Range.End]
	}
	if len(reported) != len(want) {
		t.Fatalf("dropped-context-cancellation reported %q, want %q", reported, want)
	}
	for index := range want {
		if reported[index] != want[index] {
			t.Fatalf(
				"dropped-context-cancellation reported %q, want %q",
				reported,
				want,
			)
		}
	}
}

const droppedContextCancellationErrorValueInput = `package sample

import (
	"context"
	"errors"
	"time"
)

var ErrUpstreamTimeout = errors.New("upstream timeout")

func budgetMapped(ctx context.Context, call func(context.Context) error) error {
	budget, stop := context.WithTimeout(ctx, time.Second)
	defer stop()
	err := call(budget)
	if errors.Is(err, context.DeadlineExceeded) {
		return ErrUpstreamTimeout
	}
	if err == context.DeadlineExceeded {
		return ErrUpstreamTimeout
	}
	if context.Canceled == err {
		return ErrUpstreamTimeout
	}
	return err
}

func budgetNested(ctx context.Context, call func(context.Context) error, retry bool) error {
	budget, stop := context.WithTimeout(ctx, time.Second)
	defer stop()
	err := call(budget)
	if errors.Is(err, context.DeadlineExceeded) {
		if retry {
			return ErrUpstreamTimeout
		}
		return errors.New("budget spent")
	}
	if err := budget.Err(); errors.Is(err, context.DeadlineExceeded) {
		return ErrUpstreamTimeout
	}
	return err
}

func calleeGiven(ctx context.Context, call func(context.Context) error) error {
	if err := call(ctx); errors.Is(err, context.Canceled) {
		return errors.New("callee canceled")
	}
	return nil
}

func parentChecked(ctx context.Context, call func(context.Context) error) error {
	budget, stop := context.WithTimeout(ctx, time.Second)
	defer stop()
	err := call(budget)
	if errors.Is(err, context.DeadlineExceeded) && ctx.Err() != nil {
		return ErrUpstreamTimeout
	}
	if ctx.Err() != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return errors.New("parent nested")
		}
	}
	return err
}

func operationErr(ctx context.Context) error {
	if err := ctx.Err(); errors.Is(err, context.Canceled) {
		return errors.New("init canceled")
	}
	if err := ctx.Err(); err == context.DeadlineExceeded {
		return errors.New("init deadline")
	}
	if context.DeadlineExceeded == ctx.Err() {
		return errors.New("sentinel first")
	}
	if context.Cause(ctx) != nil {
		return errors.New("cause set")
	}
	if errors.Is(context.Cause(ctx), context.Canceled) {
		return errors.New("cause canceled")
	}
	return nil
}

func localDoneValues(ctx context.Context, call func(context.Context) error) error {
	err := ctx.Err()
	if errors.Is(err, context.Canceled) {
		return errors.New("local canceled")
	}
	var cause = context.Cause(ctx)
	if cause != nil {
		return errors.New("local cause")
	}
	budget, stop := context.WithTimeout(ctx, time.Second)
	defer stop()
	if context.Cause(budget) != nil {
		return ErrUpstreamTimeout
	}
	spent := budget.Err()
	if errors.Is(spent, context.DeadlineExceeded) {
		return ErrUpstreamTimeout
	}
	reused := ctx.Err()
	reused = call(budget)
	if errors.Is(reused, context.DeadlineExceeded) {
		return ErrUpstreamTimeout
	}
	closed := ctx.Err()
	func() { closed = call(budget) }()
	if closed != nil {
		return ErrUpstreamTimeout
	}
	pointed := ctx.Err()
	_ = &pointed
	if pointed != nil {
		return ErrUpstreamTimeout
	}
	for _, each := range []error{nil} {
		if each != nil {
			return ErrUpstreamTimeout
		}
	}
	return nil
}

func capturedDoneValue(ctx context.Context) func() error {
	err := ctx.Err()
	return func() error {
		if err != nil {
			return ErrUpstreamTimeout
		}
		return nil
	}
}

func capturedAssignedInside() func(context.Context) error {
	var err error
	return func(ctx context.Context) error {
		if err != nil {
			return ErrUpstreamTimeout
		}
		err = ctx.Err()
		return nil
	}
}
`

func TestDroppedContextCancellationNeedsTheOperationContextForErrorValues(t *testing.T) {
	t.Parallel()

	result := runOnePedanticRule(
		t,
		"dropped-context-cancellation",
		droppedContextCancellationErrorValueInput,
	)
	want := []string{
		"ErrUpstreamTimeout",
		`errors.New("parent nested")`,
		`errors.New("init canceled")`,
		`errors.New("init deadline")`,
		`errors.New("sentinel first")`,
		`errors.New("cause set")`,
		`errors.New("cause canceled")`,
		`errors.New("local canceled")`,
		`errors.New("local cause")`,
	}
	diagnostics := result.Files[0].Diagnostics
	reported := make([]string, len(diagnostics))
	for index, diagnostic := range diagnostics {
		reported[index] = droppedContextCancellationErrorValueInput[diagnostic.
			Range.
			Start:diagnostic.Range.End]
	}
	if len(reported) != len(want) {
		t.Fatalf("dropped-context-cancellation reported %q, want %q", reported, want)
	}
	for index := range want {
		if reported[index] != want[index] {
			t.Fatalf(
				"dropped-context-cancellation reported %q, want %q",
				reported,
				want,
			)
		}
	}
}
