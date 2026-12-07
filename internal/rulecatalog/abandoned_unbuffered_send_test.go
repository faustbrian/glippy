package rulecatalog_test

import (
	"context"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

func TestAbandonedUnbufferedSendReportsEscapableReceives(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"
	"errors"
	"time"
)

func compute() int { return 1 }

func withContext(ctx context.Context) (int, error) {
	result := make(chan int)
	go func() {
		result <- compute()
	}()
	select {
	case value := <-result:
		return value, nil
	case <-ctx.Done():
		return 0, ctx.Err()
	}
}

func withTimeout() error {
	var done = make(chan error, 0)
	go func() {
		if compute() > 0 {
			done <- errors.New("failed")
			return
		}
		done <- nil
	}()
	select {
	case err := <-done:
		return err
	case <-time.After(time.Second):
		panic("timeout")
	}
}

func withDefault() int {
	ready := make(chan int)
	go func() { ready <- compute() }()
	select {
	case value := <-ready:
		return value
	default:
		return 0
	}
}

func fallsThrough(ctx context.Context) (int, error) {
	answer := make(chan int)
	go func() { answer <- 1 }()
	go func() { answer <- 2 }()
	var value int
	var err error
	select {
	case value = <-answer:
	case <-ctx.Done():
		err = ctx.Err()
	}
	return value, err
}

func breaks(ctx context.Context) int {
	reply := make(chan int)
	go func() { reply <- compute() }()
	select {
	case value := <-reply:
		return value
	case <-ctx.Done():
		break
	}
	return 0
}

func fanOut(ctx context.Context, count int) int {
	results := make(chan int)
	for range count {
		go func() { results <- compute() }()
	}
	total := 0
	for range count {
		select {
		case value := <-results:
			total += value
		case <-ctx.Done():
			return total
		}
	}
	return total
}

var inLiteral = func(ctx context.Context) int {
	out := make(chan int)
	go func() { out <- compute() }()
	select {
	case value := <-out:
		return value
	case <-ctx.Done():
		return 0
	}
}

func shadowed(ctx context.Context, wait bool) int {
	shadow := make(chan int)
	go func() { shadow <- 7 }()
	if wait {
		shadow := make(chan int)
		go func() { shadow <- 8 }()
		<-shadow
	}
	select {
	case value := <-shadow:
		return value
	case <-ctx.Done():
		return 0
	}
}
`
	result := runOnePedanticRule(t, "abandoned-unbuffered-send", input)
	want := [][2]string{
		{"result := make(chan int)", "make(chan int)"},
		{"var done = make(chan error, 0)", "make(chan error, 0)"},
		{"ready := make(chan int)", "make(chan int)"},
		{"answer := make(chan int)", "make(chan int)"},
		{"reply := make(chan int)", "make(chan int)"},
		{"results := make(chan int)", "make(chan int)"},
		{"out := make(chan int)", "make(chan int)"},
		{"shadow := make(chan int)", "make(chan int)"},
	}
	related := []string{
		"result <- compute()",
		"done <- errors.New(\"failed\")",
		"ready <- compute()",
		"answer <- 1",
		"reply <- compute()",
		"results <- compute()",
		"out <- compute()",
		"shadow <- 7",
	}
	names := []string{"result", "done", "ready", "answer", "reply", "results", "out", "shadow"}
	diagnostics := result.Files[0].Diagnostics
	if len(diagnostics) != len(want) {
		t.Fatalf("abandoned-unbuffered-send result = %#v", result)
	}
	for index, diagnostic := range diagnostics {
		context := strings.Index(input, want[index][0])
		if context < 0 {
			t.Fatalf("missing diagnostic context %q", want[index][0])
		}
		start := context + strings.Index(want[index][0], want[index][1])
		relatedStart := strings.Index(input, related[index])
		if diagnostic.RuleID != "abandoned-unbuffered-send" ||
			diagnostic.MessageKey != "abandoned-unbuffered-send" ||
			diagnostic.Range.Start != start ||
			diagnostic.Range.End != start + len(want[index][1]) ||
			diagnostic.Message !=
				"unbuffered channel " +
					names[index] +
					": the goroutine's send blocks forever if the select takes another case" ||
			diagnostic.Help !=
				"give the channel a buffer of one, or make the goroutine's send select on the same cancellation" ||
			len(diagnostic.Related) != 1 ||
			diagnostic.Related[0].Message != "goroutine sends here" ||
			diagnostic.Related[0].Label != "goroutine sends here" ||
			diagnostic.Label != "unbuffered channel made here" ||
			diagnostic.Related[0].Range.Start != relatedStart ||
			diagnostic.Related[0].Range.End != relatedStart + len(related[index]) ||
			len(diagnostic.Fixes) != 0 {
			t.Fatalf(
				"abandoned-unbuffered-send diagnostic[%d] = %#v",
				index,
				diagnostic,
			)
		}
	}
}

func TestAbandonedUnbufferedSendIgnoresSafeShapes(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"
	"time"
)

func compute() int { return 1 }

func buffered(ctx context.Context) int {
	result := make(chan int, 1)
	go func() { result <- compute() }()
	select {
	case value := <-result:
		return value
	case <-ctx.Done():
		return 0
	}
}

func plainReceive() int {
	result := make(chan int)
	go func() { result <- compute() }()
	return <-result
}

func cancellableSend(ctx context.Context) int {
	result := make(chan int)
	go func() {
		select {
		case result <- compute():
		case <-ctx.Done():
		}
	}()
	select {
	case value := <-result:
		return value
	case <-ctx.Done():
		return 0
	}
}

func loopingSelect(ticker *time.Ticker) int {
	result := make(chan int)
	go func() { result <- compute() }()
	for {
		select {
		case value := <-result:
			return value
		case <-ticker.C:
			continue
		}
	}
}

func drainedLater(ctx context.Context) int {
	result := make(chan int)
	go func() { result <- compute() }()
	select {
	case value := <-result:
		return value
	case <-ctx.Done():
	}
	return <-result
}

func passedOn(ctx context.Context, sink func(chan int)) int {
	result := make(chan int)
	go func() { result <- compute() }()
	sink(result)
	select {
	case value := <-result:
		return value
	case <-ctx.Done():
		return 0
	}
}

func closed(ctx context.Context) int {
	result := make(chan int)
	go func() {
		defer close(result)
		result <- compute()
	}()
	select {
	case value := <-result:
		return value
	case <-ctx.Done():
		return 0
	}
}

func notLaunched(ctx context.Context) int {
	result := make(chan int)
	send := func() { result <- compute() }
	_ = send
	select {
	case value := <-result:
		return value
	case <-ctx.Done():
		return 0
	}
}

func onlyCase() int {
	result := make(chan int)
	go func() { result <- compute() }()
	select {
	case value := <-result:
		return value
	}
}

func nestedSend(ctx context.Context) int {
	result := make(chan int)
	go func() {
		send := func() { result <- compute() }
		_ = send
	}()
	select {
	case value := <-result:
		return value
	case <-ctx.Done():
		return 0
	}
}

func nestedLaunch(ctx context.Context) int {
	result := make(chan int)
	launch := func() { go func() { result <- compute() }() }
	_ = launch
	select {
	case value := <-result:
		return value
	case <-ctx.Done():
		return 0
	}
}

func receiveInClosure(ctx context.Context) func() int {
	result := make(chan int)
	go func() { result <- compute() }()
	return func() int {
		select {
		case value := <-result:
			return value
		case <-ctx.Done():
			return 0
		}
	}
}

func gotoEscape(ctx context.Context) int {
	result := make(chan int)
	go func() { result <- compute() }()
retry:
	select {
	case value := <-result:
		return value
	case <-ctx.Done():
		goto retry
	}
}

func gotoPoller(ticker *time.Ticker) int {
	result := make(chan int)
	go func() { result <- compute() }()
poll:
	select {
	case value := <-result:
		return value
	case <-ticker.C:
	}
	goto poll
}

func reassigned(ctx context.Context) int {
	result := make(chan int)
	go func() { result <- compute() }()
	result = make(chan int)
	select {
	case value := <-result:
		return value
	case <-ctx.Done():
		return 0
	}
}

func sendInSelectBody(ctx context.Context, tick <-chan time.Time) int {
	result := make(chan int)
	go func() {
		select {
		case <-tick:
			result <- compute()
		case <-ctx.Done():
		}
	}()
	select {
	case value := <-result:
		return value
	case <-ctx.Done():
		return 0
	}
}

func sized(ctx context.Context, size int) int {
	result := make(chan int, size)
	go func() { result <- compute() }()
	select {
	case value := <-result:
		return value
	case <-ctx.Done():
		return 0
	}
}
`
	result := runOnePedanticRule(t, "abandoned-unbuffered-send", input)
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 0 {
		t.Fatalf("abandoned-unbuffered-send negative result = %#v", result)
	}
}

func TestAbandonedUnbufferedSendHonorsSuppressionsGeneratedFilesAndTypeErrors(t *testing.T) {
	t.Parallel()

	body := `
	result := make(chan int)
	go func() { result <- 1 }()
	select {
	case value := <-result:
		return value
	case <-ctx.Done():
		return 0
	}
}
`
	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/abandoned\n\ngo 1.25.0\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "suppressed.go"),
		"package sample\n\nimport \"context\"\n\nfunc suppressed(ctx context.Context) int {\n\t//glippy:ignore abandoned-unbuffered-send -- the process exits right after" +
			body,
	)
	writeFixture(
		t,
		filepath.Join(root, "generated.go"),
		"// Code generated by fixture. DO NOT EDIT.\npackage sample\n\nimport \"context\"\n\nfunc generated(ctx context.Context) int {" +
			body,
	)
	writeFixture(
		t,
		filepath.Join(root, "invalid", "invalid.go"),
		"package invalid\n\nimport \"context\"\n\nfunc invalid(ctx context.Context) int {\n\tvar broken string = 1\n\t_ = broken" +
			body,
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
				"abandoned-unbuffered-send": rules.SeverityError,
			},
			SourceGoVersion: "go1.25",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"./..."},
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Files) != 3 || len(result.LoadDiagnostics) == 0 {
		t.Fatalf("abandoned-unbuffered-send policy result = %#v", result)
	}
	for _, file := range result.Files {
		switch filepath.Base(file.Path) {
		case "suppressed.go":
			if len(file.Diagnostics) != 0 ||
				len(file.Suppressed) != 1 ||
				file.Suppressed[0].Diagnostic.RuleID !=
					"abandoned-unbuffered-send" ||
				file.Suppressed[0].Diagnostic.Severity != rules.SeverityError {
				t.Fatalf("suppressed abandoned-unbuffered-send result = %#v", file)
			}
		case "generated.go", "invalid.go":
			if len(file.Diagnostics) != 0 || len(file.Suppressed) != 0 {
				t.Fatalf("excluded abandoned-unbuffered-send result = %#v", file)
			}
		default:
			t.Fatalf("unexpected policy file %q", file.Path)
		}
	}
}

func TestAbandonedUnbufferedSendMetadata(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	older, err := registry.ResolveOptions(
		rules.ResolveOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{
				"abandoned-unbuffered-send": rules.SeverityWarn,
			},
			SourceGoVersion: "go1.24",
		},
	)
	if err != nil || len(older) != 0 {
		t.Fatalf("go1.24 abandoned-unbuffered-send selection = %#v, %v", older, err)
	}
	metadata, found := registry.Metadata("abandoned-unbuffered-send")
	if !found ||
		metadata.DefaultSeverity != rules.SeverityWarn ||
		!reflect.DeepEqual(metadata.Presets, []rules.Preset{rules.PresetSuspicious}) ||
		metadata.MinimumGoVersion != "1.25" ||
		metadata.Requirement != rules.RequireTypes ||
		!reflect.DeepEqual(
			metadata.NodeInterests,
			[]rules.NodeKind{rules.NodeFuncDecl, rules.NodeFuncLit},
		) ||
		!reflect.DeepEqual(
			metadata.Categories,
			[]rules.Category{rules.CategoryCorrectness, rules.CategorySuspicious},
		) ||
		metadata.RunOnGenerated ||
		metadata.RunDespiteTypeErrors ||
		len(metadata.Fixes) != 0 {
		t.Fatalf("abandoned-unbuffered-send metadata = %#v, found = %v", metadata, found)
	}
}

func TestAbandonedUnbufferedSendRejectsMissingTypeInformation(t *testing.T) {
	t.Parallel()

	rule := rules.NewAbandonedUnbufferedSendRule().(rules.TypesRule)
	if findings, err := rule.RunTypes(nil, nil); err == nil || findings != nil {
		t.Fatalf("RunTypes(nil, nil) = %#v, %v", findings, err)
	}
}

func BenchmarkAbandonedUnbufferedSendPackageAnalysis(b *testing.B) {
	benchmarkPedanticExpressionRule(
		b,
		"abandoned-unbuffered-send",
		"package sample\nimport \"context\"\nfunc run(ctx context.Context) int {\n\tresult := make(chan int)\n\tgo func() { result <- 1 }()\n\tselect {\n\tcase value := <-result:\n\t\treturn value\n\tcase <-ctx.Done():\n\t\treturn 0\n\t}\n}\n",
	)
}
