package nilability

import (
	"go/token"
	"go/types"
	"slices"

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
		if !f.dominates(earlier.Block(), access.Block()) ||
			!f.sameKeyAt(key, access.Index) ||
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
			// The written key is compared with the earlier access's, which
			// precedes it, since the write need not precede the read.
			if f.sameKeyAt(key, update.Key) && f.sameMap(map_, update.Map) {
				stores = append(stores, update)
				return false
			}
			return true
		}
		if f.writesBetweenBy(earlier, access, writes) {
			return lazyRead{}, false
		}
		return f.lazyRegion(earlier, stores)
	}
	return lazyRead{}, false
}

// lazyRegion collects the blocks a path from earlier reaches without
// passing one of the stores or earlier's block again. A region over
// maxRepeatSpan blocks is not collected, since a path left out of it could
// bring the read a nil.
func (f *flow) lazyRegion(earlier ssa.Instruction, stores []*ssa.MapUpdate) (lazyRead, bool) {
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
	for len(pending) > 0 {
		block := pending[len(pending) - 1]
		pending = pending[:len(pending) - 1]
		if block == start || lazy.inRegion[block.Index] || f.rpo[block.Index] < 0 {
			continue
		}
		if len(lazy.inRegion) == maxRepeatSpan {
			return lazyRead{}, false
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
	return lazy, true
}

// lazyState is the state of a read after a lazy initialization: what one
// of the stores put there, or, on a path that passed none of them, what
// the earlier access gives where the path left a block. The facts on every
// edge of such a path hold of the earlier access's value, which nothing
// changed, so each edge keeps the more precise of what arrived and what
// its own facts give, as the found side of `!ok` does. A stored value
// defined before the earlier access is the same value at the read, so the
// read's facts about it hold too. It reports false when the region's
// states do not settle within the pass bound, and the read is then a
// plain one.
func (f *flow) lazyState(read *ssa.Lookup, lazy lazyRead, current *facts) (Value, bool) {
	joined := Value{}
	for _, store := range lazy.stores {
		stored := f.at(store.Value, store)
		if fresh, stale := f.dropStaleGuards(stored, store, read, lazy.overwrites); stale {
			joined = Join(joined, fresh)
			continue
		}
		if f.definedBefore(store.Value, lazy.earlier) {
			if here := f.lookup(store.Value, current); here.State < stored.State {
				stored = here
			}
		}
		joined = Join(joined, stored)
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
	settled := false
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
			settled = true
			break
		}
	}
	if !settled {
		return Value{}, false
	}
	joined = Join(joined, arriving[read.Block().Index])
	if lookup, isLookup := lazy.earlier.(*ssa.Lookup);
		isLookup && lookup.CommaOk && extractOf(lookup, 0) == nil {
		deep := f.deepState(f.deepRoot(read.X), read, current)
		joined = joinDeep(joined, deep)
		joined.deepParams |= deep.deepParams
	}
	return joined, true
}

// definedBefore reports whether value is defined where no path from
// earlier that does not pass earlier's block again defines it anew: it is
// not an instruction, or its block strictly dominates earlier's, or it
// comes first in earlier's block.
func (f *flow) definedBefore(value ssa.Value, earlier ssa.Instruction) bool {
	instruction, isInstruction := value.(ssa.Instruction)
	if !isInstruction || instruction.Block() == nil {
		return true
	}
	if instruction.Block() == earlier.Block() {
		return instructionIndex(instruction) < instructionIndex(earlier)
	}
	return f.dominates(instruction.Block(), earlier.Block())
}

// sameMap reports whether two map values are the same map: one SSA value,
// loads of the same field of the same object or of the same global, or
// plain reads of the same entry of the same map, the earlier preceding the
// later, with nothing between that could change that field, global or
// entry (divergence N24).
func (f *flow) sameMap(earlier, later ssa.Value) bool {
	for range maxForwarding {
		if earlier == later {
			return true
		}
		if load, isLoad := earlier.(*ssa.UnOp); isLoad && load.Op == token.MUL {
			return f.sameExpression(earlier, later, maxForwarding)
		}
		left, leftIsLookup := earlier.(*ssa.Lookup)
		right, rightIsLookup := later.(*ssa.Lookup)
		if !leftIsLookup || !rightIsLookup || left.CommaOk || right.CommaOk {
			return false
		}
		if _, isMap := left.X.Type().Underlying().(*types.Map); !isMap {
			return false
		}
		if !f.precedes(left, right) || !f.sameKeyAt(left.Index, right.Index) {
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
// pointers to unsafe.Pointer or is generic, or nested in a generic
// function, where a type parameter may stand for the other type.
func (f *flow) mayAliasMap(written, read ssa.Value) bool {
	return f.convertsToUnsafe() ||
		f.generic() ||
		types.Identical(written.Type().Underlying(), read.Type().Underlying())
}

// generic reports whether the function or one it is nested in has type
// parameters.
func (f *flow) generic() bool {
	for function := f.function; function != nil; function = function.Parent() {
		if function.TypeParams().Len() > 0 || len(function.TypeArgs()) > 0 {
			return true
		}
	}
	return false
}

// overwrites reports the earlier access and the writes of the entry: a
// path through one of them brings the read another value than a store's.
func (lazy lazyRead) overwrites(instruction ssa.Instruction) bool {
	if instruction == lazy.earlier {
		return true
	}
	update, isUpdate := instruction.(*ssa.MapUpdate)
	return isUpdate && slices.Contains(lazy.stores, update)
}
