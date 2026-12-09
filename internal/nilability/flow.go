package nilability

import (
	"go/token"
	"go/types"

	"golang.org/x/tools/go/ssa"
)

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
	// exceeded reports that solving hit maxSolvePasses.
	exceeded bool
	params map[*ssa.Parameter]int
}

func newFlow(function *ssa.Function) *flow {
	f := &flow{
		function: function,
		defs: make(map[ssa.Value]Value),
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
	f.order = f.reversePostorder()
	f.dominators()
	f.computeFacts()
	f.solve()
	return f
}

// live reports whether the edge from block to its successor number index is
// taken in the private CFG.
func (f *flow) live(block *ssa.BasicBlock, index int) bool {
	return index < len(block.Succs)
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
				current = f.nthEdgeFacts(dominator, block, 0)
			} else {
				current = ends[dominator.Index]
			}
		}
		f.entry[block.Index] = current
		end := current.clone()
		for _, instruction := range block.Instrs {
			f.step(instruction, end)
		}
		ends[block.Index] = end
		f.exit[block.Index] = f.successorFacts(block, end)
	}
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
	f.refineCondition(branch.Cond, true, whenTrue, branch.Pos())
	whenFalse := end.clone()
	f.refineCondition(branch.Cond, false, whenFalse, branch.Pos())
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
			for _, instruction := range block.Instrs {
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
		return Value{State: MayNil}.withOrigin(Origin{Kind: Parameter, Index: index})
	case *ssa.Global, *ssa.Function:
		return Value{State: NonNil}
	case *ssa.FreeVar, *ssa.Builtin:
		return Value{State: Unknown}
	}
	return f.defs[value]
}

// define returns the base state of an instruction value, given the facts
// just before it. Call results are Unknown until callee summaries are
// resolved.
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
	case *ssa.Extract:
		return f.extract(value)
	case *ssa.Lookup:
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

func (f *flow) extract(value *ssa.Extract) Value {
	switch tuple := value.Tuple.(type) {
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

// refineCondition applies what the branch on cond being truth teaches.
func (f *flow) refineCondition(cond ssa.Value, truth bool, current *facts, pos token.Pos) {
	switch cond := cond.(type) {
	case *ssa.BinOp:
		if cond.Op != token.EQL && cond.Op != token.NEQ {
			return
		}
		if operand := comparedWithNil(cond); operand != nil {
			f.refineNil(operand, (cond.Op == token.EQL) == truth, current, pos)
		}
		return
	case *ssa.UnOp:
		if cond.Op == token.NOT {
			f.refineCondition(cond.X, !truth, current, pos)
		}
		return
	}
	f.refineBool(cond, truth, current, pos)
}

// refineNil records that operand is nil or not, and so does the operand of
// a conversion it came from. A nil error passes it as a guard, and a
// non-nil one fails it.
func (f *flow) refineNil(operand ssa.Value, isNil bool, current *facts, pos token.Pos) {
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
	switch converted := operand.(type) {
	case *ssa.ChangeType:
		f.refineNil(converted.X, isNil, current, pos)
	case *ssa.ChangeInterface:
		f.refineNil(converted.X, isNil, current, pos)
	}
}

// refineBool records a bool's value as a guard: an ok guard passes when true
// and fails when false. A true ok from a comma-ok assertion to an interface
// type also makes its value non-nil, since a nil interface matches no type.
func (f *flow) refineBool(value ssa.Value, truth bool, current *facts, pos token.Pos) {
	if !truth {
		current.fail(value, Origin{Kind: GuardFailed, Pos: pos})
		return
	}
	current.pass(value)
	extract, isExtract := value.(*ssa.Extract)
	if !isExtract || extract.Index != 1 {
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

// joinPhi joins a Phi's operands, each under the facts on its own edge. When
// the operands are NilWithError on some edges and NonNil, Unknown or Bottom
// on the rest, the join is NilWithError guarded by a guard Phi in the same
// block that carries each operand's guard on its edge, or else by a single
// shared guard that strictly dominates the merge. Preferring the guard Phi
// keeps the result the same while loop operands still rise from Bottom, so
// the join is monotone.
func (f *flow) joinPhi(phi *ssa.Phi) Value {
	joined := Value{}
	guards := make(map[int]ssa.Value)
	mayNil := false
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
			guards[index] = state.Guard
		case MayNil:
			mayNil = true
		}
		joined = Join(joined, state)
	}
	if mayNil || len(guards) == 0 {
		return joined
	}
	if guard := guardPhi(phi, guards); guard != nil {
		joined.State, joined.Guard = NilWithError, guard
		return joined
	}
	if joined.State == NilWithError && !f.guardDominates(joined.Guard, block) {
		joined.State, joined.Guard = MayNil, nil
	}
	return joined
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
func guardPhi(phi *ssa.Phi, guards map[int]ssa.Value) ssa.Value {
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
			if candidate.Edges[index] != guard {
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
	for _, instruction := range block.Instrs {
		if instruction == at {
			break
		}
		f.step(instruction, current)
	}
	return f.lookup(value, current)
}
