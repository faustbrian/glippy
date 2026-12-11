package nilability

import (
	"go/types"

	"golang.org/x/tools/go/ssa"
)

// lazyRead is a plain map read after a lazy initialization of its entry,
// as `if _, ok := m[k]; !ok { m[k] = v }` or `if m[k] == nil { m[k] = v }`
// before `m[k]` (divergence N31): earlier is the nearest dominating access
// to the same entry, stores are the writes of the same entry between it
// and the read, and region lists, in reverse postorder, the blocks a path
// from earlier reaches without passing a store or earlier's block again.
type lazyRead struct {
	earlier ssa.Instruction
	stores []*ssa.MapUpdate
	region []*ssa.BasicBlock
	inRegion map[int]bool
	// passes holds the region blocks a path leaves without a store.
	passes map[int]bool
}

// lazyAccess finds the lazy initialization a plain map read follows: the
// nearest dominating access to the same entry, in another block, with
// nothing between that could change the entry but writes of it. Another
// map's writes count only when the map may be this one, of the same type.
func (f *flow) lazyAccess(access *ssa.Lookup, accesses []ssa.Instruction) (lazyRead, bool) {
	for index := len(accesses) - 1; index >= 0; index-- {
		earlier := accesses[index]
		map_, key := mapAccess(earlier)
		if !stableKey(key, access.Index) ||
			!f.dominates(earlier.Block(), access.Block()) ||
			!f.sameMap(map_, access.X) {
			continue
		}
		// Only the nearest such access is tried, as for a repeated read.
		if earlier.Block() == access.Block() {
			return lazyRead{}, false
		}
		var stores []*ssa.MapUpdate
		writes := func(instruction ssa.Instruction) bool {
			update, isUpdate := instruction.(*ssa.MapUpdate)
			if !isUpdate {
				return f.mayWriteAcross(instruction)
			}
			if !f.mayAliasMap(update.Map, access.X) {
				return false
			}
			if stableKey(update.Key, access.Index) && f.sameMap(map_, update.Map) {
				stores = append(stores, update)
				return false
			}
			return true
		}
		if f.writesBetweenBy(earlier, access, writes) {
			return lazyRead{}, false
		}
		return f.lazyRegion(earlier, stores), true
	}
	return lazyRead{}, false
}

// lazyRegion collects the blocks a path from earlier reaches without
// passing one of the stores or earlier's block again.
func (f *flow) lazyRegion(earlier ssa.Instruction, stores []*ssa.MapUpdate) lazyRead {
	lazy := lazyRead{
		earlier: earlier,
		stores: stores,
		inRegion: make(map[int]bool),
		passes: make(map[int]bool),
	}
	storing := make(map[int]bool, len(stores))
	for _, store := range stores {
		storing[store.Block().Index] = true
	}
	start := earlier.Block()
	pending := f.liveSuccessors(start, nil)
	for len(pending) > 0 && len(lazy.inRegion) < maxRepeatSpan {
		block := pending[len(pending) - 1]
		pending = pending[:len(pending) - 1]
		if block == start || lazy.inRegion[block.Index] || f.rpo[block.Index] < 0 {
			continue
		}
		lazy.inRegion[block.Index] = true
		if storing[block.Index] || f.ends[block.Index] < len(block.Instrs) {
			continue
		}
		lazy.passes[block.Index] = true
		pending = f.liveSuccessors(block, pending)
	}
	for _, block := range f.order {
		if lazy.inRegion[block.Index] {
			lazy.region = append(lazy.region, block)
		}
	}
	return lazy
}

// lazyState is the state of a read after a lazy initialization: what one
// of the stores put there, or, on a path that passed none of them, what
// the earlier access gives where the path left a block. The facts on every
// edge of such a path hold of the earlier access's value, which nothing
// changed, so each edge keeps the more precise of what arrived and what
// its own facts give, as the found side of `!ok` does.
func (f *flow) lazyState(read *ssa.Lookup, lazy lazyRead, current *facts) Value {
	joined := Value{}
	for _, store := range lazy.stores {
		joined = Join(joined, f.at(store.Value, store))
	}
	start := lazy.earlier.Block()
	arriving := make(map[int]Value, len(lazy.region))
	edge := func(pred *ssa.BasicBlock, index int) (Value, bool) {
		facts := f.exit[pred.Index][index]
		if facts == nil || facts.dead {
			return Value{}, false
		}
		state := f.repeatedState(lazy.earlier, facts)
		if pred == start {
			return state, true
		}
		if before := arriving[pred.Index]; before.State < state.State {
			state = before
		}
		return state, true
	}
	// The region's states only rise, as a loop in it is passed again, so
	// as many passes as it has blocks settle them.
	for range len(lazy.region) + 1 {
		changed := false
		for _, block := range lazy.region {
			state := Value{}
			for _, pred := range block.Preds {
				if pred != start && !lazy.passes[pred.Index] {
					continue
				}
				for index, successor := range pred.Succs {
					if successor != block || !f.live(pred, index) {
						continue
					}
					if value, taken := edge(pred, index); taken {
						state = Join(state, value)
					}
				}
			}
			if !state.Equal(arriving[block.Index]) {
				arriving[block.Index] = state
				changed = true
			}
		}
		if !changed {
			break
		}
	}
	joined = Join(joined, arriving[read.Block().Index])
	if lookup, isLookup := lazy.earlier.(*ssa.Lookup);
		isLookup && lookup.CommaOk && extractOf(lookup, 0) == nil {
		deep := f.deepState(f.deepRoot(read.X), read, current)
		joined = joinDeep(joined, deep)
		joined.deepParams |= deep.deepParams
	}
	return joined
}

// sameMap reports whether two map values are the same map: one SSA value,
// loads that read the same value, or plain reads of the same entry of the
// same map, the earlier preceding the later, with nothing between that
// could change that entry.
func (f *flow) sameMap(earlier, later ssa.Value) bool {
	for range maxForwarding {
		if earlier == later || f.canonical(earlier) == f.canonical(later) {
			return true
		}
		left, leftIsLookup := earlier.(*ssa.Lookup)
		right, rightIsLookup := later.(*ssa.Lookup)
		if !leftIsLookup || !rightIsLookup || left.CommaOk || right.CommaOk {
			return false
		}
		if _, isMap := left.X.Type().Underlying().(*types.Map); !isMap {
			return false
		}
		if !stableKey(left.Index, right.Index) || !f.precedes(left, right) {
			return false
		}
		writes := func(instruction ssa.Instruction) bool {
			if update, isUpdate := instruction.(*ssa.MapUpdate);
				isUpdate && !f.mayAliasMap(update.Map, left.X) {
				return false
			}
			return f.mayWriteAcross(instruction)
		}
		if f.writesBetweenBy(left, right, writes) {
			return false
		}
		earlier, later = left.X, right.X
	}
	return false
}

// mayAliasMap reports whether a write to one map may change another: maps
// of different types are different maps, unless the function converts
// pointers to unsafe.Pointer.
func (f *flow) mayAliasMap(written, read ssa.Value) bool {
	return f.convertsToUnsafe() ||
		types.Identical(written.Type().Underlying(), read.Type().Underlying())
}

// stableKey reports whether two map keys are the same key without a load
// between them: sameKey, leaving out separate loads of one global, which
// a write between could change.
func stableKey(left, right ssa.Value) bool {
	if !sameKey(left, right) {
		return false
	}
	if left == right {
		return true
	}
	_, leftIsLoad := left.(*ssa.UnOp)
	_, rightIsLoad := right.(*ssa.UnOp)
	return !leftIsLoad && !rightIsLoad
}
