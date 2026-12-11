package nilability

import (
	"go/token"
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
	// guarded is the index of the call's final error result for a
	// nil-error-only-if condition, or -1 for a true-only-if condition on
	// the call's bool result and for a call whose only result is the
	// error, where the call value itself is the guard.
	guarded int
}

// localSources finds, for each load of an address-taken local, what it
// reads within this function (divergence N9): the nearest dominating
// store to it or load of it, the allocation itself, which starts it at its
// zero value, or a call whose library model or contract says it fills it
// when its error is nil or its bool result is true, when nothing that could
// change it runs between. A store to it, and, once its address escapes, a
// store through another pointer or a call, goroutine, defer or channel
// operation can change it.
func (f *flow) localSources() map[*ssa.UnOp]localSource {
	sources := make(map[*ssa.UnOp]localSource)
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
				if len(f.outParameters(access)) > 0 {
					accesses = append(accesses, access)
				}
			case *ssa.UnOp:
				local, isAlloc := access.X.(*ssa.Alloc)
				if access.Op != token.MUL || !isAlloc || !trackedLocal(local) {
					continue
				}
				if source, found := f.localSource(access, local, accesses, escaped);
					found {
					sources[access] = source
				}
				accesses = append(accesses, access)
			}
		}
	}
	return sources
}

// localSource finds what one load of local reads.
func (f *flow) localSource(
	load *ssa.UnOp,
	local *ssa.Alloc,
	accesses []ssa.Instruction,
	escaped *escapeMemo,
) (localSource, bool) {
	// A cell that only ever holds a parameter's own value, which literals
	// only read, keeps it whatever runs.
	spilled := spilledParameter(local) != nil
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
			if !fills {
				continue
			}
			source = localSource{call: access, guarded: guarded}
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
			if spilled {
				return false
			}
			return escapes(local, 0, escaped)
		}
		if f.writesBetweenBy(earlier, load, writes) {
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
	guard := source.guard()
	origin := Origin{Kind: OutParameter, Pos: call.Pos()}
	if callee := call.Call.StaticCallee(); callee != nil {
		if object, isFunc := callee.Object().(*types.Func); isFunc {
			origin.Callee = object
		}
	}
	if guard == nil || !hasUses(guard) {
		return Value{State: MayNil}.withOrigin(origin).withOrigin(
			Origin{Kind: ErrorDiscarded, Pos: call.Pos()},
		)
	}
	return Value{State: NilWithError, Guards: guardOf(guard)}.withOrigin(origin)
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
