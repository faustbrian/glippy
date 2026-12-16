package nilability

import (
	"go/token"
	"slices"
	"go/types"

	"golang.org/x/tools/go/ssa"
)

// localSource is what a load of an address-taken local reads: a value an
// earlier store or load gave, the zero value it starts with, or what a call
// that fills it as an out-parameter leaves there.
type localSource struct {
	value ssa.Value
	zero *ssa.Alloc
	call *ssa.Call
	// callee is the resolver's object for call, which names an interface
	// call's method too; nil for an anonymous function.
	callee *types.Func
	// guarded is the index of the call's final error result for a
	// nil-error-only-if condition, or -1 for a true-only-if condition on
	// the call's bool result and for a call whose only result is the
	// error, where the call value itself is the guard.
	guarded int
	// leavesNil marks a call whose library model or contract says it may
	// leave the local nil even when it succeeds (may-leave-nil).
	leavesNil bool
	// leavesNilOnError marks a leavesNil call that may leave the local nil
	// when it fails too, as a wrapper that validates after decoding may.
	leavesNilOnError bool
	// prior is what the local held just before a leavesNil call, which it
	// still holds where the call's final error is known not to be nil: a
	// failed decode leaves its target alone (DEVELOP-7795). It is nil when
	// that is not known.
	prior *localSource
}

// leftLocal names one local a may-leave-nil call takes the address of.
type leftLocal struct {
	call *ssa.Call
	local *ssa.Alloc
}

// localSources finds, for each load of an address-taken local, what it
// reads within this function (divergence N9): the nearest dominating
// store to it or load of it, the allocation itself, which starts it at its
// zero value, a call whose library model or contract says it fills it
// when its error is nil or its bool result is true, or a call that may
// leave it nil even when it succeeds, when nothing that could
// change it runs between. A store to it, and, once its address escapes, a
// store through another pointer or a call, goroutine, defer or channel
// operation can change it, unless only function literals that read it
// capture it.
func (f *flow) localSources() map[*ssa.UnOp]localSource {
	sources := make(map[*ssa.UnOp]localSource)
	priors := make(map[leftLocal]localSource)
	escaped := newEscapeMemo(false)
	var accesses []ssa.Instruction
	for _, block := range f.order {
		for _, instruction := range f.instructions(block) {
			switch access := instruction.(type) {
			case *ssa.Alloc:
				if trackedLocal(access) {
					accesses = append(accesses, access)
				}
			case *ssa.Store:
				if _, isAlloc := access.Addr.(*ssa.Alloc); isAlloc {
					accesses = append(accesses, access)
				}
			case *ssa.Call:
				left := f.leftNil(access)
				for local := range left {
					if prior, found := f.localSource(
						access,
						local,
						accesses,
						escaped,
						priors,
					);
						found {
						priors[leftLocal{call: access, local: local}] = prior
					}
				}
				if len(f.outParameters(access)) > 0 || len(left) > 0 {
					accesses = append(accesses, access)
				}
			case *ssa.UnOp:
				local, isAlloc := access.X.(*ssa.Alloc)
				if access.Op != token.MUL || !isAlloc || !trackedLocal(local) {
					continue
				}
				if source, found := f.localSource(
					access,
					local,
					accesses,
					escaped,
					priors,
				);
					found {
					sources[access] = source
				}
				accesses = append(accesses, access)
			}
		}
	}
	return sources
}

// localSource finds what local holds at load, a load of it or a call that
// takes its address, from the accesses before it. priors holds what each
// earlier may-leave-nil call found there.
func (f *flow) localSource(
	load ssa.Instruction,
	local *ssa.Alloc,
	accesses []ssa.Instruction,
	escaped *escapeMemo,
	priors map[leftLocal]localSource,
) (localSource, bool) {
	// A cell that only ever holds a parameter's own value, which literals
	// only read, keeps it whatever runs.
	spilled := spilledParameter(local) != nil
	// A local that only literals reading it capture changes only where
	// this function stores to it.
	readOnly := readOnlyCaptured(local)
	// A local whose address only fill calls take changes at those calls
	// alone.
	onlyFilled := f.onlyFilled(local)
	for index := len(accesses) - 1; index >= 0; index-- {
		earlier := accesses[index]
		var source localSource
		switch access := earlier.(type) {
		case *ssa.Alloc:
			if access != local {
				continue
			}
			source = localSource{zero: access}
		case *ssa.Store:
			if access.Addr != local {
				continue
			}
			source = localSource{value: access.Val}
		case *ssa.UnOp:
			if access.X != local {
				continue
			}
			source = localSource{value: access}
		case *ssa.Call:
			guarded, fills := f.outParameters(access)[local]
			onError, leaves := f.leftNil(access)[local]
			if !fills && !leaves {
				continue
			}
			source = localSource{
				call: access,
				guarded: guarded,
				leavesNil: leaves,
				leavesNilOnError: onError,
			}
			if prior, found := priors[leftLocal{call: access, local: local}];
				leaves && found {
				source.prior = &prior
			}
			if callee, known := f.resolver.Resolve(&access.Call); known {
				source.callee = callee.Object
			}
		}
		if !f.dominates(earlier.Block(), load.Block()) {
			continue
		}
		writes := func(instruction ssa.Instruction) bool {
			if store, isStore := instruction.(*ssa.Store); isStore {
				switch store.Addr.(type) {
				case *ssa.Alloc:
					return store.Addr == local
				case *ssa.FieldAddr, *ssa.IndexAddr, *ssa.Global:
					return false
				}
			}
			if _, isMapUpdate := instruction.(*ssa.MapUpdate); isMapUpdate {
				return false
			}
			if !mayWrite(instruction) {
				return false
			}
			if spilled || readOnly {
				return false
			}
			if onlyFilled {
				call, isCall := instruction.(*ssa.Call)
				if !isCall {
					return false
				}
				_, fills := f.outParameters(call)[local]
				_, leaves := f.leftNil(call)[local]
				return fills || leaves
			}
			return escapes(local, 0, escaped)
		}
		if f.writesBetweenBy(earlier, load, writes) {
			// The zero value still reaches the load along a path that
			// skips every fill call, as the second target of `as(err,
			// &a) || as(err, &b)` does when the first call succeeds.
			if source.zero != nil &&
				onlyFilled &&
				f.pathAvoiding(earlier, load, writes) {
				return source, true
			}
			return localSource{}, false
		}
		return source, true
	}
	return localSource{}, false
}

// outParameters lists the local allocations a call fills, by its callee's
// pointee-non-nil conditions, with -1 for a true-only-if condition and the
// final result's index for a nil-error-only-if one. An argument may reach
// the parameter through a conversion to an empty interface.
func (f *flow) outParameters(call *ssa.Call) map[*ssa.Alloc]int {
	callee, known := f.resolver.Resolve(&call.Call)
	if !known {
		return nil
	}
	filled := make(map[*ssa.Alloc]int)
	add := func(conditions []Condition, guard int) {
		for _, condition := range conditions {
			if condition.Holds != ConditionPointeeNonNil {
				continue
			}
			argument := argumentFor(&call.Call, condition.Param)
			for {
				converted, isInterface := argument.(*ssa.MakeInterface)
				if !isInterface {
					break
				}
				argument = converted.X
			}
			if local, isAlloc := argument.(*ssa.Alloc); isAlloc {
				filled[local] = guard
			}
		}
	}
	switch results := call.Call.Signature().Results(); {
	case results.Len() == 1:
		add(callee.Summary.TrueOnlyIf, -1)
		add(callee.Summary.NilErrorOnlyIf, -1)
	case results.Len() > 1:
		add(callee.Summary.TrueOnlyIf, 0)
		add(callee.Summary.NilErrorOnlyIf, results.Len() - 1)
	}
	return filled
}

// leftNil lists the local allocations a call may leave nil by its callee's
// may-leave-nil parameters. An argument may reach the parameter through a
// conversion to an empty interface, as json.Unmarshal's does.
func (f *flow) leftNil(call *ssa.Call) map[*ssa.Alloc]bool {
	callee, known := f.resolver.Resolve(&call.Call)
	if !known || len(callee.Summary.MayLeaveNil) == 0 {
		return nil
	}
	left := make(map[*ssa.Alloc]bool)
	for _, param := range callee.Summary.MayLeaveNil {
		argument := argumentFor(&call.Call, param)
		for {
			converted, isInterface := argument.(*ssa.MakeInterface)
			if !isInterface {
				break
			}
			argument = converted.X
		}
		if local, isAlloc := argument.(*ssa.Alloc); isAlloc {
			left[local] = left[local] ||
				slices.Contains(callee.Summary.MayLeaveNilOnError, param)
		}
	}
	return left
}

// leftNilFields lists the struct field addresses a call may leave nil by
// its callee's may-leave-nil parameters, seen through a conversion to an
// empty interface, for fields that can hold nil.
func (f *flow) leftNilFields(call *ssa.Call) []*ssa.FieldAddr {
	callee, known := f.resolver.Resolve(&call.Call)
	if !known || len(callee.Summary.MayLeaveNil) == 0 {
		return nil
	}
	var fields []*ssa.FieldAddr
	for _, param := range callee.Summary.MayLeaveNil {
		argument := argumentFor(&call.Call, param)
		for {
			converted, isInterface := argument.(*ssa.MakeInterface)
			if !isInterface {
				break
			}
			argument = converted.X
		}
		if field, isField := argument.(*ssa.FieldAddr);
			isField && nilCapable(derefType(field.Type())) {
			fields = append(fields, field)
		}
	}
	return fields
}

// forwardedMayLeaveNil lists, sorted, the parameters of the analyzed
// function that it passes straight to a may-leave-nil parameter of a call,
// through conversions to interfaces, as `func decode(b []byte, v any)
// error { return json.Unmarshal(b, v) }` passes v (DEVELOP-7796). A call
// on any path counts, since the property is a may-property.
func (f *flow) forwardedMayLeaveNil() []int {
	var forwarded []int
	for _, block := range f.function.Blocks {
		for _, instruction := range block.Instrs {
			call, isCall := instruction.(*ssa.Call)
			if !isCall {
				continue
			}
			callee, known := f.resolver.Resolve(&call.Call)
			if !known {
				continue
			}
			for _, param := range callee.Summary.MayLeaveNil {
				argument := argumentFor(&call.Call, param)
				for {
					converted, isInterface := argument.(*ssa.MakeInterface)
					if !isInterface {
						break
					}
					argument = converted.X
				}
				parameter, isParameter := argument.(*ssa.Parameter)
				if !isParameter {
					continue
				}
				// A fact's parameter bits stop at index 62; the
				// may-property is dropped past them.
				if index, own := f.params[parameter];
					own &&
						fitsParamBit(index) &&
						!slices.Contains(forwarded, index) {
					forwarded = append(forwarded, index)
				}
			}
		}
	}
	slices.Sort(forwarded)
	return forwarded
}

// fitsParamBit reports whether a parameter index has a Result.Params bit.
func fitsParamBit(index int) bool {
	_, fits := paramBit(index)
	return fits
}

// localState returns the state a local's load reads from its source.
func (f *flow) localState(load *ssa.UnOp, source localSource, current *facts) Value {
	switch {
	case source.value != nil:
		return f.lookup(source.value, current)
	case source.zero != nil:
		return Value{
			State: MayNil,
		}.withOrigin(Origin{Kind: Unassigned, Pos: source.zero.Pos()})
	}
	call := source.call
	if source.leavesNil {
		// Where the call's final error is known not to be nil, the decode
		// failed and left the local as it was.
		if source.prior != nil && !source.leavesNilOnError {
			if guard := finalError(call); guard != nil {
				if _, failed := current.failed[guard]; failed {
					return f.localState(load, *source.prior, current)
				}
			}
		}
		return Value{
			State: MayNil,
		}.withOrigin(Origin{Kind: LeftNil, Pos: call.Pos(), Callee: source.callee})
	}
	guard := source.guard()
	// The resolver's object names the method of a call devirtualized
	// through an interface, which has no static callee (DEVELOP-7366).
	origin := Origin{Kind: OutParameter, Pos: call.Pos(), Callee: source.callee}
	if guard == nil || !hasUses(guard) {
		return Value{State: MayNil}.withOrigin(origin).withOrigin(
			Origin{Kind: ErrorDiscarded, Pos: call.Pos()},
		)
	}
	return Value{State: NilWithError, Guards: guardOf(guard)}.withOrigin(origin)
}

// finalError returns the call's final result when it is an error: the call
// itself for a single result, its extract otherwise, or nil when the call
// returns no error or its error is never extracted.
func finalError(call *ssa.Call) ssa.Value {
	results := call.Call.Signature().Results()
	if results.Len() == 0 || !isErrorType(results.At(results.Len() - 1).Type()) {
		return nil
	}
	if results.Len() == 1 {
		return call
	}
	// A typed nil *ssa.Extract must not become a non-nil ssa.Value.
	if extract := extractOf(call, results.Len() - 1); extract != nil {
		return extract
	}
	return nil
}

// guard returns the value that guards an out-parameter source: the call's
// bool or single error result, the Extract of its final error, or nil when
// that error is never extracted.
func (s localSource) guard() ssa.Value {
	if s.guarded < 0 {
		return s.call
	}
	// A typed nil *ssa.Extract must not become a non-nil ssa.Value.
	if extract := extractOf(s.call, s.guarded); extract != nil {
		return extract
	}
	return nil
}

// trackedLocal reports whether loads of a local are forwarded: a
// nil-capable one, or a bool that can hold a comma-ok guard.
func trackedLocal(local *ssa.Alloc) bool {
	element := derefType(local.Type())
	basic, isBasic := element.Underlying().(*types.Basic)
	return nilCapable(element) || isBasic && basic.Info() & types.IsBoolean != 0
}

// onlyFilled reports whether a local's address is only loaded, stored to,
// or given to calls that fill it as an out-parameter or may leave it nil,
// directly or through a conversion to an interface those calls alone use.
func (f *flow) onlyFilled(local *ssa.Alloc) bool {
	if local.Referrers() == nil {
		return false
	}
	fills := func(value ssa.Value, call ssa.Instruction) bool {
		candidate, isCall := call.(*ssa.Call)
		if !isCall || candidate.Call.Value == value {
			return false
		}
		_, filled := f.outParameters(candidate)[local]
		_, left := f.leftNil(candidate)[local]
		return filled || left
	}
	filledAny := false
	for _, user := range *local.Referrers() {
		switch user := user.(type) {
		case *ssa.Store:
			if user.Addr != local || user.Val == local {
				return false
			}
		case *ssa.UnOp:
			if user.Op != token.MUL {
				return false
			}
		case *ssa.DebugRef:
		case *ssa.Call:
			if !fills(local, user) {
				return false
			}
			filledAny = true
		case *ssa.MakeInterface:
			if user.Referrers() == nil {
				return false
			}
			for _, use := range *user.Referrers() {
				if _, isDebug := use.(*ssa.DebugRef); isDebug {
					continue
				}
				if !fills(user, use) {
					return false
				}
			}
			filledAny = true
		default:
			return false
		}
	}
	return filledAny
}

// pathAvoiding reports whether some path from one instruction to a later
// one in a block it dominates runs no instruction writes reports. A path
// leaves a block only by an edge that runs, and not through a branch on a
// merged or stored flag, such as found in `if found { ... }` after a loop
// that sets it beside a fill, whose value may say the fill ran.
func (f *flow) pathAvoiding(from, to ssa.Instruction, writes func(ssa.Instruction) bool) bool {
	fromBlock, toBlock := from.Block(), to.Block()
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
	start := instructionIndex(from) + 1
	if fromBlock == toBlock {
		return false
	}
	if !clear(fromBlock, start, len(f.instructions(fromBlock))) {
		return false
	}
	seen := map[int]bool{fromBlock.Index: true}
	pending := []*ssa.BasicBlock{fromBlock}
	for len(pending) > 0 {
		block := pending[len(pending) - 1]
		pending = pending[:len(pending) - 1]
		if branchesOnFlag(block) {
			continue
		}
		for index, next := range block.Succs {
			if !f.live(block, index) {
				continue
			}
			if next == toBlock {
				if clear(toBlock, 0, instructionIndex(to)) {
					return true
				}
				continue
			}
			if seen[next.Index] ||
				f.rpo[next.Index] < 0 ||
				!f.dominates(fromBlock, next) {
				continue
			}
			seen[next.Index] = true
			if clear(next, 0, len(f.instructions(next))) {
				pending = append(pending, next)
			}
		}
	}
	return false
}

// branchesOnFlag reports whether a block ends in a branch on a Phi or a
// load, a flag that may carry what an earlier call found.
func branchesOnFlag(block *ssa.BasicBlock) bool {
	if len(block.Instrs) == 0 {
		return false
	}
	branch, isIf := block.Instrs[len(block.Instrs) - 1].(*ssa.If)
	if !isIf {
		return false
	}
	condition := branch.Cond
	for {
		negated, isUnOp := condition.(*ssa.UnOp)
		if !isUnOp || negated.Op != token.NOT {
			break
		}
		condition = negated.X
	}
	return flagValue(condition, true)
}

// flagValue reports whether a value is a flag that may record an earlier
// result: a Phi, a load, len of one, or, when compared is set, a
// comparison of one, as `n > 0`, `len(hits) > 0` or `found == true`.
func flagValue(value ssa.Value, compared bool) bool {
	switch value := value.(type) {
	case *ssa.Phi:
		return true
	case *ssa.UnOp:
		return value.Op == token.MUL
	case *ssa.Call:
		builtin, isBuiltin := value.Call.Value.(*ssa.Builtin)
		return isBuiltin &&
			builtin.Name() == "len" &&
			len(value.Call.Args) == 1 &&
			flagValue(value.Call.Args[0], false)
	case *ssa.BinOp:
		return compared && (flagValue(value.X, false) || flagValue(value.Y, false))
	}
	return false
}
