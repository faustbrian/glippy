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

const fakeOpenTelemetryTrace = `package trace

import "context"

type SpanEndOption interface{ spanEnd() }

type SpanStartOption interface{ spanStart() }

type timestamp struct{}

func (timestamp) spanEnd() {}

func WithTimestamp() SpanEndOption { return timestamp{} }

type Span interface {
	End(options ...SpanEndOption)
	RecordError(err error)
}

type Tracer interface {
	Start(ctx context.Context, name string, options ...SpanStartOption) (context.Context, Span)
}

func SpanFromContext(ctx context.Context) Span { return nil }
`

func TestSpanNotEndedReportsSpansLeftOpen(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"
	"errors"
	"log/slog"

	"go.opentelemetry.io/otel/trace"
)

var errLoad = errors.New("load")

func load(context.Context) error { return nil }

func earlyReturn(ctx context.Context, tracer trace.Tracer) error {
	ctx, span := tracer.Start(ctx, "load")
	if err := load(ctx); err != nil {
		return err
	}
	span.End()
	return nil
}

func never(ctx context.Context, tracer trace.Tracer) {
	_, span := tracer.Start(ctx, "never")
	span.RecordError(errLoad)
}

type wrapper struct{ trace.Tracer }

func promoted(ctx context.Context, tracer wrapper) {
	var _, span = tracer.Start(ctx, "promoted")
	_ = span
}

func logged(ctx context.Context, tracer trace.Tracer) {
	_, span := tracer.Start(ctx, "logged")
	slog.Info("started", "span", span)
}

func restarted(ctx context.Context, tracer trace.Tracer) {
	ctx, span := tracer.Start(ctx, "first")
	ctx, span = tracer.Start(ctx, "second")
	span.End()
}

func generic[T trace.Tracer](ctx context.Context, tracer T) {
	_, span := tracer.Start(ctx, "generic")
	_ = span
}

func caseBody(ctx context.Context, tracer trace.Tracer, kind int) {
	switch kind {
	case 1:
		_, span := tracer.Start(ctx, "case")
		_ = span
	}
}

func commBody(ctx context.Context, tracer trace.Tracer, ready chan int) {
	select {
	case <-ready:
		_, span := tracer.Start(ctx, "comm")
		_ = span
	}
}

func ifInit(ctx context.Context, tracer trace.Tracer) {
	if _, span := tracer.Start(ctx, "init"); span != nil {
		return
	}
}

func earlyNoEnd(ctx context.Context, tracer trace.Tracer) {
	var span trace.Span
	defer func() { _ = span }()
	ctx, span = tracer.Start(ctx, "early-no-end")
}

func earlyInBranch(ctx context.Context, tracer trace.Tracer, ok bool) {
	var span trace.Span
	if ok {
		defer func() { span.End() }()
	}
	ctx, span = tracer.Start(ctx, "early-branch")
}

func printAddress(ctx context.Context, tracer trace.Tracer) {
	_, span := tracer.Start(ctx, "print-address")
	slog.Info("started", "span", &span)
}

func earlyRestart(ctx context.Context, tracer trace.Tracer) {
	var span trace.Span
	defer func() { span.End() }()
	ctx, span = tracer.Start(ctx, "early-first")
	ctx, span = tracer.Start(ctx, "early-second")
}

func earlyLoop(ctx context.Context, tracer trace.Tracer, n int) {
	var span trace.Span
	defer func() { span.End() }()
	for range n {
		ctx, span = tracer.Start(ctx, "early-loop")
	}
}

func lateDefer(ctx context.Context, tracer trace.Tracer) {
	_, span := tracer.Start(ctx, "late")
	if err := load(ctx); err != nil {
		return
	}
	defer func() { span.End() }()
}

func shadowed(ctx context.Context, tracer trace.Tracer) {
	var span trace.Span
	defer func() { span.End() }()
	{
		_, span := tracer.Start(ctx, "shadow")
		_ = span
	}
}

func earlyLoopDefer(ctx context.Context, tracer trace.Tracer, n int) {
	var span trace.Span
	for range n {
		defer func() { span.End() }()
		ctx, span = tracer.Start(ctx, "loop-defer")
	}
}

func earlyLoopNested(ctx context.Context, tracer trace.Tracer, n int, ok bool) {
	var span trace.Span
	for range n {
		if ok {
			defer func() { span.End() }()
		}
		ctx, span = tracer.Start(ctx, "loop-nested")
	}
}

func earlyMethod(ctx context.Context, tracer trace.Tracer) {
	var span trace.Span
	defer span.End()
	ctx, span = tracer.Start(ctx, "early-method")
}

func discarded(ctx context.Context, tracer trace.Tracer) {
	ctx, _ = tracer.Start(ctx, "blank")
	var other, _ = tracer.Start(ctx, "declared")
	_ = other
	tracer.Start(ctx, "dropped")
}
`
	result := runSpanNotEnded(t, input)
	want := []string{
		"ctx, span := tracer.Start(ctx, \"load\")",
		"_, span := tracer.Start(ctx, \"never\")",
		"var _, span = tracer.Start(ctx, \"promoted\")",
		"_, span := tracer.Start(ctx, \"logged\")",
		"ctx, span := tracer.Start(ctx, \"first\")",
		"_, span := tracer.Start(ctx, \"generic\")",
		"_, span := tracer.Start(ctx, \"case\")",
		"_, span := tracer.Start(ctx, \"comm\")",
		"_, span := tracer.Start(ctx, \"init\")",
		"ctx, span = tracer.Start(ctx, \"early-no-end\")",
		"ctx, span = tracer.Start(ctx, \"early-branch\")",
		"_, span := tracer.Start(ctx, \"print-address\")",
		"ctx, span = tracer.Start(ctx, \"early-first\")",
		"ctx, span = tracer.Start(ctx, \"early-loop\")",
		"_, span := tracer.Start(ctx, \"late\")",
		"_, span := tracer.Start(ctx, \"shadow\")",
		"ctx, span = tracer.Start(ctx, \"loop-defer\")",
		"ctx, span = tracer.Start(ctx, \"loop-nested\")",
		"ctx, span = tracer.Start(ctx, \"early-method\")",
	}
	discards := []struct {
		line, target string
	}{
		{"ctx, _ = tracer.Start(ctx, \"blank\")", "_"},
		{"var other, _ = tracer.Start(ctx, \"declared\")", "_"},
		{"tracer.Start(ctx, \"dropped\")", "tracer"},
	}
	diagnostics := result.Files[0].Diagnostics
	if len(diagnostics) != len(want) + len(discards) {
		t.Fatalf("diagnostics = %#v", diagnostics)
	}
	for index, discard := range discards {
		diagnostic := diagnostics[len(want) + index]
		line := strings.Index(input, "\t" + discard.line) + 1
		start := line + strings.Index(discard.line, discard.target)
		if index < 2 {
			start = line + strings.Index(discard.line, ", _") + 2
		}
		if diagnostic.MessageKey != "span-discarded" ||
			diagnostic.Range.Start != start ||
			diagnostic.Message !=
				"the span that Start returns is discarded, so it is never ended" ||
			diagnostic.Help !=
				"assign the span and defer span.End() right after starting it" {
			t.Fatalf(
				"discard diagnostic[%d] = %#v, want start %d",
				index,
				diagnostic,
				start,
			)
		}
	}
	for index, diagnostic := range diagnostics[:len(want)] {
		line := strings.Index(input, want[index])
		start := line + strings.Index(want[index], "span")
		if diagnostic.MessageKey != "span-not-ended" ||
			diagnostic.Range.Start != start ||
			diagnostic.Message !=
				`span "span" is not ended on every normally returning path` ||
			diagnostic.Help != "defer span.End() right after starting the span" ||
			len(diagnostic.Fixes) != 0 {
			t.Fatalf("diagnostic[%d] = %#v, want start %d", index, diagnostic, start)
		}
	}
}

func TestSpanNotEndedIgnoresEndedAndHandedOffSpans(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"

	"go.opentelemetry.io/otel/trace"
)

func load(context.Context) error { return nil }

func deferred(ctx context.Context, tracer trace.Tracer) error {
	ctx, span := tracer.Start(ctx, "deferred")
	defer span.End()
	return load(ctx)
}

func everyPath(ctx context.Context, tracer trace.Tracer) error {
	ctx, span := tracer.Start(ctx, "every")
	if err := load(ctx); err != nil {
		span.End()
		return err
	}
	span.End()
	return nil
}

func returned(ctx context.Context, tracer trace.Tracer) (context.Context, trace.Span) {
	ctx, span := tracer.Start(ctx, "returned")
	return ctx, span
}

func finish(span trace.Span) {}

func helper(ctx context.Context, tracer trace.Tracer) {
	_, span := tracer.Start(ctx, "helper")
	finish(span)
}

type holder struct{ span trace.Span }

func stored(ctx context.Context, tracer trace.Tracer, h *holder) {
	_, h.span = tracer.Start(ctx, "stored")
}

func fromContext(ctx context.Context) {
	span := trace.SpanFromContext(ctx)
	_ = span
}

type otherTracer struct{}

func (otherTracer) Start(ctx context.Context, name string) (context.Context, func()) {
	return ctx, func() {}
}

func notASpan(ctx context.Context) {
	_, stop := otherTracer{}.Start(ctx, "other")
	_ = stop
}

type starter struct {
	Start func(context.Context, string) (context.Context, trace.Span)
}

func fieldStart(ctx context.Context, s starter) {
	_, span := s.Start(ctx, "field")
	_ = span
}

func endOptions(ctx context.Context, tracer trace.Tracer) {
	_, span := tracer.Start(ctx, "options")
	defer span.End(trace.WithTimestamp())
}

func deferredClosure(ctx context.Context, tracer trace.Tracer) {
	_, span := tracer.Start(ctx, "closure")
	defer func() { span.End() }()
}

func methodValue(ctx context.Context, tracer trace.Tracer, cleanup func(func(...trace.SpanEndOption))) {
	_, span := tracer.Start(ctx, "cleanup")
	cleanup(span.End)
}

func goroutine(ctx context.Context, tracer trace.Tracer) {
	_, span := tracer.Start(ctx, "goroutine")
	go func() { defer span.End() }()
}

func genericEnded[T trace.Tracer](ctx context.Context, tracer T) {
	_, span := tracer.Start(ctx, "generic")
	defer span.End()
}

func finishAddress(span *trace.Span, err *error) {}

func address(ctx context.Context, tracer trace.Tracer) (err error) {
	_, span := tracer.Start(ctx, "address")
	defer finishAddress(&span, &err)
	return nil
}

func addressAlias(ctx context.Context, tracer trace.Tracer) *trace.Span {
	_, span := tracer.Start(ctx, "alias")
	p := &span
	return p
}

func returnAddress(ctx context.Context, tracer trace.Tracer) *trace.Span {
	_, span := tracer.Start(ctx, "return-address")
	return &span
}

func sendAddress(ctx context.Context, tracer trace.Tracer, out chan *trace.Span) {
	_, span := tracer.Start(ctx, "send-address")
	out <- &span
}

func earlyDefer(ctx context.Context, tracer trace.Tracer) {
	var span trace.Span
	defer func() {
		if span != nil {
			span.End()
		}
	}()
	ctx, span = tracer.Start(ctx, "early")
}

func earlyInComm(ctx context.Context, tracer trace.Tracer, ready chan int) {
	select {
	case <-ready:
		var span trace.Span
		defer func() { span.End() }()
		ctx, span = tracer.Start(ctx, "early-comm")
	}
}

func earlyLoopLocal(ctx context.Context, tracer trace.Tracer, n int) {
	for range n {
		var span trace.Span
		defer func() { span.End() }()
		ctx, span = tracer.Start(ctx, "loop-local")
	}
}

func earlyInCase(ctx context.Context, tracer trace.Tracer, kind int) {
	switch kind {
	case 1:
		var span trace.Span
		defer func() { span.End() }()
		ctx, span = tracer.Start(ctx, "early-case")
	}
}

func caseEnded(ctx context.Context, tracer trace.Tracer, kind int, ready chan int) {
	switch kind {
	case 1:
		_, span := tracer.Start(ctx, "case")
		defer span.End()
	}
	select {
	case <-ready:
		_, span := tracer.Start(ctx, "comm")
		span.End()
	}
	if _, span := tracer.Start(ctx, "init"); span != nil {
		span.End()
	}
}

func panics(ctx context.Context, tracer trace.Tracer) {
	_, span := tracer.Start(ctx, "panics")
	_ = span
	panic("unreachable")
}
`
	result := runSpanNotEnded(t, input)
	if len(result.Files[0].Diagnostics) != 0 {
		t.Fatalf("diagnostics = %#v", result.Files[0].Diagnostics)
	}
}

func runSpanNotEnded(t *testing.T, input string) analysis.PackageResult {
	t.Helper()
	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/sample\n\ngo 1.25.0\n\nrequire go.opentelemetry.io/otel/trace v1.0.0\n\nreplace go.opentelemetry.io/otel/trace => ./trace\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "trace", "go.mod"),
		"module go.opentelemetry.io/otel/trace\n\ngo 1.25.0\n",
	)
	writeFixture(t, filepath.Join(root, "trace", "trace.go"), fakeOpenTelemetryTrace)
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
			Overrides: map[string]rules.Severity{"span-not-ended": rules.SeverityWarn},
			SourceGoVersion: "go1.25",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if err != nil || len(result.LoadDiagnostics) != 0 || len(result.Files) != 1 {
		t.Fatalf("fixture = %#v, %v", result, err)
	}
	return result
}

func TestSpanNotEndedRequiresControlFlow(t *testing.T) {
	t.Parallel()

	rule := rules.NewSpanNotEndedRule().(rules.ControlFlowRule)
	if _, err := rule.RunControlFlow(nil); err == nil {
		t.Fatal("RunControlFlow(nil) error = nil")
	}
}
