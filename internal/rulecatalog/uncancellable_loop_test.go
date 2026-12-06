package rulecatalog_test

import (
	"github.com/faustbrian/glippy/internal/analysis"
	"path/filepath"
	"context"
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
	"testing"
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
		handle(<-jobs)
	}
}

func idle(ctx context.Context, wake <-chan Job) {
	for { //@ diag select with a default that sleeps
		select {
		case <-wake:
		default:
			time.Sleep(time.Millisecond)
		}
	}
}

func uncalled(ctx context.Context) {
	for { //@ diag a literal that is never called doesn't observe the context
		check := func() bool { return ctx.Err() != nil }
		_ = check
		time.Sleep(time.Millisecond)
	}
}

func nested(ctx context.Context, jobs <-chan Job) {
	for { //@ diag reported once for nested loops
		for {
			handle(<-jobs)
		}
	}
}

func serve(context.Context, Job) {}

func accept(ctx context.Context, conns <-chan Job) {
	for { //@ diag a goroutine the loop starts doesn't observe the context for it
		c := <-conns
		go serve(ctx, c)
	}
}

func innerLabel(ctx context.Context, jobs <-chan Job, more func() bool) {
	for { //@ diag a break to a label inside the loop stays in it
		<-jobs
	inner:
		for {
			if !more() {
				break inner
			}
		}
	}
}

func ownContinue(ctx context.Context, jobs <-chan Job) {
again:
	for { //@ diag continuing this loop stays in it
		<-jobs
		continue again
	}
}

func skipped(ctx context.Context, t *testing.T, jobs <-chan Job) {
	for { //@ diag Skipped only reports and doesn't end the goroutine
		<-jobs
		if t.Skipped() {
			handle(Job{})
		}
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
	if message := messages["sample.go:14"];
		message !=
			"this endless loop repeats a blocking operation and has no way out, so it keeps running after the function's context is canceled | for" {
		t.Fatalf("uncancellable-loop message = %q", message)
	}
}

func TestUncancellableLoopIgnoresContextAwareAndNonBlockingLoops(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"
	"log"
	"runtime"
	"testing"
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

type server struct {
	done <-chan struct{}
}

func newServer(ctx context.Context) *server { return &server{done: ctx.Done()} }

func hoisted(ctx context.Context, jobs <-chan Job) {
	done := ctx.Done()
	for {
		select {
		case <-done:
			return
		case <-jobs:
		}
	}
}

func (s *server) field(ctx context.Context, jobs <-chan Job) {
	for {
		select {
		case <-s.done:
			return
		case <-jobs:
		}
	}
}

func closeAware(ctx context.Context, jobs <-chan Job) {
	for {
		job, ok := <-jobs
		if !ok {
			return
		}
		_ = job
	}
}

func closeAwareSelect(ctx context.Context, jobs <-chan Job, tick <-chan Job) {
	for {
		select {
		case job, ok := <-jobs:
			if !ok {
				return
			}
			_ = job
		case <-tick:
		}
	}
}

func compareAndSwap(ctx context.Context, rejections chan<- struct{}, attempt func() bool, full func() bool) {
	for {
		if full() {
			rejections <- struct{}{}
			return
		}
		if attempt() {
			break
		}
	}
}

func helper(ctx context.Context, jobs <-chan Job) {
	stopped := func() bool {
		select {
		case <-ctx.Done():
			return true
		default:
			return false
		}
	}
	for {
		if stopped() {
			return
		}
		<-jobs
	}
}

func onlyInLiteral(ctx context.Context, jobs <-chan Job, step func()) {
	for {
		go func() { <-jobs }()
		step()
	}
}

func quitChannel(ctx context.Context, jobs <-chan Job, quit <-chan struct{}) {
	for {
		select {
		case <-quit:
			return
		case <-jobs:
		}
	}
}

func bridged(ctx context.Context, jobs <-chan Job) {
	quit := make(chan struct{})
	go func() {
		<-ctx.Done()
		close(quit)
	}()
	for {
		select {
		case <-quit:
			return
		case <-jobs:
		}
	}
}

type poller struct{ closed chan struct{} }

func (p *poller) stopped() bool {
	select {
	case <-p.closed:
		return true
	default:
		return false
	}
}

func (p *poller) run(ctx context.Context, jobs <-chan Job) {
	for {
		if p.stopped() {
			return
		}
		<-jobs
	}
}

func declaredHelper(ctx context.Context, jobs <-chan Job) {
	var stopped = func() bool { return ctx.Err() != nil }
	for {
		<-jobs
		if stopped() {
			continue
		}
	}
}

func oneShot(ctx context.Context, result <-chan Job) {
	for {
		select {
		case <-result:
			return
		case <-time.After(time.Second):
			return
		}
	}
}

func declaredCommaOk(ctx context.Context, jobs <-chan Job) {
	for {
		var job, ok = <-jobs
		_, _ = job, ok
	}
}

func breaksOut(ctx context.Context, jobs <-chan Job) {
loop:
	for {
		switch <-jobs {
		default:
			break loop
		}
	}
}

func spawned(ctx context.Context, jobs <-chan Job) {
	go func() {
		for {
			<-jobs
		}
	}()
}

func breakOuter(ctx context.Context, msgs <-chan int) {
outer:
	for {
		for {
			m := <-msgs
			if m == 0 {
				break outer
			}
		}
	}
}

func breakSwitch(ctx context.Context, msgs <-chan int, kind int) {
sw:
	switch kind {
	case 1:
		for {
			if <-msgs == 0 {
				break sw
			}
		}
	}
}

func continueOuter(ctx context.Context, msgs <-chan int) {
outer:
	for {
		if <-msgs < 0 {
			return
		}
		for {
			if <-msgs == 0 {
				continue outer
			}
		}
	}
}

func goexit(ctx context.Context, msgs <-chan int) {
	for {
		if <-msgs < 0 {
			runtime.Goexit()
		}
	}
}

func fatal(ctx context.Context, t *testing.T, msgs <-chan int) {
	for {
		if <-msgs < 0 {
			t.Fatal("bad")
		}
	}
}

func loggerFatal(ctx context.Context, msgs <-chan int, logger *log.Logger) {
	for {
		if <-msgs < 0 {
			logger.Fatal("bad")
		}
	}
}

func skip(ctx context.Context, tb testing.TB, msgs <-chan int) {
	for {
		if <-msgs < 0 {
			tb.SkipNow()
		}
	}
}
`
	got, _, messages := runAnnotatedRule(
		t,
		"uncancellable-loop",
		map[string]string{
			"sample.go": input,
			"sample_test.go": "package sample\n\nimport \"context\"\n\nfunc testLoop(ctx context.Context, jobs <-chan Job) {\n\tfor {\n\t\t<-jobs\n\t}\n}\n",
		},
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
	if _, found := registry.Lookup("uncancellable-send"); found {
		t.Fatal("uncancellable-send was rejected and must not be registered")
	}
}

func TestUncancellableLoopReportsTestFilesWhenIncluded(t *testing.T) {
	t.Parallel()

	for _, includeTests := range []bool{false, true} {
		root := t.TempDir()
		writeFixture(
			t,
			filepath.Join(root, "go.mod"),
			"module example.com/loops\n\ngo 1.25.0\n",
		)
		writeFixture(t, filepath.Join(root, "sample.go"), "package sample\n")
		writeFixture(
			t,
			filepath.Join(root, "sample_test.go"),
			"package sample\n\nimport \"context\"\n\nfunc drain(ctx context.Context, jobs <-chan int) {\n\tfor {\n\t\t<-jobs\n\t}\n}\n",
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
					"uncancellable-loop": rules.SeverityWarn,
				},
				RuleOptions: map[string]rules.OptionSet{
					"uncancellable-loop": rules.NewOptionSet(
						map[string]rules.OptionValue{
							"include-tests": rules.BooleanOption(
								includeTests,
							),
						},
					),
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
		reported := 0
		for _, file := range result.Files {
			if filepath.Base(file.Path) == "sample_test.go" {
				reported += len(file.Diagnostics)
			}
		}
		if (reported == 1) != includeTests {
			t.Fatalf("include-tests=%v reported %d", includeTests, reported)
		}
	}
}
