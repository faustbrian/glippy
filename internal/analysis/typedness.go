package analysis

import (
	"context"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"slices"

	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/typeset"
	"golang.org/x/tools/go/packages"
	"golang.org/x/tools/go/ssa"
)

// typednessAnalysis derives staticcheck's nilness fact for the declared
// functions of one SSA package wave: the nilness of every pointer-like
// result on all normal returns and, for an interface result, of the concrete
// value it stores. It is a forward dataflow over each function's blocks that
// refines a value on the branches of a comparison with nil. Calls into the
// wave are summarized recursively, calls outside it use previously exported
// facts, and anything unknown may be nil.
type typednessAnalysis struct {
	ctx context.Context
	facts *nativeEffectFacts
	local map[*ssa.Package]struct{}
	variants map[*types.Func]struct{}
	functions []*ssa.Function
	results map[*ssa.Function][]rules.ValueNilness
	started map[*ssa.Function]struct{}
	infos map[*types.Package]*types.Info
	// blockBudget bounds the dataflow to this many block visits per block.
	blockBudget int
}

func newTypednessAnalysis(purity *purityAnalysis, wave []*packages.Package) *typednessAnalysis {
	infos := make(map[*types.Package]*types.Info, len(wave))
	for _, pkg := range wave {
		infos[pkg.Types] = pkg.TypesInfo
	}
	return &typednessAnalysis{
		ctx: purity.ctx,
		facts: purity.facts,
		local: purity.local,
		variants: purity.variants,
		functions: purity.functions,
		results: make(map[*ssa.Function][]rules.ValueNilness),
		started: make(map[*ssa.Function]struct{}),
		infos: infos,
		blockBudget: 64,
	}
}

func (a *typednessAnalysis) buildAll() {
	for _, function := range a.functions {
		if a.ctx.Err() != nil {
			return
		}
		a.summary(function)
	}
}

// export merges this wave's summaries into aggregated, where package variants
// of one function meet, and publishes the merged facts that say more than
// "may be nil".
func (a *typednessAnalysis) export(aggregated map[string]rules.TypednessSummary) {
	for _, function := range a.functions {
		results := a.summary(function)
		if results == nil {
			continue
		}
		identity := stableFunctionIdentity(function.Object().(*types.Func))
		summary := rules.TypednessSummary{Results: results}
		if typednessInteresting(function.Signature, summary) {
			summary.Trivial = a.isTrivial(function)
		}
		if existing, found := aggregated[identity]; found {
			summary = mergeTypedness(existing, summary)
		}
		aggregated[identity] = summary
		if typednessInteresting(function.Signature, summary) {
			a.facts.typedness[identity] = summary
		} else {
			delete(a.facts.typedness, identity)
		}
	}
}

func mergeTypedness(left, right rules.TypednessSummary) rules.TypednessSummary {
	results := make([]rules.ValueNilness, len(left.Results))
	for index := range results {
		results[index] = mergeValueNilness(left.Results[index], right.Results[index])
	}
	return rules.TypednessSummary{Results: results, Trivial: left.Trivial && right.Trivial}
}

// typednessInteresting reports whether a summary says more about one of the
// pointer-like results than that it may be nil.
func typednessInteresting(signature *types.Signature, summary rules.TypednessSummary) bool {
	for index, result := range summary.Results {
		if typednessPointerLike(signature.Results().At(index).Type()) &&
			result !=
				(rules.ValueNilness{
					Inner: rules.NilnessMaybe,
					Outer: rules.NilnessMaybe,
				}) {
			return true
		}
	}
	return false
}

// summary returns the result nilness of function, or nil when it has no
// pointer-like result to describe.
func (a *typednessAnalysis) summary(function *ssa.Function) []rules.ValueNilness {
	if origin := function.Origin(); origin != nil {
		function = origin
	}
	signature := function.Signature
	if !typednessHasPointerResult(signature) {
		return nil
	}
	object, _ := function.Object().(*types.Func)
	if object == nil {
		return defaultTypedness(signature)
	}
	if _, local := a.local[function.Pkg]; !local || function.Blocks == nil {
		if summary, found := a.facts.Typedness(object); found {
			return summary.Results
		}
		return defaultTypedness(signature)
	}
	if _, variant := a.variants[object]; variant {
		return defaultTypedness(signature)
	}
	if results, found := a.results[function]; found {
		return results
	}
	if _, recursive := a.started[function]; recursive {
		return defaultTypedness(signature)
	}
	a.started[function] = struct{}{}
	results := a.flow(function)
	a.results[function] = results
	return results
}

func typednessHasPointerResult(signature *types.Signature) bool {
	for result := range signature.Results().Variables() {
		if typednessPointerLike(result.Type()) {
			return true
		}
	}
	return false
}

func defaultTypedness(signature *types.Signature) []rules.ValueNilness {
	results := make([]rules.ValueNilness, signature.Results().Len())
	for index := range results {
		results[index] = normalizeTypedness(
			rules.ValueNilness{},
			signature.Results().At(index).Type(),
		)
	}
	return results
}

// typednessPointerLike reports whether values of a type can be nil. A type
// parameter can be nil when its type set is unrestricted or holds a type that
// can be nil.
func typednessPointerLike(type_ types.Type) bool {
	if parameter, ok := types.Unalias(type_).(*types.TypeParam); ok {
		terms, restricted := typeset.Terms(parameter)
		if !restricted {
			return true
		}
		for _, term := range terms {
			if typednessPointerLike(term) {
				return true
			}
		}
		return false
	}
	switch underlying := type_.Underlying().(type) {
	case *types.Pointer,
		*types.Map,
		*types.Chan,
		*types.Slice,
		*types.Signature,
		*types.Interface:
		return true
	case *types.Basic:
		return underlying.Kind() == types.UnsafePointer
	default:
		return false
	}
}

// typednessInterface reports whether a type is an interface, not counting a
// type parameter, whose interface constraint describes its type set rather
// than an interface value.
func typednessInterface(type_ types.Type) bool {
	if _, parameter := types.Unalias(type_).(*types.TypeParam); parameter {
		return false
	}
	return types.IsInterface(type_)
}

func normalizeTypedness(value rules.ValueNilness, type_ types.Type) rules.ValueNilness {
	if !typednessPointerLike(type_) {
		return rules.ValueNilness{Inner: rules.NilnessNever, Outer: rules.NilnessNever}
	}
	if value.Inner == rules.NilnessUnknown || !typednessInterface(type_) {
		value.Inner = rules.NilnessMaybe
	}
	if value.Outer == rules.NilnessUnknown {
		value.Outer = rules.NilnessMaybe
	}
	return value
}

var nilnessMerge = [6][6]rules.Nilness{
	rules.NilnessUnknown: {
		rules.NilnessUnknown: rules.NilnessUnknown,
		rules.NilnessNever: rules.NilnessNever,
		rules.NilnessAlways: rules.NilnessAlways,
		rules.NilnessMaybeGlobal: rules.NilnessMaybeGlobal,
		rules.NilnessMaybe: rules.NilnessMaybe,
		rules.NilnessAlwaysGlobal: rules.NilnessAlwaysGlobal,
	},
	rules.NilnessNever: {
		rules.NilnessUnknown: rules.NilnessNever,
		rules.NilnessNever: rules.NilnessNever,
		rules.NilnessAlways: rules.NilnessMaybe,
		rules.NilnessMaybeGlobal: rules.NilnessMaybeGlobal,
		rules.NilnessMaybe: rules.NilnessMaybe,
		rules.NilnessAlwaysGlobal: rules.NilnessMaybeGlobal,
	},
	rules.NilnessAlways: {
		rules.NilnessUnknown: rules.NilnessAlways,
		rules.NilnessNever: rules.NilnessMaybe,
		rules.NilnessAlways: rules.NilnessAlways,
		rules.NilnessMaybeGlobal: rules.NilnessMaybe,
		rules.NilnessMaybe: rules.NilnessMaybe,
		rules.NilnessAlwaysGlobal: rules.NilnessAlways,
	},
	rules.NilnessMaybeGlobal: {
		rules.NilnessUnknown: rules.NilnessMaybeGlobal,
		rules.NilnessNever: rules.NilnessMaybeGlobal,
		rules.NilnessAlways: rules.NilnessMaybe,
		rules.NilnessMaybeGlobal: rules.NilnessMaybeGlobal,
		rules.NilnessMaybe: rules.NilnessMaybe,
		rules.NilnessAlwaysGlobal: rules.NilnessMaybeGlobal,
	},
	rules.NilnessMaybe: {
		rules.NilnessUnknown: rules.NilnessMaybe,
		rules.NilnessNever: rules.NilnessMaybe,
		rules.NilnessAlways: rules.NilnessMaybe,
		rules.NilnessMaybeGlobal: rules.NilnessMaybe,
		rules.NilnessMaybe: rules.NilnessMaybe,
		rules.NilnessAlwaysGlobal: rules.NilnessMaybe,
	},
	rules.NilnessAlwaysGlobal: {
		rules.NilnessUnknown: rules.NilnessAlwaysGlobal,
		rules.NilnessNever: rules.NilnessMaybeGlobal,
		rules.NilnessAlways: rules.NilnessAlways,
		rules.NilnessMaybeGlobal: rules.NilnessMaybeGlobal,
		rules.NilnessMaybe: rules.NilnessMaybe,
		rules.NilnessAlwaysGlobal: rules.NilnessAlwaysGlobal,
	},
}

// mergeValueNilness joins two nilness descriptions. When one interface value
// is always nil it stores nothing, so the other side alone decides what a
// non-nil interface stores.
func mergeValueNilness(left, right rules.ValueNilness) rules.ValueNilness {
	if left == (rules.ValueNilness{}) {
		return right
	}
	if right == (rules.ValueNilness{}) {
		return left
	}
	outer := nilnessMerge[left.Outer][right.Outer]
	inner := nilnessMerge[left.Inner][right.Inner]
	if inner != rules.NilnessAlways && inner != rules.NilnessAlwaysGlobal {
		if typednessAlwaysNil(left.Outer) {
			inner = right.Inner
		} else if typednessAlwaysNil(right.Outer) {
			inner = left.Inner
		}
	}
	return rules.ValueNilness{Inner: inner, Outer: outer}
}

func typednessAlwaysNil(nilness rules.Nilness) bool {
	return nilness == rules.NilnessAlways || nilness == rules.NilnessAlwaysGlobal
}

// nilnessNumbering gives every pointer-like value of one function a dense
// index, so that block states are slices rather than maps.
type nilnessNumbering struct {
	index map[ssa.Value]int
	values []ssa.Value
}

func numberNilnessValues(function *ssa.Function) *nilnessNumbering {
	numbering := &nilnessNumbering{index: make(map[ssa.Value]int)}
	add := func(value ssa.Value) {
		if value == nil || !typednessPointerLike(value.Type()) {
			return
		}
		if _, found := numbering.index[value]; !found {
			numbering.index[value] = len(numbering.values)
			numbering.values = append(numbering.values, value)
		}
	}
	operands := make([]*ssa.Value, 0)
	for _, block := range function.Blocks {
		for _, instruction := range block.Instrs {
			if value, ok := instruction.(ssa.Value); ok {
				add(value)
			}
			operands = instruction.Operands(operands[:0])
			for _, operand := range operands {
				add(*operand)
			}
		}
	}
	return numbering
}

// nilnessState holds the nilness of a function's pointer-like values at one
// program point. A zero slot means the value has the default nilness that
// defaultNilness gives it.
type nilnessState struct {
	numbering *nilnessNumbering
	slots []rules.ValueNilness
}

func newNilnessState(numbering *nilnessNumbering) nilnessState {
	return nilnessState{
		numbering: numbering,
		slots: make([]rules.ValueNilness, len(numbering.values)),
	}
}

func (s nilnessState) clone() nilnessState {
	return nilnessState{numbering: s.numbering, slots: slices.Clone(s.slots)}
}

// get returns the nilness of a value the function's instructions define or
// use. Every pointer-like such value is numbered; any other value cannot be
// nil.
func (s nilnessState) get(value ssa.Value) rules.ValueNilness {
	if index, found := s.numbering.index[value]; found {
		return s.slot(index)
	}
	return rules.ValueNilness{Outer: rules.NilnessNever}
}

func (s nilnessState) slot(index int) rules.ValueNilness {
	if known := s.slots[index]; known != (rules.ValueNilness{}) {
		return known
	}
	return defaultNilness(s.numbering.values[index])
}

// defaultNilness is the nilness of a value before any instruction proves
// more: parameters and free variables may be nil, functions and the addresses
// of globals are not, and a constant is nil exactly when it is the nil value.
// An instruction's value is unknown until its instruction runs.
func defaultNilness(value ssa.Value) rules.ValueNilness {
	switch value := value.(type) {
	case *ssa.Parameter, *ssa.FreeVar:
		return rules.ValueNilness{Inner: rules.NilnessMaybe, Outer: rules.NilnessMaybe}
	case *ssa.Builtin, *ssa.Function, *ssa.Global:
		return rules.ValueNilness{Outer: rules.NilnessNever}
	case *ssa.Const:
		nilness := rules.NilnessMaybe
		if value.IsNil() {
			nilness = rules.NilnessAlways
		}
		return rules.ValueNilness{Inner: nilness, Outer: nilness}
	}
	return rules.ValueNilness{}
}

func (s nilnessState) set(key ssa.Value, value rules.ValueNilness) {
	index, found := s.numbering.index[key]
	if !found || s.slot(index) == value {
		return
	}
	s.slots[index] = value
}

func (s nilnessState) setOuter(key ssa.Value, outer rules.Nilness) {
	value := s.get(key)
	value.Outer = outer
	s.set(key, value)
}

func (s nilnessState) setInner(key ssa.Value, inner rules.Nilness) {
	value := s.get(key)
	value.Inner = inner
	s.set(key, value)
}

func mergeNilnessStates(left, right nilnessState) nilnessState {
	merged := nilnessState{
		numbering: left.numbering,
		slots: make([]rules.ValueNilness, len(left.slots)),
	}
	for index := range merged.slots {
		merged.slots[index] = mergeValueNilness(left.slot(index), right.slot(index))
	}
	return merged
}

// flow runs the forward dataflow over function and merges the nilness of its
// results at every reachable return. Each block's entry state is recomputed
// from the current exit states of its predecessors, as Staticcheck's dense
// dataflow does, because the interface merge, which lets a nil interface
// defer to the other side's stored value, is not monotone. A function whose
// states do not settle within the work budget may return nil.
func (a *typednessAnalysis) flow(function *ssa.Function) []rules.ValueNilness {
	type edge struct {
		from, to *ssa.BasicBlock
	}
	numbering := numberNilnessValues(function)
	entries := make(map[*ssa.BasicBlock]nilnessState)
	exits := make(map[edge]nilnessState)
	work := make([]*ssa.BasicBlock, 0, len(function.Blocks))
	for _, start := range []*ssa.BasicBlock{function.Blocks[0], function.Recover} {
		if start != nil {
			entries[start] = newNilnessState(numbering)
			work = append(work, start)
		}
	}
	budget := a.blockBudget * (len(function.Blocks) + 1)
	for len(work) != 0 {
		if budget == 0 {
			return defaultTypedness(function.Signature)
		}
		budget--
		block := work[len(work) - 1]
		work = work[:len(work) - 1]
		body := a.transferBody(block, entries[block])
		for _, successor := range block.Succs {
			exits[edge{block, successor}] = a.transferEdge(block, successor, body)
			var entry nilnessState
			for _, predecessor := range successor.Preds {
				if exit, reached := exits[edge{predecessor, successor}]; reached {
					if entry.slots == nil {
						entry = exit
					} else {
						entry = mergeNilnessStates(entry, exit)
					}
				}
			}
			if previous, seen := entries[successor];
				seen && slices.Equal(previous.slots, entry.slots) {
				continue
			}
			entries[successor] = entry
			work = append(work, successor)
		}
	}
	results := make([]rules.ValueNilness, function.Signature.Results().Len())
	// SSA removes unreachable blocks, so every block is reached from the
	// entry or from the recover block by now.
	for _, block := range function.Blocks {
		returned, ok := block.Instrs[len(block.Instrs) - 1].(*ssa.Return)
		if !ok {
			continue
		}
		state := a.transferBody(block, entries[block])
		for index, result := range returned.Results {
			results[index] = mergeValueNilness(results[index], state.get(result))
		}
	}
	for index := range results {
		results[index] = normalizeTypedness(
			results[index],
			function.Signature.Results().At(index).Type(),
		)
	}
	return results
}

// transferBody applies the instructions of block to a copy of entry.
func (a *typednessAnalysis) transferBody(block *ssa.BasicBlock, entry nilnessState) nilnessState {
	state := entry.clone()
	for _, instruction := range block.Instrs {
		a.transferInstruction(instruction, state)
	}
	return state
}

// transferEdge applies the refinement of from's branch condition on the edge
// to to, and the phis of to, to a copy of body, the state after from's
// instructions.
func (a *typednessAnalysis) transferEdge(
	from *ssa.BasicBlock,
	to *ssa.BasicBlock,
	body nilnessState,
) nilnessState {
	state := body
	if len(from.Succs) != 1 {
		state = body.clone()
	}
	if branch, ok := from.Instrs[len(from.Instrs) - 1].(*ssa.If); ok {
		refineNilComparison(branch, to == from.Succs[0], state)
	}
	index := 0
	for ; from != to.Preds[index]; index++ {
	}
	// Phis take their edge values simultaneously, so read every edge before
	// assigning any phi: a swap loop has phis that read each other.
	phis := make([]*ssa.Phi, 0)
	values := make([]rules.ValueNilness, 0)
	for _, instruction := range to.Instrs {
		phi, ok := instruction.(*ssa.Phi)
		if !ok {
			break
		}
		phis = append(phis, phi)
		values = append(values, state.get(phi.Edges[index]))
	}
	for position, phi := range phis {
		state.set(phi, values[position])
	}
	return state
}

func refineNilComparison(branch *ssa.If, taken bool, state nilnessState) {
	comparison, ok := branch.Cond.(*ssa.BinOp)
	if !ok || comparison.Op != token.EQL && comparison.Op != token.NEQ {
		return
	}
	target := comparison.X
	if constant, isConstant := target.(*ssa.Const); isConstant && constant.IsNil() {
		target = comparison.Y
	} else if constant, isConstant := comparison.Y.(*ssa.Const);
		!isConstant || !constant.IsNil() {
		return
	}
	if (comparison.Op == token.EQL) != taken {
		state.setOuter(target, rules.NilnessNever)
		return
	}
	if state.get(target).Outer == rules.NilnessMaybeGlobal ||
		state.get(target).Outer == rules.NilnessAlwaysGlobal {
		state.setOuter(target, rules.NilnessAlwaysGlobal)
		return
	}
	state.setOuter(target, rules.NilnessAlways)
}

func (a *typednessAnalysis) transferInstruction(instruction ssa.Instruction, state nilnessState) {
	maybe := rules.ValueNilness{Inner: rules.NilnessMaybe, Outer: rules.NilnessMaybe}
	switch value := instruction.(type) {
	case *ssa.Convert:
		if typednessPointerLike(value.X.Type()) {
			state.set(value, state.get(value.X))
		} else {
			state.set(value, maybe)
		}
	case *ssa.ChangeType:
		state.set(value, state.get(value.X))
	case *ssa.MultiConvert:
		state.set(value, state.get(value.X))
	case *ssa.ChangeInterface:
		state.set(value, state.get(value.X))
	case *ssa.SliceToArrayPointer:
		if nonEmptyArrayPointer(value.Type()) {
			state.setOuter(value, rules.NilnessNever)
			state.setOuter(value.X, rules.NilnessNever)
		} else {
			state.set(value, state.get(value.X))
		}
	case *ssa.Slice:
		transferSlice(value, state)
	case *ssa.UnOp:
		switch value.Op {
		case token.MUL:
			if _, global := value.X.(*ssa.Global); global {
				state.set(
					value,
					rules.ValueNilness{
						Inner: rules.NilnessMaybeGlobal,
						Outer: rules.NilnessMaybeGlobal,
					},
				)
			} else {
				state.set(value, maybe)
			}
			state.setOuter(value.X, rules.NilnessNever)
		case token.ARROW:
			state.setOuter(value.X, rules.NilnessNever)
			state.set(value, maybe)
		}
	case *ssa.FieldAddr:
		state.setOuter(value.X, rules.NilnessNever)
		state.setOuter(value, rules.NilnessNever)
	case *ssa.IndexAddr:
		state.setOuter(value.X, rules.NilnessNever)
		state.setOuter(value, rules.NilnessNever)
	case *ssa.Alloc, *ssa.MakeMap, *ssa.MakeSlice, *ssa.MakeClosure, *ssa.MakeChan:
		state.setOuter(value.(ssa.Value), rules.NilnessNever)
	case *ssa.MapUpdate:
		state.setOuter(value.Map, rules.NilnessNever)
	case *ssa.Store:
		state.setOuter(value.Addr, rules.NilnessNever)
	case *ssa.Send:
		state.setOuter(value.Chan, rules.NilnessNever)
	case *ssa.Go:
		transferCallee(value.Common(), state)
	case *ssa.Call:
		transferCallee(value.Common(), state)
		if value.Common().Signature().Results().Len() == 1 {
			a.transferResult(value, value, 0, state)
		}
	case *ssa.MakeInterface:
		if !typeset.NonInterface(value.X.Type()) {
			// A type parameter constrained only by methods or comparable may
			// be instantiated with an interface type and convert to nil.
			state.set(value, maybe)
			return
		}
		state.set(
			value,
			rules.ValueNilness{
				Inner: state.get(value.X).Outer,
				Outer: rules.NilnessNever,
			},
		)
	case *ssa.TypeAssert:
		if value.CommaOk {
			return
		}
		state.setOuter(value.X, rules.NilnessNever)
		if typednessInterface(value.AssertedType) {
			inner := state.get(value.X).Inner
			state.setOuter(value, rules.NilnessNever)
			state.setInner(value, inner)
		} else {
			state.setOuter(value, state.get(value.X).Inner)
		}
	case *ssa.Lookup:
		transferLookup(value, state)
	case *ssa.Field:
		state.set(value, maybe)
	case *ssa.Index:
		state.set(value, maybe)
	case *ssa.Extract:
		if call, ok := value.Tuple.(*ssa.Call); ok {
			a.transferResult(value, call, value.Index, state)
			return
		}
		state.set(value, maybe)
	}
}

// nonEmptyArrayPointer reports whether the core type of a slice-to-array
// conversion's result, which is always a pointer to an array, has a non-zero
// length, so that converting a nil slice panics.
func nonEmptyArrayPointer(type_ types.Type) bool {
	pointer := typeset.CoreType(type_).(*types.Pointer)
	return typeset.CoreType(pointer.Elem()).(*types.Array).Len() != 0
}

func transferSlice(value *ssa.Slice, state nilnessState) {
	if typeset.CoreType(value.X.Type()) == nil {
		state.set(
			value,
			rules.ValueNilness{Inner: rules.NilnessMaybe, Outer: rules.NilnessMaybe},
		)
		return
	}
	if _, pointer := typeset.CoreType(value.X.Type()).(*types.Pointer); pointer {
		// Slicing a nil array pointer panics, so both are non-nil after it.
		state.setOuter(value, rules.NilnessNever)
		state.setOuter(value.X, rules.NilnessNever)
		return
	}
	for _, bound := range []ssa.Value{value.Low, value.High, value.Max} {
		number, ok := bound.(*ssa.Const)
		if !ok || number.Value == nil {
			continue
		}
		if index, exact := constant.Int64Val(number.Value); !exact || index != 0 {
			// A non-zero bound panics on a nil slice.
			state.setOuter(value, rules.NilnessNever)
			state.setOuter(value.X, rules.NilnessNever)
			return
		}
	}
	state.set(value, state.get(value.X))
}

func transferCallee(call *ssa.CallCommon, state nilnessState) {
	if !call.IsInvoke() {
		// Calling, deferring or starting a nil function panics.
		state.setOuter(call.Value, rules.NilnessNever)
	}
}

func transferLookup(value *ssa.Lookup, state nilnessState) {
	if value.CommaOk {
		return
	}
	switch state.get(value.X).Outer {
	case rules.NilnessAlways:
		state.set(
			value,
			rules.ValueNilness{Inner: rules.NilnessAlways, Outer: rules.NilnessAlways},
		)
	case rules.NilnessAlwaysGlobal:
		state.set(
			value,
			rules.ValueNilness{
				Inner: rules.NilnessAlwaysGlobal,
				Outer: rules.NilnessAlwaysGlobal,
			},
		)
	default:
		state.set(
			value,
			rules.ValueNilness{Inner: rules.NilnessMaybe, Outer: rules.NilnessMaybe},
		)
	}
}

// transferResult records the nilness of one result of a call, from the
// callee's summary when it is statically known.
func (a *typednessAnalysis) transferResult(
	value ssa.Value,
	call *ssa.Call,
	index int,
	state nilnessState,
) {
	maybe := rules.ValueNilness{Inner: rules.NilnessMaybe, Outer: rules.NilnessMaybe}
	resultType := call.Common().Signature().Results().At(index).Type()
	if !typednessPointerLike(resultType) {
		return
	}
	if builtin, ok := call.Common().Value.(*ssa.Builtin); ok {
		if builtin.Name() != "append" {
			state.set(value, maybe)
			return
		}
		switch outer := state.get(call.Common().Args[0]).Outer; outer {
		case rules.NilnessNever, rules.NilnessMaybeGlobal:
			state.setOuter(value, outer)
		case rules.NilnessAlwaysGlobal:
			state.setOuter(value, rules.NilnessMaybeGlobal)
		default:
			state.setOuter(value, rules.NilnessMaybe)
		}
		return
	}
	callee := call.Common().StaticCallee()
	if callee == nil {
		state.set(value, maybe)
		return
	}
	state.set(value, normalizeTypedness(a.summary(callee)[index], resultType))
}

// isTrivial mirrors staticcheck's triviality test as it behaves on its debug
// IR, where every non-constant expression leaves a debug reference that makes
// the function non-trivial: a function is trivial when its body only returns
// constants or untyped nil. Comparisons against such a stub's result are
// usually deliberate, not defects.
//
// It is only asked about declared functions of the wave whose summary says
// something, so they have a body and type information.
func (a *typednessAnalysis) isTrivial(function *ssa.Function) bool {
	declaration := function.Syntax().(*ast.FuncDecl)
	info := a.infos[function.Pkg.Pkg]
	for _, statement := range declaration.Body.List {
		returned, ok := statement.(*ast.ReturnStmt)
		if !ok || len(returned.Results) == 0 && function.Signature.Results().Len() != 0 {
			return false
		}
		for _, result := range returned.Results {
			if !trivialResult(info, result) {
				return false
			}
		}
	}
	return true
}

func trivialResult(info *types.Info, expression ast.Expr) bool {
	expression = ast.Unparen(expression)
	if info.Types[expression].Value != nil {
		return true
	}
	identifier, ok := expression.(*ast.Ident)
	if !ok {
		return false
	}
	_, isNil := info.ObjectOf(identifier).(*types.Nil)
	return isNil
}

// standardLibraryTypedness covers standard-library constructors whose error
// result is never nil and never holds a nil value, which the selected-module
// analysis cannot see because it does not read standard-library bodies.
func standardLibraryTypedness(function *types.Func) (rules.TypednessSummary, bool) {
	if function.Pkg() == nil {
		return rules.TypednessSummary{}, false
	}
	switch function.FullName() {
	case "errors.New", "fmt.Errorf":
		return rules.TypednessSummary{
			Results: []rules.ValueNilness{
				{Inner: rules.NilnessNever, Outer: rules.NilnessNever},
			},
		}, true
	default:
		return rules.TypednessSummary{}, false
	}
}
