package nilability

import (
	"go/token"
	"go/types"

	"golang.org/x/tools/go/ssa"
)

// maxBlockVisits bounds the fixed point per block. The lattice and the env
// maps have finite height, so this only stops a defect from hanging a run;
// a function that reaches it is treated as not analyzed.
const maxBlockVisits = 256

// flow is the flow-sensitive analysis of one SSA function: base states and
// branch refinements solved together as one fixed point. It never changes
// the shared SSA function.
type flow struct {
	function *ssa.Function
	// defs holds the state of each instruction value at its definition.
	defs map[ssa.Value]Value
	// entry holds each reachable block's entry env, by block index.
	entry []*env
	// edges holds the env each block passes to each successor; nil when the
	// edge is not taken, such as after a call that never returns.
	edges [][]*env
	// exceeded reports that the fixed point hit maxBlockVisits.
	exceeded bool
	params map[*ssa.Parameter]int
}

func newFlow(function *ssa.Function) *flow {
	f := &flow{
		function: function,
		defs: make(map[ssa.Value]Value),
		entry: make([]*env, len(function.Blocks)),
		edges: make([][]*env, len(function.Blocks)),
		params: make(map[*ssa.Parameter]int, len(function.Params)),
	}
	offset := 0
	if function.Signature.Recv() != nil {
		offset = 1
	}
	for index, param := range function.Params {
		f.params[param] = index - offset
	}
	f.solve()
	return f
}

// solve iterates block transfers in reverse postorder until no entry env,
// edge env or definition changes.
func (f *flow) solve() {
	blocks := f.function.Blocks
	if len(blocks) == 0 {
		return
	}
	visits := make([]int, len(blocks))
	queued := make([]bool, len(blocks))
	worklist := []*ssa.BasicBlock{blocks[0]}
	queued[0] = true
	enqueue := func(next *ssa.BasicBlock) {
		if !queued[next.Index] {
			queued[next.Index] = true
			worklist = append(worklist, next)
		}
	}
	for len(worklist) > 0 {
		block := worklist[0]
		worklist = worklist[1:]
		queued[block.Index] = false
		if !f.refreshEntry(block) {
			continue
		}
		visits[block.Index]++
		if visits[block.Index] > maxBlockVisits {
			f.exceeded = true
			return
		}
		previous := f.edges[block.Index]
		changedDefs := f.transfer(block)
		for index, successor := range block.Succs {
			var before *env
			if index < len(previous) {
				before = previous[index]
			}
			after := f.edges[block.Index][index]
			if after != nil && (before == nil || !after.equal(before)) {
				enqueue(successor)
			}
		}
		for _, value := range changedDefs {
			for _, referrer := range referrers(value) {
				if user := referrer.Block();
					user != nil && f.entry[user.Index] != nil {
					enqueue(user)
				}
			}
		}
	}
}

// refreshEntry recomputes a block's entry env from its incoming edges. It
// reports false when no edge reaches the block yet.
func (f *flow) refreshEntry(block *ssa.BasicBlock) bool {
	var joined *env
	if block.Index == 0 {
		joined = &env{}
	}
	for pred := range block.Preds {
		joined = joinEnvs(joined, f.edgeEnv(block, pred), f.lookup)
	}
	if joined == nil {
		return false
	}
	f.entry[block.Index] = joined
	return true
}

// edgeEnv returns the env on the edge into block from its predecessor
// number pred. A predecessor that reaches the block on more than one edge
// appears once per edge, in successor order.
func (f *flow) edgeEnv(block *ssa.BasicBlock, pred int) *env {
	from := block.Preds[pred]
	occurrence := 0
	for index := range pred {
		if block.Preds[index] == from {
			occurrence++
		}
	}
	edges := f.edges[from.Index]
	for index, successor := range from.Succs {
		if successor != block || index >= len(edges) {
			continue
		}
		if occurrence == 0 {
			return edges[index]
		}
		occurrence--
	}
	return nil
}

// transfer runs one block from its entry env, records definitions and the
// envs on its outgoing edges, and returns the values whose definitions rose.
func (f *flow) transfer(block *ssa.BasicBlock) []ssa.Value {
	current := f.entry[block.Index].clone()
	changed := make([]ssa.Value, 0)
	define := func(value ssa.Value, state Value) {
		joined := Join(f.defs[value], state)
		if !joined.Equal(f.defs[value]) {
			f.defs[value] = joined
			changed = append(changed, value)
		}
	}
	for _, instruction := range block.Instrs {
		if phi, isPhi := instruction.(*ssa.Phi); isPhi {
			if nilCapable(phi.Type()) {
				define(phi, f.joinPhi(phi))
			}
			continue
		}
		if !f.step(instruction, current, define) {
			f.edges[block.Index] = make([]*env, len(block.Succs))
			return changed
		}
	}
	f.edges[block.Index] = f.successorEnvs(block, current)
	return changed
}

// step applies one non-Phi instruction to current. It reports false when
// the instruction never returns, so the rest of the block is unreachable;
// library models that mark such calls come in a later layer.
func (f *flow) step(instruction ssa.Instruction, current *env, define func(ssa.Value, Value)) bool {
	if value, isValue := instruction.(ssa.Value); isValue && nilCapable(value.Type()) {
		define(value, f.define(value, current))
	}
	for _, sink := range sinksOf(instruction) {
		if nilCapable(sink.operand.Type()) {
			// A nil operand would have panicked, so whatever the sink
			// dominates sees the operand as non-nil.
			current.set(sink.operand, Value{State: NonNil})
		}
	}
	return true
}

// successorEnvs returns the env on each outgoing edge, refined by the
// block's branch condition.
func (f *flow) successorEnvs(block *ssa.BasicBlock, current *env) []*env {
	envs := make([]*env, len(block.Succs))
	branch, isIf := block.Instrs[len(block.Instrs) - 1].(*ssa.If)
	if !isIf || len(block.Succs) != 2 {
		for index := range envs {
			envs[index] = current
		}
		return envs
	}
	whenTrue := current.clone()
	f.refineCondition(branch.Cond, true, whenTrue, branch.Pos())
	whenFalse := current.clone()
	f.refineCondition(branch.Cond, false, whenFalse, branch.Pos())
	envs[0], envs[1] = whenTrue, whenFalse
	return envs
}

// lookup returns value's state in e, after e's refinements and guards.
func (f *flow) lookup(value ssa.Value, e *env) Value {
	if !nilCapable(value.Type()) {
		if _, typeParam := value.Type().(*types.TypeParam); typeParam {
			return Value{State: Unknown}
		}
		return Value{State: NonNil}
	}
	if e != nil {
		if refined, found := e.values[value]; found {
			return e.applyGuards(refined)
		}
		return e.applyGuards(f.base(value))
	}
	return f.base(value)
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

// define returns the base state of an instruction value, given the env just
// before it. Call results are Unknown until callee summaries are resolved.
func (f *flow) define(value ssa.Value, current *env) Value {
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
		return f.extract(value, current)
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

func (f *flow) extract(value *ssa.Extract, current *env) Value {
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
func (f *flow) refineCondition(cond ssa.Value, truth bool, current *env, pos token.Pos) {
	switch cond := cond.(type) {
	case *ssa.BinOp:
		if cond.Op != token.EQL && cond.Op != token.NEQ {
			return
		}
		operand := comparedWithNil(cond)
		if operand == nil {
			return
		}
		f.refineNil(operand, (cond.Op == token.EQL) == truth, current, pos, false)
		return
	case *ssa.UnOp:
		if cond.Op == token.NOT {
			f.refineCondition(cond.X, !truth, current, pos)
		}
		return
	}
	f.refineBool(cond, truth, current, pos)
}

// refineNil records that operand is nil or not. A nil error passes it as a
// guard, and a non-nil one fails it. throughInterface also refines the
// operand of a conversion to an interface, which a library model's nil check
// sees through.
func (f *flow) refineNil(
	operand ssa.Value,
	isNil bool,
	current *env,
	pos token.Pos,
	throughInterface bool,
) {
	if isNil {
		current.pass(operand)
		state := f.lookup(operand, current)
		if nilCapable(operand.Type()) {
			state.State = MayNil
			state.Guard = nil
			current.set(operand, state.withOrigin(Origin{Kind: CheckedNil, Pos: pos}))
		}
	} else {
		current.fail(operand, Origin{Kind: GuardFailed, Pos: pos})
		if nilCapable(operand.Type()) {
			current.set(operand, Value{State: NonNil})
		}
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

// refineBool records a bool's value. An ok guard passes when true and fails
// when false, and a true ok from a comma-ok assertion to an interface type
// makes its value non-nil, since a nil interface matches no type.
func (f *flow) refineBool(value ssa.Value, truth bool, current *env, pos token.Pos) {
	current.setBool(value, truth)
	if truth {
		current.pass(value)
	} else {
		current.fail(value, Origin{Kind: GuardFailed, Pos: pos})
	}
	extract, isExtract := value.(*ssa.Extract)
	if !isExtract || extract.Index != 1 || !truth {
		return
	}
	assertion, isAssert := extract.Tuple.(*ssa.TypeAssert)
	if !isAssert || !types.IsInterface(assertion.AssertedType) {
		return
	}
	if asserted := extractOf(assertion, 0); asserted != nil {
		current.set(asserted, Value{State: NonNil})
	}
}

// joinPhi joins a Phi's operands, each at the end of its own edge. A shared
// guard is kept only when it dominates the merge. Operands that are
// NilWithError with different guards, and otherwise only NonNil, Unknown or
// Bottom, keep NilWithError when one guard Phi in the same block carries each
// operand's guard on its edge.
func (f *flow) joinPhi(phi *ssa.Phi) Value {
	joined := Value{}
	guards := make(map[int]ssa.Value)
	mayNil := false
	for index, edge := range phi.Edges {
		edgeEnv := f.edgeEnv(phi.Block(), index)
		if edgeEnv == nil {
			continue
		}
		state := f.lookup(edge, edgeEnv)
		switch state.State {
		case NilWithError:
			guards[index] = state.Guard
		case MayNil:
			mayNil = true
		}
		joined = Join(joined, state)
	}
	if joined.State == NilWithError && !dominates(joined.Guard, phi.Block()) {
		joined.State = MayNil
		joined.Guard = nil
	}
	if joined.State != MayNil || mayNil || len(guards) == 0 {
		return joined
	}
	if guard := guardPhi(phi, guards); guard != nil {
		joined.State = NilWithError
		joined.Guard = guard
	}
	return joined
}

// dominates reports whether value is defined in a block that dominates block.
// Values that are not instructions, such as parameters, dominate everything.
func dominates(value ssa.Value, block *ssa.BasicBlock) bool {
	instruction, isInstruction := value.(ssa.Instruction)
	if !isInstruction || instruction.Block() == nil {
		return true
	}
	return instruction.Block().Dominates(block)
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
// from its entry env. An unreachable instruction sees Bottom, and a function
// the fixed point gave up on sees Unknown.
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
		if _, isPhi := instruction.(*ssa.Phi); isPhi {
			continue
		}
		if !f.step(instruction, current, func(ssa.Value, Value) {}) {
			return Value{}
		}
	}
	return f.lookup(value, current)
}
