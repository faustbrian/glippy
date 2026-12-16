package nilability

import (
	"slices"
	"go/constant"
	"go/token"
	"go/types"
	"maps"

	"golang.org/x/tools/go/ssa"
)

// Callee is what the flow analysis knows about the target of a call.
type Callee struct {
	// Summary is the callee's summary after contract and model precedence.
	Summary Summary
	// Object is the called function, for origins and explanations; it is nil
	// for an anonymous function.
	Object *types.Func
}

// Resolver finds the summary of a call's target. It reports false when the
// target is unknown, such as a call of a function value, so the call's
// results are Unknown and its parameters have no demands.
type Resolver interface {
	Resolve(call *ssa.CallCommon) (Callee, bool)
}

// maxSolvePasses bounds the passes over a function's blocks while solving
// definitions. The lattice has finite height, so this only stops a defect
// from hanging a run; a function that reaches it is treated as not analyzed.
const maxSolvePasses = 128

// flow is the flow-sensitive analysis of one SSA function. Facts from
// branches and sinks are computed once by walking the dominator tree of a
// private view of the CFG; definitions are then solved to a least fixed
// point through those facts, from Bottom. The shared SSA function is never
// changed.
type flow struct {
	// guardedReads holds, for a comma-ok read whose collection also holds
	// a written value that may be nil, its ok guard and that value: where
	// ok passed, only the written value can make the read nil
	// (DEVELOP-7202).
	guardedReads map[ssa.Value]guardedRead
	// fieldEffectCalls caches the calls whose callee has field effects,
	// each resolved once, and effectsAt the call each load reads.
	fieldEffectCalls *[]effectCall
	effectsAt map[effectKey]foundEffect
	// alwaysReachedBlocks caches alwaysReached by block index.
	alwaysReachedBlocks map[int]bool
	// copies caches, by local, the whole store that makes it a copy of a
	// struct value, nil for a local that is not one.
	copies map[*ssa.Alloc]*ssa.Store
	// merges caches nearestMerge by block.
	merges map[*ssa.BasicBlock]*ssa.BasicBlock
	// stale caches redefinedBetween.
	stale map[staleKey]bool
	function *ssa.Function
	resolver Resolver
	// defs holds the state of each instruction value at its definition.
	defs map[ssa.Value]Value
	// order lists the reachable blocks in reverse postorder.
	order []*ssa.BasicBlock
	// idom holds each reachable block's immediate dominator by block index,
	// itself for the entry and -1 for unreachable blocks.
	idom []int
	rpo []int
	// entry holds each reachable block's facts on entry, and exit the facts
	// on each outgoing edge, by block index and successor index.
	entry []*facts
	exit [][]*facts
	// guards holds the guard each value carries when it is NilWithError,
	// fixed from the program's structure before solving.
	guards map[ssa.Value]guardSet
	// guardsTop holds values whose guard did not settle or outgrew
	// maxGuards; they carry no guard from then on, so assigning guards
	// stays monotone.
	guardsTop map[ssa.Value]bool
	// flags holds each block's bool Phis that take a constant on some
	// edge, computed on first use.
	flags map[*ssa.BasicBlock][]*ssa.Phi
	// narrowing is set while a Phi is joined over its feasible edges, so
	// its operands, which may be the Phi itself on a back edge, are looked
	// up without narrowing again.
	narrowing bool
	// correlating counts the nested correlated joins of the use being
	// answered, and correlations what is left of that use's budget.
	correlating, correlations int
	// copying holds the arrays whose copied elements are being read, so a
	// cycle of whole-array copies ends.
	copying map[deepKey]bool
	// valueReceivers memoizes dynamicValueReceiver by call.
	valueReceivers map[ssa.Instruction]ssa.Value
	// conditionOrigin, when its Kind is set, is the origin a nil fact gets
	// while a callee's conditions apply.
	conditionOrigin Origin
	// untrusted is set while conditions apply that may not hold where the
	// call returns, so they refine but contradict nothing: a discarded
	// assertion's, which continues when it fails, an inferred one, which
	// may rest on such an assertion, and a conditional one (N37).
	untrusted bool
	// exceeded reports that solving hit maxSolvePasses.
	exceeded bool
	params map[*ssa.Parameter]int
	// ends holds, by block index, how many of the block's instructions run:
	// a call that a library model marks as never returning ends the block.
	ends []int
	// rangeKeys holds map reads keyed by ranging over the same map.
	rangeKeys map[*ssa.Lookup]struct{}
	// repeats maps a map read to an earlier read of, or write to, the same
	// map with the same key that it repeats.
	repeats map[*ssa.Lookup]ssa.Instruction
	// lazyReads maps a map read that repeats no single access to the lazy
	// initialization of its entry it follows (divergence N31).
	lazyReads map[*ssa.Lookup]lazyRead
	// fieldSources maps a load of a struct field to the value it reads:
	// the value an earlier store put there, or an earlier load's, when
	// nothing that could change the field runs between (divergence N11).
	fieldSources map[*ssa.UnOp]ssa.Value
	// zeroFields maps a load of a struct field to the allocation whose
	// field it reads when nothing set that field since the allocation.
	zeroFields map[*ssa.UnOp]*ssa.Alloc
	// fieldLeftNil maps a load of a struct field to the may-leave-nil call
	// that last wrote it, as `json.Unmarshal(b, &c.f)` does (DEVELOP-7796).
	fieldLeftNil map[*ssa.UnOp]*ssa.Call
	// leftNilFieldCalls lists, in order, the may-leave-nil calls that take
	// a struct field's address (DEVELOP-7808).
	leftNilFieldCalls []*ssa.Call
	// fieldAccesses lists the field stores and loads in reverse postorder,
	// and returnEscapes remembers which allocations escape other than by
	// being returned, for the shapes of returned results.
	fieldAccesses []ssa.Instruction
	// fieldReassigned holds field loads that only stores to the same field
	// may have changed since an earlier access, as in a loop that sets it
	// for its next iteration, with the values that may reach them.
	fieldReassigned map[*ssa.UnOp][]reachingValue
	returnEscapes *escapeMemo
	// escapes is fieldEscapes's memo.
	escapes *escapeMemo
	// confinements holds, by root allocation, the confinement of its
	// object, or nil when it is not confined.
	confinements map[*ssa.Alloc]*confinement
	// unsafe reports, once unsafeKnown, whether the function converts a
	// value to unsafe.Pointer.
	unsafe, unsafeKnown bool
	// globalReassigned holds loads of a package variable that only direct
	// stores to it may have changed since an earlier access, as after a
	// lazy initialization, with the values that may reach them: the
	// earlier store's, if the earlier access is a store, and each store's
	// between.
	globalReassigned map[*ssa.UnOp][]reachingValue
	// locals maps a load of an address-taken local to what it reads
	// (divergence N9).
	locals map[*ssa.UnOp]localSource
	// writes maps a collection root to the values stored into its
	// elements, and elements maps an element load to the value an earlier
	// store to or load of the same root and constant index gives it.
	writes map[deepKey][]deepWrite
	appended map[deepKey]deepKey
	elements map[*ssa.UnOp]elementSource
	// slotSources maps a load from a constant index of a local array to
	// the value the slot's one store put there.
	slotSources map[*ssa.UnOp]ssa.Value
	// nilChecked memoizes elementsCheckedNil.
	nilChecked map[deepKey]bool
	// captured maps a load of a variable a function literal captures to
	// what it reads, where the literal or the call that runs it decides it.
	captured map[*ssa.UnOp]capturedSource
}

func newFlow(function *ssa.Function, resolver Resolver) *flow {
	f := &flow{
		function: function,
		resolver: resolver,
		defs: make(map[ssa.Value]Value),
		guards: make(map[ssa.Value]guardSet),
		guardsTop: make(map[ssa.Value]bool),
		entry: make([]*facts, len(function.Blocks)),
		exit: make([][]*facts, len(function.Blocks)),
		params: make(map[*ssa.Parameter]int, len(function.Params)),
		returnEscapes: newEscapeMemo(true),
	}
	offset := 0
	if function.Signature.Recv() != nil {
		offset = 1
	}
	for index, param := range function.Params {
		f.params[param] = index - offset
	}
	f.returnEscapes.flow = f
	if len(function.Blocks) == 0 {
		return f
	}
	f.ends = make([]int, len(function.Blocks))
	for _, block := range function.Blocks {
		f.ends[block.Index] = f.blockEnd(block)
	}
	f.rangeKeys = rangeKeyLookups(function)
	f.order = f.reversePostorder()
	f.dominators()
	f.repeats = f.repeatedLookups()
	f.fieldSources = f.localFieldSources()
	f.locals = f.localSources()
	// Slot sources come first: an appended array's root may be read
	// through a slot.
	f.slotSources = f.localSlotSources()
	f.appended = f.appendedArrays()
	f.writes = f.deepWrites()
	f.elements = f.elementSources()
	f.captured = f.capturedSources()
	f.computeFacts()
	f.computeGuards()
	f.solve()
	return f
}

// live reports whether the edge from block to its successor number index is
// taken in the private CFG: a block that ends in a call that never returns
// has no successors there.
func (f *flow) live(block *ssa.BasicBlock, index int) bool {
	return index < len(block.Succs) && f.ends[block.Index] == len(block.Instrs)
}

// blockEnd returns how many of a block's instructions run: all of them, or
// those up to and including the first call a library model marks as never
// returning, such as an interface call to testing.TB.Fatal. The shared SSA
// function is not changed; only this private view of it ends there.
func (f *flow) blockEnd(block *ssa.BasicBlock) int {
	for index, instruction := range block.Instrs {
		call, isCall := instruction.(*ssa.Call)
		if !isCall {
			continue
		}
		if callee, known := f.resolver.Resolve(&call.Call);
			known && callee.Summary.NoReturn {
			return index + 1
		}
	}
	return len(block.Instrs)
}

// instructions returns the instructions of a block that run.
func (f *flow) instructions(block *ssa.BasicBlock) []ssa.Instruction {
	return block.Instrs[:f.ends[block.Index]]
}

// reversePostorder lists the blocks reachable over live edges.
func (f *flow) reversePostorder() []*ssa.BasicBlock {
	visited := make([]bool, len(f.function.Blocks))
	postorder := make([]*ssa.BasicBlock, 0, len(f.function.Blocks))
	type frame struct {
		block *ssa.BasicBlock
		next int
	}
	stack := []frame{{block: f.function.Blocks[0]}}
	visited[0] = true
	for len(stack) > 0 {
		top := &stack[len(stack) - 1]
		if top.next < len(top.block.Succs) {
			index := top.next
			top.next++
			successor := top.block.Succs[index]
			if f.live(top.block, index) && !visited[successor.Index] {
				visited[successor.Index] = true
				stack = append(stack, frame{block: successor})
			}
			continue
		}
		postorder = append(postorder, top.block)
		stack = stack[:len(stack) - 1]
	}
	order := make([]*ssa.BasicBlock, len(postorder))
	for index, block := range postorder {
		order[len(postorder) - 1 - index] = block
	}
	return order
}

// livePreds lists the reachable predecessors with a live edge into block,
// once per edge.
func (f *flow) livePreds(block *ssa.BasicBlock) []*ssa.BasicBlock {
	preds := make([]*ssa.BasicBlock, 0, len(block.Preds))
	seen := make(map[*ssa.BasicBlock]bool, len(block.Preds))
	for _, pred := range block.Preds {
		if f.rpo[pred.Index] < 0 || seen[pred] {
			continue
		}
		seen[pred] = true
		for index, successor := range pred.Succs {
			if successor == block && f.live(pred, index) {
				preds = append(preds, pred)
			}
		}
	}
	return preds
}

// dominators computes the private CFG's dominator tree with the iterative
// algorithm of Cooper, Harvey and Kennedy.
func (f *flow) dominators() {
	f.rpo = make([]int, len(f.function.Blocks))
	f.idom = make([]int, len(f.function.Blocks))
	for index := range f.rpo {
		f.rpo[index], f.idom[index] = -1, -1
	}
	for index, block := range f.order {
		f.rpo[block.Index] = index
	}
	f.idom[0] = 0
	intersect := func(left, right int) int {
		for left != right {
			for f.rpo[left] > f.rpo[right] {
				left = f.idom[left]
			}
			for f.rpo[right] > f.rpo[left] {
				right = f.idom[right]
			}
		}
		return left
	}
	for changed := true; changed; {
		changed = false
		for _, block := range f.order[1:] {
			candidate := -1
			for _, pred := range f.livePreds(block) {
				switch {
				case f.idom[pred.Index] < 0:
				case candidate < 0:
					candidate = pred.Index
				default:
					candidate = intersect(pred.Index, candidate)
				}
			}
			if candidate != f.idom[block.Index] {
				f.idom[block.Index] = candidate
				changed = true
			}
		}
	}
}

// repeatedLookups maps each map read to the nearest earlier read of, or
// write to, the same map with the same key that dominates it, when nothing
// that could change the map or the key runs on any path between the two
// (divergence N17). The later read then gives the earlier read's value, or
// the value written.
func (f *flow) repeatedLookups() map[*ssa.Lookup]ssa.Instruction {
	repeats := make(map[*ssa.Lookup]ssa.Instruction)
	f.lazyReads = make(map[*ssa.Lookup]lazyRead)
	var accesses []ssa.Instruction
	for _, block := range f.order {
		for _, instruction := range f.instructions(block) {
			switch access := instruction.(type) {
			case *ssa.MapUpdate:
				if _, isPhi := access.Map.(*ssa.Phi); !isPhi {
					accesses = append(accesses, access)
				}
			case *ssa.Lookup:
				if _, isMap := access.X.Type().Underlying().(*types.Map); !isMap {
					continue
				}
				if _, isPhi := access.X.(*ssa.Phi); isPhi {
					continue
				}
				earlier, repeated := f.repeatedAccess(access, accesses)
				if !access.CommaOk {
					if repeated {
						repeats[access] = earlier
					} else if lazy, found := f.lazyAccess(access, accesses);
						found {
						f.lazyReads[access] = lazy
					}
					accesses = append(accesses, access)
					continue
				}
				// A comma-ok read whose ok is checked is what a later plain
				// read of the same key finds, nil where the ok is false,
				// unless it only repeats an earlier access, which then stays
				// the more precise source.
				if guard := extractOf(access, 1);
					!repeated && guard != nil && hasUses(guard) {
					accesses = append(accesses, access)
				}
			}
		}
	}
	return repeats
}

// repeatedAccess finds the nearest earlier access to the same map and key
// that dominates a read, with nothing between that could write the map.
func (f *flow) repeatedAccess(
	access *ssa.Lookup,
	accesses []ssa.Instruction,
) (ssa.Instruction, bool) {
	for index := len(accesses) - 1; index >= 0; index-- {
		earlier := accesses[index]
		map_, key := mapAccess(earlier)
		if !f.dominates(earlier.Block(), access.Block()) ||
			!f.sameKeyAt(key, access.Index) ||
			!f.sameMap(map_, access.X) {
			continue
		}
		// Only the nearest such access is tried. A key or map loaded anew
		// is the same only with nothing between its loads that could
		// change what they read, which sameKeyAt and sameMap check.
		if f.writesBetweenBy(earlier, access, f.mayWriteAcross) {
			return nil, false
		}
		return earlier, true
	}
	return nil, false
}

// repeatedState returns the state a repeated map read gives: the earlier
// read's state, or the state of the value written.
func (f *flow) repeatedState(earlier ssa.Instruction, current *facts) Value {
	if update, isUpdate := earlier.(*ssa.MapUpdate); isUpdate {
		return f.lookup(update.Value, current)
	}
	lookup := earlier.(*ssa.Lookup)
	if lookup.CommaOk {
		// What the comma-ok read found, with what the function knows of
		// its value here: nil only where its ok is false.
		if value := extractOf(lookup, 0); value != nil {
			return f.lookup(value, current)
		}
		return current.applyGuards(
			f.guarded(lookup, Origin{Kind: MapMiss, Pos: lookup.Pos()}),
		)
	}
	return f.lookup(lookup, current)
}

func mapAccess(instruction ssa.Instruction) (ssa.Value, ssa.Value) {
	if update, isUpdate := instruction.(*ssa.MapUpdate); isUpdate {
		return update.Map, update.Key
	}
	lookup := instruction.(*ssa.Lookup)
	return lookup.X, lookup.Index
}

// sameKeyAt reports whether two map keys, the earlier used first, are the
// same key: equal constants, or the same value of a type whose values equal
// themselves, which sameExpression decides (divergence N24). A constant is
// never NaN, so constants of any type compare.
func (f *flow) sameKeyAt(left, right ssa.Value) bool {
	// A key converted to an interface, as for a map keyed by any, is the
	// same key when the converted values are; SSA converts it anew for
	// each read.
	leftMake, leftIsMake := left.(*ssa.MakeInterface)
	rightMake, rightIsMake := right.(*ssa.MakeInterface)
	if leftIsMake || rightIsMake {
		return leftIsMake &&
			rightIsMake &&
			types.Identical(left.Type(), right.Type()) &&
			types.Identical(leftMake.X.Type(), rightMake.X.Type()) &&
			f.sameKeyAt(leftMake.X, rightMake.X)
	}
	leftConst, leftIsConst := left.(*ssa.Const)
	rightConst, rightIsConst := right.(*ssa.Const)
	if leftIsConst || rightIsConst {
		return leftIsConst &&
			rightIsConst &&
			leftConst.Value != nil &&
			rightConst.Value != nil &&
			types.Identical(leftConst.Type(), rightConst.Type()) &&
			constant.Compare(leftConst.Value, token.EQL, rightConst.Value)
	}
	return reflexiveKey(left.Type()) && f.sameExpression(left, right, maxForwarding)
}

// sameExpression reports whether two values, the earlier computed first,
// are equal: one SSA value, equal constants, or the same pure expression
// of equal operands. Pure are arithmetic, a conversion of a basic value, a
// field of a struct value, the address of the same field of the same
// object, and len or cap of a value whose length is fixed. A load of the
// same field of the same object or of the same global, a conversion of
// another value, as of a slice, which reads its elements, and len of a map
// count only with nothing between the two that could change what they
// read. A call, as of a function that may return another value each time,
// is never equal.
func (f *flow) sameExpression(left, right ssa.Value, depth int) bool {
	if left == right {
		return true
	}
	if depth == 0 || !types.Identical(left.Type(), right.Type()) {
		return false
	}
	depth--
	switch left := left.(type) {
	case *ssa.Const:
		right, isConst := right.(*ssa.Const)
		if !isConst {
			return false
		}
		if left.Value == nil || right.Value == nil {
			// The zero value of the type, as a nil slice is.
			return left.Value == nil && right.Value == nil
		}
		return constant.Compare(left.Value, token.EQL, right.Value)
	case *ssa.BinOp:
		right, isBinOp := right.(*ssa.BinOp)
		return isBinOp &&
			left.Op == right.Op &&
			f.sameExpression(left.X, right.X, depth) &&
			f.sameExpression(left.Y, right.Y, depth)
	case *ssa.UnOp:
		right, isUnOp := right.(*ssa.UnOp)
		switch {
		case !isUnOp || left.Op != right.Op || left.Op == token.ARROW:
			return false
		case left.Op == token.MUL:
			return f.sameLoad(left, right, depth)
		}
		return f.sameExpression(left.X, right.X, depth)
	case *ssa.ChangeType:
		right, isChange := right.(*ssa.ChangeType)
		return isChange && f.sameExpression(left.X, right.X, depth)
	case *ssa.Convert:
		right, isConvert := right.(*ssa.Convert)
		if !isConvert ||
			!types.Identical(left.X.Type(), right.X.Type()) ||
			!f.sameExpression(left.X, right.X, depth) {
			return false
		}
		// Only a basic value converts without reading memory; a slice's
		// elements, or a type parameter's, which may be a slice, are read.
		if _, isBasic := left.X.Type().Underlying().(*types.Basic); isBasic {
			return true
		}
		return f.unchangedBetween(left, right, f.mayWriteMemory)
	case *ssa.FieldAddr:
		right, isField := right.(*ssa.FieldAddr)
		return isField &&
			left.Field == right.Field &&
			f.sameExpression(left.X, right.X, depth)
	case *ssa.Field:
		right, isField := right.(*ssa.Field)
		return isField &&
			left.Field == right.Field &&
			f.sameExpression(left.X, right.X, depth)
	case *ssa.Call:
		right, isCall := right.(*ssa.Call)
		return isCall && f.sameLength(left, right, depth)
	}
	return false
}

// sameLength reports whether two calls are len or cap of the same value.
// A slice's, string's or array's length is fixed by its value, a map's
// holds with no write between, and a channel's, or a type parameter's,
// which may be a channel, may change at any time.
func (f *flow) sameLength(left, right *ssa.Call, depth int) bool {
	builtin, isBuiltin := left.Call.Value.(*ssa.Builtin)
	if !isBuiltin ||
		builtin.Name() != "len" && builtin.Name() != "cap" ||
		len(left.Call.Args) != 1 ||
		len(right.Call.Args) != 1 {
		return false
	}
	other, isBuiltin := right.Call.Value.(*ssa.Builtin)
	if !isBuiltin ||
		other.Name() != builtin.Name() ||
		!f.sameExpression(left.Call.Args[0], right.Call.Args[0], depth) {
		return false
	}
	switch left.Call.Args[0].Type().Underlying().(type) {
	case *types.Basic, *types.Slice, *types.Array, *types.Pointer:
		return true
	case *types.Map:
		return f.unchangedBetween(left, right, f.mayWriteAcross)
	}
	// A channel, or a type parameter, which may be one.
	return false
}

// sameLoad reports whether two loads read the same value: the same global,
// or the same field of the same object, with nothing between the two loads
// that could change it. A write to a map changes neither.
func (f *flow) sameLoad(left, right *ssa.UnOp, depth int) bool {
	switch address := left.X.(type) {
	case *ssa.Global:
		return right.X == address &&
			f.unchangedBetween(left, right, f.globalWrites(address))
	case *ssa.FieldAddr:
		other, isField := right.X.(*ssa.FieldAddr)
		if !isField ||
			other.Field != address.Field ||
			!types.Identical(other.X.Type(), address.X.Type()) ||
			!f.sameExpression(address.X, other.X, depth) {
			return false
		}
		// Repeats are found before loads are forwarded, so the base and
		// the stores' targets are compared as they are, which is the
		// conservative side of the forwarding's resolved comparison.
		identity := func(value ssa.Value) ssa.Value {
			return value
		}
		fieldWrites := f.fieldWrites(address, address.X, identity)
		writes := func(instruction ssa.Instruction) bool {
			// An object allocated after the earlier load is another
			// object than the one it read through, which was there before.
			if store, isStore := instruction.(*ssa.Store); isStore {
				target, isField := store.Addr.(*ssa.FieldAddr)
				if isField {
					allocation, isAlloc := target.X.(*ssa.Alloc)
					if isAlloc && f.precedes(left, allocation) {
						return false
					}
				}
			}
			return fieldWrites(instruction)
		}
		return f.unchangedBetween(left, right, writes)
	}
	return false
}

// unchangedBetween reports whether earlier runs before later on every path
// to it and nothing mayWrite counts runs between them.
func (f *flow) unchangedBetween(
	earlier, later ssa.Instruction,
	mayWrite func(ssa.Instruction) bool,
) bool {
	return f.precedes(earlier, later) && !f.writesBetweenBy(earlier, later, mayWrite)
}

// precedes reports whether from runs before to on every path to to: it
// comes first in the same block, or its block dominates to's.
func (f *flow) precedes(from, to ssa.Instruction) bool {
	if from.Block() == to.Block() {
		return instructionIndex(from) < instructionIndex(to)
	}
	return f.dominates(from.Block(), to.Block())
}

func instructionIndex(instruction ssa.Instruction) int {
	for index, candidate := range instruction.Block().Instrs {
		if candidate == instruction {
			return index
		}
	}
	return -1
}

// maxRepeatSpan bounds how many blocks writesBetweenBy walks between two map
// accesses; a longer span counts as written, so a read far from the access
// it would repeat stays a fresh read.
const maxRepeatSpan = 256

// writesBetweenBy reports whether an instruction mayWrite counts may run
// after from and before to, where from runs before to on every path to it.
// A path that comes back through from's block runs from again, so only
// blocks reachable from from's block without passing it again, and reaching
// to's block, count whole; from's block counts after from and to's block
// before to, or whole when a path returns to it without passing from.
func (f *flow) writesBetweenBy(from, to ssa.Instruction, mayWrite func(ssa.Instruction) bool) bool {
	fromBlock, toBlock := from.Block(), to.Block()
	writes := func(block *ssa.BasicBlock, start, end int) bool {
		for _, instruction := range
			f.instructions(
				block,
			)[min(start, f.ends[block.Index]):min(end, f.ends[block.Index])] {
			if mayWrite(instruction) {
				return true
			}
		}
		return false
	}
	start, end := instructionIndex(from) + 1, instructionIndex(to)
	if fromBlock == toBlock {
		// from runs before to on every path, so in one block it comes
		// first; anything else counts as a write rather than slicing past.
		return start > end || writes(fromBlock, start, end)
	}
	// Every block that reaches to's block without passing from's block is
	// dominated by from's block, since to's block is, so walking back from
	// to's block and stopping at from's finds exactly the blocks between.
	between := make(map[int]bool)
	pending := []*ssa.BasicBlock{toBlock}
	for len(pending) > 0 {
		block := pending[len(pending) - 1]
		pending = pending[:len(pending) - 1]
		for _, pred := range block.Preds {
			if pred == fromBlock ||
				between[pred.Index] ||
				f.rpo[pred.Index] < 0 ||
				f.ends[pred.Index] < len(pred.Instrs) {
				continue
			}
			if len(between) == maxRepeatSpan {
				return true
			}
			between[pred.Index] = true
			pending = append(pending, pred)
		}
	}
	for index := range between {
		if writes(f.function.Blocks[index], 0, len(f.function.Blocks[index].Instrs)) {
			return true
		}
	}
	return writes(fromBlock, start, len(fromBlock.Instrs)) ||
		!between[toBlock.Index] && writes(toBlock, 0, end)
}

// guardFailsOn reports whether a guard fails on an edge: an error that is
// non-nil there, or not yet solved, or a bool whose value there fails it by
// its polarity.
func (f *flow) guardFailsOn(guard guardLiteral, edgeFacts *facts) bool {
	if _, failed, _ := edgeFacts.literal(guard); failed {
		return true
	}
	if isBoolean(guard.value.Type()) || !nilCapable(guard.value.Type()) {
		return false
	}
	// Bottom counts too: an operand defined later in the visiting order
	// rises to its final state, and failing it keeps the join monotone. At
	// the fixed point Bottom marks only code that is not reached.
	state := f.lookup(guard.value, edgeFacts).State
	return state == Bottom || state == NonNil
}

// knownNonNil reports whether a value is non-nil by its definition alone:
// an allocation, a conversion to an interface, a non-nil constant, a call
// whose single result is summarized as non-nil, or a read of a package
// variable whose state is non-nil. Edge conditions are fixed
// before the flow is solved, so they cannot use solved states.
func (f *flow) knownNonNil(value ssa.Value) bool {
	switch value := value.(type) {
	case *ssa.Alloc,
		*ssa.MakeMap,
		*ssa.MakeChan,
		*ssa.MakeClosure,
		*ssa.MakeSlice,
		*ssa.MakeInterface:
		return true
	case *ssa.Const:
		return !value.IsNil()
	case *ssa.ChangeInterface:
		return f.knownNonNil(value.X)
	case *ssa.Call:
		// A call whose declared or inferred single result is non-nil, such
		// as errors.New or fmt.Errorf.
		callee, known := f.resolver.Resolve(&value.Call)
		return known &&
			len(callee.Summary.Results) == 1 &&
			callee.Summary.Results[0].State == ResultNonNil
	case *ssa.UnOp:
		global, isGlobal := value.X.(*ssa.Global)
		if value.Op != token.MUL || !isGlobal {
			return false
		}
		if globals, resolves := f.resolver.(globalResolver); resolves {
			state, known := globals.GlobalState(global)
			return known && state.State == NonNil
		}
	}
	return false
}

// knownNil reports whether a value is the nil constant, through
// conversions between interfaces and named types, or carries a dominating
// nil fact here: a comparison with nil or a nil assertion, on it or on the
// value a forwarded load reads. An interface holding a typed nil pointer is
// not nil.
func (f *flow) knownNil(value ssa.Value, current *facts) bool {
	for range maxForwarding {
		if _, checked := current.checkedNil[value]; checked {
			return true
		}
		switch converted := value.(type) {
		case *ssa.ChangeInterface:
			value = converted.X
		case *ssa.ChangeType:
			value = converted.X
		case *ssa.Const:
			return converted.IsNil()
		default:
			canonical := f.canonical(value)
			if canonical == value {
				return false
			}
			value = canonical
		}
	}
	return false
}

// mayWrite reports whether an instruction could change a map or a global.
func mayWrite(instruction ssa.Instruction) bool {
	switch instruction := instruction.(type) {
	case *ssa.MapUpdate,
		*ssa.Store,
		*ssa.Go,
		*ssa.Defer,
		*ssa.RunDefers,
		*ssa.Send,
		*ssa.Select:
		// RunDefers runs the deferred calls, which can write too.
		return true
	case *ssa.UnOp:
		return instruction.Op == token.ARROW
	case *ssa.Call:
		builtin, isBuiltin := instruction.Call.Value.(*ssa.Builtin)
		return !isBuiltin || (builtin.Name() != "len" && builtin.Name() != "cap")
	}
	return false
}

// mayWriteMemory reports whether instruction could change memory a slice
// points into: any store, or what mayWriteAcross counts.
func (f *flow) mayWriteMemory(instruction ssa.Instruction) bool {
	if _, isStore := instruction.(*ssa.Store); isStore {
		return true
	}
	return f.mayWriteAcross(instruction)
}

// mayWriteAcross reports whether instruction could change a map or a
// global key between two reads: a map write, a store other than into a
// local allocation, a call other than len,
// cap and a static call of a function declared to write nothing its caller
// can reach, such as a testify assertion, or a goroutine, defer or channel
// operation, which can hand control to code that writes.
func (f *flow) mayWriteAcross(instruction ssa.Instruction) bool {
	// A store into a local allocation, such as the array a variadic call's
	// arguments are put in, changes neither a map nor a global.
	if store, isStore := instruction.(*ssa.Store); isStore {
		address := store.Addr
		for {
			switch step := address.(type) {
			case *ssa.IndexAddr:
				address = step.X
				continue
			case *ssa.FieldAddr:
				address = step.X
				continue
			}
			break
		}
		if _, isAlloc := address.(*ssa.Alloc); isAlloc {
			return false
		}
	}
	if call, isCall := instruction.(*ssa.Call); isCall && !call.Call.IsInvoke() {
		if callee, known := f.resolver.Resolve(&call.Call);
			known && callee.Summary.WritesNothing {
			return false
		}
	}
	return mayWrite(instruction)
}

// dominates reports whether block dominates other in the private CFG.
func (f *flow) dominates(block, other *ssa.BasicBlock) bool {
	if f.rpo[block.Index] < 0 || f.rpo[other.Index] < 0 {
		return false
	}
	for current := other.Index; ; current = f.idom[current] {
		if current == block.Index {
			return true
		}
		if current == 0 {
			return false
		}
	}
}

// computeFacts walks the reachable blocks in reverse postorder, so each
// block's immediate dominator is done first. A block starts from the facts
// on the edge from its immediate dominator when that edge dominates it, and
// otherwise from the facts at the end of its immediate dominator, with the
// facts every incoming edge carries added at a merge whose predecessors are
// all done.
func (f *flow) computeFacts() {
	ends := make([]*facts, len(f.function.Blocks))
	for _, block := range f.order {
		current := &facts{}
		if block.Index != 0 {
			dominator := f.function.Blocks[f.idom[block.Index]]
			switch {
			case f.edgeDominates(dominator, block):
				current = f.liveEdgeFacts(dominator, block)
			default:
				current = ends[dominator.Index]
				// At a merge every predecessor of which has been seen, what
				// holds on every incoming edge holds too, as an ok checked on
				// both branches of an if does, over the dominator's facts.
				if merged, complete := f.mergedFacts(block); complete {
					current = current.clone()
					current.overlay(merged)
				}
			}
		}
		f.entry[block.Index] = current
		end := current.clone()
		for _, instruction := range f.instructions(block) {
			f.step(instruction, end)
		}
		ends[block.Index] = end
		f.exit[block.Index] = f.successorFacts(block, end)
	}
}

// infeasible reports whether the observed bools contradict every edge into
// some merge, as flags that start false and are set on one branch each do.
func (f *flow) infeasible(current *facts) bool {
	if len(current.truth) == 0 {
		return false
	}
	for block := range f.flagPhis() {
		if feasible := f.feasibleEdges(block, current);
			feasible != nil && !slices.Contains(feasible, true) {
			return true
		}
	}
	return false
}

// flagPhis maps each block to its bool Phis that take a constant on some
// edge, the flags whose observed value can rule edges out.
func (f *flow) flagPhis() map[*ssa.BasicBlock][]*ssa.Phi {
	if f.flags != nil {
		return f.flags
	}
	f.flags = make(map[*ssa.BasicBlock][]*ssa.Phi)
	for _, block := range f.order {
		for _, instruction := range block.Instrs {
			phi, isPhi := instruction.(*ssa.Phi)
			if !isPhi {
				break
			}
			if slices.ContainsFunc(phi.Edges, isFlagConst) {
				f.flags[block] = append(f.flags[block], phi)
			}
		}
	}
	return f.flags
}

// isFlagConst reports whether value is a bool constant.
func isFlagConst(value ssa.Value) bool {
	constant_, isConst := value.(*ssa.Const)
	return isConst && constant_.Value != nil && constant_.Value.Kind() == constant.Bool
}

// feasibleEdges returns which edges into block agree with the observed
// values of its flags, or nil when none is ruled out: an edge on which an
// observed flag is a constant of the other value cannot have been taken.
func (f *flow) feasibleEdges(block *ssa.BasicBlock, current *facts) []bool {
	var feasible []bool
	if narrowed, found := current.narrowed[block]; found {
		feasible = slices.Clone(narrowed)
	}
	for _, flag := range f.flagPhis()[block] {
		fact, observed := current.truth[flag]
		if !observed || !current.sure(flag) {
			continue
		}
		for index, edge := range flag.Edges {
			if isFlagConst(edge) &&
				constant.BoolVal(edge.(*ssa.Const).Value) != fact.value {
				if feasible == nil {
					feasible = make([]bool, len(flag.Edges))
					for edge := range feasible {
						feasible[edge] = true
					}
				}
				feasible[index] = false
			}
		}
	}
	return feasible
}

// mergedFacts returns the facts every live edge into a merge block
// carries, and reports whether every predecessor was already seen, as
// none is when a loop's back edge enters the block.
func (f *flow) mergedFacts(block *ssa.BasicBlock) (*facts, bool) {
	preds := f.livePreds(block)
	if len(preds) < 2 {
		return nil, false
	}
	var merged *facts
	for _, pred := range preds {
		if f.exit[pred.Index] == nil || f.rpo[pred.Index] >= f.rpo[block.Index] {
			return nil, false
		}
		edge := f.liveEdgeFacts(pred, block)
		if edge == nil {
			return nil, false
		}
		// An edge no execution takes constrains nothing.
		if edge.dead {
			continue
		}
		if merged == nil {
			merged = edge.clone()
			continue
		}
		merged.intersect(edge)
	}
	if merged == nil {
		return &facts{dead: true}, true
	}
	return merged, true
}

// liveEdgeFacts returns the facts on the live edge from block to to.
func (f *flow) liveEdgeFacts(block, to *ssa.BasicBlock) *facts {
	for index, successor := range block.Succs {
		if successor == to && f.live(block, index) {
			return f.exit[block.Index][index]
		}
	}
	return nil
}

// edgeDominates reports whether the only live edge from dominator into
// block dominates block: every other live predecessor is reached through
// block itself, as a loop's back edge is. The edge's facts name only values
// defined before it, which a loop does not redefine, so they still hold when
// the back edge re-enters block.
func (f *flow) edgeDominates(dominator, block *ssa.BasicBlock) bool {
	edges := 0
	for _, pred := range f.livePreds(block) {
		switch {
		case pred == dominator:
			edges++
		case !f.dominates(block, pred):
			return false
		}
	}
	return edges == 1
}

// step adds the facts one instruction establishes for what follows it. A
// nil operand of a sink would have panicked, so what the sink dominates sees
// the operand as non-nil. A deferred call of a function value panics only
// when the deferred call runs, so it refines nothing.
func (f *flow) step(instruction ssa.Instruction, current *facts) {
	if deferred, isDefer := instruction.(*ssa.Defer); isDefer && !deferred.Call.IsInvoke() {
		return
	}
	// A value-receiver or promoted method called through an interface
	// holding a pointer dereferenced it, so it was not nil. A deferred call or a go
	// statement dereferences it only when the call runs.
	if _, isCall := instruction.(*ssa.Call); isCall {
		if pointer := f.dynamicValueReceiver(instruction); pointer != nil {
			current.setNonNil(pointer)
		}
	}
	for _, sink := range sinksOf(instruction) {
		if nilCapable(sink.operand.Type()) {
			// A dereference of a pointer, map, channel or function a
			// comparison or model found nil panics, so nothing after it
			// runs. An interface is left out: one holding a typed nil
			// pointer is not nil, yet its refinement reaches the pointer.
			if fact, checked := current.checkedNil[sink.operand];
				checked &&
					!types.IsInterface(sink.operand.Type()) &&
					!fact.assumed {
				current.dead = true
			}
			current.setNonNil(sink.operand)
		}
	}
	call, isCall := instruction.(*ssa.Call)
	if !isCall {
		return
	}
	callee, known := f.resolver.Resolve(&call.Call)
	if !known {
		return
	}
	f.applyConditions(
		&call.Call,
		callee.Summary.ReturnsOnlyIf,
		current,
		call.Pos(),
		whenReturns,
	)
	if !hasUses(call) {
		// Everything the assumption compares nil, through conversions and
		// forwarded loads included, is assumed rather than checked.
		before := maps.Clone(current.checkedNil)
		f.untrusted = true
		f.applyConditions(
			&call.Call,
			callee.Summary.AssumesOnlyIf,
			current,
			call.Pos(),
			whenAssumed,
		)
		f.untrusted = false
		// A value checked before the assumption keeps its record as it
		// was: genuine if it was, assumed if an earlier assumption made
		// it, with its explanation (DEVELOP-7367).
		for value, fact := range current.checkedNil {
			if earlier, existed := before[value]; existed {
				fact = earlier
			} else {
				fact.assumed = true
			}
			current.checkedNil[value] = fact
		}
	}
}

// applyConditions refines a call's arguments by the conditions a library
// model declares for it. A parameter of type any, such as testify's object
// argument, is checked by reflection, which sees through a typed nil, so the
// operand converted to it is refined too. A parameter of another interface
// type, such as error, is compared with nil directly and a typed nil passes,
// so its operand is not.
func (f *flow) applyConditions(
	common *ssa.CallCommon,
	conditions []Condition,
	current *facts,
	pos token.Pos,
	when int,
) {
	// A nil fact the conditions give explains with the callee and the
	// condition, not as a nil comparison the caller never wrote.
	previous := f.conditionOrigin
	f.conditionOrigin = Origin{Kind: CalleeCondition, Index: when, Pos: pos}
	if callee, known := f.resolver.Resolve(common); known {
		f.conditionOrigin.Callee = callee.Object
	}
	defer func() {
		f.conditionOrigin = previous
	}()
	for _, condition := range conditions {
		argument := argumentFor(common, condition.Param)
		if argument == nil {
			continue
		}
		if condition.When != "" &&
			!namesSymbol(argumentFor(common, condition.Other), condition.When) {
			continue
		}
		if condition.Conditional {
			when := argumentFor(common, condition.WhenNonNil)
			// errors.Is(err, target) with a target that may be nil is
			// itself a bug, so only a target known to be nil here keeps
			// the condition from holding (divergence N37).
			if when == nil || f.knownNil(when, current) {
				continue
			}
		}
		untrusted := f.untrusted
		f.untrusted = untrusted || condition.Inferred || condition.Conditional
		f.applyCondition(common, condition, argument, current, pos)
		f.untrusted = untrusted
	}
}

// applyCondition refines one argument by one condition.
func (f *flow) applyCondition(
	common *ssa.CallCommon,
	condition Condition,
	argument ssa.Value,
	current *facts,
	pos token.Pos,
) {
	switch condition.Holds {
	case ConditionNil, ConditionNonNil:
		through := !condition.Inferred && emptyInterfaceParam(common, condition.Param)
		f.refineNil(argument, condition.Holds == ConditionNil, current, pos, through)
	case ConditionTrue, ConditionFalse:
		// A selected condition may test a bool passed as any.
		if converted, isMake := argument.(*ssa.MakeInterface);
			isMake && isBoolean(converted.X.Type()) {
			argument = converted.X
		}
		f.refineCondition(argument, condition.Holds == ConditionTrue, current, pos)
	case ConditionNonEmpty:
		// testify's isEmpty holds for false, so a bool passed as any
		// passes only when true; anything else passes only when it is
		// not nil, seen through its interface by reflection.
		if converted, isMake := argument.(*ssa.MakeInterface);
			isMake && isBoolean(converted.X.Type()) {
			f.refineCondition(converted.X, true, current, pos)
		} else {
			f.refineNil(argument, false, current, pos, true)
		}
	case ConditionPasses:
		// gotest.tools switches on the comparison's dynamic type: a true
		// bool and a nil value pass, and any value implementing error, a
		// typed nil among them, fails.
		switch converted := argument.(type) {
		case *ssa.MakeInterface:
			if isBoolean(converted.X.Type()) {
				f.refineCondition(converted.X, true, current, pos)
			}
		case *ssa.ChangeInterface:
			if types.Implements(converted.X.Type(), errorInterface) {
				f.refineNil(converted.X, true, current, pos, false)
			}
		}
	default:
		f.applyComparison(common, condition, argument, current, pos)
	}
}

// applyComparison refines the arguments of a compared condition. Equal and
// not-equal with a nil constant refine the other side as an interface
// only: ObjectsAreEqual compares interfaces, so a typed nil pointer passed
// as any is not equal to nil. A length above zero, as in
// `Greater(t, len(s), 0)` or `Len(t, s, 1)`, makes its operand non-nil.
func (f *flow) applyComparison(
	common *ssa.CallCommon,
	condition Condition,
	argument ssa.Value,
	current *facts,
	pos token.Pos,
) {
	other := argumentFor(common, condition.Other)
	if other == nil {
		return
	}
	switch condition.Holds {
	case ConditionEqual, ConditionNotEqual:
		for _, pair := range [][2]ssa.Value{{argument, other}, {other, argument}} {
			if isNilConst(pair[1]) {
				f.refineNil(
					pair[0],
					condition.Holds == ConditionEqual,
					current,
					pos,
					false,
				)
			}
		}
	case ConditionGreater, ConditionAtLeast:
		least := int64(0)
		if condition.Holds == ConditionAtLeast {
			least = 1
		}
		bound, isConst := intConst(other)
		if operand := lenOperand(argument); operand != nil && isConst && bound >= least {
			f.refineNil(operand, false, current, pos, false)
		}
	case ConditionLength:
		// reflect's Len gives a pointer to an array its array's length
		// without dereferencing it, so a nil one passes Len and is not
		// seen through.
		through := true
		if converted, isMake := argument.(*ssa.MakeInterface); isMake {
			_, isPointer := converted.X.Type().Underlying().(*types.Pointer)
			through = !isPointer
		}
		if length, isConst := intConst(other); isConst && length > 0 {
			f.refineNil(argument, false, current, pos, through)
		}
	}
}

// intConst returns the integer constant value holds, seen through a
// conversion to an interface.
func intConst(value ssa.Value) (int64, bool) {
	if converted, isMake := value.(*ssa.MakeInterface); isMake {
		value = converted.X
	}
	constant_, isConst := value.(*ssa.Const)
	if !isConst || constant_.Value == nil || constant_.Value.Kind() != constant.Int {
		return 0, false
	}
	return constant.Int64Val(constant_.Value)
}

// lenOperand returns the operand of a call of the builtin len, seen through
// a conversion to an interface, or nil.
func lenOperand(value ssa.Value) ssa.Value {
	if converted, isMake := value.(*ssa.MakeInterface); isMake {
		value = converted.X
	}
	call, isCall := value.(*ssa.Call)
	if !isCall {
		return nil
	}
	builtin, isBuiltin := call.Call.Value.(*ssa.Builtin)
	if !isBuiltin || builtin.Name() != "len" || len(call.Call.Args) != 1 {
		return nil
	}
	return call.Call.Args[0]
}

// successorFacts returns the facts on each outgoing edge, refined by the
// block's branch condition.
func (f *flow) successorFacts(block *ssa.BasicBlock, end *facts) []*facts {
	edges := make([]*facts, len(block.Succs))
	branch, isIf := block.Instrs[len(block.Instrs) - 1].(*ssa.If)
	if !isIf || len(block.Succs) != 2 {
		for index := range edges {
			edges[index] = end
		}
		return edges
	}
	whenTrue := end.clone()
	f.refineCondition(branch.Cond, true, whenTrue, conditionPos(branch.Cond))
	f.correlateMerge(block, end, whenTrue)
	whenFalse := end.clone()
	f.refineCondition(branch.Cond, false, whenFalse, conditionPos(branch.Cond))
	f.correlateMerge(block, end, whenFalse)
	whenTrue.dead = whenTrue.dead || f.infeasible(whenTrue)
	whenFalse.dead = whenFalse.dead || f.infeasible(whenFalse)
	edges[0], edges[1] = whenTrue, whenFalse
	return edges
}

// correlateMerge adds to refined, the facts on one edge out of block,
// what held on every edge into a merge above block that the facts the
// branch learned still allow (DEVELOP-7347). It looks at the nearest
// merge and at the merge of each Phi the branch learned about, however
// far above it is, at most maxCorrelatedMerges of them. A fact about a
// value defined before a merge holds on each edge into it, and a fact
// about a Phi of the merge holds of the operand it takes there; an edge
// that knows the opposite was not taken. Only sure facts count on either
// side: a fact from an assumption, an inferred or conditional library
// condition, or a nil check of an interface never rules out an edge.
// What every remaining edge knows of a value then holds here, and the
// merge is narrowed to the remaining edges, so a Phi of it is the join of
// their operands alone, even where an operand is merely Unknown, as a
// result whose error was checked. With no edge left, the branch is dead.
// A merge a back edge enters is left alone, since its edges' facts
// describe other executions of it too.
func (f *flow) correlateMerge(block *ssa.BasicBlock, before, refined *facts) {
	if refined.dead {
		return
	}
	learned := learnedFacts(before, refined)
	if learned.empty() {
		return
	}
	// The nearest merge, and the merge of each Phi the branch learned
	// about, however far above the branch it is.
	var merges []*ssa.BasicBlock
	if merge := f.nearestMerge(block); merge != nil {
		merges = append(merges, merge)
	}
	for _, value := range learned.values() {
		phi, isPhi := value.(*ssa.Phi)
		if isPhi &&
			!slices.Contains(merges, phi.Block()) &&
			f.dominates(phi.Block(), block) {
			merges = append(merges, phi.Block())
		}
	}
	for index, merge := range merges {
		if index == maxCorrelatedMerges || refined.dead {
			return
		}
		f.correlateAt(merge, learned, refined)
	}
}

// maxCorrelatedMerges bounds the merges one branch edge correlates.
const maxCorrelatedMerges = 4

// correlateAt drops the edges into merge that learned rules out, and adds
// to refined what every remaining edge knows.
func (f *flow) correlateAt(merge *ssa.BasicBlock, learned learned, refined *facts) {
	if len(merge.Preds) > maxCorrelatedEdges {
		return
	}
	var survivors []*facts
	var operands []int
	dropped := false
	seen := make(map[*ssa.BasicBlock]int)
	for index, pred := range merge.Preds {
		occurrence := seen[pred]
		seen[pred]++
		if f.rpo[pred.Index] < 0 {
			continue
		}
		if f.rpo[pred.Index] >= f.rpo[merge.Index] {
			return
		}
		edge := f.nthEdgeFacts(pred, merge, occurrence)
		if edge == nil || edge.dead {
			continue
		}
		observed := edge.clone()
		if !f.observeLearned(observed, learned, merge, index) {
			dropped = true
			continue
		}
		survivors = append(survivors, observed)
		operands = append(operands, index)
	}
	if len(survivors) == 0 {
		refined.dead = true
		return
	}
	if !dropped {
		// Every edge stays, so the merge's own facts already say this.
		return
	}
	for value := range survivors[0].nonNil {
		if allNonNil(survivors[1:], value) {
			refined.setNonNil(value)
			if !allSure(survivors, value) {
				refined.markUnsure(value)
			}
		}
	}
	feasible := make([]bool, len(merge.Preds))
	for _, index := range operands {
		feasible[index] = true
	}
	refined.narrow(merge, feasible)
}

// nearestMerge returns the nearest block at or above block on its
// dominator chain that more than one live edge enters, or nil.
func (f *flow) nearestMerge(block *ssa.BasicBlock) *ssa.BasicBlock {
	if f.merges == nil {
		f.merges = make(map[*ssa.BasicBlock]*ssa.BasicBlock)
	}
	merge, known := f.merges[block]
	if !known {
		merge = f.findMerge(block)
		f.merges[block] = merge
	}
	return merge
}

// findMerge walks block's dominator chain for nearestMerge.
func (f *flow) findMerge(block *ssa.BasicBlock) *ssa.BasicBlock {
	for index := block.Index; ; index = f.idom[index] {
		if index < 0 || f.rpo[index] < 0 {
			return nil
		}
		candidate := f.function.Blocks[index]
		if len(f.livePreds(candidate)) > 1 {
			return candidate
		}
		if index == 0 {
			return nil
		}
	}
}

// learned holds the facts a branch added to those before it.
type learned struct {
	nonNil []ssa.Value
	checkedNil []ssa.Value
	truth map[ssa.Value]bool
}

// values returns every value learned names.
func (l learned) values() []ssa.Value {
	values := slices.Concat(l.nonNil, l.checkedNil)
	for value := range l.truth {
		values = append(values, value)
	}
	return values
}

func (l learned) empty() bool {
	return len(l.nonNil) == 0 && len(l.checkedNil) == 0 && len(l.truth) == 0
}

// learnedFacts returns the trusted facts refined holds that before does
// not. A fact that may not hold rules out no edge, so it is left out.
func learnedFacts(before, refined *facts) learned {
	result := learned{truth: make(map[ssa.Value]bool)}
	for value := range refined.nonNil {
		if _, known := before.nonNil[value]; !known && refined.sure(value) {
			result.nonNil = append(result.nonNil, value)
		}
	}
	for value := range refined.checkedNil {
		if _, known := before.checkedNil[value]; !known && refined.sure(value) {
			result.checkedNil = append(result.checkedNil, value)
		}
	}
	for value, fact := range refined.truth {
		if _, known := before.truth[value]; !known && refined.sure(value) {
			result.truth[value] = fact.value
		}
	}
	return result
}

// observeLearned records on an edge into merge, the edge-th, the learned
// facts that name values the edge can see, and reports false when the
// edge knows the opposite of one, so it was not taken.
func (f *flow) observeLearned(edge *facts, learned learned, merge *ssa.BasicBlock, index int) bool {
	// translate maps a value to what it is on this edge: a Phi of the
	// merge to its operand, a value defined before the merge to itself.
	translate := func(value ssa.Value) (ssa.Value, bool) {
		if phi, isPhi := value.(*ssa.Phi); isPhi && phi.Block() == merge {
			return phi.Edges[index], true
		}
		return value, f.definedAbove(value, merge)
	}
	for _, value := range learned.nonNil {
		operand, visible := translate(value)
		if !visible {
			continue
		}
		if isNilConst(operand) {
			return false
		}
		if _, checked := edge.checkedNil[operand]; checked && edge.sure(operand) {
			return false
		}
		edge.setNonNil(operand)
	}
	for _, value := range learned.checkedNil {
		operand, visible := translate(value)
		if !visible {
			continue
		}
		if madeNonNil(operand) {
			return false
		}
		if _, nonNil := edge.nonNil[operand]; nonNil && edge.sure(operand) {
			return false
		}
	}
	for value, truth := range learned.truth {
		operand, visible := translate(value)
		if !visible {
			continue
		}
		if isFlagConst(operand) {
			if constant.BoolVal(operand.(*ssa.Const).Value) != truth {
				return false
			}
			continue
		}
		if known, isKnown := edge.boolValue(operand); isKnown && edge.sure(operand) {
			if known != truth {
				return false
			}
			continue
		}
		f.refineCondition(operand, truth, edge, token.NoPos)
		if edge.dead {
			return false
		}
	}
	return true
}

// definedAbove reports whether value is defined before merge on every
// path to it, so it has one value on all edges into it.
func (f *flow) definedAbove(value ssa.Value, merge *ssa.BasicBlock) bool {
	if _, isConst := value.(*ssa.Const); isConst {
		return false
	}
	return f.guardDominates(value, merge)
}

// madeNonNil reports whether value makes a new object, so it is never
// nil. Facts are computed before definitions are solved, so a
// definition's state cannot be read here.
func madeNonNil(value ssa.Value) bool {
	switch value.(type) {
	case *ssa.Alloc, *ssa.MakeMap, *ssa.MakeChan, *ssa.MakeClosure, *ssa.MakeSlice:
		return true
	}
	return false
}

// allSure reports whether every one of edges trusts its fact about value.
func allSure(edges []*facts, value ssa.Value) bool {
	for _, edge := range edges {
		if !edge.sure(value) {
			return false
		}
	}
	return true
}

// allNonNil reports whether every one of edges knows value is not nil.
func allNonNil(edges []*facts, value ssa.Value) bool {
	for _, edge := range edges {
		if _, nonNil := edge.nonNil[value]; !nonNil {
			return false
		}
	}
	return true
}

// solve iterates definitions over the reachable blocks until none changes.
// Each pass joins a definition's new state into its old one, so
// definitions only rise and solving ends at a post-fixpoint. Lookups and
// Phi joins are monotone in the definitions, except a correlated lookup
// at a stored value's use, which may give a non-nilable state that the
// plain lookup would not. Every state it gives is sound, so the result is
// sound in any visiting order; only its precision may depend on the order.
func (f *flow) solve() {
	for pass := 0; ; pass++ {
		if pass == maxSolvePasses {
			f.exceeded = true
			return
		}
		changed := false
		for _, block := range f.order {
			current := f.entry[block.Index].clone()
			for _, instruction := range f.instructions(block) {
				if value, isValue := instruction.(ssa.Value);
					isValue && nilCapable(value.Type()) {
					var state Value
					if phi, isPhi := value.(*ssa.Phi); isPhi {
						state = f.joinPhi(phi)
					} else {
						state = f.define(value, current)
					}
					joined := Join(f.defs[value], state)
					if !joined.Equal(f.defs[value]) {
						f.defs[value] = joined
						changed = true
					}
				}
				f.step(instruction, current)
			}
		}
		if !changed {
			return
		}
	}
}

// lookup returns value's state where current holds, after refinement.
func (f *flow) lookup(value ssa.Value, current *facts) Value {
	if !nilCapable(value.Type()) {
		if _, typeParam := value.Type().(*types.TypeParam); typeParam {
			return Value{State: Unknown}
		}
		return Value{State: NonNil}
	}
	// A Phi whose merge some observed bools narrow to fewer edges is the
	// join of those edges alone.
	if phi, isPhi := value.(*ssa.Phi);
		isPhi && !f.narrowing && (len(current.truth) != 0 || len(current.narrowed) != 0) {
		if feasible := f.feasibleEdges(phi.Block(), current); feasible != nil {
			f.narrowing = true
			joined := f.joinPhiOver(phi, feasible)
			f.narrowing = false
			return current.apply(value, joined)
		}
	}
	base := f.base(value)
	if read, guarded := f.guardedReads[value]; guarded && current.passedAll(read.guards) {
		return current.apply(value, read.written)
	}
	return current.apply(value, base)
}

// guardedRead is a comma-ok read's ok guard and the state of what was
// written into its collection.
type guardedRead struct {
	guards guardSet
	written Value
}

// base returns the state of a value at its definition.
func (f *flow) base(value ssa.Value) Value {
	switch value := value.(type) {
	case *ssa.Const:
		if value.IsNil() {
			return Value{State: MayNil}.withOrigin(Origin{Kind: LiteralNil})
		}
		return Value{State: NonNil}
	case *ssa.Parameter:
		index, own := f.params[value]
		if !own {
			return Value{State: Unknown}
		}
		return Value{
			State: MayNil,
		}.withOrigin(Origin{Kind: Parameter, Index: index, Pos: value.Pos()})
	case *ssa.Global, *ssa.Function:
		return Value{State: NonNil}
	case *ssa.FreeVar, *ssa.Builtin:
		return Value{State: Unknown}
	}
	return f.defs[value]
}

// define returns the base state of an instruction value, given the facts
// just before it.
func (f *flow) define(value ssa.Value, current *facts) Value {
	switch value := value.(type) {
	case *ssa.Alloc,
		*ssa.MakeMap,
		*ssa.MakeChan,
		*ssa.MakeClosure,
		*ssa.MakeSlice,
		*ssa.MakeInterface,
		*ssa.FieldAddr,
		*ssa.IndexAddr,
		*ssa.Slice:
		return Value{State: NonNil}
	case *ssa.Call:
		return f.callResult(value, 0, current)
	case *ssa.Extract:
		return f.extract(value, current)
	case *ssa.UnOp:
		if call, left := f.fieldLeftNil[value]; left {
			// A failed decode never sets a target that held a value to nil,
			// and what the field held before is not followed, so the read
			// is unknown where the call's error is known not to be nil
			// (DEVELOP-7795).
			if guard := finalError(call); guard != nil {
				if _, failed := current.failed[guard]; failed {
					return Value{State: Unknown}
				}
			}
			origin := Origin{Kind: LeftNil, Pos: call.Pos(), Index: leftNilField}
			if callee, known := f.resolver.Resolve(&call.Call); known {
				origin.Callee = callee.Object
			}
			return Value{State: MayNil}.withOrigin(origin)
		}
		if source, forwarded := f.fieldSources[value]; forwarded {
			return f.lookup(source, current)
		}
		if allocation, zero := f.zeroFields[value]; zero {
			return Value{
				State: MayNil,
			}.withOrigin(Origin{Kind: Field, Pos: allocation.Pos()})
		}
		// A call's field effect is newer than the object's constructor.
		if state, effected := f.loadEffect(value, current); effected {
			return state
		}
		if state, fromResult := f.resultFieldState(value, current); fromResult {
			// A callee that says nothing about the field leaves its
			// declaration to apply (DEVELOP-7093).
			if state.State == Unknown {
				if declared, found := f.declaredFieldRead(value); found {
					return declared
				}
			}
			return state
		}
		if state, fromValue := f.valueFieldState(value, value, current); fromValue {
			return state
		}
		if source, local := f.locals[value]; local {
			return f.localState(value, source, current)
		}
		if source, captured := f.captured[value]; captured {
			if source.value != nil {
				return f.lookup(source.value, current)
			}
			return source.initial
		}
		if reaching, reassigned := f.fieldReassigned[value]; reassigned {
			return f.reachingState(value, reaching, current)
		}
		if reaching, reassigned := f.globalReassigned[value]; reassigned {
			return f.reachingState(value, reaching, current)
		}

		if global, isGlobal := value.X.(*ssa.Global); isGlobal && value.Op == token.MUL {
			if globals, resolves := f.resolver.(globalResolver); resolves {
				if state, known := globals.GlobalState(global); known {
					if !state.Nilable() {
						return Value{State: state.State}
					}
					return Value{
						State: state.State,
					}.withOrigin(Origin{Kind: Global, Pos: value.Pos()})
				}
			}
		}
		if source, forwarded := f.elements[value]; forwarded {
			state := f.lookup(source.value, current)
			if !source.called || !state.Nilable() {
				return state
			}
		}
		if root, read := f.deepRead(value); read {
			return f.deepState(root, value, current)
		}
		if state, declared := f.declaredFieldRead(value); declared {
			return state
		}
	case *ssa.Field:
		if state, fromValue := f.valueFieldState(value, value, current); fromValue {
			return state
		}
		if state, declared := f.declaredField(fieldOf(value.X.Type(), value.Field), value);
			declared {
			return state
		}
	case *ssa.Index:
		if root, read := f.deepRead(value); read {
			return f.deepState(root, value, current)
		}
	case *ssa.Lookup:
		if _, keyed := f.rangeKeys[value]; keyed {
			return Value{State: Unknown}
		}
		if earlier, repeated := f.repeats[value]; repeated {
			state := f.repeatedState(earlier, current)
			if lookup, isLookup := earlier.(*ssa.Lookup);
				isLookup && lookup.CommaOk && extractOf(lookup, 0) == nil {
				deep := f.deepState(f.deepRoot(value.X), value, current)
				state = joinDeep(state, deep)
				state.deepParams |= deep.deepParams
			}
			return state
		}
		if lazy, found := f.lazyReads[value]; found {
			if state, settled := f.lazyState(value, lazy, current); settled {
				return state
			}
		}
		read := Value{State: MayNil}.withOrigin(Origin{Kind: MapRead, Pos: value.Pos()})
		return joinDeep(read, f.deepState(f.deepRoot(value.X), value, current))
	case *ssa.ChangeType:
		return f.lookup(value.X, current)
	case *ssa.ChangeInterface:
		return f.lookup(value.X, current)
	case *ssa.Convert:
		if !nilCapable(value.X.Type()) {
			return Value{State: Unknown}
		}
		return f.lookup(value.X, current)
	}
	return Value{State: Unknown}
}

// declaredField is the state a read of a struct field has when a project
// contract declares the field nilable or non-nil and nothing in the
// function says more (DEVELOP-7093).
func (f *flow) declaredField(field *types.Var, read ssa.Value) (Value, bool) {
	declarer, declares := f.resolver.(fieldDeclarer)
	if !declares || field == nil {
		return Value{}, false
	}
	state, declared := declarer.DeclaredField(field)
	if !declared {
		return Value{}, false
	}
	if state != MayNil {
		return Value{State: state}, true
	}
	return Value{State: MayNil}.withOrigin(Origin{Kind: DeclaredField, Pos: read.Pos()}), true
}

// declaredFieldRead is declaredField for a load of a struct field through
// a pointer.
func (f *flow) declaredFieldRead(load *ssa.UnOp) (Value, bool) {
	address, isField := load.X.(*ssa.FieldAddr)
	if !isField || load.Op != token.MUL {
		return Value{}, false
	}
	return f.declaredField(fieldOf(address.X.Type(), address.Field), load)
}

// declaredFieldStore returns the value a store puts into a struct field a
// project contract declares non-nil, or nil for any other instruction.
func (f *flow) declaredFieldStore(instruction ssa.Instruction) ssa.Value {
	store, isStore := instruction.(*ssa.Store)
	if !isStore {
		return nil
	}
	address, isField := store.Addr.(*ssa.FieldAddr)
	if !isField {
		return nil
	}
	declarer, declares := f.resolver.(fieldDeclarer)
	if !declares {
		return nil
	}
	if state, declared := declarer.DeclaredField(fieldOf(address.X.Type(), address.Field));
		declared && state == NonNil {
		return store.Val
	}
	return nil
}

// fieldOf returns field index of the struct a value of type t is, or
// points to.
func fieldOf(t types.Type, index int) *types.Var {
	if pointer, isPointer := t.Underlying().(*types.Pointer); isPointer {
		t = pointer.Elem()
	}
	structure, isStruct := t.Underlying().(*types.Struct)
	if !isStruct || index < 0 || index >= structure.NumFields() {
		return nil
	}
	return structure.Field(index)
}

// reachingValue is a value that may reach a read, with the store that
// put it there when the facts where it was stored apply rather than the
// read's, as for a store that comes around a loop.
type reachingValue struct {
	value ssa.Value
	store ssa.Instruction
	// overwrites reports the instructions that replace the stored value on
	// the way to the read, as another store to the same variable does: a
	// path through one brings the read its value, not this one's. Nil
	// means none.
	overwrites func(ssa.Instruction) bool
	// ahead marks a store that reaches the read without going around a
	// loop, so the read's facts about its value hold too and the more
	// precise of the two states applies.
	ahead bool
}

// reachingState is the state of load, a read that gives one of the
// reaching values: Unknown unless one of them may be nil.
func (f *flow) reachingState(load ssa.Instruction, reaching []reachingValue, current *facts) Value {
	joined := Value{}
	for _, candidate := range reaching {
		if candidate.store == nil {
			joined = Join(joined, f.lookup(candidate.value, current))
			continue
		}
		stored := f.at(candidate.value, candidate.store)
		if fresh, stale := f.dropStaleGuards(
			stored,
			candidate.store,
			load,
			candidate.overwrites,
		);
			stale {
			// The read's facts about a stale guard describe a later run of
			// it, so they do not refine the stored value.
			joined = Join(joined, fresh)
			continue
		}
		// The read's facts describe the stored value only when nothing
		// defines that value again on the way from the store to the read,
		// as a loop that carries the store around to a later iteration's
		// read does (DEVELOP-7351).
		if candidate.ahead && !f.valueRedefined(candidate, load) {
			if read := f.lookup(candidate.value, current); read.State < stored.State {
				stored = read
			}
		}
		joined = Join(joined, stored)
	}
	if joined.Nilable() {
		return joined
	}
	return Value{State: Unknown}
}

// dropStaleGuards makes a NilWithError value stored at store MayNil when
// one of its guards is defined again on a path that carries the value from
// store to load without passing an instruction overwrites reports, as a
// guard defined inside the loop that carries the store around to load is:
// at load the guard holds the value of a later run, which says nothing
// about the one that guarded the stored value (DEVELOP-7340). A path
// through an overwrite brings load another value, so it does not count.
func (f *flow) dropStaleGuards(
	stored Value,
	store, load ssa.Instruction,
	overwrites func(ssa.Instruction) bool,
) (Value, bool) {
	if stored.State != NilWithError {
		return stored, false
	}
	for _, guard := range stored.Guards {
		definition, defined := guard.value.(ssa.Instruction)
		if !defined || definition.Block() == nil || definition.Parent() != f.function {
			continue
		}
		// A guard not defined before the load on every path to it, as one
		// a loop defines below a read that a later read forwards to, tests
		// a later run where its check is seen, whatever the path from the
		// store (DEVELOP-7352).
		if !f.precedes(definition, load) ||
			f.redefinedBetween(definition, store, load, overwrites) {
			stored.State = MayNil
			stored.Guards = nil
			return stored, true
		}
	}
	return stored, false
}

// valueRedefined reports whether a store candidate's value is defined
// again on a path from its store to the read that passes no overwrite.
func (f *flow) valueRedefined(candidate reachingValue, load ssa.Instruction) bool {
	// A load that reads a value defined before it, as `x := h` of a
	// global nothing writes in the loop, gives that value however often
	// it runs.
	definition, defined := f.canonical(candidate.value).(ssa.Instruction)
	if !defined || definition.Block() == nil {
		return false
	}
	return f.redefinedBetween(definition, candidate.store, load, candidate.overwrites)
}

// staleKey names the definition of a guard or stored value on the way
// from a store to a read.
// Each store and read pair has one overwrites rule, so it is not part of
// the key.
type staleKey struct {
	definition, store, load ssa.Instruction
}

// redefinedBetween reports whether some path from store reaches load
// through definition without passing an instruction overwrites reports.
// It depends on the graph alone, so each answer is kept for the solver's
// later passes.
func (f *flow) redefinedBetween(
	definition, store, load ssa.Instruction,
	overwrites func(ssa.Instruction) bool,
) bool {
	key := staleKey{definition, store, load}
	if answer, known := f.stale[key]; known {
		return answer
	}
	passes := func(instruction ssa.Instruction) bool {
		return overwrites != nil && overwrites(instruction)
	}
	answer := f.reachesWithout(store, definition, passes) &&
		f.reachesWithout(definition, load, passes)
	if f.stale == nil {
		f.stale = make(map[staleKey]bool)
	}
	f.stale[key] = answer
	return answer
}

func (f *flow) extract(value *ssa.Extract, current *facts) Value {
	switch tuple := value.Tuple.(type) {
	case *ssa.Call:
		return f.callResult(tuple, value.Index, current)
	case *ssa.Lookup:
		if value.Index == 0 && tuple.CommaOk {
			miss := f.guarded(tuple, Origin{Kind: MapMiss, Pos: tuple.Pos()})
			deep := f.deepState(f.deepRoot(tuple.X), value, current)
			// What a parameter map holds still reaches the sinks of a value
			// its ok guards, as for a channel.
			read := joinDeep(miss, deep)
			read.deepParams |= deep.deepParams
			f.noteGuardedRead(value, miss, deep)
			return read
		}
	case *ssa.UnOp:
		// A closed channel gives the zero value, guarded by ok; what was
		// sent is not guarded. With ok discarded, only what was sent
		// counts (N47).
		if root, read := f.deepRead(value); read {
			deep := f.deepState(root, value, current)
			if guard := extractOf(tuple, 1); guard == nil || !hasUses(guard) {
				return deep
			}
			closed := f.guarded(tuple, Origin{Kind: ClosedChannel, Pos: tuple.Pos()})
			// What a parameter channel carries still reaches the sinks of
			// a value its ok guards, as a range over it does.
			received := joinDeep(closed, deep)
			received.deepParams |= deep.deepParams
			f.noteGuardedRead(value, closed, deep)
			return received
		}
	case *ssa.Next:
		if root, read := f.deepRead(value); read {
			return f.deepState(root, value, current)
		}
	case *ssa.TypeAssert:
		if value.Index == 0 && tuple.CommaOk {
			return f.guarded(tuple, Origin{Kind: FailedAssertion, Pos: tuple.Pos()})
		}
	}
	return Value{State: Unknown}
}

// noteGuardedRead remembers a comma-ok read's guard when what was written
// into its collection may be nil, so the join with the guarded miss no
// longer hides that a passed ok rules the miss out. Like a definition, the
// remembered state only rises across passes, so lookups stay monotone.
func (f *flow) noteGuardedRead(read ssa.Value, miss, written Value) {
	if miss.State != NilWithError || !written.Nilable() {
		return
	}
	if f.guardedReads == nil {
		f.guardedReads = make(map[ssa.Value]guardedRead)
	}
	if earlier, known := f.guardedReads[read]; known {
		written = Join(earlier.written, written)
	}
	f.guardedReads[read] = guardedRead{guards: miss.Guards, written: written}
}

// guarded returns the NilWithError state of result 0 of tuple, guarded by
// result 1. A discarded guard makes the value MayNil.
func (f *flow) guarded(tuple ssa.Value, origin Origin) Value {
	value := Value{State: NilWithError}.withOrigin(origin)
	guard := extractOf(tuple, 1)
	if guard == nil || !hasUses(guard) {
		value.State = MayNil
		return value.withOrigin(Origin{Kind: ErrorDiscarded, Pos: tuple.Pos()})
	}
	value.Guards = guardOf(guard)
	return value
}

// callResult instantiates result index of the callee's summary at a call:
// FromParams joins the floor with the arguments' states, NilWithError is
// guarded by the call's own result, and a discarded guard makes the result
// MayNil.
func (f *flow) callResult(call *ssa.Call, index int, current *facts) Value {
	callee, known := f.resolver.Resolve(&call.Call)
	if !known || index >= len(callee.Summary.Results) {
		return Value{State: Unknown}
	}
	result := callee.Summary.Results[index]
	if result.State == ResultUnknown {
		if state, aliased := f.aliasedResult(call, index, current); aliased {
			return state
		}
	}
	origin := Origin{
		Kind: CalleeResult,
		Callee: callee.Object,
		Index: index,
		Reason: result.Reason,
		Pos: call.Pos(),
	}
	state := f.instantiate(call, result, origin, current)
	if state.State == NilWithError {
		state.Guards = withBesides(call, index, callee.Summary.Besides, state.Guards)
	}
	return state
}

// withBesides marks each guard of a call's nil-with-error result with the
// sentinel errors it is not nil beside, so the guard passes for it where
// the error is known to be one of them (DEVELOP-7123). The value's state
// and its guard set, as callGuard gives it, carry the same marks, so a
// merge compares them alike.
func withBesides(call *ssa.Call, index int, besides []Beside, guards guardSet) guardSet {
	if len(besides) == 0 {
		return guards
	}
	guards = slices.Clone(guards)
	for _, beside := range besides {
		if beside.Result != index {
			continue
		}
		guard := extractOf(call, beside.Error)
		for position := range guards {
			if guards[position].value == guard && !guards[position].inverted {
				guards[position].besides = unionSentinels(
					guards[position].besides,
					beside.Sentinel,
				)
			}
		}
	}
	return guards
}

// sentinelCompared returns the error a condition finds to be a package
// variable of error type, and that variable as package/path.Name: the
// first argument of `errors.Is(err, Sentinel)` or the other operand of
// `err == Sentinel`.
func sentinelCompared(cond ssa.Value) (ssa.Value, string) {
	sentinel := sentinelOf
	switch cond := cond.(type) {
	case *ssa.Call:
		callee := cond.Call.StaticCallee()
		if callee == nil ||
			callee.Pkg == nil ||
			callee.Pkg.Pkg.Path() != "errors" ||
			callee.Name() != "Is" ||
			len(cond.Call.Args) != 2 {
			return nil, ""
		}
		if name := sentinel(cond.Call.Args[1]); name != "" {
			return stripConversions(cond.Call.Args[0]), name
		}
	case *ssa.BinOp:
		if cond.Op != token.EQL && cond.Op != token.NEQ {
			return nil, ""
		}
		if name := sentinel(cond.Y); name != "" {
			return stripConversions(cond.X), name
		}
		if name := sentinel(cond.X); name != "" {
			return stripConversions(cond.Y), name
		}
	}
	return nil, ""
}

// instantiate gives a callee's result summary, or a shape entry of one,
// its state at a call.
func (f *flow) instantiate(call *ssa.Call, result Result, origin Origin, current *facts) Value {
	switch result.State {
	case ResultBottom:
		return Value{}
	case ResultNonNil:
		return Value{State: NonNil}
	case ResultUnknown:
		return Value{State: Unknown}
	case ResultFromParams:
		if result.AllParams && f.someArgumentNonNil(call, result.Params, current) {
			return Value{State: NonNil}
		}
		// With no argument at all for its variadic parameters, every
		// argument is vacuously nil, as `errors.Join()` returns nil.
		if result.AllParams && noArguments(call, result.Params) {
			return Value{State: MayNil}.withOrigin(origin)
		}
		state := Value{State: result.Floor}
		for _, param := range paramIndexes(result.Params) {
			state = Join(state, f.argumentState(call, param, current))
		}
		return f.withArgumentElements(call, result, state, current)
	case ResultNilWithError:
		// A discarded guard, even one of several, could be the one that
		// failed, so the result is then MayNil.
		guards, kept := resultGuards(call, result)
		if !kept {
			return Value{State: MayNil}.withOrigin(origin).withOrigin(
				Origin{Kind: ErrorDiscarded, Pos: call.Pos()},
			)
		}
		state := Value{State: NilWithError, Guards: guards}.withOrigin(origin)
		for _, param := range paramIndexes(result.Params) {
			state = Join(state, f.argumentState(call, param, current))
		}
		return f.withArgumentElements(call, result, state, current)
	}
	return Value{State: MayNil}.withOrigin(origin)
}

// withArgumentElements joins into state the elements of each argument a
// result's element entry may be, as they are at the call.
func (f *flow) withArgumentElements(
	call *ssa.Call,
	result Result,
	state Value,
	current *facts,
) Value {
	for _, param := range paramIndexes(result.ElementParams) {
		argument := argumentFor(&call.Call, param)
		if argument == nil || !deepElements(argument.Type()) {
			continue
		}
		state = Join(state, f.deepState(f.deepRoot(argument), call, current))
	}
	return state
}

// someArgumentNonNil reports whether the argument for one of params is not
// nil, counting each element of a variadic slice the call builds in place.
func (f *flow) someArgumentNonNil(call *ssa.Call, params uint64, current *facts) bool {
	common := &call.Call
	signature := calleeSignature(common)
	for _, param := range paramIndexes(params) {
		argument := argumentFor(common, param)
		if argument == nil {
			continue
		}
		if signature.Variadic() && param == signature.Params().Len() - 1 {
			elements, inPlace := inPlaceElements(argument, call)
			if !inPlace {
				continue
			}
			for _, element := range elements {
				if nonNilOrUnsolved(f.lookup(element, current).State) {
					return true
				}
			}
			continue
		}
		if nonNilOrUnsolved(f.lookup(argument, current).State) {
			return true
		}
	}
	return false
}

// noArguments reports whether every one of params is a variadic parameter
// the call passes no element for.
func noArguments(call *ssa.Call, params uint64) bool {
	common := &call.Call
	signature := calleeSignature(common)
	indexes := paramIndexes(params)
	if len(indexes) == 0 {
		return false
	}
	for _, param := range indexes {
		if !signature.Variadic() || param != signature.Params().Len() - 1 {
			return false
		}
		constant_, isConst := argumentFor(common, param).(*ssa.Const)
		if !isConst || !constant_.IsNil() {
			return false
		}
	}
	return true
}

// nonNilOrUnsolved reports whether a state is NonNil, or Bottom, which a
// value still rising to its final state has; counting it keeps the result
// monotone, and at the fixed point Bottom marks only unreached code.
func nonNilOrUnsolved(state State) bool {
	return state == Bottom || state == NonNil
}

// argumentState returns the state of the argument passed to parameter param
// (-1 for the receiver). A variadic parameter contributes the join of its
// elements when the call builds the slice in place, and Unknown otherwise.
func (f *flow) argumentState(call *ssa.Call, param int, current *facts) Value {
	common := &call.Call
	argument := argumentFor(common, param)
	if argument == nil {
		return Value{State: Unknown}
	}
	signature := calleeSignature(common)
	if signature.Variadic() && param == signature.Params().Len() - 1 {
		return f.variadicState(argument, call, current)
	}
	return f.lookup(argument, current)
}

// variadicState joins the elements of a variadic slice that the call
// builds in place, and is Unknown for any other slice.
func (f *flow) variadicState(argument ssa.Value, call *ssa.Call, current *facts) Value {
	elements, inPlace := inPlaceElements(argument, call)
	if !inPlace {
		return Value{State: Unknown}
	}
	state := Value{}
	for _, element := range elements {
		state = Join(state, f.lookup(element, current))
	}
	return state
}

// inPlaceElements returns the values a call stores into a variadic slice it
// builds in place: an array allocated, filled once at each constant index
// and sliced whole in the call's own block before the call, with nothing
// else using it. Any other slice, such as a local array filled under a
// branch, or no arguments at all, is not in place.
func inPlaceElements(argument ssa.Value, call *ssa.Call) ([]ssa.Value, bool) {
	slice, isSlice := argument.(*ssa.Slice)
	if !isSlice || slice.Low != nil || slice.High != nil || slice.Max != nil {
		return nil, false
	}
	array, isAlloc := slice.X.(*ssa.Alloc)
	block := call.Block()
	if !isAlloc || array.Block() != block || slice.Block() != block {
		return nil, false
	}
	positions := make(map[ssa.Instruction]int, len(block.Instrs))
	for index, instruction := range block.Instrs {
		positions[instruction] = index
	}
	before := func(first, second ssa.Instruction) bool {
		at, found := positions[first]
		return found && at < positions[second]
	}
	if !before(array, slice) || !before(slice, call) {
		return nil, false
	}
	for _, use := range referrers(slice) {
		if _, debug := use.(*ssa.DebugRef); !debug && use != call {
			// The slice could be written before the call.
			return nil, false
		}
	}
	arrayType, isArray := derefType(array.Type()).Underlying().(*types.Array)
	if !isArray {
		return nil, false
	}
	elements := make([]ssa.Value, arrayType.Len())
	for _, referrer := range referrers(array) {
		switch user := referrer.(type) {
		case *ssa.DebugRef:
		case *ssa.Slice:
			if user != slice {
				return nil, false
			}
		case *ssa.IndexAddr:
			index, isConst := user.Index.(*ssa.Const)
			if !isConst {
				return nil, false
			}
			position, exact := constant.Int64Val(index.Value)
			stores := referrers(user)
			if !exact ||
				position < 0 ||
				position >= int64(len(elements)) ||
				len(stores) != 1 {
				return nil, false
			}
			store, isStore := stores[0].(*ssa.Store)
			if !isStore ||
				store.Addr != user ||
				elements[position] != nil ||
				!before(user, store) ||
				!before(store, slice) {
				return nil, false
			}
			elements[position] = store.Val
		default:
			return nil, false
		}
	}
	for _, element := range elements {
		if element == nil {
			return nil, false
		}
	}
	return elements, true
}

// callGuard returns the guards of result index of a call: its own error or
// ok results when the summary is NilWithError, and for FromParams the one
// guard set the arguments in the set share, since the result is then nil
// only when such an argument is. It returns nil otherwise.
func (f *flow) callGuard(call *ssa.Call, index int) guardSet {
	callee, known := f.resolver.Resolve(&call.Call)
	if !known || index >= len(callee.Summary.Results) {
		return nil
	}
	result := callee.Summary.Results[index]
	switch result.State {
	case ResultNilWithError:
		guards, kept := resultGuards(call, result)
		if !kept {
			return nil
		}
		return withBesides(call, index, callee.Summary.Besides, guards)
	case ResultFromParams:
		var shared guardSet
		for _, param := range paramIndexes(result.Params) {
			argument := argumentFor(&call.Call, param)
			if argument == nil {
				continue
			}
			guards := f.guards[argument]
			if guards == nil {
				continue
			}
			if shared != nil && !guards.equal(shared) {
				return nil
			}
			shared = guards
		}
		return shared
	}
	return nil
}

// resultGuards returns the call's own results that guard a NilWithError
// result, each in its polarity, and reports false when one of them is not
// extracted or never used.
func resultGuards(call *ssa.Call, result Result) (guardSet, bool) {
	guards := make(guardSet, 0, maxGuards)
	for _, index := range paramIndexes(result.Guards << 1) {
		guard := extractOf(call, index)
		if guard == nil || !hasUses(guard) {
			return nil, false
		}
		guards = append(
			guards,
			guardLiteral{value: guard, inverted: result.Inverted & (1 << index) != 0},
		)
	}
	return guards.normalize()
}

// conditionPos returns a position for a branch condition, for the origins
// its refinement adds: the comparison or negation, or the call whose ok
// result is tested. An If instruction has no position of its own.
func conditionPos(cond ssa.Value) token.Pos {
	switch cond := cond.(type) {
	case *ssa.UnOp:
		if cond.Pos().IsValid() {
			return cond.Pos()
		}
		return conditionPos(cond.X)
	case *ssa.Extract:
		return cond.Tuple.Pos()
	}
	return cond.Pos()
}

// refineCondition applies what the branch on cond being truth teaches.
func (f *flow) refineCondition(cond ssa.Value, truth bool, current *facts, pos token.Pos) {
	// An error found to be a sentinel passes the guards of the values not
	// nil beside it (DEVELOP-7123).
	if err, sentinel := sentinelCompared(cond); err != nil {
		holds := truth
		if binary, isBinary := cond.(*ssa.BinOp); isBinary && binary.Op == token.NEQ {
			holds = !truth
		}
		if holds {
			// The error may be a load of a stored call result, as a named
			// result in a function with a deferred call, which the guard
			// names by the stored value.
			for range maxForwarding {
				current.isSentinel(err, sentinel)
				source, forwarded := f.forwardedSource(err)
				if !forwarded {
					break
				}
				err = stripConversions(source)
			}
		}
	}
	switch cond := cond.(type) {
	case *ssa.BinOp:
		// A positive length proves its operand is not nil, as in
		// `if len(m) == 0 { return }` (DEVELOP-7794).
		if operand, found := positiveLength(cond, truth); found {
			f.refineNil(operand, false, current, pos, false)
			return
		}
		if cond.Op != token.EQL && cond.Op != token.NEQ {
			return
		}
		if operand := comparedWithNil(cond); operand != nil {
			// The comparison is the caller's own, even inside a callee's
			// argument, as `require.True(t, p == nil)`.
			inherited := f.conditionOrigin
			f.conditionOrigin = Origin{}
			f.refineNil(operand, (cond.Op == token.EQL) == truth, current, pos, false)
			f.conditionOrigin = inherited
			return
		}
		// `ok == true`, `false != ok` and the like branch on ok itself.
		if operand, value, found := comparedWithBool(cond); found {
			f.refineCondition(
				operand,
				(cond.Op == token.EQL) == truth == value,
				current,
				pos,
			)
		}
		return
	case *ssa.UnOp:
		if cond.Op == token.NOT {
			f.refineCondition(cond.X, !truth, current, pos)
			return
		}
		// A load that reads a stored condition branches on it.
		if source, forwarded := f.forwardedSource(cond); forwarded {
			f.refineCondition(source, truth, current, pos)
		}
	case *ssa.ChangeType:
		// A conversion to a named bool type, such as flag(ok).
		f.refineCondition(cond.X, truth, current, pos)
		return
	case *ssa.Extract:
		// A bool first result beside others, as ok in `ok, err :=
		// accepted(err)`, carries its callee's conditions too.
		if call, isCall := cond.Tuple.(*ssa.Call); isCall && cond.Index == 0 {
			if callee, known := f.resolver.Resolve(&call.Call); known {
				conditions, when := callee.Summary.FalseOnlyIf, whenFalse
				if truth {
					conditions, when = callee.Summary.TrueOnlyIf, whenTrue
				}
				f.applyConditions(&call.Call, conditions, current, pos, when)
				f.refineSiblingResults(call, current)
			}
		}
	case *ssa.Call:
		if callee, known := f.resolver.Resolve(&cond.Call); known {
			if truth {
				f.applyConditions(
					&cond.Call,
					callee.Summary.TrueOnlyIf,
					current,
					pos,
					whenTrue,
				)
			} else {
				f.applyConditions(
					&cond.Call,
					callee.Summary.FalseOnlyIf,
					current,
					pos,
					whenFalse,
				)
			}
		}
	}
	f.refineBool(cond, truth, current, pos)
}

// positiveLength returns x when cond being truth proves that len(x) is
// above zero: a comparison of len(x) with an integer constant, such as
// `len(m) > 0`, `len(m) != 0`, `0 < len(m)` or a failed `len(m) == 0`.
// A nil map or channel has length zero.
func positiveLength(cond *ssa.BinOp, truth bool) (ssa.Value, bool) {
	// Interfaces compare dynamic types too, so any(int64(0)) != any(len(m))
	// holds even for a nil m.
	if types.IsInterface(cond.X.Type()) {
		return nil, false
	}
	op, length, limit := cond.Op, cond.X, cond.Y
	if _, isConst := limit.(*ssa.Const); !isConst {
		op, length, limit = mirrored(op), cond.Y, cond.X
	}
	value, isConst := intConst(limit)
	operand := lenOperand(length)
	if !isConst || operand == nil || !nilCapable(operand.Type()) {
		return nil, false
	}
	if !truth {
		op = negated(op)
	}
	switch op {
	case token.NEQ:
		return operand, value == 0
	case token.EQL, token.GEQ:
		return operand, value >= 1
	case token.GTR:
		return operand, value >= 0
	}
	return nil, false
}

// mirrored returns the comparison that holds with its operands swapped.
func mirrored(op token.Token) token.Token {
	switch op {
	case token.LSS:
		return token.GTR
	case token.GTR:
		return token.LSS
	case token.LEQ:
		return token.GEQ
	case token.GEQ:
		return token.LEQ
	}
	return op
}

// negated returns the comparison that holds when op does not.
func negated(op token.Token) token.Token {
	switch op {
	case token.EQL:
		return token.NEQ
	case token.NEQ:
		return token.EQL
	case token.LSS:
		return token.GEQ
	case token.GEQ:
		return token.LSS
	case token.GTR:
		return token.LEQ
	case token.LEQ:
		return token.GTR
	}
	return op
}

// refineSiblingResults marks non-nil the other results of a call that,
// passing a parameter through, are non-nil now that conditions refined
// the arguments, as err in `ok, err := accepted(err)` once ok fails.
func (f *flow) refineSiblingResults(call *ssa.Call, current *facts) {
	if call.Referrers() == nil {
		return
	}
	for _, user := range *call.Referrers() {
		sibling, isExtract := user.(*ssa.Extract)
		if !isExtract || sibling.Index == 0 || !nilCapable(sibling.Type()) {
			continue
		}
		if f.callResult(call, sibling.Index, current).State == NonNil {
			current.setNonNil(sibling)
			// A sibling made non-nil from an argument whose fact may not
			// hold may be nil too.
			// The receiver the conditions refine, as an interface method
			// call's Value or a bound method value's binding, need not be
			// among the arguments. An interface receiver is never sure.
			arguments := call.Call.Args
			if receiver := argumentFor(&call.Call, -1); receiver != nil {
				arguments = append([]ssa.Value{receiver}, arguments...)
			}
			if slices.ContainsFunc(
				arguments,
				func(argument ssa.Value) bool {
					return !current.sure(argument)
				},
			) {
				current.markUnsure(sibling)
			}
		}
	}
}

// refineNil records that operand is nil or not, and so does the operand of
// a conversion it came from. A nil error passes it as a guard, and a
// non-nil one fails it. throughInterface also refines the operand of a
// conversion to an interface.
func (f *flow) refineNil(
	operand ssa.Value,
	isNil bool,
	current *facts,
	pos token.Pos,
	throughInterface bool,
) {
	// A value that cannot be in the refined state ends the path: a branch
	// that requires it is never taken, and an assertion that requires it
	// does not return.
	if !f.untrusted && f.contradicts(operand, isNil, current, throughInterface) {
		current.dead = true
	}
	if isNil {
		current.pass(operand)
		if nilCapable(operand.Type()) {
			// An untrusted refinement that restates a sure fact, as
			// assert.Nil(t, p) inside `if p == nil`, leaves it sure
			// (DEVELOP-7368), as refineBool does for a bool.
			_, checked := current.checkedNil[operand]
			restated := checked && current.sure(operand)
			current.setCheckedNil(operand, pos)
			if f.conditionOrigin.Kind == CalleeCondition {
				current.condition(operand, f.conditionOrigin)
			}
			if (f.untrusted || throughInterface) && !restated {
				current.markUnsure(operand)
			}
		}
		f.applyNilErrorConditions(operand, current, pos)
	} else {
		current.fail(operand, Origin{Kind: GuardFailed, Pos: pos})
		if nilCapable(operand.Type()) {
			_, known := current.nonNil[operand]
			restated := known && current.sure(operand)
			current.setNonNil(operand)
			if (f.untrusted || throughInterface) && !restated {
				current.markUnsure(operand)
			}
		}
	}
	if source, forwarded := f.forwardedSource(operand); forwarded {
		f.refineNil(source, isNil, current, pos, throughInterface)
	}
	switch converted := operand.(type) {
	case *ssa.ChangeType:
		f.refineNil(converted.X, isNil, current, pos, throughInterface)
	case *ssa.ChangeInterface:
		f.refineNil(converted.X, isNil, current, pos, throughInterface)
	case *ssa.MakeInterface:
		if throughInterface {
			f.refineNil(converted.X, isNil, current, pos, throughInterface)
		}
	}
}

// contradicts reports whether operand cannot be in the refined state: the
// nil constant refined as non-nil, or a value made by an allocation, or an
// interface made from a concrete value that the refinement does not see
// through, refined as nil. Facts are not consulted: a nil fact may come
// from a check that sees through a typed nil in an interface, or from an
// assertion that continued.
func (f *flow) contradicts(operand ssa.Value, isNil bool, _ *facts, throughInterface bool) bool {
	for range maxForwarding {
		converted, isChange := operand.(*ssa.ChangeType)
		if !isChange {
			break
		}
		operand = converted.X
	}
	if !isNil {
		constant_, isConst := operand.(*ssa.Const)
		return isConst && constant_.IsNil()
	}
	switch operand.(type) {
	case *ssa.Alloc, *ssa.MakeMap, *ssa.MakeChan, *ssa.MakeClosure, *ssa.MakeSlice:
		return true
	case *ssa.MakeInterface:
		return !throughInterface
	}
	return false
}

// applyNilErrorConditions applies, where a call's final error result is
// nil, the non-nil and nil conditions its callee declares or infers for
// that case.
func (f *flow) applyNilErrorConditions(operand ssa.Value, current *facts, pos token.Pos) {
	var call *ssa.Call
	switch value := operand.(type) {
	case *ssa.Call:
		if _, tuple := value.Type().(*types.Tuple); !tuple {
			call = value
		}
	case *ssa.Extract:
		tuple, isCall := value.Tuple.(*ssa.Call)
		if isCall && value.Index == tuple.Call.Signature().Results().Len() - 1 {
			call = tuple
		}
	}
	if call == nil || !isErrorType(operand.Type()) {
		return
	}
	callee, known := f.resolver.Resolve(&call.Call)
	if !known || len(callee.Summary.NilErrorOnlyIf) == 0 {
		return
	}
	f.applyConditions(&call.Call, callee.Summary.NilErrorOnlyIf, current, pos, whenNilError)
}

// refineBool records a bool's value as a guard: an ok guard passes when true
// and fails when false. A true ok from a comma-ok assertion to an interface
// type also makes its value non-nil, since a nil interface matches no type.
func (f *flow) refineBool(value ssa.Value, truth bool, current *facts, pos token.Pos) {
	// A load that reads a stored value refines that value too.
	if source, forwarded := f.forwardedSource(value); forwarded {
		f.refineBool(source, truth, current, pos)
	}
	// An assumption that restates a sure fact, as assertTrue(c) inside
	// `if c`, leaves it sure, as step keeps an earlier genuine nil check.
	known, isKnown := current.boolValue(value)
	restated := isKnown && known == truth && current.sure(value)
	current.setTruth(value, truth, pos)
	if f.untrusted && !restated {
		current.markUnsure(value)
	}
	if !truth {
		return
	}
	extract, isExtract := value.(*ssa.Extract)
	if !isExtract || extract.Index != 1 {
		return
	}
	// A key present in a map means the map is not nil.
	if lookup, isLookup := extract.Tuple.(*ssa.Lookup); isLookup && lookup.CommaOk {
		if _, isMap := lookup.X.Type().Underlying().(*types.Map); isMap {
			current.setNonNil(lookup.X)
			if f.untrusted {
				current.markUnsure(lookup.X)
			}
		}
		return
	}
	assertion, isAssert := extract.Tuple.(*ssa.TypeAssert)
	if !isAssert || !types.IsInterface(assertion.AssertedType) {
		return
	}
	if asserted := extractOf(assertion, 0); asserted != nil {
		current.setNonNil(asserted)
		if f.untrusted {
			current.markUnsure(asserted)
		}
	}
}

// maxGuardPasses bounds the passes that settle Phi guards. A Phi guard
// that still changes after it is dropped, so that Phi is MayNil when its
// operands may be nil.
const maxGuardPasses = 8

// computeGuards fixes the guards each value carries when it is NilWithError:
// a comma-ok result's ok, a call's guarding results, a conversion's
// operand's guards, and for a Phi guards chosen from its operands' guards.
// Passes in reverse postorder repeat until no guard changes, so a loop Phi
// also sees the guards of operands on its back edges. Fixing the guards from
// structure before solving keeps the Phi join monotone: it never switches
// guard as operands rise from Bottom. A value whose guards still change at
// the last pass, or that loses its guards, carries none from then on.
func (f *flow) computeGuards() {
	for pass := 1; ; pass++ {
		changed := f.assignGuards()
		if len(changed) == 0 {
			return
		}
		if pass == maxGuardPasses {
			for _, value := range changed {
				f.dropGuards(value)
			}
			return
		}
	}
}

// dropGuards makes a value carry no guard for good.
func (f *flow) dropGuards(value ssa.Value) {
	delete(f.guards, value)
	f.guardsTop[value] = true
}

// assignGuards runs one pass over the reachable blocks and returns the
// values whose guards changed.
func (f *flow) assignGuards() []ssa.Value {
	changed := make([]ssa.Value, 0)
	for _, block := range f.order {
		for _, instruction := range block.Instrs {
			var guards guardSet
			switch typed := instruction.(type) {
			case *ssa.Extract:
				guards = guardOf(commaOkGuard(typed))
				if call, isCall := typed.Tuple.(*ssa.Call);
					isCall && guards == nil {
					guards = f.callGuard(call, typed.Index)
				}
			case *ssa.Call:
				if _, tuple := typed.Type().(*types.Tuple); !tuple {
					guards = f.callGuard(typed, 0)
				}
			case *ssa.ChangeType:
				guards = f.guards[typed.X]
			case *ssa.ChangeInterface:
				guards = f.guards[typed.X]
			case *ssa.Convert:
				guards = f.guards[typed.X]
			case *ssa.UnOp:
				// A load that reads a stored value carries its guards, and
				// one that reads an out-parameter the guard of its call.
				if source := f.canonical(typed); source != ssa.Value(typed) {
					guards = f.guards[source]
				} else if local, found := f.locals[typed];
					found && local.call != nil {
					guards = guardOf(local.guard())
				} else {
					guards = f.shapeGuard(typed)
				}
			case *ssa.Phi:
				guards = f.phiGuard(typed)
			}
			value, isValue := instruction.(ssa.Value)
			if !isValue || f.guardsTop[value] || f.guards[value].equal(guards) {
				continue
			}
			changed = append(changed, value)
			if guards == nil {
				f.dropGuards(value)
			} else {
				f.guards[value] = guards
			}
		}
	}
	return changed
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
			if ok := extractOf(tuple, 1); ok != nil {
				return ok
			}
		}
	case *ssa.TypeAssert:
		if tuple.CommaOk {
			if ok := extractOf(tuple, 1); ok != nil {
				return ok
			}
		}
	}
	return nil
}

// phiGuard chooses a Phi's guards. When every guarded edge carries the same
// set and each of its guards strictly dominates the merge, that set guards
// the Phi. Otherwise each edge's guard maps to a guard Phi in the same block
// that carries it on that edge, or, failing that, stays when it strictly
// dominates the merge; a guard that maps to neither leaves the Phi unguarded.
// A Phi with no guarded edge may still be guarded by an error Phi beside its
// nil operands.
func (f *flow) phiGuard(phi *ssa.Phi) guardSet {
	guards := f.markedPhiGuard(phi)
	// A sentinel mark holds only for the declaring call's own result: a
	// nil that reaches the merge another way is nil beside any error.
	seen := make(map[*ssa.BasicBlock]int)
	for index, edge := range phi.Edges {
		pred := phi.Block().Preds[index]
		occurrence := seen[pred]
		seen[pred]++
		if f.nthEdgeFacts(pred, phi.Block(), occurrence) != nil &&
			f.guards[edge] == nil &&
			isNilConst(stripConversions(edge)) {
			return guards.withoutBesides()
		}
	}
	return guards
}

// markedPhiGuard returns a Phi's guards as its edges' guards give them,
// sentinel marks included.
func (f *flow) markedPhiGuard(phi *ssa.Phi) guardSet {
	edges := make(map[int]guardSet)
	var shared guardSet
	sharedByAll := true
	seen := make(map[*ssa.BasicBlock]int)
	for index, edge := range phi.Edges {
		pred := phi.Block().Preds[index]
		occurrence := seen[pred]
		seen[pred]++
		if f.nthEdgeFacts(pred, phi.Block(), occurrence) == nil {
			// A dead edge, such as one after a call that never returns,
			// imposes no guard.
			continue
		}
		guards := f.guards[edge]
		if guards == nil {
			continue
		}
		if len(edges) == 0 {
			shared = guards
		} else if !guards.equal(shared) {
			sharedByAll = false
		}
		edges[index] = guards
	}
	if len(edges) == 0 {
		return guardOf(f.failingGuardPhi(phi))
	}
	if sharedByAll && f.setDominates(shared, phi.Block()) {
		return shared
	}
	candidates := f.guardPhis(phi, edges)
	var mapped guardSet
	for index, guards := range edges {
		for _, guard := range guards {
			target := guardPhiOn(candidates, index, guard.value, f)
			switch {
			case target != nil:
				guard.value = target
			case f.guardDominates(guard.value, phi.Block()):
			default:
				return nil
			}
			joined, fits := mapped.union(guardSet{guard})
			if !fits {
				return nil
			}
			mapped = joined
		}
	}
	return mapped
}

// setDominates reports whether every guard of a set strictly dominates
// block.
func (f *flow) setDominates(guards guardSet, block *ssa.BasicBlock) bool {
	for _, guard := range guards {
		if !f.guardDominates(guard.value, block) {
			return false
		}
	}
	return true
}

// failingGuardPhi returns the error Phi beside a Phi whose nil operands all
// arrive with a known non-nil error, as when a switch leaves a value nil on
// the cases that set an error. The value is then nil only when the error
// is not; joinPhi checks each edge's state.
func (f *flow) failingGuardPhi(phi *ssa.Phi) ssa.Value {
	nilEdges := make([]int, 0, len(phi.Edges))
	for index, edge := range phi.Edges {
		if constant, isConst := edge.(*ssa.Const); isConst && constant.IsNil() {
			nilEdges = append(nilEdges, index)
		}
	}
	if len(nilEdges) == 0 {
		return nil
	}
	for _, instruction := range phi.Block().Instrs {
		candidate, isPhi := instruction.(*ssa.Phi)
		if !isPhi {
			break
		}
		if candidate == phi || !isErrorType(candidate.Type()) {
			continue
		}
		fails := true
		for _, index := range nilEdges {
			if !f.knownNonNil(candidate.Edges[index]) {
				fails = false
				break
			}
		}
		if fails {
			return candidate
		}
	}
	return nil
}

// joinPhi joins a Phi's operands, each under the facts on its own edge.
// Operands that are NilWithError on some edges and NonNil, Unknown or Bottom
// on the rest join to NilWithError under the Phi's fixed guards, provided
// each operand's guards are among those the Phi's guards expect on its
// edge; anything else that may be nil makes the Phi MayNil.
func (f *flow) joinPhi(phi *ssa.Phi) Value {
	return f.joinPhiOver(phi, nil)
}

// joinPhiOver joins a Phi over the edges feasible marks, or all of them
// when feasible is nil, as where observed bools rule some edges out.
func (f *flow) joinPhiOver(phi *ssa.Phi, feasible []bool) Value {
	joined := Value{}
	guards := f.guards[phi]
	if guards == nil && feasible != nil {
		guards = f.feasibleGuards(phi, feasible)
	}
	consistent, guarded, mayNil := guards != nil, false, false
	block := phi.Block()
	seen := make(map[*ssa.BasicBlock]int)
	for index, edge := range phi.Edges {
		pred := block.Preds[index]
		occurrence := seen[pred]
		seen[pred]++
		edgeFacts := f.nthEdgeFacts(pred, block, occurrence)
		if edgeFacts == nil || edgeFacts.dead || feasible != nil && !feasible[index] {
			continue
		}
		state := f.lookup(edge, edgeFacts)
		expected := f.expectedGuards(guards, phi, index)
		switch state.State {
		case NilWithError:
			// An operand can carry a guard its edge does not expect, such as
			// a FromParams result whose arguments' guards conflict; it is
			// then not guarded by the Phi's guards.
			guarded = true
			consistent = consistent && state.Guards.subsetOf(expected)
		case MayNil:
			// A nil that arrives beside a failing guard, as in
			// `err = ErrFull` on a path that leaves the value nil, is nil
			// only when that guard fails.
			if guards != nil && f.someGuardFailsOn(expected, edgeFacts) {
				// The nil arrives beside the failing guard, not as the
				// declaring call's result, so no sentinel mark holds.
				guarded = true
				guards = guards.withoutBesides()
				state.State, state.Guards = NilWithError, guards
			} else {
				mayNil = true
			}
		}
		joined = Join(joined, state)
	}
	if mayNil || !guarded {
		return joined
	}
	if consistent {
		joined.State, joined.Guards = NilWithError, guards
	} else {
		joined.State, joined.Guards = MayNil, nil
	}
	return joined
}

// feasibleGuards returns the guards a Phi has over its feasible edges
// alone: the guards every feasible operand carries, each named by the
// merge's Phi that takes it on that edge, so facts about the merge's flags
// reach them. It is nil unless every feasible operand agrees.
func (f *flow) feasibleGuards(phi *ssa.Phi, feasible []bool) guardSet {
	block := phi.Block()
	var common guardSet
	for index, edge := range phi.Edges {
		if !feasible[index] {
			continue
		}
		state := f.defs[edge]
		// Operands that cannot be nil need no guard; one that may be nil
		// unguarded leaves the Phi unguarded.
		switch state.State {
		case MayNil:
			return nil
		case NilWithError:
		default:
			continue
		}
		renamed := make(guardSet, 0, len(state.Guards))
		for _, guard := range state.Guards {
			found := false
			for _, instruction := range block.Instrs {
				flag, isPhi := instruction.(*ssa.Phi)
				if !isPhi {
					break
				}
				if f.canonical(flag.Edges[index]) == f.canonical(guard.value) {
					guard.value = flag
					found = true
					break
				}
			}
			if !found {
				return nil
			}
			renamed = append(renamed, guard)
		}
		renamed, valid := renamed.normalize()
		if !valid {
			return nil
		}
		if common == nil {
			common = renamed
		} else if !common.equal(renamed) {
			return nil
		}
	}
	return common
}

// expectedGuards returns the guards an operand on edge index may carry for
// a Phi guarded by guards: each guard Phi's operand on that edge, in its
// polarity and canonical, and each other guard itself.
func (f *flow) expectedGuards(guards guardSet, phi *ssa.Phi, index int) guardSet {
	expected := make(guardSet, 0, len(guards))
	for _, guard := range guards {
		if guardPhi, isPhi := guard.value.(*ssa.Phi);
			isPhi && guardPhi.Block() == phi.Block() {
			guard.value = f.canonical(guardPhi.Edges[index])
		}
		expected = append(expected, guard)
	}
	return expected
}

// someGuardFailsOn reports whether one of the guards fails on an edge.
func (f *flow) someGuardFailsOn(guards guardSet, edgeFacts *facts) bool {
	for _, guard := range guards {
		if f.guardFailsOn(guard, edgeFacts) {
			return true
		}
	}
	return false
}

// nthEdgeFacts returns the facts on the occurrence-th edge from pred to
// block, or nil when that edge is not live or pred is unreachable.
func (f *flow) nthEdgeFacts(pred, block *ssa.BasicBlock, occurrence int) *facts {
	if f.rpo[pred.Index] < 0 {
		return nil
	}
	for index, successor := range pred.Succs {
		if successor != block {
			continue
		}
		if occurrence > 0 {
			occurrence--
			continue
		}
		if !f.live(pred, index) {
			return nil
		}
		return f.exit[pred.Index][index]
	}
	return nil
}

// guardDominates reports whether guard is defined in a block that strictly
// dominates block. A guard defined in block itself, such as in a loop
// header, may belong to another iteration than the merged value.
func (f *flow) guardDominates(guard ssa.Value, block *ssa.BasicBlock) bool {
	instruction, isInstruction := guard.(ssa.Instruction)
	if !isInstruction || instruction.Block() == nil {
		return true
	}
	return instruction.Block() != block && f.dominates(instruction.Block(), block)
}

// guardPhis returns the Phis in phi's block that carry one of each guarded
// edge's guards on that edge, so a guard maps only to a Phi that guards
// the merge on every guarded edge, as a single guard Phi does.
func (f *flow) guardPhis(phi *ssa.Phi, edges map[int]guardSet) []*ssa.Phi {
	var candidates []*ssa.Phi
	for _, instruction := range phi.Block().Instrs {
		candidate, isPhi := instruction.(*ssa.Phi)
		if !isPhi {
			break
		}
		if candidate == phi {
			continue
		}
		matches := true
		for index, guards := range edges {
			operand := f.canonical(candidate.Edges[index])
			if !slices.ContainsFunc(
				guards,
				func(guard guardLiteral) bool {
					return guard.value == operand
				},
			) {
				matches = false
				break
			}
		}
		if matches {
			candidates = append(candidates, candidate)
		}
	}
	return candidates
}

// guardPhiOn returns the first candidate whose operand on edge index is
// guard, or nil.
func guardPhiOn(candidates []*ssa.Phi, index int, guard ssa.Value, f *flow) *ssa.Phi {
	for _, candidate := range candidates {
		if f.canonical(candidate.Edges[index]) == guard {
			return candidate
		}
	}
	return nil
}

// at returns value's state just before instruction at, replaying at's block
// from its entry facts. An unreachable instruction sees Bottom, and a
// function whose solving gave up sees Unknown.
func (f *flow) at(value ssa.Value, at ssa.Instruction) Value {
	block := at.Block()
	if block == nil || block.Parent() != f.function || f.exceeded {
		return Value{State: Unknown}
	}
	if f.entry[block.Index] == nil {
		return Value{}
	}
	current := f.entry[block.Index].clone()
	for _, instruction := range f.instructions(block) {
		if instruction == at {
			return f.lookupAt(value, at, current)
		}
		f.step(instruction, current)
	}
	// at follows a call that never returns.
	return Value{}
}

// emptyInterfaceParam reports whether parameter param of a call's callee has
// an empty interface type.
func emptyInterfaceParam(common *ssa.CallCommon, param int) bool {
	signature := calleeSignature(common)
	if param < 0 || param >= signature.Params().Len() {
		return false
	}
	parameter := signature.Params().At(param).Type()
	if signature.Variadic() && param == signature.Params().Len() - 1 {
		if slice, isSlice := parameter.(*types.Slice); isSlice {
			parameter = slice.Elem()
		}
	}
	iface, isInterface := parameter.Underlying().(*types.Interface)
	return isInterface && iface.Empty()
}

// comparedWithBool returns the operand a comparison compares with a boolean
// constant, and that constant.
func comparedWithBool(comparison *ssa.BinOp) (ssa.Value, bool, bool) {
	for _, pair := range
		[][2]ssa.Value{{comparison.X, comparison.Y}, {comparison.Y, comparison.X}} {
		constant_, isConst := pair[1].(*ssa.Const)
		if !isConst || constant_.Value == nil || constant_.Value.Kind() != constant.Bool {
			continue
		}
		if _, isBool := pair[0].Type().Underlying().(*types.Basic); !isBool {
			continue
		}
		return pair[0], constant.BoolVal(constant_.Value), true
	}
	return nil, false, false
}

func isErrorType(type_ types.Type) bool {
	return types.Identical(type_, types.Universe.Lookup("error").Type())
}

// namesSymbol reports whether value is the package-level variable, read, or
// the function that symbol names, as path.Name.
func namesSymbol(value ssa.Value, symbol string) bool {
	// A conversion to a named function type, as from goconvey's Should*
	// variables to its Assertion parameter, keeps the same value.
	for range maxForwarding {
		converted, isChange := value.(*ssa.ChangeType)
		if !isChange {
			break
		}
		value = converted.X
	}
	switch value := value.(type) {
	case *ssa.UnOp:
		global, isGlobal := value.X.(*ssa.Global)
		return value.Op == token.MUL &&
			isGlobal &&
			global.Pkg != nil &&
			global.Pkg.Pkg.Path() + "." + global.Name() == symbol
	case *ssa.Function:
		return value.Pkg != nil &&
			value.Signature.Recv() == nil &&
			value.Pkg.Pkg.Path() + "." + value.Name() == symbol
	}
	return false
}

// dynamicValueReceiver returns, for a method call through an interface that
// holds a value converted from a pointer, the pointer when the method has a
// value receiver declared on the pointee: the call dereferences the pointer to get
// the receiver, so a nil one panics, as `var p *T; var e error = p;
// e.Error()` does for `func (T) Error() string`, or when the method is
// promoted from an embedded field, which the call reads through it.
func (f *flow) dynamicValueReceiver(instruction ssa.Instruction) ssa.Value {
	call, isCall := instruction.(ssa.CallInstruction)
	if !isCall || !call.Common().IsInvoke() {
		return nil
	}
	if pointer, seen := f.valueReceivers[instruction]; seen {
		return pointer
	}
	pointer := f.findValueReceiver(call)
	if f.valueReceivers == nil {
		f.valueReceivers = make(map[ssa.Instruction]ssa.Value)
	}
	f.valueReceivers[instruction] = pointer
	return pointer
}

// findValueReceiver computes dynamicValueReceiver for one call.
func (f *flow) findValueReceiver(call ssa.CallInstruction) ssa.Value {
	value := call.Common().Value
	for range maxForwarding {
		value = f.canonical(value)
		converted, isChange := value.(*ssa.ChangeInterface)
		if !isChange {
			break
		}
		value = converted.X
	}
	made, isMake := value.(*ssa.MakeInterface)
	if !isMake {
		return nil
	}
	if _, isPointer := made.X.Type().Underlying().(*types.Pointer); !isPointer {
		return nil
	}
	method := call.Common().Method
	selection := types.NewMethodSet(made.X.Type()).Lookup(method.Pkg(), method.Name())
	if selection == nil {
		return nil
	}
	object, isFunc := selection.Obj().(*types.Func)
	if !isFunc {
		return nil
	}
	receiver := object.Type().(*types.Signature).Recv()
	if receiver == nil {
		return nil
	}
	// A promoted method's wrapper reads the embedded field through the
	// pointer, which panics when it is nil, whatever the method's
	// receiver kind (DEVELOP-7298).
	if len(selection.Index()) > 1 {
		return made.X
	}
	if _, pointerReceiver := receiver.Type().Underlying().(*types.Pointer); pointerReceiver {
		return nil
	}
	return made.X
}

// errorInterface is the error interface's method set.
var errorInterface = types.Universe.Lookup("error").Type().Underlying().(*types.Interface)

// lookupAt returns value's state just before use, where current holds. A
// Phi that is nilable there may still be checked on every edge once the
// bools observed at use are carried back onto its edges, as an ok checked
// after a later merge checks the read it guards. That needs the Phi to be
// defined before use on every path, so the bools observed at use are
// about the same execution as the Phi's edges; any other value is looked
// up without correlation. Each use gets its own budget.
func (f *flow) lookupAt(value ssa.Value, use ssa.Instruction, current *facts) Value {
	definition, isInstruction := value.(ssa.Instruction)
	if !isInstruction ||
		definition.Block() == nil ||
		definition.Parent() != f.function ||
		use.Block() == nil ||
		use.Parent() != f.function ||
		!f.precedes(definition, use) {
		return f.lookup(value, current)
	}
	if f.correlating == 0 {
		// A use reached inside a correlated join, through a stored value's
		// state, shares that join's budget.
		f.correlations = maxCorrelations
	}
	return f.correlatedLookup(value, current)
}

// correlatedLookup is lookup that, for a Phi still nilable where current
// holds, tries the correlated join. The Phi must be defined before the
// point where current holds on every path to it. A correlated join that
// is not nilable answers. One that may be nil answers only where the
// plain state may be nil too, since its edges' facts can drop origins,
// such as the miss of a read whose ok passed after the merge
// (DEVELOP-7417). Otherwise the plain state stays: the correlated join
// takes raw operands, so it would lose the error a failing-guard join
// is nil with, and it does not change a finding's kind.
func (f *flow) correlatedLookup(value ssa.Value, current *facts) Value {
	result := f.lookup(value, current)
	phi, isPhi := value.(*ssa.Phi)
	if !isPhi ||
		!result.Nilable() ||
		len(current.truth) == 0 ||
		f.correlating == maxCorrelatingDepth ||
		len(phi.Edges) > maxCorrelatedEdges {
		return result
	}
	if joined, correlated := f.correlatedJoin(phi, current); correlated {
		if state := current.apply(value, joined);
			!state.Nilable() || state.State == MayNil && result.State == MayNil {
			return state
		}
	}
	return result
}

// maxCorrelatingDepth bounds the Phis a correlated join looks through and
// maxCorrelatedEdges the edges of a Phi it joins. maxCorrelations is one
// use's budget: each observed bool a join scans and each edge whose facts
// it copies costs one. Past them the plain lookup answers, which is sound,
// only less precise.
const (
	maxCorrelatingDepth = 3
	maxCorrelatedEdges = 16
	maxCorrelations = 256
)

// correlatedJoin joins a Phi's operands, each under the facts on its edge
// together with the bools observed where the Phi is used that hold on
// that edge too: a bool defined in a block that strictly dominates the
// merge has the same value on every edge into it, and a bool Phi of the
// merge is, on each edge, the operand it takes there. Both hold only when
// the Phi is defined before the point where current holds on every path to
// it, so that point sees the same execution of the merge. An edge whose
// constant flag contradicts an observed value was not taken. Each operand
// keeps its own guards, so no Phi guard is needed. It reports false when
// nothing observed reaches the edges, or the budget ran out.
func (f *flow) correlatedJoin(phi *ssa.Phi, current *facts) (Value, bool) {
	if !f.charge(len(current.truth)) {
		return Value{}, false
	}
	block := phi.Block()
	dominating := make(map[ssa.Value]truthFact)
	// Only sure bools rule out an edge: one an assumption or an inferred or
	// conditional condition set may not hold (DEVELOP-7363).
	for value, fact := range current.truth {
		if _, isConst := value.(*ssa.Const);
			!isConst && current.sure(value) && f.guardDominates(value, block) {
			dominating[value] = fact
		}
	}
	var flags []*ssa.Phi
	for _, instruction := range block.Instrs {
		flag, isPhi := instruction.(*ssa.Phi)
		if !isPhi {
			break
		}
		if _, observed := current.truth[flag]; observed && current.sure(flag) {
			flags = append(flags, flag)
		}
	}
	if len(dominating) == 0 && len(flags) == 0 {
		return Value{}, false
	}
	f.correlating++
	defer func() {
		f.correlating--
	}()
	joined := Value{}
	seen := make(map[*ssa.BasicBlock]int)
	for index, edge := range phi.Edges {
		pred := block.Preds[index]
		occurrence := seen[pred]
		seen[pred]++
		edgeFacts := f.nthEdgeFacts(pred, block, occurrence)
		if edgeFacts == nil || edgeFacts.dead {
			continue
		}
		if !f.charge(1) {
			return Value{}, false
		}
		observed := edgeFacts.clone()
		taken := true
		for value, fact := range dominating {
			taken = observe(observed, value, fact) && taken
		}
		for _, flag := range flags {
			taken = observe(
				observed,
				f.canonical(flag.Edges[index]),
				current.truth[flag],
			) &&
				taken
		}
		if !taken {
			continue
		}
		joined = Join(joined, f.correlatedLookup(edge, observed))
	}
	return joined, true
}

// charge spends cost from the current use's correlation budget, and
// reports false when not enough is left.
func (f *flow) charge(cost int) bool {
	if cost > f.correlations {
		f.correlations = 0
		return false
	}
	f.correlations -= cost
	return true
}

// observe records a bool's observed value on an edge's facts, and reports
// false when the edge surely knows the other value, so it was not taken.
func observe(edge *facts, value ssa.Value, fact truthFact) bool {
	if known, isKnown := edge.boolValue(value); isKnown && edge.sure(value) {
		return known == fact.value
	}
	edge.setTruth(value, fact.value, fact.pos)
	return true
}
