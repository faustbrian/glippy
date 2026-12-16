package rules

import (
	"fmt"
	"go/token"
	"strings"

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
	discardedInTestsDefault := BooleanOption(false)
	mapReadsDefault := BooleanOption(false)
	return Metadata{
		ID: "nil-flow",
		Summary: "detects values that may be nil reaching an operation that panics on nil",
		Documentation: "Follows where a value may be nil: a nil literal, a map read, a failed type assertion, a result used after its error was discarded or not checked, a function whose summary says it may return nil, or a local or struct field that a call such as json.Unmarshal may leave nil, which a library model or project contract declares with may-leave-nil. It reports the operation that panics when the value is nil: a dereference, a field access, a method call through an interface or, through a pointer, a value-receiver method or a method promoted from an embedded field, a call of a function value, a write into a map, closing a channel, an argument to a parameter that the callee dereferences, or a collection whose elements may be nil passed to a parameter whose elements the callee dereferences without checking them. Elements of slices, arrays, maps and channels are followed: a nil stored into a collection makes reads of its elements may-nil within the function, a returned collection carries that to its callers, and a package-level collection joins what the package stores into it. Each finding explains the steps from where the nil comes from to where it panics. When the only nil comes from an error or ok result discarded with _ in the same function, the finding stands whatever invariant the code relies on and asks for that invariant: if the call, map read or assertion cannot fail, suppress the finding with the reason. Function summaries cross packages, and library models and project contracts declare what the summaries cannot infer. A dereference of a value proven nil is left to the nilness rule.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetNursery},
		MinimumGoVersion: "1.25",
		Requirement: RequireSSA,
		RequiresEffectFacts: true,
		RequiresNilabilityFacts: true,
		Categories: []Category{CategoryCorrectness, CategorySafety},
		Options: []OptionMetadata{
			{
				Name: "discarded-errors-in-tests",
				Summary: "report call results that may be nil only because their error or ok result was discarded, in files whose base name ends in _test.go",
				Kind: OptionBoolean,
				Default: &discardedInTestsDefault,
			},
			{
				Name: "map-reads",
				Summary: "report values that may be nil only because they are plain map reads without comma-ok, or callee results that return one",
				Kind: OptionBoolean,
				Default: &mapReadsDefault,
			},
		},
		KnownLimitations: []string{
			"In test files, a call result that may be nil only because the error or ok result guarding it was discarded is not reported by default: a nil there panics and fails the test, which is a test failure rather than a production bug. Such a result joined with another call's nil result is skipped too, and so is the result of a callee that only returns such a discarded result, as a test helper's m, _ := New(); return m does. A comma-ok map read or type assertion whose ok was discarded is still reported. discarded-errors-in-tests reports them all.",
			"A plain map read without comma-ok, a write into one such as m[a][b] = v, and a callee result whose only nil evidence is one, is not reported by default, because in measured code almost every such read was guaranteed by an invariant the engine does not track, such as keys taken from the same map or an entry created first. A callee that also returns nil beside an error, or returns a parameter, stays reported, and so does a result passed on through a further call or stored in a package variable. map-reads reports them all. A comma-ok read whose miss reaches the use, directly or through a callee, is always reported. A plain read of a key after a comma-ok read of it whose ok is used, unless that read itself repeats an earlier read of or write to the key, with nothing between that could write the map, reads what the comma-ok read found: it is silent under a passed ok and reported where the ok failed or is not checked. A plain read after a lazy initialization of its key, as `if _, ok := m[k]; !ok { m[k] = v }` or `if m[k] == nil { m[k] = v }`, with nothing between that could write the map but writes of that key or, outside generic functions, of maps of another type, reads what was stored or, on the path that stored nothing, what the check found; this follows nested maps whose entries are read again with nothing between that could change them.",
			"Values loaded from memory are tracked only for a struct field stored or read earlier in the same function with nothing between that could change it, and for a package variable of the package's own, whose state joins every value the package stores into it. Globals of other packages and function variables are not tracked. Collection elements are tracked without telling indexes apart, so a nil stored at one index makes every element read of that collection may-nil, except after clearing stores, removal and insertion idioms, and composite literal contents; a value stored into elements that is nil only through the storing function's parameters is not counted, and a map read gives no element demand on a parameter map. A local whose address is taken is tracked within its function until a call that its address escaped to, other than one a library model or contract says fills it or may leave it nil, as json.Unmarshal may for a JSON null, after which the local may be nil whatever it held, except where the call's error is known not to be nil; a local that only function literals reading it capture changes only where its function stores to it, so a goroutine or deferred call of such a literal does not end the tracking.",
			"A function literal that dereferences a parameter it captures, which nothing writes again, nothing compares with nil and no predicate or callee with conditions on it is given, demands the parameter non-nil where the literal is made, unless the enclosing function only calls the literal directly; a dereference inside a literal nested in that one is not followed.",
			"A function value or interface method whose implementation is not known statically is assumed to return a value that is not nil, unless it follows the error or comma-ok convention.",
			"Functions over 20,000 SSA instructions, and call-graph components that do not settle in 64 passes, are not analyzed, and the other functions of such a component keep summaries made without package variable states.",
			"A dereference the compiler inserts with no position of its own, other than a value-receiver or promoted method call or method value through a pointer and a range over a function, is not reported.",
			"A dereference that nilness reports as proven nil is left to nilness, so nil-flow alone does not report it.",
			"Generated files and packages with type errors are excluded.",
		},
		Examples: []Example{
			{
				Title: "Check the error before using the result",
				Incorrect: "target, _ := url.Parse(raw)\nreturn target.Host",
				Correct: "target, err := url.Parse(raw)\nif err != nil {\n\treturn \"\", err\n}\nreturn target.Host, nil",
			},
			{
				Title: "Return when a comma-ok map read misses",
				Incorrect: "client, ok := clients[name]\nif !ok {\n\tlog.Printf(\"unknown client %q\", name)\n}\nreturn client.Do(request)",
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
	nilability.SinkElements: nilability.Dereference,
	nilability.SinkDeclaredField: nilability.AnnotationContract,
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
	discardedInTests, found := ctx.BooleanOption("discarded-errors-in-tests")
	if !found {
		return nil, fmt.Errorf("nil-flow requires the discarded-errors-in-tests option")
	}
	mapReads, found := ctx.BooleanOption("map-reads")
	if !found {
		return nil, fmt.Errorf("nil-flow requires the map-reads option")
	}
	findings := make([]Finding, 0, len(sinks))
	for _, sink := range sinks {
		position, class, err := nilFlowSite(ctx, sink)
		if err != nil {
			return nil, err
		}
		if !position.IsValid() {
			continue
		}
		if !mapReads && sink.Value.OnlyMapRead() {
			continue
		}
		if !discardedInTests &&
			sink.Value.OnlyDiscardedGuard() &&
			strings.HasSuffix(ctx.FileSet().Position(position).Filename, "_test.go") {
			continue
		}
		range_, err := ctx.TokenRange(position)
		if err != nil {
			return nil, err
		}
		if _, reported := proven[range_.Start]; reported {
			continue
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

// nilFlowSite returns where a sink panics and its class. A sink the
// compiler inserted has no position of its own and is placed at the
// syntax that caused it: a value-receiver or promoted method called or
// bound through a pointer loads the receiver at the call or the method
// value, and ranging
// over a function calls it at the range expression. It returns no position
// for a sink that has none of these.
func nilFlowSite(ctx *SSAContext, sink nilability.Sink) (token.Pos, nilability.Class, error) {
	class, known := nilFlowClasses[sink.Kind]
	if !known {
		return token.NoPos, "", fmt.Errorf(
			"nil-flow has no class for sink kind %s",
			sink.Kind,
		)
	}
	if sink.Kind == nilability.SinkDemandedParam && sink.Callee != nil {
		class = demandedClass(ctx, sink)
	}
	// A pointer dereferenced to call its value-receiver or promoted method
	// through an interface panics at the method call.
	if call, isCall := sink.Instr.(ssa.CallInstruction);
		isCall && sink.Kind == nilability.SinkLoad && call.Common().IsInvoke() {
		class = nilability.MethodCall
	}
	if position := sink.Instr.Pos(); position.IsValid() {
		return position, class, nil
	}
	if load, isLoad := sink.Instr.(*ssa.UnOp); isLoad && load.Referrers() != nil {
		for _, referrer := range *load.Referrers() {
			switch referrer := referrer.(type) {
			case ssa.CallInstruction:
				common := referrer.Common()
				if common.Signature().Recv() != nil &&
					len(common.Args) > 0 &&
					common.Args[0] == load {
					return referrer.Pos(), nilability.MethodCall, nil
				}
			case *ssa.MakeClosure:
				if len(referrer.Bindings) > 0 && referrer.Bindings[0] == load {
					return referrer.Pos(), nilability.Dereference, nil
				}
			}
		}
	}
	if call, isCall := sink.Instr.(ssa.CallInstruction); isCall {
		for _, argument := range call.Common().Args {
			yield, isClosure := argument.(*ssa.MakeClosure)
			if isClosure &&
				yield.Fn.(*ssa.Function).Synthetic == "range-over-func yield" {
				return yield.Fn.Pos(), class, nil
			}
		}
	}
	return sink.Operand.Pos(), class, nil
}

// demandedClass returns the class of the operation a callee reaches with a
// demanded argument, preferring the most specific one it performs itself.
func demandedClass(ctx *SSAContext, sink nilability.Sink) nilability.Class {
	summary, found := ctx.NilabilitySummary(sink.Callee)
	if !found {
		return nilability.Dereference
	}
	demands := summary.Param(sink.Param).Demands
	if sink.Field.Len > 0 {
		demands = 0
		for _, demand := range summary.FieldDemands {
			if demand.Param == sink.Param && demand.Path == sink.Field {
				demands = demand.Demands
			}
		}
	}
	for _, kind := range
		[]nilability.SinkKind{
			nilability.SinkDeclaredField,
			nilability.SinkFieldAddr,
			nilability.SinkInvoke,
			nilability.SinkMapUpdate,
		} {
		if demands.Has(kind) {
			return nilFlowClasses[kind]
		}
	}
	return nilability.Dereference
}

func nilFlowMessage(sink nilability.Sink, explanation nilability.Explanation) string {
	subject := "value that may be nil"
	if sink.Kind == nilability.SinkElements {
		subject = "collection whose elements may be nil"
	}
	message := fmt.Sprintf("%s is %s", subject, sink.Kind)
	if sink.Field.Len > 0 {
		message = "value whose field may be nil is passed to a parameter whose field must not be nil"
	}
	if len(explanation.Steps) != 0 {
		message += ": " + explanation.Steps[0].Text
	}
	if sink.Value.DiscardedGuard() {
		// The finding stands whatever invariant the code relies on: a
		// discarded error is a hazard until the invariant is written down.
		message += "; discarded error or ok: if this cannot fail, suppress with the invariant"
	}
	return message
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

// nilnessDereferences returns the start offsets where the nilness rule
// reports a dereference of a value proven nil, which nil-flow leaves to it.
func nilnessDereferences(ctx *SSAContext) (map[int]struct{}, error) {
	findings, err := nilnessRule{}.RunSSA(ctx)
	if err != nil {
		return nil, err
	}
	starts := make(map[int]struct{}, len(findings))
	for _, finding := range findings {
		if finding.MessageKey == "nilderef" {
			starts[finding.Range.Start] = struct{}{}
		}
	}
	return starts, nil
}
