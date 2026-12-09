package nilability

import (
	"maps"

	"golang.org/x/tools/go/ssa"
)

// env holds what is known at one program point beyond each value's base
// state: refined values, guards known to have passed or failed, and bools
// known true or false. Each refinement maps states by a fixed monotone
// function, and join only raises, so iterating envs to a fixed point
// terminates.
type env struct {
	values map[ssa.Value]Value
	// passed holds guards known not to have failed.
	passed map[ssa.Value]struct{}
	// failed holds guards known to have failed, with the origin to add.
	failed map[ssa.Value]Origin
	bools map[ssa.Value]bool
}

func (e *env) clone() *env {
	return &env{
		values: maps.Clone(e.values),
		passed: maps.Clone(e.passed),
		failed: maps.Clone(e.failed),
		bools: maps.Clone(e.bools),
	}
}

func (e *env) set(value ssa.Value, state Value) {
	if e.values == nil {
		e.values = make(map[ssa.Value]Value)
	}
	e.values[value] = state
}

// pass records that guard did not fail.
func (e *env) pass(guard ssa.Value) {
	if _, failed := e.failed[guard]; failed {
		return
	}
	if e.passed == nil {
		e.passed = make(map[ssa.Value]struct{})
	}
	e.passed[guard] = struct{}{}
}

// fail records that guard failed.
func (e *env) fail(guard ssa.Value, origin Origin) {
	delete(e.passed, guard)
	if e.failed == nil {
		e.failed = make(map[ssa.Value]Origin)
	}
	if existing, found := e.failed[guard]; !found || compareOrigins(origin, existing) < 0 {
		e.failed[guard] = origin
	}
}

func (e *env) setBool(value ssa.Value, truth bool) {
	if e.bools == nil {
		e.bools = make(map[ssa.Value]bool)
	}
	e.bools[value] = truth
}

// applyGuards maps a NilWithError value through the env's guard knowledge:
// a passed guard makes it Unknown, a failed one MayNil.
func (e *env) applyGuards(value Value) Value {
	if value.State != NilWithError {
		return value
	}
	if origin, failed := e.failed[value.Guard]; failed {
		failedValue := value
		failedValue.State = MayNil
		failedValue.Guard = nil
		return failedValue.withOrigin(origin)
	}
	if _, passed := e.passed[value.Guard]; passed {
		return Value{State: Unknown}
	}
	return value
}

// joinEnvs returns the env at a merge of left and right. lookup returns a
// value's state in an env, so a value refined on one side joins with its
// state on the other.
func joinEnvs(left, right *env, lookup func(ssa.Value, *env) Value) *env {
	if left == nil {
		return right
	}
	if right == nil {
		return left
	}
	joined := &env{}
	for value := range left.values {
		joined.set(value, Join(lookup(value, left), lookup(value, right)))
	}
	for value := range right.values {
		if _, done := left.values[value]; !done {
			joined.set(value, Join(lookup(value, left), lookup(value, right)))
		}
	}
	for guard := range left.passed {
		if _, both := right.passed[guard]; both {
			joined.pass(guard)
		}
	}
	for guard, origin := range left.failed {
		joined.fail(guard, origin)
	}
	for guard, origin := range right.failed {
		joined.fail(guard, origin)
	}
	for value, truth := range left.bools {
		if other, found := right.bools[value]; found && other == truth {
			joined.setBool(value, truth)
		}
	}
	return joined
}

func (e *env) equal(other *env) bool {
	if e == nil || other == nil {
		return e == other
	}
	if len(e.values) != len(other.values) ||
		!maps.Equal(e.passed, other.passed) ||
		!maps.Equal(e.failed, other.failed) ||
		!maps.Equal(e.bools, other.bools) {
		return false
	}
	for value, state := range e.values {
		if otherState, found := other.values[value]; !found || !state.Equal(otherState) {
			return false
		}
	}
	return true
}
