package rulecatalog_test

import (
	"reflect"
	"testing"

	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

func TestUncancellableLoopReportsBlockingLoopsThatIgnoreContext(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"
	"time"
)

type Job struct{}

func handle(Job) {}

func poll(ctx context.Context, jobs <-chan Job) {
	for { //@ diag receive
		handle(<-jobs)
	}
}

func forward(ctx context.Context, in <-chan Job, out chan<- Job) {
	for { //@ diag select without default
		select {
		case job := <-in:
			out <- job
		}
	}
}

func produce(ctx context.Context, out chan<- Job) {
	for { //@ diag send
		out <- Job{}
	}
}

func tick(ctx context.Context) {
	for { //@ diag sleep
		time.Sleep(time.Second)
	}
}

var worker = func(ctx context.Context, jobs <-chan Job) {
	for { //@ diag function literal with a context parameter
		job, ok := <-jobs
		if !ok {
			return
		}
		handle(job)
	}
}
`
	got, want, messages := runAnnotatedRule(
		t,
		"uncancellable-loop",
		map[string]string{"sample.go": input},
	)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("uncancellable-loop lines = %v, want %v (%v)", got, want, messages)
	}
	if message := messages["sample.go:13"];
		message !=
			"this endless loop blocks on every iteration but never checks a context, so it keeps running after the function's context is canceled | for" {
		t.Fatalf("uncancellable-loop message = %q", message)
	}
}

func TestUncancellableLoopIgnoresContextAwareAndNonBlockingLoops(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"
	"time"
)

type Job struct{}

func handle(context.Context, Job) {}

func selected(ctx context.Context, jobs <-chan Job) {
	for {
		select {
		case job := <-jobs:
			handle(ctx, job)
		case <-ctx.Done():
			return
		}
	}
}

func checked(ctx context.Context, jobs <-chan Job) {
	for {
		if ctx.Err() != nil {
			return
		}
		<-jobs
	}
}

func derived(ctx context.Context) {
	timeout, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	for {
		<-timeout.Done()
		return
	}
}

func nonBlocking(ctx context.Context, jobs chan Job, closing <-chan struct{}) {
	for {
		select {
		case jobs <- Job{}:
			return
		default:
		}
		select {
		case <-jobs:
		default:
		}
	}
}

func bounded(ctx context.Context, jobs <-chan Job) {
	for i := 0; i < 3; i++ {
		<-jobs
	}
	for job := range jobs {
		_ = job
	}
}

func noContext(jobs <-chan Job) {
	for {
		<-jobs
	}
}

func spawned(ctx context.Context, jobs <-chan Job) {
	go func() {
		for {
			<-jobs
		}
	}()
}
`
	got, _, messages := runAnnotatedRule(
		t,
		"uncancellable-loop",
		map[string]string{"sample.go": input},
	)
	if len(got) != 0 {
		t.Fatalf("uncancellable-loop near misses = %v (%v)", got, messages)
	}
}

func TestUncancellableLoopMetadata(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	rule, found := registry.Lookup("uncancellable-loop")
	if !found {
		t.Fatal("uncancellable-loop is not registered")
	}
	metadata := rule.Metadata()
	if metadata.Requirement != rules.RequireTypes ||
		!reflect.DeepEqual(metadata.Presets, []rules.Preset{rules.PresetSuspicious}) ||
		metadata.DefaultSeverity != rules.SeverityWarn ||
		len(metadata.Examples) != 1 {
		t.Fatalf("uncancellable-loop metadata = %#v", metadata)
	}
	send, found := registry.Lookup("uncancellable-send")
	if !found ||
		!reflect.DeepEqual(
			send.Metadata().Presets,
			[]rules.Preset{rules.PresetRestriction},
		) {
		t.Fatal("uncancellable-send must be registered in the restriction preset")
	}
}

func TestUncancellableSendReportsSendsThatIgnoreContext(t *testing.T) {
	t.Parallel()

	input := `package sample

import "context"

type Item struct{}

func produce(ctx context.Context, out chan<- Item, items []Item) {
	for _, item := range items {
		out <- item //@ diag plain send on a parameter channel
	}
}

func sendOnly(ctx context.Context, a, b chan<- Item) {
	select {
	case a <- Item{}: //@ diag select of sends only
	case b <- Item{}:
	}
}

func cancellable(ctx context.Context, out chan<- Item) error {
	select {
	case out <- Item{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func nonBlocking(ctx context.Context, out chan<- Item) {
	select {
	case out <- Item{}:
	default:
	}
}

func bounded(ctx context.Context, items []Item) {
	results := make(chan Item, len(items))
	for _, item := range items {
		results <- item
	}
	close(results)
}

func unbufferedLocal(ctx context.Context) {
	results := make(chan Item)
	go func() { <-results }()
	results <- Item{} //@ diag unbuffered local channel
}

func noContext(out chan<- Item) {
	out <- Item{}
}

func captured(ctx context.Context, out chan<- Item) {
	go func() { out <- Item{} }()
}
`
	got, want, messages := runAnnotatedRule(
		t,
		"uncancellable-send",
		map[string]string{"sample.go": input},
	)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("uncancellable-send lines = %v, want %v (%v)", got, want, messages)
	}
}
