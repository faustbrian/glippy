package nilability

import (
	"go/token"
	"slices"

	"golang.org/x/tools/go/ssa"
)

// maxClosureDepth bounds how many enclosing functions a captured
// variable's value is followed through.
const maxClosureDepth = 4

// capturedSources finds, for each load of a variable a function literal
// captures, what it reads: the value the nearest dominating store to it or
// load of it in the literal gave, or, when the literal is called right
// where it is made and nothing in it could change the variable before the
// load, the value the variable holds at that call, as far as the
// enclosing function's own stores show it.
func (f *flow) capturedSources() map[*ssa.UnOp]capturedSource {
	captured := make(map[*ssa.UnOp]capturedSource)
	if len(f.function.FreeVars) == 0 {
		return captured
	}
	var accesses []ssa.Instruction
	for _, block := range f.order {
		for _, instruction := range f.instructions(block) {
			switch access := instruction.(type) {
			case *ssa.Store:
				if _, isFree := access.Addr.(*ssa.FreeVar); isFree {
					accesses = append(accesses, access)
				}
			case *ssa.UnOp:
				variable, isFree := access.X.(*ssa.FreeVar)
				if access.Op != token.MUL || !isFree || !nilCapable(access.Type()) {
					continue
				}
				if state, found := f.capturedSource(
					access,
					variable,
					accesses,
					captured,
				);
					found {
					captured[access] = state
				}
				accesses = append(accesses, access)
			}
		}
	}
	return captured
}

// capturedSource finds what one load of a captured variable reads.
func (f *flow) capturedSource(
	load *ssa.UnOp,
	variable *ssa.FreeVar,
	accesses []ssa.Instruction,
	captured map[*ssa.UnOp]capturedSource,
) (capturedSource, bool) {
	writes := func(instruction ssa.Instruction) bool {
		if store, isStore := instruction.(*ssa.Store); isStore {
			return store.Addr == variable || !localAddress(store.Addr)
		}
		_, isMapUpdate := instruction.(*ssa.MapUpdate)
		return !isMapUpdate && !printing(instruction) && mayWrite(instruction)
	}
	for index := len(accesses) - 1; index >= 0; index-- {
		earlier := accesses[index]
		var target ssa.Value
		switch access := earlier.(type) {
		case *ssa.Store:
			target = access.Addr
		case *ssa.UnOp:
			target = access.X
		}
		if target != variable || !f.dominates(earlier.Block(), load.Block()) {
			continue
		}
		// Only the nearest such access is tried.
		if f.writesBetweenBy(earlier, load, writes) {
			return capturedSource{}, false
		}
		if store, isStore := earlier.(*ssa.Store); isStore {
			return capturedSource{value: store.Val}, true
		}
		// A load the literal already made reads the same value, and a
		// check of it holds here too.
		return capturedSource{value: earlier.(*ssa.UnOp)}, true
	}
	entry := f.function.Blocks[0]
	if len(entry.Instrs) == 0 || f.writesFromEntry(load, writes) {
		return capturedSource{}, false
	}
	state, found := capturedAtCall(f.function, indexOf(f.function.FreeVars, variable), 0)
	return capturedSource{initial: state}, found
}

// capturedSource is what a load of a captured variable reads: a value of
// the literal, or the state the variable holds when the literal runs.
type capturedSource struct {
	value ssa.Value
	initial Value
}

// printing reports whether an instruction is a call of the print or
// println builtin, which writes nothing a program can read.
func printing(instruction ssa.Instruction) bool {
	call, isCall := instruction.(*ssa.Call)
	if !isCall {
		return false
	}
	builtin, isBuiltin := call.Call.Value.(*ssa.Builtin)
	return isBuiltin && (builtin.Name() == "print" || builtin.Name() == "println")
}

// writesFromEntry reports whether something that may write can run from
// the function's entry to load.
func (f *flow) writesFromEntry(load *ssa.UnOp, writes func(ssa.Instruction) bool) bool {
	first := f.function.Blocks[0].Instrs[0]
	return writes(first) ||
		first != ssa.Instruction(load) && f.writesBetweenBy(first, load, writes)
}

// localAddress reports whether a store address is a field, element or
// local allocation, which cannot be a captured variable of the enclosing
// function.
func localAddress(address ssa.Value) bool {
	switch address.(type) {
	case *ssa.FieldAddr, *ssa.IndexAddr, *ssa.Alloc:
		return true
	}
	return false
}

func indexOf(variables []*ssa.FreeVar, variable *ssa.FreeVar) int {
	for index, candidate := range variables {
		if candidate == variable {
			return index
		}
	}
	return -1
}

// capturedValue gives the state of a stored value that its form alone
// decides: the nil constant, or an allocation or other value that is
// never nil. Anything else is Unknown.
func capturedValue(value ssa.Value) Value {
	switch value := value.(type) {
	case *ssa.Const:
		if value.IsNil() {
			return Value{State: MayNil}.withOrigin(Origin{Kind: LiteralNil})
		}
		return Value{State: NonNil}
	case *ssa.Alloc,
		*ssa.MakeMap,
		*ssa.MakeChan,
		*ssa.MakeClosure,
		*ssa.MakeSlice,
		*ssa.Function:
		return Value{State: NonNil}
	}
	return Value{State: Unknown}
}

// capturedAtCall gives the value free variable index of a function
// literal holds when the literal runs: the literal must be made once and
// called right there, and the enclosing function's nearest store to the
// captured variable before the call, or its zero value, decides it when
// nothing between could change it. A variable the enclosing literal itself
// captured is followed to its own enclosing function.
func capturedAtCall(literal *ssa.Function, index, depth int) (Value, bool) {
	parent := literal.Parent()
	if index < 0 || parent == nil || depth > maxClosureDepth {
		return Value{}, false
	}
	call, closure := immediateCall(parent, literal)
	if call == nil {
		return Value{}, false
	}
	switch binding := closure.Bindings[index].(type) {
	case *ssa.Alloc:
		return valueAtCall(binding, call)
	case *ssa.FreeVar:
		if storesTo(parent, binding) || callsBefore(call) {
			return Value{}, false
		}
		return capturedAtCall(parent, indexOf(parent.FreeVars, binding), depth + 1)
	}
	return Value{}, false
}

// immediateCall returns the call that runs a function literal right where
// its only closure is made, and that closure.
func immediateCall(parent, literal *ssa.Function) (*ssa.Call, *ssa.MakeClosure) {
	var found *ssa.MakeClosure
	for _, block := range parent.Blocks {
		for _, instruction := range block.Instrs {
			closure, isClosure := instruction.(*ssa.MakeClosure)
			if !isClosure || closure.Fn != literal {
				continue
			}
			if found != nil {
				return nil, nil
			}
			found = closure
		}
	}
	if found == nil || found.Referrers() == nil {
		return nil, nil
	}
	// Debug-mode SSA adds references to the closure value; they do not use
	// it.
	var call *ssa.Call
	for _, user := range *found.Referrers() {
		if _, debug := user.(*ssa.DebugRef); debug {
			continue
		}
		candidate, isCall := user.(*ssa.Call)
		if call != nil ||
			!isCall ||
			candidate.Call.Value != found ||
			candidate.Block() != found.Block() {
			return nil, nil
		}
		call = candidate
	}
	return call, found
}

// valueAtCall gives a captured local's value at the call: the nearest
// earlier store to it in the call's block, or in a block on the call's
// dominator path when no other block can run between, or its zero value
// from the allocation, when no call, store to it or other write runs
// between.
func valueAtCall(local *ssa.Alloc, call *ssa.Call) (Value, bool) {
	block := call.Block()
	position := indexIn(block, call)
	for {
		for index := position - 1; index >= 0; index-- {
			switch instruction := block.Instrs[index].(type) {
			case *ssa.Store:
				if instruction.Addr == local {
					return capturedValue(instruction.Val), true
				}
				if !localAddress(instruction.Addr) {
					return Value{}, false
				}
			case *ssa.Alloc:
				if instruction == local {
					return Value{
						State: MayNil,
					}.withOrigin(
						Origin{Kind: Unassigned, Pos: local.Pos()},
					), true
				}
			case *ssa.MakeClosure, *ssa.DebugRef:
			default:
				if !printing(instruction) && mayWrite(instruction) {
					return Value{}, false
				}
			}
		}
		// Only a straight-line predecessor keeps the order known.
		if len(block.Preds) != 1 || len(block.Preds[0].Succs) != 1 {
			return Value{}, false
		}
		block = block.Preds[0]
		position = len(block.Instrs)
	}
}

func indexIn(block *ssa.BasicBlock, instruction ssa.Instruction) int {
	for index, candidate := range block.Instrs {
		if candidate == instruction {
			return index
		}
	}
	return len(block.Instrs)
}

// storesTo reports whether a function stores to a captured variable.
func storesTo(function *ssa.Function, variable *ssa.FreeVar) bool {
	for _, block := range function.Blocks {
		for _, instruction := range block.Instrs {
			if store, isStore := instruction.(*ssa.Store);
				isStore && store.Addr == variable {
				return true
			}
		}
	}
	return false
}

// callsBefore reports whether a call or other write runs before
// instruction in its function, on the straight-line path from the entry.
func callsBefore(call *ssa.Call) bool {
	block := call.Block()
	position := indexIn(block, call)
	for {
		for index := position - 1; index >= 0; index-- {
			instruction := block.Instrs[index]
			if _, isClosure := instruction.(*ssa.MakeClosure);
				isClosure || printing(instruction) {
				continue
			}
			// A store to the function's own local, field or element
			// cannot change a variable it captured.
			if store, isStore := instruction.(*ssa.Store);
				isStore && localAddress(store.Addr) {
				continue
			}
			if mayWrite(instruction) {
				return true
			}
		}
		if block.Index == 0 {
			return false
		}
		if len(block.Preds) != 1 || len(block.Preds[0].Succs) != 1 {
			return true
		}
		block = block.Preds[0]
		position = len(block.Instrs)
	}
}

// capturedDereference is a parameter of the enclosing function that a
// literal dereferences, and how.
type capturedDereference struct {
	parameter *ssa.Parameter
	kind SinkKind
}

// capturedDereferences lists the parameters of the enclosing function that
// a literal captures and dereferences: a binding that is a local holding
// only the parameter's own value, stored once when the parameter was
// spilled and only read by every literal it is bound to, whose loads in
// this literal reach a nil-panicking operation without being compared with
// nil or passed to a call that may check them: a predicate whose bool
// result a branch takes, or a callee with conditions on that parameter. A
// dereference in a literal nested in this one is not followed.
func capturedDereferences(closure *ssa.MakeClosure, resolver Resolver) []capturedDereference {
	literal, isFunction := closure.Fn.(*ssa.Function)
	if !isFunction {
		return nil
	}
	var found []capturedDereference
	for index, binding := range closure.Bindings {
		cell, isAlloc := binding.(*ssa.Alloc)
		if !isAlloc || index >= len(literal.FreeVars) {
			continue
		}
		parameter := spilledParameter(cell)
		if parameter == nil || !nilCapable(parameter.Type()) {
			continue
		}
		if kind, dereferenced := literalDereferences(
			literal,
			literal.FreeVars[index],
			resolver,
		);
			dereferenced {
			found = append(found, capturedDereference{parameter: parameter, kind: kind})
		}
	}
	return found
}

// spilledParameter returns the parameter a local holds when its only
// store is the parameter's own value, its other uses only load it or bind
// it to literals, and every such literal only reads it.
func spilledParameter(cell *ssa.Alloc) *ssa.Parameter {
	if cell.Referrers() == nil {
		return nil
	}
	var parameter *ssa.Parameter
	for _, user := range *cell.Referrers() {
		switch user := user.(type) {
		case *ssa.Store:
			stored, isParameter := user.Val.(*ssa.Parameter)
			if user.Addr != cell || !isParameter || parameter != nil {
				return nil
			}
			parameter = stored
		case *ssa.UnOp:
			if user.Op != token.MUL {
				return nil
			}
		case *ssa.MakeClosure:
			if !literalOnlyReads(user, cell) {
				return nil
			}
		case *ssa.DebugRef:
		default:
			return nil
		}
	}
	return parameter
}

// readOnlyCaptured reports whether a local's address goes nowhere but to
// loads of it, stores straight to it and literals that only read it, so
// only those stores change it, whatever runs between, a goroutine or
// deferred call of such a literal included.
func readOnlyCaptured(cell *ssa.Alloc) bool {
	if cell.Referrers() == nil {
		return false
	}
	captured := false
	for _, user := range *cell.Referrers() {
		switch user := user.(type) {
		case *ssa.Store:
			if user.Addr != cell || user.Val == cell {
				return false
			}
		case *ssa.UnOp:
			if user.Op != token.MUL {
				return false
			}
		case *ssa.MakeClosure:
			if !literalOnlyReads(user, cell) {
				return false
			}
			captured = true
		case *ssa.DebugRef:
		default:
			return false
		}
	}
	return captured
}

// literalOnlyReads reports whether the literal a closure makes only loads
// the variables cell is bound to.
func literalOnlyReads(closure *ssa.MakeClosure, cell ssa.Value) bool {
	literal, isFunction := closure.Fn.(*ssa.Function)
	if !isFunction {
		return false
	}
	for index, binding := range closure.Bindings {
		if binding != cell || index >= len(literal.FreeVars) {
			continue
		}
		variable := literal.FreeVars[index]
		if variable.Referrers() == nil {
			continue
		}
		for _, user := range *variable.Referrers() {
			switch user := user.(type) {
			case *ssa.UnOp:
				if user.Op != token.MUL {
					return false
				}
			case *ssa.DebugRef:
			default:
				return false
			}
		}
	}
	return true
}

// literalDereferences reports whether a literal passes a load of the
// captured variable to a nil-panicking operation, and the operation's
// kind, when no load of it is compared with nil or passed to a call that
// may check it.
func literalDereferences(
	literal *ssa.Function,
	variable *ssa.FreeVar,
	resolver Resolver,
) (SinkKind, bool) {
	if variable.Referrers() == nil {
		return 0, false
	}
	var kind SinkKind
	for _, user := range *variable.Referrers() {
		load, isLoad := user.(*ssa.UnOp)
		if !isLoad || load.Op != token.MUL || load.Referrers() == nil {
			continue
		}
		for _, use := range *load.Referrers() {
			if comparison, isBinOp := use.(*ssa.BinOp);
				isBinOp && comparedWithNil(comparison) == load {
				return 0, false
			}
			// A call given the value may check it, as a helper such as
			// isNil(v) guarding the dereference does.
			if passedToCheck(load, use, resolver) {
				return 0, false
			}
			for _, sink := range sinksOf(use) {
				if sink.operand == load && kind == 0 {
					kind = sink.kind
				}
			}
		}
	}
	return kind, kind != 0
}

// closureCalls returns the direct calls of a closure value when calling it
// is all that is done with it.
func closureCalls(closure *ssa.MakeClosure) ([]*ssa.Call, bool) {
	if closure.Referrers() == nil {
		return nil, false
	}
	var calls []*ssa.Call
	for _, user := range *closure.Referrers() {
		switch user := user.(type) {
		case *ssa.Call:
			if user.Call.Value != closure {
				return nil, false
			}
			calls = append(calls, user)
		case *ssa.DebugRef:
		default:
			return nil, false
		}
	}
	return calls, len(calls) > 0
}

// passedToCheck reports whether a use passes value, directly or
// converted, as isNil(any(v)) does, to a call that may check it: one whose
// bool result a branch takes, directly or negated, or whose callee has
// conditions on that parameter. Another call, as v.Name() beside a read
// of v.Email, checks nothing.
func passedToCheck(value ssa.Value, use ssa.Instruction, resolver Resolver) bool {
	switch use := use.(type) {
	case *ssa.MakeInterface, *ssa.ChangeInterface, *ssa.ChangeType:
		converted := use.(ssa.Value)
		if converted.Referrers() == nil {
			return false
		}
		for _, next := range *converted.Referrers() {
			if passedToCheck(converted, next, resolver) {
				return true
			}
		}
	case *ssa.Call:
		index := slices.Index(use.Call.Args, value)
		if index < 0 {
			return false
		}
		if branchedOn(use) {
			return true
		}
		callee, known := resolver.Resolve(&use.Call)
		if !known {
			return false
		}
		param := index
		if use.Call.Signature().Recv() != nil {
			param = index - 1
		}
		for _, conditions := range
			[][]Condition{
				callee.Summary.TrueOnlyIf,
				callee.Summary.FalseOnlyIf,
				callee.Summary.ReturnsOnlyIf,
				callee.Summary.NilErrorOnlyIf,
			} {
			for _, condition := range conditions {
				if condition.Param == param {
					return true
				}
			}
		}
	}
	return false
}

// branchedOn reports whether a branch takes a value, directly or negated.
func branchedOn(value ssa.Value) bool {
	if value.Referrers() == nil {
		return false
	}
	for _, user := range *value.Referrers() {
		switch user := user.(type) {
		case *ssa.If:
			return true
		case *ssa.UnOp:
			if user.Op == token.NOT && branchedOn(user) {
				return true
			}
		}
	}
	return false
}
