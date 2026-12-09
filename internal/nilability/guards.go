package nilability

import (
	"slices"

	"golang.org/x/tools/go/ssa"
)

// guardSet is a value's alternative guards in a fixed order: each one,
// passed, proves the value non-nil. The first is the guard a NilWithError
// Value names.
type guardSet []ssa.Value

// computeGuards fixes each value's guard set from the program's structure
// before solving, so the Phi join never changes guard as operands rise from
// Bottom and stays monotone.
//
// A comma-ok result has its ok, and a conversion its operand's set. A Phi
// starts from every candidate and keeps those that every constraining edge
// agrees with: a guard Phi in the same block whose operand on the edge is in
// the edge operand's set, or a guard that strictly dominates the merge and is
// in that set itself. An edge constrains when its operand can be
// NilWithError and the edge's facts do not already settle it. Sets only
// shrink, so the passes reach the greatest fixed point and stop; a value
// whose set ends empty is MayNil wherever an operand may be nil.
func (f *flow) computeGuards() {
	for _, block := range f.order {
		for _, instruction := range block.Instrs {
			if extract, isExtract := instruction.(*ssa.Extract); isExtract {
				if guard := commaOkGuard(extract); guard != nil {
					f.guards[extract] = guardSet{guard}
				}
			}
		}
	}
	for changed := true; changed; {
		changed = false
		for _, block := range f.order {
			for _, instruction := range block.Instrs {
				value, isValue := instruction.(ssa.Value)
				if !isValue {
					continue
				}
				next, tracked := f.nextGuards(value)
				previous, had := f.guards[value]
				if !tracked || (had && slices.Equal(previous, next)) {
					continue
				}
				f.guards[value] = next
				changed = true
			}
		}
	}
}

// nextGuards recomputes one value's set from its operands' current sets. It
// reports false for a value that cannot be NilWithError.
func (f *flow) nextGuards(value ssa.Value) (guardSet, bool) {
	switch typed := value.(type) {
	case *ssa.ChangeType:
		return f.operandGuards(typed.X)
	case *ssa.ChangeInterface:
		return f.operandGuards(typed.X)
	case *ssa.Convert:
		return f.operandGuards(typed.X)
	case *ssa.Phi:
		return f.phiGuards(typed)
	}
	return nil, false
}

func (f *flow) operandGuards(operand ssa.Value) (guardSet, bool) {
	guards, tracked := f.guards[operand]
	return guards, tracked
}

// phiGuards narrows a Phi's candidates by its constraining edges.
func (f *flow) phiGuards(phi *ssa.Phi) (guardSet, bool) {
	initialized := f.narrowed[phi]
	var candidates guardSet
	if initialized {
		candidates = f.guards[phi]
	}
	block := phi.Block()
	seen := make(map[*ssa.BasicBlock]int)
	for index, edge := range phi.Edges {
		pred := block.Preds[index]
		occurrence := seen[pred]
		seen[pred]++
		edgeFacts := f.nthEdgeFacts(pred, block, occurrence)
		operand, tracked := f.guards[edge]
		if edgeFacts == nil || !tracked || edgeFacts.decided(edge, operand) {
			continue
		}
		if !initialized {
			candidates = f.phiCandidates(phi, operand)
			initialized = true
			f.narrowed[phi] = true
		}
		candidates = slices.DeleteFunc(
			slices.Clone(candidates),
			func(guard ssa.Value) bool {
				return !slices.Contains(operand, edgeGuard(guard, phi, index))
			},
		)
	}
	if !initialized {
		return nil, f.mayBeGuarded(phi)
	}
	return candidates, true
}

// phiCandidates returns a Phi's starting candidates: the other Phis of its
// block, then the guards of its first constraining operand that strictly
// dominate the merge. Every guard that survives narrowing is among them.
func (f *flow) phiCandidates(phi *ssa.Phi, first guardSet) guardSet {
	candidates := make(guardSet, 0)
	for _, instruction := range phi.Block().Instrs {
		other, isPhi := instruction.(*ssa.Phi)
		if !isPhi {
			break
		}
		if other != phi {
			candidates = append(candidates, other)
		}
	}
	for _, guard := range first {
		if f.guardDominates(guard, phi.Block()) && !slices.Contains(candidates, guard) {
			candidates = append(candidates, guard)
		}
	}
	return candidates
}

// mayBeGuarded reports whether any operand of a Phi can be NilWithError, so
// the Phi is tracked even before an edge constrains it.
func (f *flow) mayBeGuarded(phi *ssa.Phi) bool {
	for _, edge := range phi.Edges {
		if _, tracked := f.guards[edge]; tracked {
			return true
		}
	}
	return false
}

// edgeGuard returns what guard is on edge index of phi: a guard Phi of the
// same block is its operand there, and any other guard is itself.
func edgeGuard(guard ssa.Value, phi *ssa.Phi, index int) ssa.Value {
	if guardPhi, isPhi := guard.(*ssa.Phi); isPhi && guardPhi.Block() == phi.Block() {
		return guardPhi.Edges[index]
	}
	return guard
}

// commaOkGuard returns the ok guarding result 0 of a comma-ok map read or
// type assertion, or nil.
func commaOkGuard(extract *ssa.Extract) ssa.Value {
	if extract.Index != 0 {
		return nil
	}
	switch tuple := extract.Tuple.(type) {
	case *ssa.Lookup:
		if tuple.CommaOk {
			return extractOf(tuple, 1)
		}
	case *ssa.TypeAssert:
		if tuple.CommaOk {
			return extractOf(tuple, 1)
		}
	}
	return nil
}

// joinPhi joins a Phi's operands, each under the facts on its own edge.
// When the operands are NilWithError on some edges and NonNil, Unknown or
// Bottom on the rest, the join is NilWithError under the Phi's fixed guard
// set, provided each guarded operand agrees with every guard in it; anything
// else that may be nil makes the Phi MayNil.
func (f *flow) joinPhi(phi *ssa.Phi) Value {
	joined := Value{}
	guards := f.guards[phi]
	consistent, guarded, mayNil := len(guards) > 0, false, false
	block := phi.Block()
	seen := make(map[*ssa.BasicBlock]int)
	for index, edge := range phi.Edges {
		pred := block.Preds[index]
		occurrence := seen[pred]
		seen[pred]++
		edgeFacts := f.nthEdgeFacts(pred, block, occurrence)
		if edgeFacts == nil {
			continue
		}
		state := f.lookup(edge, edgeFacts)
		switch state.State {
		case NilWithError:
			// Guard sets are fixed so that this holds; the check keeps a
			// mismatch from being reported as guarded.
			guarded = true
			operand := f.guards[edge]
			for _, guard := range guards {
				consistent = consistent &&
					slices.Contains(operand, edgeGuard(guard, phi, index))
			}
		case MayNil:
			mayNil = true
		}
		joined = Join(joined, state)
	}
	if mayNil || !guarded {
		return joined
	}
	if consistent {
		joined.State, joined.Guard = NilWithError, guards[0]
	} else {
		joined.State, joined.Guard = MayNil, nil
	}
	return joined
}
