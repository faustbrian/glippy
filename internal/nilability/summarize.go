package nilability

import (
	"go/token"
	"go/types"
	"slices"

	"golang.org/x/tools/go/ssa"
)

// summarize computes a function's summary from its analysis, as the design
// note's Function Summaries section gives it: each result joins what every
// normal return contributes, and each parameter has the demands the
// analysis found.
func summarize(result *analyzed) Summary {
	function := result.flow.function
	signature := function.Signature
	summary := Summary{
		Results: make([]Result, signature.Results().Len()),
		Params: make([]Param, signature.Params().Len()),
	}
	summary.MayLeaveNil = result.flow.forwardedMayLeaveNil()
	summary.MayLeaveNilOnError = slices.Clone(summary.MayLeaveNil)
	written := result.flow.writtenParamPaths()
	aliases := make(map[aliasKey][]ResultAlias)
	returns := 0
	besides := newBesideInference(function, result.flow.resolver)
	var valueShapes []valueShape
	for _, block := range result.flow.order {
		instructions := result.flow.instructions(block)
		if len(instructions) == 0 {
			continue
		}
		ret, isReturn := instructions[len(instructions) - 1].(*ssa.Return)
		if !isReturn {
			continue
		}
		current := result.flow.entry[block.Index].clone()
		for _, instruction := range instructions[:len(instructions) - 1] {
			result.flow.step(instruction, current)
		}
		// A return no execution reaches contributes nothing.
		if current.dead {
			continue
		}
		summary.FieldEffects = joinFieldEffects(
			summary.FieldEffects,
			result.flow.returnEffects(ret, written, current),
		)
		returns++
		for index := range summary.Results {
			for _, alias := range result.flow.returnAliases(ret, index) {
				key := aliasKey{result: index, path: alias.ResultPath}
				aliases[key] = append(aliases[key], alias)
			}
		}
		for index := range summary.Results {
			contribution := result.flow.returnContribution(ret, index, current)
			besides.observe(ret, index, contribution)
			summary.Results[index] = JoinResult(summary.Results[index], contribution)
			shape := result.flow.returnShape(ret, index, current)
			// A struct value's field set only on some successful returns,
			// as a tagged union's variant field is, follows a part of the
			// value a shape cannot say: only fields every successful
			// return leaves nil are kept.
			if _, isValue := valueStruct(ret.Results[index].Type());
				isValue && !result.flow.failingReturn(ret, current) {
				if valueShapes == nil {
					valueShapes = make([]valueShape, len(summary.Results))
				}
				valueShapes[index].add(shape)
				continue
			}
			if len(shape) > 0 {
				if summary.Shapes == nil {
					summary.Shapes = make([]Shape, len(summary.Results))
				}
				summary.Shapes[index] = joinShapes(
					summary.Shapes[index],
					shape,
					JoinResult,
				)
			}
		}
	}
	for index, value := range valueShapes {
		shape := value.shape()
		if len(shape) == 0 {
			continue
		}
		if summary.Shapes == nil {
			summary.Shapes = make([]Shape, len(summary.Results))
		}
		summary.Shapes[index] = joinShapes(summary.Shapes[index], shape, JoinResult)
	}
	// A deferred call may recover a panic and return normally from any
	// path, so a function that defers infers no conditions.
	if !hasDefer(function) {
		summary.TrueOnlyIf, summary.FalseOnlyIf = result.flow.boolConditions()
		summary.ReturnsOnlyIf = result.flow.returnConditions()
		summary.NilErrorOnlyIf = result.flow.nilErrorConditions()
	}
	summary.analyzed = true
	summary.FieldDemands = fieldDemandsOf(result.fieldDemands)
	summary.Besides = besides.besides()
	summary.ResultAliases = summarizeAliases(aliases, returns)
	summary.CompleteEffects = result.flow.completeEffects(
		written,
		summary.FieldEffects,
		summary.ResultAliases,
	)
	for param, demands := range result.demands {
		reason := PassesToDemandedParameter
		if result.direct[param] {
			reason = DereferencesParameter
		}
		entry := Param{Demands: demands, Reason: reason}
		switch {
		case param == -1:
			summary.Receiver = entry
		case param >= 0 && param < len(summary.Params):
			summary.Params[param] = entry
		}
	}
	return summary
}

// valueShape is the shape of a struct-valued result over its successful
// returns: the entries nil on every one of them, and the entries some of
// them leave nil only where a guard they return fails.
type valueShape struct {
	nilOnAll Shape
	guarded Shape
	returns int
}

// add takes in one more successful return's shape.
func (v *valueShape) add(shape Shape) {
	v.returns++
	var nilable Shape
	for _, entry := range shape {
		if entry.Result.State == ResultNilWithError {
			v.guarded = joinShapes(v.guarded, Shape{entry}, JoinResult)
			continue
		}
		nilable = append(nilable, entry)
	}
	if v.returns == 1 {
		v.nilOnAll = nilable
		return
	}
	kept := v.nilOnAll[:0]
	for _, entry := range v.nilOnAll {
		if other, found := nilable.entry(entry.Path); found {
			entry.Result = JoinResult(entry.Result, other)
			kept = append(kept, entry)
		}
	}
	v.nilOnAll = kept
}

// shape returns the result's shape over its successful returns.
func (v valueShape) shape() Shape {
	return joinShapes(v.guarded, v.nilOnAll, JoinResult)
}

// returnContribution returns what one Return contributes to result index.
func (f *flow) returnContribution(ret *ssa.Return, index int, current *facts) Result {
	value := ret.Results[index]
	if _, typeParam := value.Type().(*types.TypeParam); typeParam {
		return Result{State: ResultUnknown}
	}
	if !nilCapable(value.Type()) {
		return Result{State: ResultNonNil}
	}
	return f.stateContribution(
		ret,
		index,
		FieldPath{},
		f.lookupAt(value, ret, current),
		current,
	)
}

// stateContribution returns what a nil-capable state at a Return
// contributes to result index, or to path of its shape, empty for the
// result itself.
func (f *flow) stateContribution(
	ret *ssa.Return,
	index int,
	path FieldPath,
	state Value,
	current *facts,
) Result {
	// A callee's result returned directly, as the callee has not
	// returned it yet, gives nothing yet: a member of this function's
	// recursive component in an early round has not. A check before the
	// return would otherwise refine it to nil or non-nil whatever the
	// callee returns, and the summary join would keep that once the
	// callee's own guard arrives (DEVELOP-7446). Where the callee never
	// returns, neither does this return.
	if f.calleeNotReturned(ret.Results[index]) {
		return Result{}
	}
	switch state.State {
	case Bottom:
		return Result{}
	case NonNil:
		return Result{State: ResultNonNil}
	case Unknown:
		return Result{State: ResultUnknown}
	}
	if params, overflow, only := onlyParameterOrigins(state); only {
		if overflow {
			return Result{
				State: ResultUnknown,
				reasons: reasonSet(0).with(ReturnsParameter),
			}
		}
		// A parameter returned beside an error known non-nil here, not
		// merely assumed so, is not the caller's to use, as for a nil
		// beside it. Bottom counts too: an error of a callee still rising
		// from Bottom is at least NonNil, and if it rises past that, the
		// summary join brings the parameter back.
		for _, guard := range guardResults(ret.Parent().Signature, index) {
			bit, fits := guardBit(guard)
			if fits &&
				nilCapable(ret.Results[guard].Type()) &&
				f.lookup(ret.Results[guard], current).State <= NonNil {
				return Result{
					State: ResultNilWithError,
					Guards: bit,
					reasons: reasonSet(0).with(ReturnsGuardedByError),
				}
			}
		}
		floor := NonNil
		if state.Assumed {
			floor = Unknown
		}
		return Result{
			State: ResultFromParams,
			Params: params,
			Floor: floor,
			reasons: reasonSet(0).with(ReturnsParameter),
		}
	}
	// The value whose guards extendedGuards maps: a passthrough's
	// definition where it is inverted on its returned bool.
	guarded := state
	for _, guard := range guardResults(ret.Parent().Signature, index) {
		bit, fits := guardBit(guard)
		if !fits {
			continue
		}
		// A callee's result, or one of its shape entries, returned beside
		// the callee's own ok keeps what the callee returns: its
		// definition decides, not its state here, since a check before
		// the return refines the value without changing what the callee
		// returns (DEVELOP-7440, DEVELOP-7444).
		// Only a bool guard: a nil beside an error the function cannot
		// see keeps the convention that the error is non-nil, as a callee
		// returning nil, errors.Join(cause, ...) for a non-nil cause has.
		definition, written, passthrough := Value{}, false, false
		if isBoolean(ret.Results[guard].Type()) &&
			sameCallResults(ret.Results[index], ret.Results[guard]) {
			definition, written, passthrough = f.passthroughDefinition(ret, index, path)
		}
		// A guard the return's facts passed, as an error checked before
		// it, no longer makes the value nil here.
		if passthrough {
			definition = withoutPassedGuards(definition, current)
		}
		// One that may be nil even where ok is true stays MayNil, as
		// `return inner()` of a function that returns nil, nil, true does.
		if passthrough &&
			definition.State == MayNil &&
			!f.guardKnownFailing(ret.Results[guard], current) {
			continue
		}
		// One nil only where ok is true keeps that polarity: the guard's
		// failing alone would make the inverted guard plain, so
		// extendedGuards maps the definition's guards instead
		// (DEVELOP-7318, DEVELOP-7416). Not where its elements may have
		// been written since the call: a nil written there is nil
		// whatever ok is.
		if passthrough && !written && f.invertedOn(definition, ret.Results[guard]) {
			guarded = definition
			continue
		}
		// Where its elements were written since the call, a may-nil
		// state at the return holds a written value the callee's guard
		// does not cover: that nil is nil whatever ok is, so the plain
		// guard would hide it where ok is true (DEVELOP-7447). Not where
		// ok is known false: the failed guard alone makes the state
		// may-nil there, which the plain guard covers.
		if written &&
			state.State == MayNil &&
			!f.guardKnownFailing(ret.Results[guard], current) {
			continue
		}
		// A value nil only where the returned bool is true keeps that
		// polarity too, also where the bool is known false, as a merge
		// whose edge that knew it true is dead leaves it: the value is
		// nil only where the bool is true, so the inverted guard stays
		// sound.
		if !f.invertedOn(state, ret.Results[guard]) &&
			f.guardFails(ret.Results[guard], current) ||
			(state.State == NilWithError &&
				len(state.Guards) == 1 &&
				!state.Guards[0].inverted &&
				f.canonical(stripConversions(ret.Results[guard])) ==
					state.Guards[0].value) {
			// The value's parameters stay on the result, so a return that
			// was FromParams while a callee was still rising only grows.
			return Result{
				State: ResultNilWithError,
				Guards: bit,
				Params: state.params,
				reasons: reasonSet(0).with(ReturnsGuardedByError),
			}
		}
	}
	if state.kinds == 1 << LiteralNil {
		if result, found := f.nilForNilParameter(current); found {
			return result
		}
	}
	// Only where the rules above give nothing: a bool result whose value
	// marks the nil, or guards that each map to a returned result. These
	// only turn what would be MayNil into NilWithError.
	if guards, inverted, found := f.extendedGuards(ret, index, guarded, current); found {
		// The value's own reasons stay, so a result that a conflicting
		// return makes MayNil again explains itself as it did before.
		return Result{
			State: ResultNilWithError,
			Guards: guards,
			Inverted: inverted,
			Params: state.params,
			reasons: originReasons(state.kinds) | reasonExtendedGuard,
		}
	}
	if state.onlyDiscarded(
		1 << CalleeResult |
			1 << ResultField |
			1 << ArgumentField |
			1 << ResultElement |
			1 << OutParameter,
	) {
		return Result{
			State: ResultMayNil,
			reasons: reasonSet(0).with(ReturnsDiscardedResult),
		}
	}
	return Result{State: ResultMayNil, reasons: originReasons(state.kinds)}
}

// nilForNilParameter returns what a return of the nil literal contributes
// where a parameter is known to be nil, as in `if err == nil { return nil }`:
// the result is nil only when that parameter is, so it is FromParams of it.
// The parameter with the lowest index is used; any one is exact. Only a
// direct comparison with nil counts: a fact from a library model's
// assumption, such as a discarded testify assertion, may not hold.
func (f *flow) nilForNilParameter(current *facts) (Result, bool) {
	best, found := 0, false
	for param, index := range f.params {
		fact, checked := current.checkedNil[param]
		// An assumption, as a discarded testify assertion gives, may not
		// hold, even where a comparison on another path set the same fact.
		if fact.assumed {
			continue
		}
		if !checked || !comparedWithNilAt(param, fact.pos) {
			continue
		}
		if !found || index < best {
			best, found = index, true
		}
	}
	if !found {
		return Result{}, false
	}
	bit, fits := paramBit(best)
	if !fits {
		return Result{}, false
	}
	return Result{
		State: ResultFromParams,
		Params: bit,
		Floor: NonNil,
		reasons: reasonSet(0).with(ReturnsParameter),
	}, true
}

// guardResults lists the results that can guard result index: every other
// result of the built-in error type, and a final bool result.
func guardResults(signature *types.Signature, index int) []int {
	results := signature.Results()
	guards := make([]int, 0, 1)
	for candidate := range results.Len() {
		if candidate == index {
			continue
		}
		type_ := results.At(candidate).Type()
		if types.Identical(type_, types.Universe.Lookup("error").Type()) ||
			(candidate == results.Len() - 1 &&
				types.Identical(type_.Underlying(), types.Typ[types.Bool])) {
			guards = append(guards, candidate)
		}
	}
	return guards
}

// guardFails reports whether a returned guard is known to fail at the
// return: an error that is non-nil or Unknown, which is assumed non-nil,
// or a bool that is false or not known to be true.
func (f *flow) guardFails(guard ssa.Value, current *facts) bool {
	if nilCapable(guard.Type()) {
		// Bottom counts too: a callee still rising from Bottom will be at
		// least NonNil, so treating it as failing keeps the contribution
		// monotone while a component is solved.
		return f.lookup(guard, current).State <= Unknown
	}
	if constant, isConst := guard.(*ssa.Const); isConst {
		return constant.Value != nil && constant.Value.String() == "false"
	}
	truth, known := current.boolValue(guard)
	return !known || !truth
}

// extendedGuards finds the guards of a nilable return that the rules for
// errors and a final ok do not cover. A bool result whose value at the
// return is known marks the nil: one that is true is a guard that fails
// when true, as the wait of `return nil, nil, true`, and one that is false,
// other than the final one, a guard that fails when false. The final bool
// is preferred, then the lowest index. Failing that, a NilWithError value
// whose guards are each a returned result, in their polarity, keeps them.
func (f *flow) extendedGuards(
	ret *ssa.Return,
	index int,
	state Value,
	current *facts,
) (guards, inverted uint64, found bool) {
	results := ret.Parent().Signature.Results()
	candidates := make([]int, 0, results.Len())
	if last := results.Len() - 1; last != index && isBoolean(results.At(last).Type()) {
		candidates = append(candidates, last)
	}
	for candidate := range results.Len() - 1 {
		if candidate != index && isBoolean(results.At(candidate).Type()) {
			candidates = append(candidates, candidate)
		}
	}
	for _, candidate := range candidates {
		bit, fits := guardBit(candidate)
		truth, known := current.boolValue(ret.Results[candidate])
		if !fits || !known || !truth && candidate == results.Len() - 1 {
			continue
		}
		if truth {
			return bit, bit, true
		}
		return bit, 0, true
	}
	if state.State != NilWithError {
		return 0, 0, false
	}
	for _, guard := range state.Guards {
		mapped := false
		for candidate := range results.Len() {
			bit, fits := guardBit(candidate)
			if candidate == index ||
				!fits ||
				f.canonical(stripConversions(ret.Results[candidate])) !=
					guard.value {
				continue
			}
			if guard.inverted && !isBoolean(results.At(candidate).Type()) {
				continue
			}
			guards |= bit
			if guard.inverted {
				inverted |= bit
			}
			mapped = true
			break
		}
		if !mapped {
			return 0, 0, false
		}
	}
	return guards, inverted, true
}

// sameCallResults reports whether two values are results of one call.
func sameCallResults(value, guard ssa.Value) bool {
	valueExtract, isValue := stripConversions(value).(*ssa.Extract)
	guardExtract, isGuard := stripConversions(guard).(*ssa.Extract)
	if !isValue || !isGuard || valueExtract.Tuple != guardExtract.Tuple {
		return false
	}
	_, isCall := valueExtract.Tuple.(*ssa.Call)
	return isCall
}

// guardKnownFailing reports whether a bool guard result is known false
// at the return. guardFails also counts a bool it knows nothing about,
// which a callee's own summary decides for a passthrough instead.
func (f *flow) guardKnownFailing(guard ssa.Value, current *facts) bool {
	truth, known := current.boolValue(guard)
	return known && !truth
}

// passthroughDefinition returns the state by its definition of a
// callee's result that ret returns directly as result index, or of its
// shape entry at path: the callee's summary instantiated with the facts
// at the call, without the arguments that are only this function's
// parameters. A result nil only where such a parameter is keeps its guard
// and that parameter instead, as a recursive passthrough of a guarded
// result does. It reports whether the elements, for the element path, may
// have been written since the call, also where the definition does not
// decide, as for a callee without an element entry, and whether the
// definition decides, false as for a field written after the call.
func (f *flow) passthroughDefinition(
	ret *ssa.Return,
	index int,
	path FieldPath,
) (definition Value, elementsWritten, decides bool) {
	root := stripConversions(ret.Results[index])
	call, result, isCall := callRoot(root)
	if !isCall {
		return Value{}, false, false
	}
	elementsWritten = path == elementPath && f.resultElementsWritten(call, root, ret)
	callee, known := f.resolver.Resolve(&call.Call)
	if !known {
		return Value{}, elementsWritten, false
	}
	var entry Result
	switch {
	case path.Len == 0 && result < len(callee.Summary.Results):
		entry = callee.Summary.Results[result]
	case path.Len > 0 && result < len(callee.Summary.Shapes):
		found := false
		entry, found = callee.Summary.Shapes[result].entry(path)
		// A field written after the call holds what was written.
		if !found || path != elementPath && f.resultPathWritten(call, root, path, ret) {
			return Value{}, elementsWritten, false
		}
	default:
		return Value{}, elementsWritten, false
	}
	// The facts just before the call, not at the return: a check after
	// the call refines its result without changing what the callee returns.
	// No entry facts means no execution reaches the call, as for any
	// block the facts walk skips, so nothing passes through to return.
	// The call defines a value the return uses, so its block dominates
	// the return's, which the summary reaches only when it is reachable.
	entryFacts := f.entry[call.Block().Index]
	if entryFacts == nil {
		return Value{}, elementsWritten, false
	}
	atCall := entryFacts.clone()
	for _, instruction := range f.instructions(call.Block()) {
		if instruction == call {
			break
		}
		f.step(instruction, atCall)
	}
	for _, param := range paramIndexes(entry.Params) {
		argument := f.argumentState(call, param, atCall)
		if _, _, only := onlyParameterOrigins(argument); !only {
			continue
		}
		// Nil only where every argument is, so only where this one is.
		if entry.AllParams {
			return Value{}, elementsWritten, false
		}
		bit, _ := paramBit(param)
		entry.Params &^= bit
	}
	return f.instantiate(call, entry, Origin{Kind: CalleeResult}, atCall), elementsWritten, true
}

// calleeNotReturned reports whether value is a callee's result, through
// conversions, that no normal return of the callee has reached: still
// Bottom while its component solves, or marked unreached once it settled.
func (f *flow) calleeNotReturned(value ssa.Value) bool {
	call, result, isCall := callRoot(stripConversions(value))
	if !isCall {
		return false
	}
	callee, known := f.resolver.Resolve(&call.Call)
	if !known || result >= len(callee.Summary.Results) {
		return false
	}
	bit, fits := guardBit(result)
	return callee.Summary.Results[result].State == ResultBottom ||
		fits && callee.Summary.unreached & bit != 0
}

// resultElementsWritten reports whether something between a call and at
// may write an element of the call's collection result root: a store
// into the same collection, a store that may reach any collection, as
// writesElement counts one, or any other write, such as a call.
func (f *flow) resultElementsWritten(call *ssa.Call, root ssa.Value, at ssa.Instruction) bool {
	key := f.deepRoot(root)
	return f.writesBetweenBy(
		call,
		at,
		func(instruction ssa.Instruction) bool {
			switch write := instruction.(type) {
			case *ssa.Store:
				if target, isIndex := write.Addr.(*ssa.IndexAddr); isIndex {
					if _, isArray := write.Val.Type().Underlying().(*types.Array);
						isArray {
						return true
					}
					return f.deepRoot(target.X) == key
				}
				switch write.Val.Type().Underlying().(type) {
				case *types.Array, *types.Struct:
					return true
				}
				switch write.Addr.(type) {
				case *ssa.FieldAddr, *ssa.Alloc:
					return false
				}
				return true
			case *ssa.MapUpdate:
				return f.deepRoot(write.Map) == key
			}
			return mayWrite(instruction)
		},
	)
}

// withoutPassedGuards returns a nil-with-error value without the guards
// that current knows passed, Unknown when none is left.
func withoutPassedGuards(value Value, current *facts) Value {
	if value.State != NilWithError {
		return value
	}
	value.Guards = slices.DeleteFunc(
		slices.Clone(value.Guards),
		func(guard guardLiteral) bool {
			passed, _, _ := current.literal(guard)
			return passed
		},
	)
	if len(value.Guards) == 0 {
		// Unknown, as applyGuards gives a value whose guards all passed.
		return Value{State: Unknown, deepParams: value.deepParams}
	}
	return value
}

// invertedOn reports whether a nil-with-error state is nil where the
// returned bool guard is true: its guards hold that bool inverted.
func (f *flow) invertedOn(state Value, guard ssa.Value) bool {
	if state.State != NilWithError || !isBoolean(guard.Type()) {
		return false
	}
	value := f.canonical(stripConversions(guard))
	return slices.ContainsFunc(
		state.Guards,
		func(literal guardLiteral) bool {
			return literal.inverted && literal.value == value
		},
	)
}

// stripConversions returns the value a chain of conversions starts from.
func stripConversions(value ssa.Value) ssa.Value {
	for {
		switch converted := value.(type) {
		case *ssa.ChangeType:
			value = converted.X
		case *ssa.ChangeInterface:
			value = converted.X
		case *ssa.MakeInterface:
			value = converted.X
		default:
			return value
		}
	}
}

// originReasons maps the kinds of a nilable value's origins, including
// those past the origin cap, to result reason codes.
func originReasons(kinds uint32) reasonSet {
	reasons := reasonSet(0)
	for kind, reason := range
		map[OriginKind]Reason{
			LiteralNil: ReturnsNilLiteral,
			MapRead: ReturnsMapRead,
			MapMiss: ReturnsMapMiss,
			ClosedChannel: ReturnsClosedChannel,
			FailedAssertion: ReturnsFailedAssertion,
			CheckedNil: ReturnsCheckedNil,
			CalleeCondition: ReturnsCheckedNil,
			CalleeResult: ReturnsCalleeResult,
			ErrorDiscarded: ReturnsCalleeResult,
			Global: ReturnsPackageVariable,
			Field: ReturnsZeroField,
			ResultField: ReturnsCalleeResult,
			ArgumentField: ReturnsCalleeResult,
			ResultElement: ReturnsCalleeResult,
			Unassigned: ReturnsNilLiteral,
			OutParameter: ReturnsCalleeResult,
			LeftNil: ReturnsCalleeResult,
			DeclaredField: DeclaredByModel,
		} {
		if kinds & (1 << kind) != 0 {
			reasons = reasons.with(reason)
		}
	}
	return reasons
}

// bottomSummary is a summary that every result and demand starts from.
func bottomSummary(function *ssa.Function) Summary {
	return Summary{
		Results: make([]Result, function.Signature.Results().Len()),
		Params: make([]Param, function.Signature.Params().Len()),
	}
}

// unknownSummary is the summary of a function nothing is known about.
func unknownSummary(signature *types.Signature) Summary {
	summary := Summary{
		Results: make([]Result, signature.Results().Len()),
		Params: make([]Param, signature.Params().Len()),
	}
	for index := range summary.Results {
		summary.Results[index] = Result{State: ResultUnknown}
	}
	return summary
}

// convention gives a function with no summary NilAway's convention: when
// its last result is an error or a bool, every other nil-capable result is
// nil only when that result fails. It reports false otherwise, so the
// caller treats the function as unknown.
func convention(function *types.Func) (Summary, bool) {
	signature, _ := function.Type().(*types.Signature)
	if signature == nil {
		return Summary{}, false
	}
	results := signature.Results()
	last := results.Len() - 1
	if last < 1 {
		return Summary{}, false
	}
	lastType := results.At(last).Type()
	if !types.Identical(lastType, types.Universe.Lookup("error").Type()) &&
		!types.Identical(lastType.Underlying(), types.Typ[types.Bool]) {
		return Summary{}, false
	}
	summary := unknownSummary(signature)
	for index := range last {
		if nilCapable(results.At(index).Type()) {
			summary.Results[index] = Result{
				State: ResultNilWithError,
				Guards: 1 << last,
				Reason: FollowsConvention,
			}
		}
	}
	return summary, true
}

// besideInference finds results not nil beside a sentinel error from a
// function's returns (DEVELOP-7123): every return of the sentinel, as a
// direct load of the package variable, returns a result that is not nil,
// and every return of a result that may be nil returns nil or another
// such sentinel as its error. Each such sentinel must be a variable of
// the function's own package that its initializer sets, once, to a fresh
// errors.New value, so `errors.Is` and `==` tell them apart: neither
// wraps nor aliases another. A variable some other code reassigns is not
// followed.
type besideInference struct {
	errors []int
	// distinct holds the package's variables set only to errors.New.
	distinct map[*ssa.Global]bool
	// returned holds, by result and error index, the sentinels returned
	// beside a non-nil result; spoiled those returned beside one that may
	// be nil; unknown the pairs where a result that may be nil is returned
	// beside an error that may be anything.
	returned map[[2]int]map[string]bool
	spoiled map[[2]int]map[string]bool
	unknown map[[2]int]bool
}

func newBesideInference(function *ssa.Function, resolver Resolver) *besideInference {
	inference := &besideInference{
		returned: make(map[[2]int]map[string]bool),
		spoiled: make(map[[2]int]map[string]bool),
		unknown: make(map[[2]int]bool),
	}
	results := function.Signature.Results()
	errorType := types.Universe.Lookup("error").Type()
	for index := range results.Len() {
		if types.Identical(results.At(index).Type(), errorType) {
			inference.errors = append(inference.errors, index)
		}
	}
	if pkg, isPackage := resolver.(*Package); isPackage && len(inference.errors) > 0 {
		inference.distinct = pkg.distinctSentinels()
	}
	return inference
}

// distinctSentinels returns the package's variables its initializer sets
// exactly once, to the result of errors.New, that none of its code stores
// to otherwise or takes the address of.
func distinctSentinels(pkg *ssa.Package, functions []*ssa.Function) map[*ssa.Global]bool {
	fresh := make(map[*ssa.Global]bool)
	spoiled := make(map[*ssa.Global]bool)
	var operands []*ssa.Value
	for _, function := range functions {
		for _, block := range function.Blocks {
			for _, instruction := range block.Instrs {
				if _, isDebug := instruction.(*ssa.DebugRef); isDebug {
					continue
				}
				if store, isStore := instruction.(*ssa.Store); isStore {
					// Storing a variable's address lets other code write it.
					if stored, isGlobal := store.Val.(*ssa.Global);
						isGlobal && stored.Pkg == pkg {
						spoiled[stored] = true
					}
					global, isGlobal := store.Addr.(*ssa.Global)
					if isGlobal && global.Pkg == pkg {
						if fresh[global] ||
							!initializedByErrorsNew(function, store) {
							spoiled[global] = true
						}
						fresh[global] = true
					}
					continue
				}
				if load, isLoad := instruction.(*ssa.UnOp);
					isLoad && load.Op == token.MUL {
					continue
				}
				operands = instruction.Operands(operands[:0])
				for _, operand := range operands {
					if global, isGlobal := (*operand).(*ssa.Global);
						isGlobal && global.Pkg == pkg {
						spoiled[global] = true
					}
				}
			}
		}
	}
	distinct := make(map[*ssa.Global]bool)
	for global := range fresh {
		if !spoiled[global] {
			distinct[global] = true
		}
	}
	return distinct
}

// initializedByErrorsNew reports whether a store is the package
// initializer's, of a value errors.New returns.
func initializedByErrorsNew(function *ssa.Function, store *ssa.Store) bool {
	call, isCall := store.Val.(*ssa.Call)
	if function.Synthetic != "package initializer" || !isCall {
		return false
	}
	callee := call.Call.StaticCallee()
	return callee != nil &&
		callee.Pkg != nil &&
		callee.Pkg.Pkg.Path() == "errors" &&
		callee.Name() == "New"
}

// observe records one return's contribution to result index.
func (b *besideInference) observe(ret *ssa.Return, index int, contribution Result) {
	// A result still at Bottom, as from a call into the function's own
	// recursive component, says nothing yet; the solver intersects the
	// relations of every pass, so a later pass that sees it rules them out.
	if contribution.State == ResultBottom {
		return
	}
	for _, errorIndex := range b.errors {
		if errorIndex == index || !nilCapable(ret.Results[index].Type()) {
			continue
		}
		key := [2]int{index, errorIndex}
		sentinel := ""
		if load, isLoad := stripConversions(ret.Results[errorIndex]).(*ssa.UnOp);
			isLoad && load.Op == token.MUL {
			if global, isGlobal := load.X.(*ssa.Global);
				isGlobal && b.distinct[global] {
				sentinel = sentinelOf(ret.Results[errorIndex])
			}
		}
		mayNil := contribution.State != ResultNonNil
		switch {
		case sentinel != "" && !mayNil:
			if b.returned[key] == nil {
				b.returned[key] = make(map[string]bool)
			}
			b.returned[key][sentinel] = true
		case sentinel != "":
			if b.spoiled[key] == nil {
				b.spoiled[key] = make(map[string]bool)
			}
			b.spoiled[key][sentinel] = true
		case mayNil && !isNilConst(stripConversions(ret.Results[errorIndex])):
			b.unknown[key] = true
		}
	}
}

// besides returns the relations the returns support, sorted.
func (b *besideInference) besides() []Beside {
	var found []Beside
	for key, sentinels := range b.returned {
		if b.unknown[key] {
			continue
		}
		for sentinel := range sentinels {
			if !b.spoiled[key][sentinel] {
				found = append(
					found,
					Beside{Result: key[0], Error: key[1], Sentinel: sentinel},
				)
			}
		}
	}
	slices.SortFunc(found, compareBesides)
	// Dropping a relation only drops a suppression, so a list past what a
	// fact holds is cut rather than failing the package.
	return found[:min(len(found), maxFactBesides)]
}

// sentinelOf returns the package variable a returned error loads directly,
// as package/path.Name, or the empty string.
func sentinelOf(value ssa.Value) string {
	load, isLoad := stripConversions(value).(*ssa.UnOp)
	if !isLoad || load.Op != token.MUL {
		return ""
	}
	global, isGlobal := load.X.(*ssa.Global)
	if !isGlobal || global.Pkg == nil {
		return ""
	}
	return global.Pkg.Pkg.Path() + "." + global.Name()
}

// intersectBesides keeps the relations both lists hold.
func intersectBesides(left, right []Beside) []Beside {
	var shared []Beside
	for _, beside := range left {
		if slices.Contains(right, beside) {
			shared = append(shared, beside)
		}
	}
	return shared
}

// joinSummaries joins two summaries of one function entry by entry.
func joinSummaries(left, right Summary) Summary {
	joined := Summary{
		Results: make([]Result, len(left.Results)),
		Receiver: joinParams(left.Receiver, right.Receiver),
		Params: make([]Param, len(left.Params)),
	}
	for index := range joined.Results {
		joined.Results[index] = JoinResult(left.Results[index], right.Results[index])
	}
	for index := range joined.Params {
		joined.Params[index] = joinParams(left.Params[index], right.Params[index])
	}
	joined.Shapes = joinAllShapes(left.Shapes, right.Shapes, JoinResult)
	joined.FieldDemands = joinFieldDemands(left.FieldDemands, right.FieldDemands)
	joined.FieldEffects = joinFieldEffects(left.FieldEffects, right.FieldEffects)
	// A parameter some analysis may leave nil stays so.
	joined.MayLeaveNil = mergeIndices(left.MayLeaveNil, right.MayLeaveNil)
	joined.MayLeaveNilOnError = mergeIndices(left.MayLeaveNilOnError, right.MayLeaveNilOnError)
	// Inferred conditions shrink as solving goes on: the first analysis
	// gives them, and each later one keeps only those it confirms, so a
	// recursive component still settles.
	// Complete effects are a must-property too.
	if left.analyzed {
		joined.CompleteEffects = left.CompleteEffects & right.CompleteEffects
	} else {
		joined.CompleteEffects = right.CompleteEffects
	}
	// Effects cut at their bound may leave out a written path.
	if len(joined.FieldEffects) >= maxFieldEffects {
		joined.CompleteEffects = 0
	}
	// An alias holds only where every analysis agrees, as an inferred
	// condition does.
	if left.analyzed {
		joined.ResultAliases = intersectResultAliases(
			left.ResultAliases,
			right.ResultAliases,
		)
	} else {
		joined.ResultAliases = right.ResultAliases
	}
	// A sentinel relation, like a condition, holds only where every
	// analysis agrees.
	if left.analyzed {
		joined.Besides = intersectBesides(left.Besides, right.Besides)
	} else {
		joined.Besides = right.Besides
	}
	joined.analyzed = left.analyzed || right.analyzed
	if left.analyzed {
		joined.TrueOnlyIf = intersectConditions(left.TrueOnlyIf, right.TrueOnlyIf)
		joined.FalseOnlyIf = intersectConditions(left.FalseOnlyIf, right.FalseOnlyIf)
		joined.ReturnsOnlyIf = intersectConditions(left.ReturnsOnlyIf, right.ReturnsOnlyIf)
		joined.NilErrorOnlyIf = intersectConditions(
			left.NilErrorOnlyIf,
			right.NilErrorOnlyIf,
		)
	} else {
		joined.TrueOnlyIf, joined.FalseOnlyIf = right.TrueOnlyIf, right.FalseOnlyIf
		joined.ReturnsOnlyIf = right.ReturnsOnlyIf
		joined.NilErrorOnlyIf = right.NilErrorOnlyIf
	}
	return joined
}

// intersectConditions returns the conditions in both lists.
func intersectConditions(left, right []Condition) []Condition {
	var both []Condition
	for _, condition := range left {
		if slices.Contains(right, condition) {
			both = append(both, condition)
		}
	}
	return both
}

// joinParams unites two demand sets. A direct dereference outranks passing
// the parameter on as the reason.
func joinParams(left, right Param) Param {
	joined := Param{Demands: left.Demands | right.Demands, Reason: left.Reason}
	if joined.Reason != DereferencesParameter {
		joined.Reason = right.Reason
	}
	if joined.Reason == ReasonNone {
		joined.Reason = left.Reason
	}
	return joined
}

func summariesEqual(left, right Summary) bool {
	return slices.Equal(left.Results, right.Results) &&
		left.Receiver == right.Receiver &&
		slices.Equal(left.Params, right.Params) &&
		slices.Equal(left.TrueOnlyIf, right.TrueOnlyIf) &&
		slices.Equal(left.FalseOnlyIf, right.FalseOnlyIf) &&
		slices.Equal(left.ReturnsOnlyIf, right.ReturnsOnlyIf) &&
		slices.Equal(left.NilErrorOnlyIf, right.NilErrorOnlyIf) &&
		shapesEqual(left.Shapes, right.Shapes) &&
		slices.Equal(left.FieldDemands, right.FieldDemands) &&
		slices.Equal(left.FieldEffects, right.FieldEffects) &&
		left.CompleteEffects == right.CompleteEffects &&
		slices.Equal(left.ResultAliases, right.ResultAliases) &&
		slices.Equal(left.Besides, right.Besides) &&
		slices.Equal(left.MayLeaveNil, right.MayLeaveNil) &&
		slices.Equal(left.MayLeaveNilOnError, right.MayLeaveNilOnError)
}

// pickReasons sets each result's reason code from the evidence seen while
// solving, by a fixed priority.
func pickReasons(summary Summary) Summary {
	for index, result := range summary.Results {
		if result.Reason == ReasonNone {
			summary.Results[index].Reason = result.reasons.pickResult(result.State)
		}
	}
	for _, shape := range summary.Shapes {
		for index, entry := range shape {
			if entry.Result.Reason == ReasonNone {
				shape[index].Result.Reason = entry.Result.reasons.pickResult(
					entry.Result.State,
				)
			}
		}
	}
	for index, effect := range summary.FieldEffects {
		if effect.Result.Reason == ReasonNone {
			summary.FieldEffects[index].Result.Reason = effect.
				Result.
				reasons.
				pickResult(effect.Result.State)
		}
	}
	return summary
}

// JoinSummaries joins two summaries of one function, such as the facts of
// two variants of its package, so the result holds for both. A result's
// reason code is picked by the fixed priority from the operands whose state
// it keeps, so the join does not depend on which variant comes first.
func JoinSummaries(left, right Summary) Summary {
	joined := joinSummaries(left, right)
	for index := range joined.Results {
		joined.Results[index] = joinVariantResults(
			left.Results[index],
			right.Results[index],
		)
	}
	joined.Shapes = joinAllShapes(left.Shapes, right.Shapes, joinVariantResults)
	joined.FieldEffects = joinFieldEffectsWith(
		left.FieldEffects,
		right.FieldEffects,
		joinVariantResults,
	)
	return joined
}

// joinVariantResults joins one result of two variants, picking the reason
// from the operands whose state it keeps.
func joinVariantResults(left, right Result) Result {
	joined := JoinResult(left, right)
	reasons := reasonSet(0)
	for _, operand := range []Result{left, right} {
		if operand.State == joined.State {
			reasons = reasons.with(operand.Reason)
		}
	}
	joined.Reason = reasons.pickResult(joined.State)
	joined.reasons = 0
	return joined
}

// comparedWithNilAt reports whether a direct comparison of param with nil at
// pos established that it is nil.
func comparedWithNilAt(param *ssa.Parameter, pos token.Pos) bool {
	for _, user := range referrers(param) {
		comparison, isBinOp := user.(*ssa.BinOp)
		if isBinOp && comparison.Pos() == pos && comparedWithNil(comparison) == param {
			return true
		}
	}
	return false
}

// boolConditions infers, for a function whose first result is a bool, which
// parameters are non-nil whenever it returns true and whenever it returns
// false, as for helpers such as `func isNil(v any) bool { return v == nil }`
// or `func provided(ctx context.Context) bool { return ctx != nil }`. Each
// normal return that can give the value is refined as if the result were
// that value; a parameter that is non-nil at all of them gives a condition.
// A value no return can give gives no condition. A bool beside other
// results, as `func accepted(err error) (bool, error) { return err == nil,
// err }` returns, says the same about its parameters. A bool parameter
// whose value all of them know gives a condition on that value, as exists
// in `return exists && v.Content != nil` does. Such a value may come from
// an assumption in the body; a caller refines by it but rules out nothing,
// since inferred conditions are untrusted there.
func (f *flow) boolConditions() (trueOnlyIf, falseOnlyIf []Condition) {
	results := f.function.Signature.Results()
	if results.Len() == 0 || !isBoolean(results.At(0).Type()) || len(f.params) == 0 {
		return nil, nil
	}
	for _, truth := range []bool{true, false} {
		nonNil := make(map[*ssa.Parameter]bool)
		for param, index := range f.params {
			if nilCapable(param.Type()) && conditionParam(index) {
				nonNil[param] = true
			}
		}
		// A bool parameter whose value every such return knows, as exists
		// in `return exists && v.Content != nil`, gives a condition too
		// (DEVELOP-7338).
		flags := make(map[*ssa.Parameter]bool)
		agreed := make(map[*ssa.Parameter]bool)
		for param, index := range f.params {
			if isBoolean(param.Type()) && conditionParam(index) {
				agreed[param] = true
			}
		}
		returns := 0
		for _, block := range f.order {
			instructions := f.instructions(block)
			if len(instructions) == 0 {
				continue
			}
			ret, isReturn := instructions[len(instructions) - 1].(*ssa.Return)
			if !isReturn || f.entry[block.Index] == nil {
				continue
			}
			for _, outcome := range f.returnOutcomes(block, ret, truth) {
				returns++
				for param := range nonNil {
					if f.lookup(param, outcome).State != NonNil {
						delete(nonNil, param)
					}
				}
				for param := range agreed {
					value, known := outcome.boolValue(param)
					if !known {
						delete(agreed, param)
						continue
					}
					if previous, seen := flags[param];
						seen && previous != value {
						delete(agreed, param)
						continue
					}
					flags[param] = value
				}
			}
		}
		if returns == 0 {
			continue
		}
		conditions := make([]Condition, 0, len(nonNil) + len(agreed))
		for param := range nonNil {
			conditions = append(
				conditions,
				Condition{
					Param: f.params[param],
					Holds: ConditionNonNil,
					Inferred: true,
				},
			)
		}
		for param := range agreed {
			holds := ConditionFalse
			if flags[param] {
				holds = ConditionTrue
			}
			conditions = append(
				conditions,
				Condition{Param: f.params[param], Holds: holds, Inferred: true},
			)
		}
		slices.SortFunc(
			conditions,
			func(left, right Condition) int {
				return left.Param - right.Param
			},
		)
		if len(conditions) == 0 {
			conditions = nil
		}
		if truth {
			trueOnlyIf = conditions
		} else {
			falseOnlyIf = conditions
		}
	}
	return trueOnlyIf, falseOnlyIf
}

func isBoolean(type_ types.Type) bool {
	basic, isBasic := type_.Underlying().(*types.Basic)
	return isBasic && basic.Info() & types.IsBoolean != 0
}

// returnConditions infers which parameters are nil whenever the function
// returns normally, as for helpers such as
// `func check(err error) { if err != nil { panic(err) } }` or a test's
// `must(t, err)` that calls t.Fatal: a parameter compared equal to nil on
// every path to a normal return gives a condition. A
// function with no normal return gives none; its NoReturn says more.
func (f *flow) returnConditions() []Condition {
	checkedNil := make(map[*ssa.Parameter]bool)
	for param, index := range f.params {
		if nilCapable(param.Type()) && conditionParam(index) {
			checkedNil[param] = true
		}
	}
	returns := 0
	for _, block := range f.order {
		instructions := f.instructions(block)
		if len(instructions) == 0 || f.entry[block.Index] == nil {
			continue
		}
		if _, isReturn := instructions[len(instructions) - 1].(*ssa.Return); !isReturn {
			continue
		}
		current := f.entry[block.Index].clone()
		for _, instruction := range instructions[:len(instructions) - 1] {
			f.step(instruction, current)
		}
		returns++
		for param := range checkedNil {
			// A fact assumed from a discarded library-model assertion may
			// not hold; a comparison or a callee's returns-only-if does.
			fact, checked := current.checkedNil[param]
			if !checked || fact.assumed {
				delete(checkedNil, param)
			}
		}
	}
	if returns == 0 || len(checkedNil) == 0 {
		return nil
	}
	conditions := make([]Condition, 0, len(checkedNil))
	for param := range checkedNil {
		conditions = append(
			conditions,
			Condition{Param: f.params[param], Holds: ConditionNil, Inferred: true},
		)
	}
	slices.SortFunc(
		conditions,
		func(left, right Condition) int {
			return left.Param - right.Param
		},
	)
	return conditions
}

func hasDefer(function *ssa.Function) bool {
	for _, block := range function.Blocks {
		for _, instruction := range block.Instrs {
			if _, isDefer := instruction.(*ssa.Defer); isDefer {
				return true
			}
		}
	}
	return false
}

// conditionParam reports whether a fact can name the parameter at index in
// a condition, whose parameter field is one signed byte.
func conditionParam(index int) bool {
	return index >= -1 && index <= 127
}

// returnOutcomes returns the facts at a return of a bool that can give
// truth, refined as if it did. A result Phi in the returning block, as
// `a && b` and `a || b` build, is taken edge by edge, each from the facts
// on its edge; an edge whose operand is the other constant gives nothing.
func (f *flow) returnOutcomes(block *ssa.BasicBlock, ret *ssa.Return, truth bool) []*facts {
	other := func(value ssa.Value) bool {
		constant, isConst := value.(*ssa.Const)
		return isConst &&
			constant.Value != nil &&
			(constant.Value.String() == "true") != truth
	}
	value := ret.Results[0]
	if phi, isPhi := value.(*ssa.Phi); isPhi && phi.Block() == block {
		outcomes := make([]*facts, 0, len(phi.Edges))
		seen := make(map[*ssa.BasicBlock]int)
		for index, edge := range phi.Edges {
			pred := block.Preds[index]
			occurrence := seen[pred]
			seen[pred]++
			edgeFacts := f.nthEdgeFacts(pred, block, occurrence)
			if edgeFacts == nil || other(edge) {
				continue
			}
			// Every instruction of the block runs between the edge and the
			// return; stepping a Phi does nothing.
			current := edgeFacts.clone()
			for _, instruction := range
				f.instructions(block)[:len(f.instructions(block)) - 1] {
				f.step(instruction, current)
			}
			f.refineCondition(edge, truth, current, ret.Pos())
			outcomes = append(outcomes, current)
		}
		return outcomes
	}
	if other(value) {
		return nil
	}
	instructions := f.instructions(block)
	current := f.entry[block.Index].clone()
	for _, instruction := range instructions[:len(instructions) - 1] {
		f.step(instruction, current)
	}
	f.refineCondition(value, truth, current, ret.Pos())
	return []*facts{current}
}

// nilErrorConditions infers, for a function whose final result is an
// error, the parameters that are non-nil at every return whose error may
// be nil: a caller that sees a nil error may rely on them. It also infers
// those compared equal to nil at every such return, not assumed so, as the
// error parameter `if err != nil { return nil, err }` passes on: a caller
// that sees a nil error knows the argument was nil. A return whose
// error is known non-nil does not count, and a check that a callee's error
// is nil applies that callee's conditions, so wrappers pass them on. Like
// boolConditions, and unlike returnConditions, it counts non-nil facts a
// discarded assertion assumed: the code after a failed assertion does not
// run in a test that has already failed.
func (f *flow) nilErrorConditions() []Condition {
	results := f.function.Signature.Results()
	last := results.Len() - 1
	if last < 0 || !isErrorType(results.At(last).Type()) || len(f.params) == 0 {
		return nil
	}
	nonNil := make(map[*ssa.Parameter]bool)
	checkedNil := make(map[*ssa.Parameter]bool)
	for param, index := range f.params {
		if nilCapable(param.Type()) && conditionParam(index) {
			nonNil[param] = true
			checkedNil[param] = true
		}
	}
	returns := 0
	for _, block := range f.order {
		instructions := f.instructions(block)
		if len(instructions) == 0 {
			continue
		}
		ret, isReturn := instructions[len(instructions) - 1].(*ssa.Return)
		if !isReturn || f.entry[block.Index] == nil {
			continue
		}
		for _, outcome := range f.nilErrorOutcomes(block, ret, last) {
			returns++
			for param := range nonNil {
				if f.lookup(param, outcome).State != NonNil {
					delete(nonNil, param)
				}
			}
			// A parameter compared equal to nil, not assumed so from a
			// discarded assertion, is nil there, as the error that
			// `if err != nil { return nil, err }` passes on.
			for param := range checkedNil {
				fact, checked := outcome.checkedNil[param]
				if !checked || fact.assumed {
					delete(checkedNil, param)
				}
			}
		}
	}
	if returns == 0 {
		return nil
	}
	conditions := make([]Condition, 0, len(nonNil) + len(checkedNil))
	for param := range nonNil {
		conditions = append(
			conditions,
			Condition{Param: f.params[param], Holds: ConditionNonNil, Inferred: true},
		)
	}
	for param := range checkedNil {
		conditions = append(
			conditions,
			Condition{Param: f.params[param], Holds: ConditionNil, Inferred: true},
		)
	}
	if len(conditions) == 0 {
		return nil
	}
	// Non-nil conditions first, as their facts decode.
	slices.SortFunc(
		conditions,
		func(left, right Condition) int {
			if left.Holds != right.Holds {
				return int(right.Holds) - int(left.Holds)
			}
			return left.Param - right.Param
		},
	)
	return conditions
}

// nilErrorOutcomes returns the facts at a return on each path where its
// error result may be nil, with that error refined to nil.
func (f *flow) nilErrorOutcomes(block *ssa.BasicBlock, ret *ssa.Return, last int) []*facts {
	value := ret.Results[last]
	refined := func(current *facts, value ssa.Value) *facts {
		if f.knownNonNil(value) {
			return nil
		}
		if _, nonNil := current.nonNil[value]; nonNil {
			return nil
		}
		f.refineNil(value, true, current, ret.Pos(), false)
		return current
	}
	if phi, isPhi := value.(*ssa.Phi); isPhi && phi.Block() == block {
		outcomes := make([]*facts, 0, len(phi.Edges))
		seen := make(map[*ssa.BasicBlock]int)
		for index, edge := range phi.Edges {
			pred := block.Preds[index]
			occurrence := seen[pred]
			seen[pred]++
			edgeFacts := f.nthEdgeFacts(pred, block, occurrence)
			if edgeFacts == nil {
				continue
			}
			current := edgeFacts.clone()
			for _, instruction := range
				f.instructions(block)[:len(f.instructions(block)) - 1] {
				f.step(instruction, current)
			}
			if outcome := refined(current, edge); outcome != nil {
				outcomes = append(outcomes, outcome)
			}
		}
		return outcomes
	}
	instructions := f.instructions(block)
	current := f.entry[block.Index].clone()
	for _, instruction := range instructions[:len(instructions) - 1] {
		f.step(instruction, current)
	}
	if outcome := refined(current, value); outcome != nil {
		return []*facts{outcome}
	}
	return nil
}
