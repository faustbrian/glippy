package rulecatalog_test

import (
	"context"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"path/filepath"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/source"
)

func runRetryLoopRule(t *testing.T, ruleID string, input string) analysis.PackageResult {
	t.Helper()
	return runRetryLoopFiles(
		t,
		ruleID,
		map[string]string{
			"sample.go": input,
			"sample_test.go": `package sample

import "testing"

func testAttempt() error { return nil }

func TestRetry(t *testing.T) {
	for {
		if err := testAttempt(); err == nil {
			return
		}
	}
}
`,
		},
	)
}

// runRetryLoopFiles runs one retry rule over a module with the given files,
// tests included, and returns sample.go's result after checking that no
// test file was reported.
func runRetryLoopFiles(
	t *testing.T,
	ruleID string,
	files map[string]string,
) analysis.PackageResult {
	t.Helper()
	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "go.mod"), "module example.com/retry\n\ngo 1.25.0\n")
	for name, content := range files {
		writeFixture(t, filepath.Join(root, name), content)
	}
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	result, err := analysis.RunPackages(
		context.Background(),
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{ruleID: rules.SeverityWarn},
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
	if len(result.LoadDiagnostics) != 0 {
		t.Fatalf("%s fixture does not load: %#v", ruleID, result.LoadDiagnostics)
	}
	sources := make([]analysis.Result, 0, 1)
	for _, file := range result.Files {
		if strings.HasSuffix(file.Path, "_test.go") {
			if len(file.Diagnostics) != 0 {
				t.Fatalf("%s reported a test file: %#v", ruleID, file.Diagnostics)
			}
			continue
		}
		if filepath.Base(file.Path) == "sample.go" {
			sources = append(sources, file)
		}
	}
	result.Files = sources
	return result
}

func assertNoRetryDiagnostics(
	t *testing.T,
	ruleID string,
	input string,
	result analysis.PackageResult,
) {
	t.Helper()
	if len(result.Files) != 1 {
		t.Fatalf("%s files = %d", ruleID, len(result.Files))
	}
	for _, diagnostic := range result.Files[0].Diagnostics {
		line := 1 + strings.Count(input[:diagnostic.Range.Start], "\n")
		t.Errorf("%s reported line %d: %s", ruleID, line, diagnostic.Message)
	}
}

const retryLoopPreamble = `package sample

import (
	"context"
	"errors"
	"log"
	"math"
	"math/rand/v2"
	"os"
	"runtime"
	"sync"
	"testing"
	"time"
)

var errPermanent = errors.New("permanent")

func call(...any) error { return nil }

func fetch(...any) (int, error) { return 0, nil }

var _ = []any{
	log.Print,
	math.Pow,
	rand.Float64,
	errors.Is,
	os.Exit,
	sync.NewCond,
	runtime.Gosched,
	testing.Short,
}

var stopping bool

var deadline time.Time

func retryAfter(int) int { return 1 }

func shuttingDown() bool { return false }

type codeError struct{ code int }

func (codeError) Error() string { return "code" }

func retryable(error) bool { return true }

func sleep(ctx context.Context, d time.Duration) error { return ctx.Err() }

type waiter struct{}

func (waiter) Wait(context.Context) error { return nil }

func (waiter) Next() time.Duration { return time.Second }
`

func TestUnboundedRetryReportsLoopsWithoutAnExit(t *testing.T) {
	t.Parallel()

	input := retryLoopPreamble +
		`
func plain() {
	for {
		if err := call(); err == nil {
			return
		}
		time.Sleep(time.Second)
	}
}

func classified() error {
	for {
		value, err := fetch()
		if err == nil && value > 0 {
			return nil
		}
		if !retryable(err) || errors.Is(err, errPermanent) || err.(codeError).code == 1 {
			return err
		}
	}
}

func continued(ctx context.Context) int {
	attempt := 0
	for ; ; attempt++ {
		value, err := fetch()
		if err != nil {
			log.Print(err)
			continue
		}
		return value
	}
}

func whileFailing() {
	var err error = errPermanent
	for err != nil {
		err = call()
		if err == nil {
			break
		}
	}
}

func breaksInner() {
outer:
	for {
		var err error = call()
		if err != nil {
			for range 3 {
				break
			}
			switch {
			default:
				break
			}
			select {
			default:
			}
			continue outer
		}
		break
	}
}

func shapes(handler func()) {
	var target *codeError
	for {
		value, err := fetch()
		tries := 0
		tries = tries + 1
		tries += 1
		const limit = 3
		if value > 0 && nil == err {
			return
		}
		go func() {
			return
		}()
		handler()
		_ = len("x")
		for index := 0; index < 3; index++ {
			if index > 1 {
				break
			}
		}
	inner:
		for {
			break inner
		}
		if errors.As(err, &target) {
			return
		}
	}
}

func labeledLiteral() {
retry:
	for {
		if err := call(); err != nil {
			go func() {}()
			for {
				func() {}()
				continue retry
			}
		}
		return
	}
}

func fresh(ctx context.Context, base string, items []int) {
	for {
		request := base + "/x"
		var first, second = 1, 2
		var number, failure = fetch()
		_, _, _, _ = first, second, number, failure
		for index := range items {
			_ = index
		}
		count := 0
		count++
		if err := call(ctx, request); err == nil {
			return
		}
	}
}

func disjunct() error {
	for {
		err := call()
		if err == nil || !retryable(err) {
			return err
		}
	}
}

func nestedClassified() error {
	for {
		err := call()
		if err != nil {
			if retryable(err) {
				continue
			}
			return err
		}
		return nil
	}
}

func wrapped() error {
	for {
		err := call()
		if err == nil {
			return nil
		}
		err = errors.Join(err, errPermanent)
		if err != nil && !retryable(err) {
			return err
		}
	}
}

func resetAfterWait(ctx context.Context) error {
	var err error
	for {
		err = sleep(ctx, time.Second)
		err = call()
		if err == nil {
			return nil
		}
		if !retryable(err) {
			return err
		}
	}
}
`
	result := runRetryLoopRule(t, "unbounded-retry", input)
	assertRuleRanges(
		t,
		input,
		result,
		"unbounded-retry",
		"unbounded-retry",
		[]string{
			"call()",
			"fetch()",
			"fetch()",
			"call()",
			"call()",
			"fetch()",
			"call()",
			"call(ctx, request)",
			"call()",
			"call()",
			"call()",
			"call()",
		},
	)
	if result.Files[0].Diagnostics[0].Message !=
		"call is retried until it succeeds, with no attempt limit and no cancellation check" {
		t.Fatalf("unbounded-retry message = %#v", result.Files[0].Diagnostics[0])
	}
}

func TestUnboundedRetryAcceptsBoundedLoops(t *testing.T) {
	t.Parallel()

	input := retryLoopPreamble +
		`
func counted() error {
	var err error
	for attempt := 0; attempt < 3; attempt++ {
		if err = call(); err == nil {
			return nil
		}
	}
	return err
}

func counter() error {
	for attempt := 1; ; attempt++ {
		err := call()
		if err == nil {
			return nil
		}
		if attempt >= 5 {
			return err
		}
	}
}

func cancelled(ctx context.Context) error {
	for {
		if err := call(); err == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

func helperSleep(ctx context.Context) error {
	for {
		err := call()
		if err != nil {
			if sleepErr := sleep(ctx, time.Second); sleepErr != nil {
				return sleepErr
			}
			continue
		}
		return nil
	}
}

func contextChecked(ctx context.Context) error {
	for {
		if err := call(); err == nil {
			break
		}
		if ctx.Err() != nil {
			panic("cancelled")
		}
	}
	return nil
}

func notALoop() error {
	for {
		if err := call(); err == nil {
			return nil
		} else {
			return err
		}
	}
}

func labeled() {
outer:
	for {
		if err := call(); err != nil {
			for index := range 3 {
				if index > 1 {
					break outer
				}
			}
			continue
		}
		break
	}
}

func exitsByCounter(ctx context.Context, limit int) {
	tries := 0
	for {
		err := call()
		if err == nil {
			break
		}
		tries++
		switch {
		case tries > limit:
			log.Fatal(err)
		}
	}
}

func typeSwitched(value any) {
	for {
		if err := call(); err == nil {
			return
		}
		switch value.(type) {
		case string:
			return
		}
	}
}

func worker() {
	for {
		value, err := fetch()
		if err != nil {
			continue
		}
		_ = value
	}
}

func contextOnly(ctx context.Context) {
	for {
		if err := ctx.Err(); err == nil {
			return
		}
	}
}

func odd(done bool, pointer *int, ch chan int) {
	for {
		if done {
			return
		}
		if pointer == nil {
			return
		}
		err := call()
		if err != errPermanent {
			return
		}
		if err == nil {
		}
	}
}

func declaredOnly() {
	for {
		var err error
		if err != nil {
			continue
		}
		return
	}
}

func walk(path string) {
	current := path
	for {
		_, err := os.Stat(current)
		if err == nil {
			return
		}
		current = current + "/.."
	}
}

func derived() {
	for attempt := 0; ; attempt++ {
		name := attempt + 1
		if err := call(name); err == nil {
			return
		}
	}
}

func limited(limit int) error {
	for attempt := 1; ; attempt++ {
		err := call()
		if err == nil || attempt == limit {
			return err
		}
		runtime.Gosched()
	}
}

func polled(ctx context.Context, t *testing.T) {
	for {
		if err := call(); err == nil {
			return
		}
		t.Log("waiting")
		select {
		case <-ctx.Done():
			t.Fatalf("timed out")
		}
	}
}

func goexit(stop bool) {
	for {
		if err := call(); err == nil {
			return
		}
		if stop {
			runtime.Goexit()
		}
	}
}

func againAttempt() (int, error) {
	for attempt := 0; ; attempt++ {
		value, err := fetch()
		if err != nil && attempt < 5 {
			time.Sleep(time.Second)
			continue
		}
		return value, err
	}
}

func againContext(ctx context.Context) (int, error) {
	for {
		value, err := fetch(ctx)
		if err != nil && ctx.Err() == nil {
			continue
		}
		return value, err
	}
}

func reusedError(ctx context.Context) error {
	var err error
	for {
		if err = call(); err == nil {
			return nil
		}
		if err = ctx.Err(); err != nil {
			return err
		}
	}
}

func reusedSleep(ctx context.Context) error {
	for {
		err := call()
		if err == nil {
			return nil
		}
		err = sleep(ctx, time.Second)
		if err != nil {
			return err
		}
	}
}

func sentinels() error {
	for {
		err := call()
		if err == nil {
			return nil
		}
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return err
		}
	}
}

func stopFlag() {
	for !stopping {
		if err := call(); err == nil {
			return
		}
	}
}

func pastDeadline() error {
	for {
		err := call()
		if err == nil {
			return nil
		}
		if time.Now().After(deadline) {
			return err
		}
	}
}

func gotoOut() {
	for {
		if err := call(); err == nil {
			return
		}
		goto done
	}
done:
}

func continueOuter(items []int) {
outer:
	for range items {
		for {
			err := call()
			if err == nil {
				break
			}
			continue outer
		}
	}
}

func shutdown() error {
	for {
		err := call()
		if err == nil {
			return nil
		}
		if !shuttingDown() {
			continue
		}
		return err
	}
}

func ranged() {
	for range 3 {
		if err := call(); err == nil {
			return
		}
	}
}

func exits(limit int) {
	for {
		if err := call(); err == nil {
			log.Panicf("done")
		}
		if limit > 3 {
			os.Exit(1)
		}
	}
}

func typed(value any) {
	for {
		if err := call(); err == nil {
			return
		}
		switch typed := value.(type) {
		case string:
			_ = typed
			return
		}
	}
}

func literal() {
	go func() {
		for attempt := 0; attempt < 3; attempt++ {
			if err := call(); err == nil {
				return
			}
		}
	}()
}
`
	assertNoRetryDiagnostics(
		t,
		"unbounded-retry",
		input,
		runRetryLoopRule(t, "unbounded-retry", input),
	)
}

func TestRetryWithoutBackoffReportsImmediateConstantAndUnjitteredRetries(t *testing.T) {
	t.Parallel()

	input := retryLoopPreamble +
		`
func immediate() error {
	var err error
	for attempt := 0; attempt < 3; attempt++ {
		if err = call(); err == nil {
			return nil
		}
	}
	return err
}

func noisy(steps []func(), results []int) error {
	var group sync.WaitGroup
	for attempt := 0; attempt < 3; attempt++ {
		if err := call(); err == nil {
			return nil
		}
		go func() {
			time.Sleep(time.Second)
		}()
		group.Wait()
		_ = time.Now()
		steps[0]()
		results[0] = attempt
	}
	return nil
}

func ticked(ticker *time.Ticker) error {
	for attempt := 0; attempt < 3; attempt++ {
		if err := call(); err == nil {
			return nil
		}
		<-ticker.C
	}
	return nil
}

func ticks() error {
	for attempt := 0; attempt < 3; attempt++ {
		if err := call(); err == nil {
			return nil
		}
		<-time.Tick(time.Second)
	}
	return nil
}

func nonBlocking(ready chan struct{}) error {
	for attempt := 0; attempt < 3; attempt++ {
		if err := call(); err == nil {
			return nil
		}
		select {
		case <-ready:
		case <-time.After(time.Second):
		default:
			_ = attempt
		}
	}
	return nil
}

func rangedImmediate() error {
	for range 3 {
		if err := call(); err == nil {
			return nil
		}
	}
	return nil
}

func rangedDoubling() error {
	for attempt := range 5 {
		if err := call(); err == nil {
			return nil
		}
		time.Sleep(time.Duration(1<<attempt) * time.Millisecond)
	}
	return nil
}

func capped(maxDelay time.Duration) error {
	delay := 100 * time.Millisecond
	for attempt := 0; attempt < 5; attempt++ {
		if err := call(); err == nil {
			return nil
		}
		time.Sleep(delay)
		delay = min(delay*2, maxDelay)
	}
	return nil
}

func cappedMath(maxDelay time.Duration) error {
	for attempt := 0; attempt < 5; attempt++ {
		if err := call(); err == nil {
			return nil
		}
		time.Sleep(time.Duration(math.Min(math.Pow(2, float64(attempt)), float64(maxDelay))))
	}
	return nil
}

func constant(ctx context.Context) error {
	const pause = 2 * time.Second
	delay := time.Second
	for attempt := 0; attempt < 3; attempt++ {
		if err := call(); err == nil {
			return nil
		}
		time.Sleep(delay)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(pause):
		}
	}
	return nil
}

func doubling(ctx context.Context, base time.Duration) error {
	delay := base
	for attempt := 0; attempt < 5; attempt++ {
		err := call()
		if err != nil {
			if sleepErr := sleep(ctx, delay); sleepErr != nil {
				return sleepErr
			}
			delay *= 2
			continue
		}
		return nil
	}
	return nil
}

func shifted() error {
	for attempt := 0; attempt < 5; attempt++ {
		if err := call(); err == nil {
			return nil
		}
		time.Sleep(time.Duration(1<<attempt) * time.Millisecond)
	}
	return nil
}

func powered() error {
	timer := time.NewTimer(0)
	for attempt := 0; attempt < 5; attempt++ {
		if err := call(); err == nil {
			return nil
		}
		timer.Reset(time.Duration(math.Pow(2, float64(attempt))) * time.Second)
		<-timer.C
	}
	return nil
}
`
	result := runRetryLoopRule(t, "retry-without-backoff", input)
	assertRuleRanges(
		t,
		input,
		result,
		"retry-without-backoff",
		"retry-without-backoff",
		[]string{
			"call()",
			"call()",
			"call()",
			"call()",
			"call()",
			"call()",
			"call()",
			"call()",
			"call()",
			"call()",
			"call()",
			"call()",
			"call()",
		},
	)
	want := []string{
		"call is retried immediately, without waiting between attempts",
		"call is retried immediately, without waiting between attempts",
		"call is retried after a constant delay",
		"call is retried after a constant delay",
		"call is retried immediately, without waiting between attempts",
		"call is retried immediately, without waiting between attempts",
		"call is retried after a growing delay without jitter",
		"call is retried after a growing delay without jitter",
		"call is retried after a growing delay without jitter",
		"call is retried after a constant delay",
		"call is retried after a growing delay without jitter",
		"call is retried after a growing delay without jitter",
		"call is retried after a growing delay without jitter",
	}
	for index, diagnostic := range result.Files[0].Diagnostics {
		if diagnostic.Message != want[index] {
			t.Fatalf("retry-without-backoff diagnostic[%d] = %#v", index, diagnostic)
		}
	}
}

func TestRetryWithoutBackoffAcceptsJitterAndHelpers(t *testing.T) {
	t.Parallel()

	input := retryLoopPreamble +
		`
func jittered() error {
	delay := time.Second
	for attempt := 0; attempt < 5; attempt++ {
		if err := call(); err == nil {
			return nil
		}
		time.Sleep(delay + rand.N(delay))
		delay *= 2
	}
	return nil
}

func jitterHelper(jitter func(time.Duration) time.Duration) error {
	for attempt := 0; attempt < 5; attempt++ {
		if err := call(); err == nil {
			return nil
		}
		time.Sleep(jitter(time.Duration(attempt) * time.Second))
	}
	return nil
}

func helper(ctx context.Context, backoff waiter) error {
	for attempt := 0; attempt < 5; attempt++ {
		if err := call(); err == nil {
			return nil
		}
		if err := backoff.Wait(ctx); err != nil {
			return err
		}
	}
	return nil
}

func scheduled(delays []time.Duration) error {
	for attempt := 0; attempt <= len(delays); attempt++ {
		if err := call(); err == nil {
			return nil
		}
		time.Sleep(delays[attempt])
		delays[0] = time.Second
	}
	return nil
}

func computed(backoff waiter) error {
	for attempt := 0; attempt < 5; attempt++ {
		if err := call(); err == nil {
			return nil
		}
		time.Sleep(backoff.Next())
	}
	return nil
}

func configured(pause time.Duration, scale int) error {
	for attempt := 0; attempt < 5; attempt++ {
		if err := call(); err == nil {
			return nil
		}
		time.Sleep(time.Duration(scale) * pause)
	}
	return nil
}

func mixed(pause time.Duration) error {
	var first, second = fetch()
	_, _ = first, second
	for attempt := 0; attempt < 5; attempt++ {
		if err := call(); err == nil {
			return nil
		}
		time.Sleep(time.Second)
		time.Sleep(pause)
	}
	return nil
}

func incremented() error {
	delay := time.Second
	for attempt := 0; attempt < 5; attempt++ {
		if err := call(); err == nil {
			return nil
		}
		time.Sleep(delay)
		delay++
	}
	return nil
}

func floored() error {
	for attempt := 0; attempt < 5; attempt++ {
		if err := call(); err == nil {
			return nil
		}
		time.Sleep(time.Duration(math.Floor(float64(attempt))) * time.Second)
	}
	return nil
}

func computedDelay() error {
	for attempt := 0; attempt < 5; attempt++ {
		if err := call(); err == nil {
			return nil
		}
		time.Sleep(time.Duration(retryAfter(attempt)) * time.Millisecond)
	}
	return nil
}

func signalled(ready chan struct{}) error {
	for attempt := 0; attempt < 5; attempt++ {
		if err := call(); err == nil {
			return nil
		}
		<-ready
	}
	return nil
}

func notRetry() {
	for {
		value, err := fetch()
		if err != nil {
			continue
		}
		_ = value
	}
}
`
	assertNoRetryDiagnostics(
		t,
		"retry-without-backoff",
		input,
		runRetryLoopRule(t, "retry-without-backoff", input),
	)
}

func TestRetryLoopRulesRejectMissingContextAndUnmappedRanges(t *testing.T) {
	t.Parallel()

	plain := "package sample\n\nfunc call() error { return nil }\n\nfunc run() {\n\tfor {\n\t\tif err := call(); err == nil {\n\t\t\treturn\n\t\t}\n\t}\n}\n"
	keyed := `package sample

import (
	"math/rand/v2"
	"net/http"
	"strconv"
)

func run(client *http.Client, endpoint string) {
	request, _ := http.NewRequest(http.MethodPost, endpoint, nil)
	for {
		request.Header.Set("Idempotency-Key", strconv.Itoa(rand.Int()))
		if response, err := client.Do(request); err == nil {
			_ = response
			return
		}
	}
}
`
	keyless := strings.Replace(
		keyed,
		`request.Header.Set("Idempotency-Key", strconv.Itoa(rand.Int()))`,
		`_ = strconv.Itoa(rand.Int())`,
		1,
	)
	for _, test := range
		[]struct {
			rule rules.Rule
			input string
		}{
			{rules.NewUnboundedRetryRule(), plain},
			{rules.NewRetryWithoutBackoffRule(), plain},
			{rules.NewNonIdempotentRetryRule(), keyless},
			{rules.NewIdempotencyKeyPerAttemptRule(), keyed},
			{
				rules.NewRetryOnClientErrorRule(),
				strings.Replace(
					keyless,
					"err == nil",
					"err == nil && response.StatusCode < 400",
					1,
				),
			},
		} {
		typed := test.rule.(rules.TypesRule)
		if findings, err := typed.RunTypes(nil, nil); err == nil || findings != nil {
			t.Fatalf(
				"%s RunTypes(nil) = %v, %v",
				test.rule.Metadata().ID,
				findings,
				err,
			)
		}
		fileSet := token.NewFileSet()
		syntax, err := parser.ParseFile(fileSet, "sample.go", test.input, 0)
		if err != nil {
			t.Fatal(err)
		}
		info := &types.Info{
			Types: map[ast.Expr]types.TypeAndValue{},
			Defs: map[*ast.Ident]types.Object{},
			Uses: map[*ast.Ident]types.Object{},
			Selections: map[*ast.SelectorExpr]*types.Selection{},
		}
		package_, err := (&types.Config{
			Importer: importer.ForCompiler(fileSet, "source", nil),
		}).Check("example.com/sample", fileSet, []*ast.File{syntax}, info)
		if err != nil {
			t.Fatal(err)
		}
		for _, path := range []string{"other.go", "other_test.go"} {
			file, err := source.Load(path, []byte(test.input))
			if err != nil {
				t.Fatal(err)
			}
			ctx := rules.NewTypesContext(
				file,
				syntax,
				fileSet,
				"",
				package_,
				info,
				false,
				rules.OptionSet{},
				nil,
			)
			findings, err := typed.RunTypes(ctx, syntax)
			if (err != nil) != (path == "other.go") || len(findings) != 0 {
				t.Fatalf(
					"%s RunTypes(%s) = %v, %v",
					test.rule.Metadata().ID,
					path,
					findings,
					err,
				)
			}
		}
	}
}
