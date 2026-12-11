package nilability

import (
	"slices"
	"go/token"
	"maps"

	"golang.org/x/tools/go/ssa"
)

// facts is what a program point learned from the branches, sinks and calls
// that dominate it. Facts are structural: they name values and guards, not
// states, so they are computed once by walking the dominator tree, and a
// value's state at a point is its definition's state mapped through them. A
// fact holds where what established it dominates, as the design note
// requires, and at a merge whose every incoming edge carries it.
type facts struct {
	nonNil map[ssa.Value]struct{}
	// checkedNil holds values compared equal to nil, with the comparison.
	checkedNil map[ssa.Value]token.Pos
	// passed holds error guards known not to have failed.
	passed map[ssa.Value]struct{}
	// failed holds error guards known to have failed, with the origin to add.
	failed map[ssa.Value]Origin
	// truth holds the observed value of bools, such as an ok result, with
	// where it was observed. A bool guard passes or fails by its polarity,
	// which is read here rather than recorded, since facts are computed
	// before guards.
	truth map[ssa.Value]truthFact
	// dead marks a point no execution reaches: past a dereference of a
	// non-interface value a comparison or model found nil, or on a branch
	// whose observed flags contradict every edge into their merge.
	dead bool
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
		truth: maps.Clone(f.truth),
		assumed: maps.Clone(f.assumed),
		dead: f.dead,
	}
}

// intersect keeps only the facts other holds too, as at a merge where
// either may have run. An assumption stays wherever its fact stays, since
// it may hold on either side.
func (f *facts) intersect(other *facts) {
	keep := func(present func(ssa.Value) bool, delete_ func(ssa.Value), values []ssa.Value) {
		for _, value := range values {
			if !present(value) {
				delete_(value)
			}
		}
	}
	keep(
		func(value ssa.Value) bool {
			_, found := other.nonNil[value]
			return found
		},
		func(value ssa.Value) {
			delete(f.nonNil, value)
		},
		slices.Collect(maps.Keys(f.nonNil)),
	)
	keep(
		func(value ssa.Value) bool {
			_, found := other.checkedNil[value]
			return found
		},
		func(value ssa.Value) {
			delete(f.checkedNil, value)
		},
		slices.Collect(maps.Keys(f.checkedNil)),
	)
	keep(
		func(value ssa.Value) bool {
			_, found := other.passed[value]
			return found
		},
		func(value ssa.Value) {
			delete(f.passed, value)
		},
		slices.Collect(maps.Keys(f.passed)),
	)
	keep(
		func(value ssa.Value) bool {
			_, found := other.failed[value]
			return found
		},
		func(value ssa.Value) {
			delete(f.failed, value)
		},
		slices.Collect(maps.Keys(f.failed)),
	)
	keep(
		func(value ssa.Value) bool {
			fact, found := other.truth[value]
			return found && fact.value == f.truth[value].value
		},
		func(value ssa.Value) {
			delete(f.truth, value)
		},
		slices.Collect(maps.Keys(f.truth)),
	)
	for value := range other.assumed {
		if _, checked := f.checkedNil[value]; checked {
			if f.assumed == nil {
				f.assumed = make(map[ssa.Value]struct{})
			}
			f.assumed[value] = struct{}{}
		}
	}
}

// overlay adds other's facts, each replacing what f says about the same
// value, as a later fact on a path does.
func (f *facts) overlay(other *facts) {
	f.dead = f.dead || other.dead
	for value := range other.nonNil {
		f.setNonNil(value)
	}
	for value, pos := range other.checkedNil {
		f.setCheckedNil(value, pos)
		if _, assumed := other.assumed[value]; assumed {
			if f.assumed == nil {
				f.assumed = make(map[ssa.Value]struct{})
			}
			f.assumed[value] = struct{}{}
		}
	}
	for guard := range other.passed {
		f.pass(guard)
	}
	for guard, origin := range other.failed {
		f.fail(guard, origin)
	}
	for value, fact := range other.truth {
		f.setTruth(value, fact.value, fact.pos)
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

// truthFact is the observed value of a bool and where it was observed.
type truthFact struct {
	value bool
	pos token.Pos
}

// setTruth records a bool's observed value.
func (f *facts) setTruth(value ssa.Value, truth bool, pos token.Pos) {
	if f.truth == nil {
		f.truth = make(map[ssa.Value]truthFact)
	}
	f.truth[value] = truthFact{value: truth, pos: pos}
}

// literal reports whether a guard is known to have passed or failed, and
// for a failed one the origin to add. A bool guard reads its observed
// value through its polarity, and a constant bool its value.
func (f *facts) literal(guard guardLiteral) (passed, failed bool, origin Origin) {
	truth, known := f.boolValue(guard.value)
	if known {
		if truth != guard.inverted {
			return true, false, Origin{}
		}
		return false, true, Origin{Kind: GuardFailed, Pos: f.truth[guard.value].pos}
	}
	if origin, failed := f.failed[guard.value]; failed {
		return false, true, origin
	}
	_, passed = f.passed[guard.value]
	return passed, false, Origin{}
}

// boolValue returns a bool guard's value where it is known: a constant, or
// an observed value.
func (f *facts) boolValue(value ssa.Value) (truth, known bool) {
	if constant, isConst := value.(*ssa.Const); isConst && isBoolConst(constant) {
		return constant.Value.String() == "true", true
	}
	fact, observed := f.truth[value]
	return fact.value, observed
}

// isBoolConst reports whether a constant is a bool constant.
func isBoolConst(constant *ssa.Const) bool {
	return constant.Value != nil && isBoolean(constant.Type())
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
		state.Guards = nil
		return state.withOrigin(Origin{Kind: CheckedNil, Pos: pos})
	}
	return f.applyGuards(state)
}

// applyGuards maps a NilWithError state through the facts about its
// guards alone.
func (f *facts) applyGuards(state Value) Value {
	if state.State != NilWithError {
		return state
	}
	// The value is nil only where one of its guards failed: a failed one
	// makes it MayNil, a passed one is dropped, and when all passed it is
	// Unknown, as a value whose guard was checked.
	remaining := make(guardSet, 0, len(state.Guards))
	for _, guard := range state.Guards {
		passed, failed, origin := f.literal(guard)
		if failed {
			state.State = MayNil
			state.Guards = nil
			return state.withOrigin(origin)
		}
		if !passed {
			remaining = append(remaining, guard)
		}
	}
	if len(remaining) == 0 {
		// What a parameter's collection holds is still unchecked.
		return Value{State: Unknown, deepParams: state.deepParams}
	}
	state.Guards = remaining
	return state
}
