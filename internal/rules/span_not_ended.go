package rules

import (
	"go/ast"
	"go/types"
)

const openTelemetryTracePath = "go.opentelemetry.io/otel/trace"

type spanNotEndedRule struct{}

// NewSpanNotEndedRule constructs the rule for OpenTelemetry spans that are
// started and not ended on every returning path.
func NewSpanNotEndedRule() Rule {
	return spanNotEndedRule{}
}

func (spanNotEndedRule) Metadata() Metadata {
	return Metadata{
		ID: "span-not-ended",
		Summary: "detects OpenTelemetry spans not ended on a returning path",
		Documentation: "An OpenTelemetry span is recorded and exported only when End runs. A path that returns without ending a span it started loses the span and its timing, and a span processor that holds unended spans keeps them in memory. The rule is adapted from golangci-lint's spancheck. It follows the trace.Span that a Start method returns, such as tracer.Start(ctx, name) on a trace.Tracer, through the shared control-flow graph, and reports when a normally returning path reaches neither End nor an ownership hand-off. A deferred End covers every path. Returning the span, storing it, or passing it to any function hands it off, since a helper may end it.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireControlFlow,
		RequiresEffectFacts: true,
		Categories: []Category{CategoryCorrectness, CategoryMaintainability},
		KnownLimitations: []string{
			"Candidates are identifier-backed local assignments or one-spec initialized local var declarations of the trace.Span result of a method named Start whose results are a context.Context and a go.opentelemetry.io/otel/trace.Span; spans from trace.SpanFromContext, which the caller does not own, and from a struct field of function type named Start are not candidates.",
			"Passing the span to any call, including a helper in the same module, hands it off without checking that the helper ends it.",
			"spancheck's other checks, RecordError and SetStatus on error paths, are not ported.",
			"Generated files and packages with type errors are excluded.",
		},
		Examples: []Example{
			{
				Title: "End the span on every path",
				Incorrect: "ctx, span := tracer.Start(ctx, \"load\")\nif err := load(ctx); err != nil {\n\treturn err\n}\nspan.End()\nreturn nil",
				Correct: "ctx, span := tracer.Start(ctx, \"load\")\ndefer span.End()\nreturn load(ctx)",
			},
		},
	}
}

var openTelemetrySpanResource = pgxResourceSpec{
	ruleID: "span-not-ended",
	acquired: func(ctx *ControlFlowContext, call *ast.CallExpr, result types.Type) bool {
		return namedReceiver(result, openTelemetryTracePath, "Span") &&
			spanStartCall(ctx.Info(), call)
	},
	released: func(info *types.Info, call *ast.CallExpr, object types.Object) bool {
		return pgxMethodCallOnWithArguments(info, call, object, "End")
	},
	acceptedEffects: ParameterEffectTransfer,
	opaqueHelpers: true,
	messageKey: "span-not-ended",
	message: "span %q is not ended on every normally returning path",
	help: "defer span.End() right after starting the span",
}

func (spanNotEndedRule) RunControlFlow(ctx *ControlFlowContext) ([]Finding, error) {
	return runPGXResourceNotReleased(ctx, openTelemetrySpanResource)
}

// spanStartCall reports whether a call invokes a method named Start whose
// results are a context and an OpenTelemetry span.
func spanStartCall(info *types.Info, call *ast.CallExpr) bool {
	selector, _ := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if selector == nil || selector.Sel.Name != "Start" {
		return false
	}
	method, _ := selectionObject(info.Selections[selector]).(*types.Func)
	if method == nil {
		return false
	}
	results := method.Signature().Results()
	return results.Len() == 2 &&
		namedReceiver(results.At(0).Type(), "context", "Context") &&
		namedReceiver(results.At(1).Type(), openTelemetryTracePath, "Span")
}
