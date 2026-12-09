package nilability

import (
	"go/constant"
	"go/token"
	"go/types"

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
	guards map[ssa.Value]ssa.Value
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
	// fieldSources maps a load of a struct field to the value it reads:
	// the value an earlier store put there, or an earlier load's, when
	// nothing that could change the field runs between (divergence N11).
	fieldSources map[*ssa.UnOp]ssa.Value
	// globalReassigned holds loads of a package variable that only direct
	// stores to it may have changed since an earlier access, as after a
	// lazy initialization, with the values that may reach them: the
	// earlier store's, if the earlier access is a store, and each store's
	// between.
	globalReassigned map[*ssa.UnOp][]ssa.Value
	// locals maps a load of an address-taken local to what it reads
	// (divergence N9).
	locals map[*ssa.UnOp]localSource
}

func newFlow(function *ssa.Function, resolver Resolver) *flow {
	f := &flow{
		function: function,
		resolver: resolver,
		defs: make(map[ssa.Value]Value),
		guards: make(map[ssa.Value]ssa.Value),
		entry: make([]*facts, len(function.Blocks)),
		exit: make([][]*facts, len(function.Blocks)),
		params: make(map[*ssa.Parameter]int, len(function.Params)),
	}
	offset := 0
	if function.Signature.Recv() != nil {
		offset = 1
	}
	for index, param := range function.Params {
		f.params[param] = index - offset
	}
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
	var accesses []ssa.Instruction
	for _, block := range f.order {
		for _, instruction := range f.instructions(block) {
			switch access := instruction.(type) {
			case *ssa.MapUpdate:
				if _, isPhi := access.Map.(*ssa.Phi); !isPhi {
					accesses = append(accesses, access)
				}
			case *ssa.Lookup:
				if access.CommaOk {
					continue
				}
				if _, isMap := access.X.Type().Underlying().(*types.Map); !isMap {
					continue
				}
				if _, isPhi := access.X.(*ssa.Phi); isPhi {
					continue
				}
				for index := len(accesses) - 1; index >= 0; index-- {
					earlier := accesses[index]
					map_, key := mapAccess(earlier)
					if map_ != access.X ||
						!sameKey(key, access.Index) ||
						!f.dominates(earlier.Block(), access.Block()) {
						continue
					}
					// Only the nearest such access is tried. A global key is
					// loaded before each access, so nothing may write between
					// the earlier load and this access either.
					from := earlier
					if load, isLoad := key.(*ssa.UnOp);
						isLoad && key != access.Index {
						from = load
						if !f.precedes(load, access.Index.(*ssa.UnOp)) {
							break
						}
					}
					if !f.writesBetween(from, access) {
						repeats[access] = earlier
					}
					break
				}
				accesses = append(accesses, access)
			}
		}
	}
	return repeats
}

// repeatedState returns the state a repeated map read gives: the earlier
// read's state, or the state of the value written.
func (f *flow) repeatedState(earlier ssa.Instruction, current *facts) Value {
	if update, isUpdate := earlier.(*ssa.MapUpdate); isUpdate {
		return f.lookup(update.Value, current)
	}
	return f.lookup(earlier.(*ssa.Lookup), current)
}

func mapAccess(instruction ssa.Instruction) (ssa.Value, ssa.Value) {
	if update, isUpdate := instruction.(*ssa.MapUpdate); isUpdate {
		return update.Map, update.Key
	}
	lookup := instruction.(*ssa.Lookup)
	return lookup.X, lookup.Index
}

// sameKey reports whether two map keys are the same value: one SSA value of
// a type whose values equal themselves, equal constants, or loads of the
// same global. A constant is never NaN, so constants of any type compare.
// The caller rules out a write to the global between the two loads.
func sameKey(left, right ssa.Value) bool {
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
	if !reflexiveKey(left.Type()) {
		return false
	}
	if left == right {
		return true
	}
	leftLoad, leftIsLoad := left.(*ssa.UnOp)
	rightLoad, rightIsLoad := right.(*ssa.UnOp)
	if !leftIsLoad || !rightIsLoad || leftLoad.Op != token.MUL || rightLoad.Op != token.MUL {
		return false
	}
	global, isGlobal := leftLoad.X.(*ssa.Global)
	return isGlobal && rightLoad.X == global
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

// maxRepeatSpan bounds how many blocks writesBetween walks between two map
// accesses; a longer span counts as written, so a read far from the access
// it would repeat stays a fresh read.
const maxRepeatSpan = 256

// writesBetween reports whether an instruction that could change a map or a
// global key may run after from and before to, where from runs before to on
// every path to it: a map write, a store, a call other than len and cap, or
// a goroutine, defer or channel operation, which can hand control to code
// that writes. A path that comes back through from's block runs from again,
// so only blocks reachable from from's block without passing it again, and
// reaching to's block, count whole; from's block counts after from and to's
// block before to, or whole when a path returns to it without passing from.
func (f *flow) writesBetween(from, to ssa.Instruction) bool {
	return f.writesBetweenBy(from, to, mayWrite)
}

// writesBetweenBy is writesBetween with the predicate that decides what
// counts as a write.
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
// non-nil there, or not yet solved, or a false constant ok.
func (f *flow) guardFailsOn(guard ssa.Value, edgeFacts *facts) bool {
	if constant, isConst := guard.(*ssa.Const); isConst {
		return constant.Value != nil && constant.Value.String() == "false"
	}
	if !nilCapable(guard.Type()) {
		return false
	}
	// Bottom counts too: an operand defined later in the visiting order
	// rises to its final state, and failing it keeps the join monotone. At
	// the fixed point Bottom marks only code that is not reached.
	state := f.lookup(guard, edgeFacts).State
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
// otherwise from the facts at the end of its immediate dominator.
func (f *flow) computeFacts() {
	ends := make([]*facts, len(f.function.Blocks))
	for _, block := range f.order {
		current := &facts{}
		if block.Index != 0 {
			dominator := f.function.Blocks[f.idom[block.Index]]
			if f.edgeDominates(dominator, block) {
				current = f.liveEdgeFacts(dominator, block)
			} else {
				current = ends[dominator.Index]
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
	for _, sink := range sinksOf(instruction) {
		if nilCapable(sink.operand.Type()) {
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
	f.applyConditions(&call.Call, callee.Summary.ReturnsOnlyIf, current, call.Pos())
	if !hasUses(call) {
		f.applyConditions(&call.Call, callee.Summary.AssumesOnlyIf, current, call.Pos())
		for _, condition := range callee.Summary.AssumesOnlyIf {
			// Mark the argument and every value the assumption refined
			// through a conversion.
			for argument := argumentFor(&call.Call, condition.Param); argument != nil; {
				if current.assumed == nil {
					current.assumed = make(map[ssa.Value]struct{})
				}
				current.assumed[argument] = struct{}{}
				switch converted := argument.(type) {
				case *ssa.ChangeType:
					argument = converted.X
				case *ssa.ChangeInterface:
					argument = converted.X
				case *ssa.MakeInterface:
					argument = converted.X
				default:
					argument = nil
				}
			}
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
) {
	for _, condition := range conditions {
		argument := argumentFor(common, condition.Param)
		if argument == nil {
			continue
		}
		if condition.Conditional {
			when := argumentFor(common, condition.WhenNonNil)
			if when == nil || !f.knownNonNil(when) {
				continue
			}
		}
		switch condition.Holds {
		case ConditionNil, ConditionNonNil:
			through := !condition.Inferred &&
				emptyInterfaceParam(common, condition.Param)
			f.refineNil(
				argument,
				condition.Holds == ConditionNil,
				current,
				pos,
				through,
			)
		case ConditionTrue, ConditionFalse:
			f.refineCondition(argument, condition.Holds == ConditionTrue, current, pos)
		}
	}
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
	whenFalse := end.clone()
	f.refineCondition(branch.Cond, false, whenFalse, conditionPos(branch.Cond))
	edges[0], edges[1] = whenTrue, whenFalse
	return edges
}

// solve iterates definitions over the reachable blocks until none changes.
// Definitions only rise, and every lookup and Phi join is monotone in them,
// so the result does not depend on the visiting order.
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
	return current.apply(value, f.base(value))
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
		if source, forwarded := f.fieldSources[value]; forwarded {
			return f.lookup(source, current)
		}
		if source, local := f.locals[value]; local {
			return f.localState(value, source, current)
		}
		if reaching, reassigned := f.globalReassigned[value]; reassigned {
			// The read gives one of the reaching values; it is Unknown
			// unless one of them may be nil.
			joined := Value{}
			for _, candidate := range reaching {
				joined = Join(joined, f.lookup(candidate, current))
			}
			if joined.Nilable() {
				return joined
			}
			return Value{State: Unknown}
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
	case *ssa.Lookup:
		if _, keyed := f.rangeKeys[value]; keyed {
			return Value{State: Unknown}
		}
		if earlier, repeated := f.repeats[value]; repeated {
			return f.repeatedState(earlier, current)
		}
		return Value{State: MayNil}.withOrigin(Origin{Kind: MapRead, Pos: value.Pos()})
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

func (f *flow) extract(value *ssa.Extract, current *facts) Value {
	switch tuple := value.Tuple.(type) {
	case *ssa.Call:
		return f.callResult(tuple, value.Index, current)
	case *ssa.Lookup:
		if value.Index == 0 && tuple.CommaOk {
			return f.guarded(tuple, Origin{Kind: MapMiss, Pos: tuple.Pos()})
		}
	case *ssa.TypeAssert:
		if value.Index == 0 && tuple.CommaOk {
			return f.guarded(tuple, Origin{Kind: FailedAssertion, Pos: tuple.Pos()})
		}
	}
	return Value{State: Unknown}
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
	value.Guard = guard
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
	origin := Origin{
		Kind: CalleeResult,
		Callee: callee.Object,
		Index: index,
		Reason: result.Reason,
		Pos: call.Pos(),
	}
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
		state := Value{State: result.Floor}
		for _, param := range paramIndexes(result.Params) {
			state = Join(state, f.argumentState(call, param, current))
		}
		return state
	case ResultNilWithError:
		guard := extractOf(call, result.Guard)
		if guard == nil || !hasUses(guard) {
			return Value{State: MayNil}.withOrigin(origin).withOrigin(
				Origin{Kind: ErrorDiscarded, Pos: call.Pos()},
			)
		}
		state := Value{State: NilWithError, Guard: guard}.withOrigin(origin)
		for _, param := range paramIndexes(result.Params) {
			state = Join(state, f.argumentState(call, param, current))
		}
		return state
	}
	return Value{State: MayNil}.withOrigin(origin)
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

// callGuard returns the guard of result index of a call: its own error or
// ok result when the summary is NilWithError, and for FromParams the one
// guard the arguments in the set share, since the result is then nil only
// when such an argument is. It returns nil otherwise.
func (f *flow) callGuard(call *ssa.Call, index int) ssa.Value {
	callee, known := f.resolver.Resolve(&call.Call)
	if !known || index >= len(callee.Summary.Results) {
		return nil
	}
	result := callee.Summary.Results[index]
	switch result.State {
	case ResultNilWithError:
		return extractOf(call, result.Guard)
	case ResultFromParams:
		var shared ssa.Value
		for _, param := range paramIndexes(result.Params) {
			argument := argumentFor(&call.Call, param)
			if argument == nil {
				continue
			}
			guard := f.guards[argument]
			if guard == nil {
				continue
			}
			if shared != nil && guard != shared {
				return nil
			}
			shared = guard
		}
		return shared
	}
	return nil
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
	switch cond := cond.(type) {
	case *ssa.BinOp:
		if cond.Op != token.EQL && cond.Op != token.NEQ {
			return
		}
		if operand := comparedWithNil(cond); operand != nil {
			f.refineNil(operand, (cond.Op == token.EQL) == truth, current, pos, false)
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
	case *ssa.Call:
		if callee, known := f.resolver.Resolve(&cond.Call); known {
			if truth {
				f.applyConditions(
					&cond.Call,
					callee.Summary.TrueOnlyIf,
					current,
					pos,
				)
			} else {
				f.applyConditions(
					&cond.Call,
					callee.Summary.FalseOnlyIf,
					current,
					pos,
				)
			}
		}
	}
	f.refineBool(cond, truth, current, pos)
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
	if isNil {
		current.pass(operand)
		if nilCapable(operand.Type()) {
			current.setCheckedNil(operand, pos)
		}
	} else {
		current.fail(operand, Origin{Kind: GuardFailed, Pos: pos})
		if nilCapable(operand.Type()) {
			current.setNonNil(operand)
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

// refineBool records a bool's value as a guard: an ok guard passes when true
// and fails when false. A true ok from a comma-ok assertion to an interface
// type also makes its value non-nil, since a nil interface matches no type.
func (f *flow) refineBool(value ssa.Value, truth bool, current *facts, pos token.Pos) {
	// A load that reads a stored value refines that value too.
	if source, forwarded := f.forwardedSource(value); forwarded {
		f.refineBool(source, truth, current, pos)
	}
	if !truth {
		current.fail(value, Origin{Kind: GuardFailed, Pos: pos})
		return
	}
	current.pass(value)
	extract, isExtract := value.(*ssa.Extract)
	if !isExtract || extract.Index != 1 {
		return
	}
	// A key present in a map means the map is not nil.
	if lookup, isLookup := extract.Tuple.(*ssa.Lookup); isLookup && lookup.CommaOk {
		if _, isMap := lookup.X.Type().Underlying().(*types.Map); isMap {
			current.setNonNil(lookup.X)
		}
		return
	}
	assertion, isAssert := extract.Tuple.(*ssa.TypeAssert)
	if !isAssert || !types.IsInterface(assertion.AssertedType) {
		return
	}
	if asserted := extractOf(assertion, 0); asserted != nil {
		current.setNonNil(asserted)
	}
}

// maxGuardPasses bounds the passes that settle Phi guards. A Phi guard
// that still changes after it is dropped, so that Phi is MayNil when its
// operands may be nil.
const maxGuardPasses = 8

// computeGuards fixes the guard each value carries when it is NilWithError:
// a comma-ok result's ok, a conversion's operand's guard, and for a Phi a
// guard chosen from its operands' guards. Passes in reverse postorder repeat
// until no guard changes, so a loop Phi also sees the guards of operands on
// its back edges. Fixing the guards from structure before solving keeps the
// Phi join monotone: it never switches guard as operands rise from Bottom.
func (f *flow) computeGuards() {
	for pass := 1; ; pass++ {
		changed := f.assignGuards()
		if len(changed) == 0 {
			return
		}
		if pass == maxGuardPasses {
			for _, value := range changed {
				delete(f.guards, value)
			}
			return
		}
	}
}

// assignGuards runs one pass over the reachable blocks and returns the
// values whose guard changed.
func (f *flow) assignGuards() []ssa.Value {
	changed := make([]ssa.Value, 0)
	for _, block := range f.order {
		for _, instruction := range block.Instrs {
			var guard ssa.Value
			switch typed := instruction.(type) {
			case *ssa.Extract:
				guard = commaOkGuard(typed)
				if call, isCall := typed.Tuple.(*ssa.Call); isCall && guard == nil {
					guard = f.callGuard(call, typed.Index)
				}
			case *ssa.Call:
				if _, tuple := typed.Type().(*types.Tuple); !tuple {
					guard = f.callGuard(typed, 0)
				}
			case *ssa.ChangeType:
				guard = f.guards[typed.X]
			case *ssa.ChangeInterface:
				guard = f.guards[typed.X]
			case *ssa.Convert:
				guard = f.guards[typed.X]
			case *ssa.UnOp:
				// A load that reads a stored value carries its guard, and
				// one that reads an out-parameter the guard of its call.
				if source := f.canonical(typed); source != ssa.Value(typed) {
					guard = f.guards[source]
				} else if local, found := f.locals[typed];
					found && local.call != nil {
					guard = local.guard()
				}
			case *ssa.Phi:
				guard = f.phiGuard(typed)
			}
			value, isValue := instruction.(ssa.Value)
			if !isValue || f.guards[value] == guard {
				continue
			}
			changed = append(changed, value)
			if guard == nil {
				delete(f.guards, value)
			} else {
				f.guards[value] = guard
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
			return extractOf(tuple, 1)
		}
	case *ssa.TypeAssert:
		if tuple.CommaOk {
			return extractOf(tuple, 1)
		}
	}
	return nil
}

// phiGuard chooses a Phi's guard: the operands' one shared guard when it
// strictly dominates the merge, else a guard Phi in the same block that
// carries each operand's guard on its edge.
func (f *flow) phiGuard(phi *ssa.Phi) ssa.Value {
	edges := make(map[int]ssa.Value)
	var shared ssa.Value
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
		if guard := f.guards[edge]; guard != nil {
			if len(edges) > 0 && guard != shared {
				shared = nil
			} else if len(edges) == 0 {
				shared = guard
			}
			edges[index] = guard
		}
	}
	if len(edges) == 0 {
		return f.failingGuardPhi(phi)
	}
	if shared != nil && f.guardDominates(shared, phi.Block()) {
		return shared
	}
	return f.guardPhi(phi, edges)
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
// on the rest join to NilWithError under the Phi's fixed guard, provided
// each operand's guard is the one that guard expects on its edge; anything
// else that may be nil makes the Phi MayNil.
func (f *flow) joinPhi(phi *ssa.Phi) Value {
	joined := Value{}
	guard := f.guards[phi]
	consistent, guarded, mayNil := guard != nil, false, false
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
			// An operand can carry a guard its edge does not expect, such as
			// a FromParams result whose arguments' guards conflict; it is
			// then not guarded by the Phi's guard.
			guarded = true
			consistent = consistent &&
				state.Guard == f.canonical(expectedGuard(guard, phi, index))
		case MayNil:
			// A nil that arrives beside a failing guard, as in
			// `err = ErrFull` on a path that leaves the value nil, is nil
			// only when the guard fails.
			if guard != nil &&
				f.guardFailsOn(expectedGuard(guard, phi, index), edgeFacts) {
				guarded = true
				state.State, state.Guard = NilWithError, guard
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
		joined.State, joined.Guard = NilWithError, guard
	} else {
		joined.State, joined.Guard = MayNil, nil
	}
	return joined
}

// expectedGuard returns the guard an operand on edge index must carry for a
// Phi guarded by guard: the guard Phi's operand on that edge, or the shared
// guard itself.
func expectedGuard(guard ssa.Value, phi *ssa.Phi, index int) ssa.Value {
	if guardPhi, isPhi := guard.(*ssa.Phi); isPhi && guardPhi.Block() == phi.Block() {
		return guardPhi.Edges[index]
	}
	return guard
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

// guardPhi finds a Phi in phi's block whose operand on each guarded edge is
// that edge's guard.
func (f *flow) guardPhi(phi *ssa.Phi, guards map[int]ssa.Value) ssa.Value {
	for _, instruction := range phi.Block().Instrs {
		candidate, isPhi := instruction.(*ssa.Phi)
		if !isPhi {
			break
		}
		if candidate == phi {
			continue
		}
		matches := true
		for index, guard := range guards {
			if f.canonical(candidate.Edges[index]) != guard {
				matches = false
				break
			}
		}
		if matches {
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
			return f.lookup(value, current)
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
