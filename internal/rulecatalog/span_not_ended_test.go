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

type Span interface {
	End(options ...SpanEndOption)
	RecordError(err error)
}

type Tracer interface {
	Start(ctx context.Context, name string) (context.Context, Span)
}

func SpanFromContext(ctx context.Context) Span { return nil }
`

func TestSpanNotEndedReportsSpansLeftOpen(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"
	"errors"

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
`
	result := runSpanNotEnded(t, input)
	want := []string{
		"ctx, span := tracer.Start(ctx, \"load\")",
		"_, span := tracer.Start(ctx, \"never\")",
		"var _, span = tracer.Start(ctx, \"promoted\")",
	}
	diagnostics := result.Files[0].Diagnostics
	if len(diagnostics) != len(want) {
		t.Fatalf("diagnostics = %#v", diagnostics)
	}
	for index, diagnostic := range diagnostics {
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
