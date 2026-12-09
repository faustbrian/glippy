package nilability

import (
	"go/token"
	"maps"

	"golang.org/x/tools/go/ssa"
)

// facts is what a program point learned from the branches, sinks and calls
// that dominate it. Facts are structural: they name values and guards, not
// states, so they are computed once by walking the dominator tree, and a
// value's state at a point is its definition's state mapped through them. A
// fact holds only where what established it dominates, as the design note
// requires, so facts never merge.
type facts struct {
	nonNil map[ssa.Value]struct{}
	// checkedNil holds values compared equal to nil, with the comparison.
	checkedNil map[ssa.Value]token.Pos
	// passed holds guards known not to have failed.
	passed map[ssa.Value]struct{}
	// failed holds guards known to have failed, with the origin to add.
	failed map[ssa.Value]Origin
	// assumed holds values whose checkedNil fact a library model's
	// assumption gave, such as a discarded testify assertion, which may not
	// hold.
	assumed map[ssa.Value]struct{}
}

func (f *facts) clone() *facts {
	return &facts{
		nonNil: maps.Clone(f.nonNil),
		checkedNil: maps.Clone(f.checkedNil),
		passed: maps.Clone(f.passed),
		failed: maps.Clone(f.failed),
		assumed: maps.Clone(f.assumed),
	}
}

// setNonNil records that value is not nil. A later fact on a path replaces
// an earlier one about the same value.
func (f *facts) setNonNil(value ssa.Value) {
	delete(f.checkedNil, value)
	if f.nonNil == nil {
		f.nonNil = make(map[ssa.Value]struct{})
	}
	f.nonNil[value] = struct{}{}
}

func (f *facts) setCheckedNil(value ssa.Value, pos token.Pos) {
	delete(f.nonNil, value)
	delete(f.assumed, value)
	if f.checkedNil == nil {
		f.checkedNil = make(map[ssa.Value]token.Pos)
	}
	f.checkedNil[value] = pos
}

// pass records that guard did not fail.
func (f *facts) pass(guard ssa.Value) {
	delete(f.failed, guard)
	if f.passed == nil {
		f.passed = make(map[ssa.Value]struct{})
	}
	f.passed[guard] = struct{}{}
}

// fail records that guard failed.
func (f *facts) fail(guard ssa.Value, origin Origin) {
	delete(f.passed, guard)
	if f.failed == nil {
		f.failed = make(map[ssa.Value]Origin)
	}
	f.failed[guard] = origin
}

// apply maps value's definition state through the facts. Each mapping is
// monotone in the definition state, so solving definitions to a fixed point
// through it stays monotone.
func (f *facts) apply(value ssa.Value, state Value) Value {
	if _, nonNil := f.nonNil[value]; nonNil {
		return Value{State: NonNil}
	}
	if pos, checked := f.checkedNil[value]; checked {
		state.State = MayNil
		state.Guard = nil
		return state.withOrigin(Origin{Kind: CheckedNil, Pos: pos})
	}
	if state.State != NilWithError {
		return state
	}
	if origin, failed := f.failed[state.Guard]; failed {
		state.State = MayNil
		state.Guard = nil
		return state.withOrigin(origin)
	}
	if _, passed := f.passed[state.Guard]; passed {
		return Value{State: Unknown}
	}
	return state
}
