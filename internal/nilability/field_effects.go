package nilability

import (
	"cmp"
	"go/token"
	"go/types"
	"slices"

	"golang.org/x/tools/go/ssa"
)

// maxFieldEffects bounds the field effects of one function.
const maxFieldEffects = 32

// FieldEffect is what a field path of the object a parameter points to,
// -1 the receiver, holds after the function returns normally, for a path
// the function may write, as `x.newPtr = nil` leaves nil.
type FieldEffect struct {
	Param int
	Path FieldPath
	Result Result
}

func compareFieldEffects(left, right FieldEffect) int {
	if order := cmp.Compare(left.Param, right.Param); order != 0 {
		return order
	}
	return comparePaths(left.Path, right.Path)
}

// joinFieldEffects joins two sorted effect lists path by path. A path one
// side lacks is not written there, so the other side's effect stands.
// Past the bound the later entries are dropped; a dropped path reads as
// Unknown, which only loses findings.
func joinFieldEffects(left, right []FieldEffect) []FieldEffect {
	return joinFieldEffectsWith(left, right, JoinResult)
}

// joinFieldEffectsWith is joinFieldEffects with join for a path both
// sides have.
func joinFieldEffectsWith(
	left, right []FieldEffect,
	join func(Result, Result) Result,
) []FieldEffect {
	joined := make([]FieldEffect, 0, len(left) + len(right))
	for len(left) > 0 || len(right) > 0 {
		switch {
		case len(right) == 0 || len(left) > 0 && compareFieldEffects(left[0], right[0]) < 0:
			joined = append(joined, left[0])
			left = left[1:]
		case len(left) == 0 || compareFieldEffects(left[0], right[0]) > 0:
			joined = append(joined, right[0])
			right = right[1:]
		default:
			entry := left[0]
			entry.Result = join(entry.Result, right[0].Result)
			joined = append(joined, entry)
			left, right = left[1:], right[1:]
		}
	}
	if len(joined) > maxFieldEffects {
		joined = joined[:maxFieldEffects]
	}
	if len(joined) == 0 {
		return nil
	}
	return joined
}

// writtenParamPaths lists the field paths of the function's own
// pointer-to-struct parameters that a store in it, or a call's field
// effect on an argument that is such a parameter or a field chain of one,
// may write.
func (f *flow) writtenParamPaths() []FieldDemand {
	seen := make(map[FieldDemand]bool)
	var paths []FieldDemand
	add := func(root ssa.Value, path FieldPath) {
		parameter, isParameter := root.(*ssa.Parameter)
		if !isParameter || path.Len == 0 {
			return
		}
		index, own := f.params[parameter]
		if !own || index > maxFactParam {
			return
		}
		// A struct value parameter is the function's own copy, which its
		// callers do not see.
		if _, isPointer := pointedStruct(parameter.Type()); !isPointer {
			return
		}
		key := FieldDemand{Param: index, Path: path}
		if !seen[key] {
			seen[key] = true
			paths = append(paths, key)
		}
	}
	for _, block := range f.order {
		for _, instruction := range f.instructions(block) {
			switch access := instruction.(type) {
			case *ssa.Store:
				address, isField := access.Addr.(*ssa.FieldAddr)
				if !isField || !nilCapable(access.Val.Type()) {
					continue
				}
				prefix, root, chained := f.fieldChain(address.X)
				if !chained || prefix.Len >= maxFieldDepth {
					continue
				}
				add(root, prefix.with(address.Field))
			case *ssa.Call:
				callee, known := f.resolver.Resolve(&access.Call)
				if !known {
					continue
				}
				for _, effect := range callee.Summary.FieldEffects {
					argument := argumentFor(&access.Call, effect.Param)
					if argument == nil {
						continue
					}
					prefix, root, chained := f.fieldChain(argument)
					if !chained ||
						prefix.Len + effect.Path.Len > maxFieldDepth {
						continue
					}
					for _, step := range effect.Path.Fields[:effect.Path.Len] {
						prefix = prefix.with(int(step))
					}
					add(root, prefix)
				}
			}
		}
	}
	slices.SortFunc(paths, compareFieldDemands)
	if len(paths) > maxFieldEffects {
		paths = paths[:maxFieldEffects]
	}
	return paths
}

// returnEffects returns what one normal return leaves in each written
// parameter field path.
func (f *flow) returnEffects(ret *ssa.Return, paths []FieldDemand, current *facts) []FieldEffect {
	effects := make([]FieldEffect, 0, len(paths))
	// A return beside an error known non-nil leaves fields its callers
	// do not use once they check that error, as for its results.
	if f.failingReturn(ret, current) {
		return effects
	}
	for _, key := range paths {
		parameter := f.paramAt(key.Param)
		if parameter == nil {
			continue
		}
		// A return no write to the path reaches leaves the caller's value,
		// which the other returns' effects join with nothing.
		writes := f.pathWrites(parameter, key.Path)
		first := f.function.Blocks[0].Instrs[0]
		if !writes(first) && !f.writesBetweenBy(first, ret, writes) {
			continue
		}
		state := f.pathValue(parameter, key.Path, ret, current)
		if state.State == Unknown || state.State == NilWithError {
			state = f.joinedWrites(parameter, key.Path, ret, writes)
		}
		effects = append(
			effects,
			FieldEffect{Param: key.Param, Path: key.Path, Result: effectResult(state)},
		)
	}
	return effects
}

// failingReturn reports whether a return gives a final error known
// non-nil, or a final bool known false, as `return false` after a failed
// load does.
func (f *flow) failingReturn(ret *ssa.Return, current *facts) bool {
	results := ret.Parent().Signature.Results()
	last := results.Len() - 1
	if last < 0 {
		return false
	}
	if isErrorType(results.At(last).Type()) {
		return f.lookup(ret.Results[last], current).State <= NonNil
	}
	if !isBoolean(results.At(last).Type()) {
		return false
	}
	if constant, isConst := ret.Results[last].(*ssa.Const);
		isConst && constant.Value != nil && constant.Value.String() == "false" {
		return true
	}
	truth, known := current.boolValue(ret.Results[last])
	return known && !truth
}

// paramAt returns the function's parameter index, or its receiver for -1.
func (f *flow) paramAt(index int) *ssa.Parameter {
	for parameter, own := range f.params {
		if own == index {
			return parameter
		}
	}
	return nil
}

// effectResult turns a field's state at a return into the effect's result.
func effectResult(state Value) Result {
	switch state.State {
	case Bottom:
		return Result{}
	case NonNil:
		return Result{State: ResultNonNil}
	case Unknown, NilWithError:
		// A guarded value left in a field keeps no guard a caller can
		// check, so it says nothing either way.
		return Result{State: ResultUnknown}
	}
	if params, overflow, only := onlyParameterOrigins(state); only {
		if overflow {
			return Result{State: ResultUnknown}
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

// effectAt returns what the field at path of root holds at an
// instruction when the nearest call before it that dominates it has a
// field effect there for an argument that is root, and nothing that may
// write a field on the path runs between that call and the instruction.
func (f *flow) effectAt(
	root ssa.Value,
	path FieldPath,
	at ssa.Instruction,
	current *facts,
) (Value, bool) {
	if len(f.effectCalls()) == 0 {
		return Value{}, false
	}
	root = f.canonical(root)
	// Which call's effect reaches at depends on the graph and summaries
	// alone, so it is found once per load; only instantiate reads the
	// facts (DEVELOP-7336).
	key := effectKey{root: root, path: path, at: at}
	found, known := f.effectsAt[key]
	if !known {
		found = f.findEffect(root, path, at)
		if f.effectsAt == nil {
			f.effectsAt = make(map[effectKey]foundEffect)
		}
		f.effectsAt[key] = found
	}
	if found.call == nil {
		return Value{}, false
	}
	// The resolver's object names the method of a call devirtualized
	// through an interface, which has no static callee (DEVELOP-7337).
	origin := Origin{
		Kind: ArgumentField,
		Pos: found.call.Pos(),
		Reason: found.effect.Result.Reason,
		Callee: found.method,
	}
	return f.instantiate(found.call, found.effect.Result, origin, current), true
}

// effectKey names one load's question to effectAt.
type effectKey struct {
	root ssa.Value
	path FieldPath
	at ssa.Instruction
}

// foundEffect is the call whose field effect a load reads, nil for none.
type foundEffect struct {
	call *ssa.Call
	method *types.Func
	effect FieldEffect
}

// findEffect returns the nearest call that dominates at and has a field
// effect on root's path, with no write of the path after it.
func (f *flow) findEffect(root ssa.Value, path FieldPath, at ssa.Instruction) foundEffect {
	var found foundEffect
	for _, call := range f.effectCalls() {
		if !f.dominatesInstruction(call.call, at) {
			continue
		}
		for _, candidate := range call.arguments {
			// The argument may itself be a field chain of root, as
			// o.mid passed to a function that writes its leaf.
			if !candidate.chained ||
				candidate.root != root ||
				candidate.prefix.Len + candidate.effect.Path.Len > maxFieldDepth {
				if !f.confinedEffect(
					root,
					path,
					candidate.argument,
					candidate.effect.Path,
					call.call,
				) ||
					replacesContainer(call.effects, candidate.effect) {
					continue
				}
			} else {
				prefix := candidate.prefix
				for _, step := range
					candidate.effect.Path.Fields[:candidate.effect.Path.Len] {
					prefix = prefix.with(int(step))
				}
				if prefix != path {
					continue
				}
			}
			if found.call == nil || f.dominatesInstruction(found.call, call.call) {
				found = foundEffect{
					call: call.call,
					method: call.method,
					effect: candidate.effect,
				}
			}
		}
	}
	if found.call != nil && f.writesBetweenBy(found.call, at, f.pathWrites(root, path)) {
		return foundEffect{}
	}
	return found
}

// effectCall is a call whose callee has field effects, resolved once with
// each effect's argument and the field chain that argument is.
type effectCall struct {
	call *ssa.Call
	method *types.Func
	effects []FieldEffect
	arguments []effectArgument
}

// effectArgument is one field effect of a call with its argument.
type effectArgument struct {
	effect FieldEffect
	argument ssa.Value
	prefix FieldPath
	root ssa.Value
	chained bool
}

// effectCalls lists, once per flow, the calls whose callee has field
// effects, each resolved once.
func (f *flow) effectCalls() []effectCall {
	if f.fieldEffectCalls != nil {
		return *f.fieldEffectCalls
	}
	calls := make([]effectCall, 0)
	for _, block := range f.order {
		for _, instruction := range f.instructions(block) {
			call, isCall := instruction.(*ssa.Call)
			if !isCall {
				continue
			}
			callee, known := f.resolver.Resolve(&call.Call)
			if !known || len(callee.Summary.FieldEffects) == 0 {
				continue
			}
			entry := effectCall{
				call: call,
				method: callee.Object,
				effects: callee.Summary.FieldEffects,
			}
			for _, effect := range callee.Summary.FieldEffects {
				argument := argumentFor(&call.Call, effect.Param)
				if argument == nil {
					continue
				}
				prefix, root, chained := f.fieldChain(argument)
				entry.arguments = append(
					entry.arguments,
					effectArgument{
						effect: effect,
						argument: argument,
						prefix: prefix,
						root: root,
						chained: chained,
					},
				)
			}
			calls = append(calls, entry)
		}
	}
	f.fieldEffectCalls = &calls
	return calls
}

// dominatesInstruction reports whether one instruction runs before another
// on every path to it.
func (f *flow) dominatesInstruction(first, second ssa.Instruction) bool {
	if first.Block() == second.Block() {
		return instructionIndex(first) < instructionIndex(second)
	}
	return f.dominates(first.Block(), second.Block())
}

// loadEffect returns what a field load reads from a call's field effect on
// the object its chain of field loads starts from.
func (f *flow) loadEffect(load *ssa.UnOp, current *facts) (Value, bool) {
	if load.Op != token.MUL || !nilCapable(load.Type()) {
		return Value{}, false
	}
	path, root, chained := f.fieldChain(load)
	if !chained || path.Len == 0 {
		return Value{}, false
	}
	return f.effectAt(root, path, load, current)
}

// joinedWrites joins what each write to a parameter's field path that may
// reach a return stores there, when no single write decides it: a store's
// value where it stores. Any other write leaves it Unknown. A path from
// entry that no write is on leaves the caller's value, which joins with
// nothing, as a return no write reaches does.
func (f *flow) joinedWrites(
	parameter *ssa.Parameter,
	path FieldPath,
	ret *ssa.Return,
	writes func(ssa.Instruction) bool,
) Value {
	joined := Value{}
	for _, block := range f.order {
		for _, instruction := range f.instructions(block) {
			if !writes(instruction) || !f.reachesWithout(instruction, ret, writes) {
				continue
			}
			switch write := instruction.(type) {
			case *ssa.Store:
				address, isField := write.Addr.(*ssa.FieldAddr)
				if !isField ||
					path.Len != 1 ||
					f.canonical(address.X) != parameter ||
					address.Field != int(path.Fields[0]) {
					return Value{State: Unknown}
				}
				joined = Join(joined, f.at(write.Val, write))
			default:
				return Value{State: Unknown}
			}
		}
	}
	return joined
}

// reachesWithout reports whether some path from one instruction reaches
// another without running an instruction writes reports between them, as
// a store that a later store on every path overwrites does not.
func (f *flow) reachesWithout(from, to ssa.Instruction, writes func(ssa.Instruction) bool) bool {
	clear := func(block *ssa.BasicBlock, start, end int) bool {
		instructions := f.instructions(block)
		for _, instruction := range
			instructions[min(start, len(instructions)):min(end, len(instructions))] {
			if writes(instruction) {
				return false
			}
		}
		return true
	}
	fromBlock, toBlock := from.Block(), to.Block()
	start := instructionIndex(from) + 1
	if fromBlock == toBlock && start <= instructionIndex(to) {
		return clear(fromBlock, start, instructionIndex(to))
	}
	if !clear(fromBlock, start, len(f.instructions(fromBlock))) {
		return false
	}
	seen := map[int]bool{}
	pending := f.liveSuccessors(fromBlock, nil)
	for len(pending) > 0 {
		block := pending[len(pending) - 1]
		pending = pending[:len(pending) - 1]
		if seen[block.Index] || f.rpo[block.Index] < 0 {
			continue
		}
		seen[block.Index] = true
		if block == toBlock {
			if clear(toBlock, 0, instructionIndex(to)) {
				return true
			}
			continue
		}
		if clear(block, 0, len(f.instructions(block))) {
			pending = f.liveSuccessors(block, pending)
		}
	}
	return false
}

// replacesContainer reports whether a callee's effects on the same
// parameter include a proper prefix of an effect's path: the callee then
// stores a new object on the way, so what the effect describes is not the
// caller's object that was there.
func replacesContainer(effects []FieldEffect, effect FieldEffect) bool {
	for _, other := range effects {
		if other.Param == effect.Param &&
			other.Path.Len > 0 &&
			hasPathPrefix(effect.Path, other.Path) {
			return true
		}
	}
	return false
}
