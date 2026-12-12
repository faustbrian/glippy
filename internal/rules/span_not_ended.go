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
		Documentation: "An OpenTelemetry span is recorded and exported only when End runs. A path that returns without ending a span it started loses the span and its timing, and a span processor that holds unended spans keeps them in memory. The rule is adapted from golangci-lint's spancheck. It follows the trace.Span that a Start method returns, such as tracer.Start(ctx, name) on a trace.Tracer, through the shared control-flow graph, and reports when a normally returning path reaches neither End nor an ownership hand-off. It also reports a span that Start returns into the blank identifier or a Start call whose results are discarded, since nothing can end that span. A deferred End covers every path. Returning the span, storing it, sending it, taking its address, capturing it in a function literal, taking its End method value, or passing it to a call other than a formatting or logging call hands it off, since the receiver may end it; spans started in case bodies and if init statements are followed too.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireControlFlow,
		RequiresEffectFacts: true,
		Categories: []Category{CategoryCorrectness, CategoryMaintainability},
		KnownLimitations: []string{
			"Candidates are identifier-backed local assignments or one-spec initialized local var declarations of the trace.Span result of a method named Start whose results are a context.Context and a go.opentelemetry.io/otel/trace.Span; spans from trace.SpanFromContext, which the caller does not own, and from a struct field of function type named Start are not candidates.",
			"Passing the span to any call other than the formatting calls below, including a helper in the same module, hands it off without checking that the helper ends it, and a function literal that captures the span, such as a deferred closure, hands it off whatever its paths do.",
			"Passing the span to a fmt function, or as an any-typed argument of a log or log/slog function or method such as log.Printf, slog.Info or slog.Any, only lends it for formatting and leaves the obligation open.",
			"Taking the span's address, as in defer finish(&span, &err), p := &span or return &span, hands it off without checking that the holder of the pointer ends it, except as a formatting argument.",
			"A deferred function literal declared before Start assigns the span counts as ending it on every return when it calls End on the span anywhere in its body, even conditionally, and its block or case body encloses the Start call and is not a loop body reusing a span declared outside the loop, though overwriting the span still reports; a deferred span.End() written before Start does not, since it captures the span's value at that point.",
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
	findings, err := runPGXResourceNotReleased(ctx, openTelemetrySpanResource)
	if err != nil {
		return nil, err
	}
	discarded, err := discardedSpans(ctx)
	if err != nil {
		return nil, err
	}
	return append(findings, discarded...), nil
}

// discardedSpans reports Start calls whose span result goes to the blank
// identifier or whose results are dropped, in the function body itself;
// function literals are checked as their own bodies.
func discardedSpans(ctx *ControlFlowContext) ([]Finding, error) {
	info := ctx.Info()
	var targets []ast.Node
	ast.Inspect(
		ctx.Body(),
		func(node ast.Node) bool {
			switch value := node.(type) {
			case *ast.FuncLit:
				return false
			case *ast.ExprStmt:
				if call, ok := ast.Unparen(value.X).(*ast.CallExpr);
					ok && spanStartCall(info, call) {
					targets = append(targets, call)
				}
			case *ast.AssignStmt:
				if len(value.Lhs) == 2 && len(value.Rhs) == 1 {
					targets = appendBlankSpan(
						info,
						targets,
						value.Lhs[1],
						value.Rhs[0],
					)
				}
			case *ast.ValueSpec:
				if len(value.Names) == 2 && len(value.Values) == 1 {
					targets = appendBlankSpan(
						info,
						targets,
						value.Names[1],
						value.Values[0],
					)
				}
			}
			return true
		},
	)
	findings := make([]Finding, 0, len(targets))
	for _, target := range targets {
		range_, err := ctx.Range(target)
		if err != nil {
			return nil, err
		}
		findings = append(
			findings,
			Finding{
				MessageKey: "span-discarded",
				Message: "the span that Start returns is discarded, so it is never ended",
				Range: range_,
				Help: "assign the span and defer span.End() right after starting it",
			},
		)
	}
	return findings, nil
}

// appendBlankSpan appends a blank identifier that receives the span of a
// Start call.
func appendBlankSpan(info *types.Info, targets []ast.Node, target, value ast.Expr) []ast.Node {
	identifier, _ := target.(*ast.Ident)
	call, _ := ast.Unparen(value).(*ast.CallExpr)
	if identifier != nil && identifier.Name == "_" && call != nil && spanStartCall(info, call) {
		return append(targets, identifier)
	}
	return targets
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
