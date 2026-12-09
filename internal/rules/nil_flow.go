package rules

import (
	"fmt"
	"go/token"

	"github.com/faustbrian/glippy/internal/nilability"
	"golang.org/x/tools/go/ssa"
)

type nilFlowRule struct{}

// NewNilFlowRule constructs the rule for values that may be nil reaching an
// operation that panics on nil.
func NewNilFlowRule() Rule {
	return nilFlowRule{}
}

func (nilFlowRule) Metadata() Metadata {
	return Metadata{
		ID: "nil-flow",
		Summary: "detects values that may be nil reaching an operation that panics on nil",
		Documentation: "Follows where a value may be nil: a nil literal, a map read, a failed type assertion, a result used after its error was discarded or not checked, or a function whose summary says it may return nil. It reports the operation that panics when the value is nil: a dereference, a field access, a method call through an interface, a write into a map, or an argument to a parameter that the callee dereferences. Each finding explains the steps from where the nil comes from to where it panics. Function summaries cross packages, and library models and project contracts declare what the summaries cannot infer. A dereference of a value proven nil is left to the nilness rule.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetNursery},
		MinimumGoVersion: "1.25",
		Requirement: RequireSSA,
		RequiresEffectFacts: true,
		RequiresNilabilityFacts: true,
		Categories: []Category{CategoryCorrectness, CategorySafety},
		KnownLimitations: []string{
			"Values loaded from memory, such as struct fields, globals, slice and map elements other than a direct map read, and locals whose address is taken, are not tracked, so a nil stored there and read back is not reported.",
			"A function value or interface method whose implementation is not known statically is assumed to return a value that is not nil, unless it follows the error or comma-ok convention.",
			"Functions over 20,000 SSA instructions, and call-graph components that do not settle in 64 passes, are not analyzed.",
			"Generated files and packages with type errors are excluded.",
		},
		Examples: []Example{
			{
				Title: "Check the error before using the result",
				Incorrect: "target, _ := url.Parse(raw)\nreturn target.Host",
				Correct: "target, err := url.Parse(raw)\nif err != nil {\n\treturn \"\", err\n}\nreturn target.Host, nil",
			},
			{
				Title: "Use the comma-ok form of a map read",
				Incorrect: "return clients[name].Do(request)",
				Correct: "client, ok := clients[name]\nif !ok {\n\treturn nil, errUnknownClient\n}\nreturn client.Do(request)",
			},
		},
	}
}

// nilFlowClasses maps each sink kind to the class of operation that panics.
var nilFlowClasses = map[nilability.SinkKind]nilability.Class{
	nilability.SinkLoad: nilability.Dereference,
	nilability.SinkStore: nilability.Dereference,
	nilability.SinkFieldAddr: nilability.FieldAccess,
	nilability.SinkIndexAddr: nilability.Dereference,
	nilability.SinkSlice: nilability.Dereference,
	nilability.SinkCallValue: nilability.Dereference,
	nilability.SinkInvoke: nilability.MethodCall,
	nilability.SinkMapUpdate: nilability.MapWrite,
	nilability.SinkClose: nilability.Dereference,
	nilability.SinkDemandedParam: nilability.Dereference,
}

// NilFlowClass returns the class of a nil-flow finding from its message key.
func NilFlowClass(messageKey string) (nilability.Class, bool) {
	for _, class := range nilability.Classes() {
		if messageKey == string(class) {
			return class, true
		}
	}
	return "", false
}

func (nilFlowRule) RunSSA(ctx *SSAContext) ([]Finding, error) {
	if ctx == nil || ctx.Function() == nil || ctx.FileSet() == nil {
		return nil, fmt.Errorf("nil-flow requires a complete SSA context")
	}
	analysis := ctx.Nilability()
	sinks := analysis.Sinks()
	if len(sinks) == 0 {
		return nil, nil
	}
	proven, err := nilnessDereferences(ctx)
	if err != nil {
		return nil, err
	}
	findings := make([]Finding, 0, len(sinks))
	for _, sink := range sinks {
		if _, reported := proven[sink.Instr.Pos()]; reported {
			continue
		}
		class, known := nilFlowClasses[sink.Kind]
		if !known {
			return nil, fmt.Errorf("nil-flow has no class for sink kind %s", sink.Kind)
		}
		position := sink.Instr.Pos()
		if !position.IsValid() {
			position, class = implicitLoadSite(sink)
		}
		if !position.IsValid() {
			return nil, fmt.Errorf(
				"nil-flow sink %s %s in %s has no position",
				sink.Kind,
				sink.Instr,
				ctx.Function().String(),
			)
		}
		range_, err := ctx.TokenRange(position)
		if err != nil {
			return nil, err
		}
		explanation := analysis.Explain(sink)
		related, err := nilFlowRelated(ctx, explanation)
		if err != nil {
			return nil, err
		}
		findings = append(
			findings,
			Finding{
				MessageKey: string(class),
				Message: nilFlowMessage(sink, explanation),
				Range: range_,
				Related: related,
				Help: "run `glippy explain nil-flow` for the rule contract and limitations",
			},
		)
	}
	return findings, nil
}

func nilFlowMessage(sink nilability.Sink, explanation nilability.Explanation) string {
	if len(explanation.Steps) == 0 {
		return fmt.Sprintf("value that may be nil is %s", sink.Kind)
	}
	return fmt.Sprintf("value that may be nil is %s: %s", sink.Kind, explanation.Steps[0].Text)
}

// nilFlowRelated turns the explanation's steps in this package into related
// locations, origin first.
func nilFlowRelated(ctx *SSAContext, explanation nilability.Explanation) ([]Related, error) {
	var related []Related
	for _, step := range explanation.Steps {
		if step.Pos == token.NoPos {
			continue
		}
		range_, err := ctx.TokenRange(step.Pos)
		if err != nil {
			return nil, err
		}
		related = append(related, Related{Range: range_, Message: step.Text})
	}
	return related, nil
}

// implicitLoadSite places a load the compiler inserted, which has no
// position: calling a value-receiver method through a pointer loads the
// receiver, and the call is the operation that panics.
func implicitLoadSite(sink nilability.Sink) (token.Pos, nilability.Class) {
	load, isLoad := sink.Instr.(*ssa.UnOp)
	if !isLoad || sink.Kind != nilability.SinkLoad || load.Referrers() == nil {
		return token.NoPos, ""
	}
	for _, referrer := range *load.Referrers() {
		call, isCall := referrer.(ssa.CallInstruction)
		if !isCall {
			continue
		}
		common := call.Common()
		if common.Signature().Recv() != nil &&
			len(common.Args) > 0 &&
			common.Args[0] == load {
			return call.Pos(), nilability.MethodCall
		}
	}
	return token.NoPos, ""
}

// nilnessDereferences returns the positions where the nilness rule reports
// a dereference of a value proven nil, which nil-flow leaves to it.
func nilnessDereferences(ctx *SSAContext) (map[token.Pos]struct{}, error) {
	diagnostics, err := nilnessDiagnostics(ctx)
	if err != nil {
		return nil, err
	}
	positions := make(map[token.Pos]struct{}, len(diagnostics))
	for _, diagnostic := range diagnostics {
		if diagnostic.Category == "nilderef" {
			positions[diagnostic.Pos] = struct{}{}
		}
	}
	return positions, nil
}
