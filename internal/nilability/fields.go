package nilability

import (
	"strings"
	"slices"
	"maps"
	"go/token"
	"go/types"

	"golang.org/x/tools/go/ssa"

	"github.com/faustbrian/glippy/internal/typeset"
)

// localFieldSources finds, for each load of a struct field, the value it
// reads within this function: the value the nearest dominating store to
// the same field of the same object put there, or the source of the
// nearest dominating load of it, when nothing that could change that field
// runs between (divergence N11). Two field addresses name the same field
// when they use the same field of the same struct type on bases that
// resolve to the same value through earlier forwarded loads; distinct
// allocations never share a field.
func (f *flow) localFieldSources() map[*ssa.UnOp]ssa.Value {
	sources := make(map[*ssa.UnOp]ssa.Value)
	f.zeroFields = make(map[*ssa.UnOp]*ssa.Alloc)
	f.fieldLeftNil = make(map[*ssa.UnOp]*ssa.Call)
	f.fieldReassigned = make(map[*ssa.UnOp][]reachingValue)
	escaped := f.fieldEscapes()
	f.globalReassigned = make(map[*ssa.UnOp][]reachingValue)
	var accesses, globalAccesses []ssa.Instruction
	resolve := func(value ssa.Value) ssa.Value {
		for range maxForwarding {
			load, isLoad := value.(*ssa.UnOp)
			if !isLoad {
				return value
			}
			source, forwarded := sources[load]
			if !forwarded {
				return value
			}
			value = source
		}
		return value
	}
	for _, block := range f.order {
		for _, instruction := range f.instructions(block) {
			switch access := instruction.(type) {
			case *ssa.Store:
				switch access.Addr.(type) {
				case *ssa.FieldAddr:
					accesses = append(accesses, access)
				case *ssa.Global:
					globalAccesses = append(globalAccesses, access)
				}
			case *ssa.Call:
				if len(f.leftNilFields(access)) > 0 {
					accesses = append(accesses, access)
				}
			case *ssa.UnOp:
				if global, isGlobal := access.X.(*ssa.Global);
					isGlobal && access.Op == token.MUL {
					if source, found := f.globalSource(
						access,
						global,
						globalAccesses,
						resolve,
					);
						found {
						sources[access] = source
					}
					globalAccesses = append(globalAccesses, access)
					continue
				}
				address, isField := access.X.(*ssa.FieldAddr)
				if access.Op != token.MUL || !isField {
					continue
				}
				base := resolve(address.X)
				found := false
				for index := len(accesses) - 1; index >= 0; index-- {
					earlier := accesses[index]
					// A may-leave-nil call that takes this field's address
					// leaves it possibly nil, whatever it held.
					if call, isCall := earlier.(*ssa.Call); isCall {
						if !slices.ContainsFunc(
							f.leftNilFields(call),
							func(target *ssa.FieldAddr) bool {
								return sameField(target, address) &&
									resolve(target.X) == base
							},
						) ||
							!f.dominates(
								earlier.Block(),
								access.Block(),
							) {
							continue
						}
						found = true
						if !f.writesBetweenBy(
							earlier,
							access,
							f.fieldWrites(address, base, resolve),
						) {
							f.fieldLeftNil[access] = call
						}
						break
					}
					earlierAddress := fieldAddress(earlier)
					if !sameField(earlierAddress, address) ||
						resolve(earlierAddress.X) != base ||
						!f.dominates(earlier.Block(), access.Block()) {
						continue
					}
					// Only the nearest such access is tried, as for map reads.
					found = true
					writes := f.fieldWrites(address, base, resolve)
					var source ssa.Value
					if store, isStore := earlier.(*ssa.Store); isStore {
						source = store.Val
					} else {
						source = resolve(earlier.(*ssa.UnOp))
					}
					if !f.writesBetweenBy(earlier, access, writes) {
						sources[access] = source
						break
					}
					// Only stores to this very field may have run between,
					// as a loop that sets it for the next iteration does:
					// the load reads one of their values or the earlier
					// access's.
					reaching := []reachingValue{{value: source}}
					others := func(instruction ssa.Instruction) bool {
						if store, isStore := instruction.(*ssa.Store);
							isStore {
							if target, isField := store.Addr.(*ssa.FieldAddr);
								isField &&
									sameField(
										target,
										address,
									) &&
									resolve(target.X) == base {
								// A store ahead of the load, as a lazy
								// initialization's `if x.f == nil { x.f =
								// v }` makes, is reached only where a check
								// the join cannot see failed, so it counts
								// as a write; only stores that come back
								// around a loop are joined.
								if f.precedesInOrder(
									store,
									access,
								) {
									return true
								}
								reaching = append(
									reaching,
									reachingValue{
										value: store.Val,
										store: store,
										overwrites: func(
											instruction ssa.Instruction,
										) bool {
											return instruction ==
												earlier ||
												writes(
													instruction,
												)
										},
									},
								)
								return false
							}
						}
						return writes(instruction)
					}
					if !f.writesBetweenBy(earlier, access, others) {
						f.fieldReassigned[access] = reaching
					}
					break
				}
				if !found {
					f.zeroField(access, address, base, resolve, escaped)
				}
				accesses = append(accesses, access)
			}
		}
	}
	// Other analyses read fieldAccesses as stores and loads alone.
	f.leftNilFieldCalls = nil
	for _, access := range accesses {
		if call, isCall := access.(*ssa.Call); isCall {
			f.leftNilFieldCalls = append(f.leftNilFieldCalls, call)
		}
	}
	f.fieldAccesses = slices.DeleteFunc(
		accesses,
		func(access ssa.Instruction) bool {
			_, isCall := access.(*ssa.Call)
			return isCall
		},
	)
	return sources
}

// zeroField records a field load as reading its zero value when its base
// is an allocation of this function, which zeroes the object, that
// dominates the load with nothing that could change the field between, as
// in `b := &A{}; b.next.f` (divergence N11). A struct allocated in a loop
// is zeroed on each iteration, so the allocation is the nearest write.
func (f *flow) zeroField(
	load *ssa.UnOp,
	address *ssa.FieldAddr,
	base ssa.Value,
	resolve func(ssa.Value) ssa.Value,
	escaped *escapeMemo,
) {
	allocation, isAlloc := base.(*ssa.Alloc)
	if isAlloc &&
		nilCapable(load.Type()) &&
		f.zeroAt(allocation, address.Field, address.X.Type(), load, resolve, escaped) {
		f.zeroFields[load] = allocation
	}
	if phi, isPhi := base.(*ssa.Phi); isPhi && nilCapable(load.Type()) {
		if allocation := f.zeroThroughPhi(load, address, phi, resolve, escaped);
			allocation != nil {
			f.zeroFields[load] = allocation
		}
	}
}

// zeroThroughPhi returns an allocation of this function whose field the
// load may read still zero through base, a Phi, as a loop that walks a
// list from `a := &A{}` with `a = a.f` does: some path from the
// allocation reaches the load with base holding it and nothing that could
// change the field running on the way. The load then may read nil.
func (f *flow) zeroThroughPhi(
	load *ssa.UnOp,
	address *ssa.FieldAddr,
	base *ssa.Phi,
	resolve func(ssa.Value) ssa.Value,
	escaped *escapeMemo,
) *ssa.Alloc {
	for _, allocation := range phiAllocations(base) {
		if f.zeroReaches(allocation, load, address, base, resolve, escaped) {
			return allocation
		}
	}
	return nil
}

// phiAllocations lists the allocations a Phi may be, through nested Phis.
func phiAllocations(phi *ssa.Phi) []*ssa.Alloc {
	var allocations []*ssa.Alloc
	seen := map[*ssa.Phi]bool{}
	pending := []*ssa.Phi{phi}
	for len(pending) > 0 {
		current := pending[len(pending) - 1]
		pending = pending[:len(pending) - 1]
		if seen[current] {
			continue
		}
		seen[current] = true
		for _, edge := range current.Edges {
			switch edge := edge.(type) {
			case *ssa.Alloc:
				if !slices.Contains(allocations, edge) {
					allocations = append(allocations, edge)
				}
			case *ssa.Phi:
				pending = append(pending, edge)
			}
		}
	}
	return allocations
}

// zeroReaches searches the paths from the allocation to the load for one
// on which no instruction that could change the field runs and the Phis
// passed take the allocation along, so that base holds it at the load.
func (f *flow) zeroReaches(
	allocation *ssa.Alloc,
	load *ssa.UnOp,
	address *ssa.FieldAddr,
	base *ssa.Phi,
	resolve func(ssa.Value) ssa.Value,
	escaped *escapeMemo,
) bool {
	writes := func(instruction ssa.Instruction) bool {
		return mayWriteField(
			instruction,
			address.Field,
			address.X.Type(),
			allocation,
			resolve,
			escaped,
		)
	}
	clean := func(instructions []ssa.Instruction) bool {
		return !slices.ContainsFunc(instructions, writes)
	}
	type state struct {
		block *ssa.BasicBlock
		names string
	}
	key := func(block *ssa.BasicBlock, names map[ssa.Value]bool) state {
		list := make([]string, 0, len(names))
		for name := range names {
			list = append(list, name.Name())
		}
		slices.Sort(list)
		return state{block: block, names: strings.Join(list, ",")}
	}
	start := allocation.Block()
	// An allocation no execution reaches, past a call that never returns
	// or in a block the private CFG cuts off, is never the base.
	if f.rpo[start.Index] < 0 || instructionIndex(allocation) >= f.ends[start.Index] {
		return false
	}
	// Every path from the allocation runs the rest of its block, the load
	// in it included only around a loop through base's Phi.
	if !clean(f.instructions(start)[instructionIndex(allocation) + 1:]) {
		return false
	}
	seen := map[state]bool{}
	type step struct {
		block *ssa.BasicBlock
		names map[ssa.Value]bool
	}
	pending := []step{{block: start, names: map[ssa.Value]bool{allocation: true}}}
	for len(pending) > 0 && len(seen) < maxRepeatSpan {
		current := pending[len(pending) - 1]
		pending = pending[:len(pending) - 1]
		for _, successor := range f.liveSuccessors(current.block, nil) {
			if f.rpo[successor.Index] < 0 {
				continue
			}
			names := maps.Clone(current.names)
			index := slices.Index(successor.Preds, current.block)
			for _, instruction := range successor.Instrs {
				phi, isPhi := instruction.(*ssa.Phi)
				if !isPhi {
					break
				}
				if index >= 0 && names[phi.Edges[index]] {
					names[phi] = true
				}
			}
			instructions := f.instructions(successor)
			if successor == load.Block() && names[base] {
				if clean(instructions[:instructionIndex(load)]) {
					return true
				}
			}
			if !clean(instructions) || len(instructions) < len(successor.Instrs) {
				continue
			}
			next := key(successor, names)
			if seen[next] {
				continue
			}
			seen[next] = true
			pending = append(pending, step{block: successor, names: names})
		}
	}
	return false
}

// zeroAt reports whether field of allocation, of the struct pointer type
// structPointer, still holds its zero value at instruction at: the
// allocation dominates it and nothing that could change the field runs
// between.
func (f *flow) zeroAt(
	allocation *ssa.Alloc,
	field int,
	structPointer types.Type,
	at ssa.Instruction,
	resolve func(ssa.Value) ssa.Value,
	escaped *escapeMemo,
) bool {
	if !f.dominates(allocation.Block(), at.Block()) {
		return false
	}
	writes := func(instruction ssa.Instruction) bool {
		// Storing the zero value into the whole object, as `var b = A{}`
		// builds, keeps every field zero.
		if store, isStore := instruction.(*ssa.Store); isStore && store.Addr == allocation {
			if constant, isConst := store.Val.(*ssa.Const);
				isConst && constant.Value == nil {
				return false
			}
		}
		return mayWriteField(
			instruction,
			field,
			structPointer,
			allocation,
			resolve,
			escaped,
		)
	}
	return !f.writesBetweenBy(allocation, at, writes)
}

// convertsToUnsafe reports whether the function converts a value to
// unsafe.Pointer anywhere, remembering the answer.
func (f *flow) convertsToUnsafe() bool {
	if f.unsafeKnown {
		return f.unsafe
	}
	f.unsafeKnown = true
	for _, block := range f.function.Blocks {
		for _, instruction := range block.Instrs {
			if convert, isConvert := instruction.(*ssa.Convert); isConvert {
				if basic, isBasic := convert.Type().Underlying().(*types.Basic);
					isBasic && basic.Kind() == types.UnsafePointer {
					f.unsafe = true
					return true
				}
			}
		}
	}
	return false
}

// globalSource finds what a load of a package variable reads within this
// function: the value the nearest dominating store to it put there, or the
// source of the nearest dominating load of it, when nothing that could
// change it runs between. A store to it, a store through a pointer that is
// not a field or element address or a local allocation, and a call,
// goroutine, defer or channel operation can change it.
func (f *flow) globalSource(
	load *ssa.UnOp,
	global *ssa.Global,
	accesses []ssa.Instruction,
	resolve func(ssa.Value) ssa.Value,
) (ssa.Value, bool) {
	for index := len(accesses) - 1; index >= 0; index-- {
		earlier := accesses[index]
		var target ssa.Value
		switch access := earlier.(type) {
		case *ssa.Store:
			target = access.Addr
		case *ssa.UnOp:
			target = access.X
		}
		if target != global || !f.dominates(earlier.Block(), load.Block()) {
			continue
		}
		writes := f.globalWrites(global)
		if f.writesBetweenBy(earlier, load, writes) {
			// Only stores to the variable itself may have run between, as
			// in a lazy initialization: the read gives one of their values
			// or the earlier store's, so the package state does not apply.
			// An earlier read is left out: a check of it, as in a lazy
			// initialization, does not hold where the paths merge.
			var reaching []reachingValue
			if store, isStore := earlier.(*ssa.Store); isStore {
				reaching = []reachingValue{{value: store.Val}}
			}
			others := func(instruction ssa.Instruction) bool {
				if store, isStore := instruction.(*ssa.Store);
					isStore && store.Addr == global {
					reaching = append(
						reaching,
						reachingValue{
							value: store.Val,
							store: store,
							overwrites: writes,
							ahead: f.precedesInOrder(store, load),
						},
					)
					return false
				}
				return writes(instruction)
			}
			if !f.writesBetweenBy(earlier, load, others) {
				f.globalReassigned[load] = reaching
			}
			return nil, false
		}
		if store, isStore := earlier.(*ssa.Store); isStore {
			return store.Val, true
		}
		return resolve(earlier.(*ssa.UnOp)), true
	}
	return nil, false
}

// canonical returns the value a chain of forwarded loads, of fields or
// of address-taken locals, reads, or value itself, so a guard stored and
// loaded back is the same guard.
func (f *flow) canonical(value ssa.Value) ssa.Value {
	for range maxForwarding {
		source, forwarded := f.forwardedSource(value)
		if !forwarded {
			return value
		}
		value = source
	}
	return value
}

// forwardedSource returns the value a load reads, when it is a load of a
// field or of an address-taken local that reads a stored or loaded value.
func (f *flow) forwardedSource(value ssa.Value) (ssa.Value, bool) {
	load, isLoad := value.(*ssa.UnOp)
	if !isLoad {
		return nil, false
	}
	if source, forwarded := f.fieldSources[load]; forwarded {
		return source, true
	}
	if source, local := f.locals[load]; local && source.value != nil {
		return source.value, true
	}
	return nil, false
}

// maxForwarding bounds how many forwarded loads one resolution follows.
const maxForwarding = 32

// fieldAddress returns the field address a store writes or a load reads.
func fieldAddress(instruction ssa.Instruction) *ssa.FieldAddr {
	switch access := instruction.(type) {
	case *ssa.Store:
		address, _ := access.Addr.(*ssa.FieldAddr)
		return address
	case *ssa.UnOp:
		address, _ := access.X.(*ssa.FieldAddr)
		return address
	}
	return nil
}

// sameField reports whether two field addresses select the same field of
// the same struct type.
func sameField(left, right *ssa.FieldAddr) bool {
	return left != nil &&
		right != nil &&
		left.Field == right.Field &&
		types.Identical(left.X.Type(), right.X.Type())
}

// mayWriteField reports whether an instruction could change the field that
// address selects on base: a store to the same field of an object that may
// be base, a store through a pointer of the field's type that is not a
// field address, in a function that converts to unsafe.Pointer a field
// store on another struct type that may view base, a call other than len
// and cap, or a goroutine, defer or channel operation.
func mayWriteField(
	instruction ssa.Instruction,
	field int,
	structPointer types.Type,
	base ssa.Value,
	resolve func(ssa.Value) ssa.Value,
	escaped *escapeMemo,
) bool {
	store, isStore := instruction.(*ssa.Store)
	if !isStore {
		if _, isMapUpdate := instruction.(*ssa.MapUpdate); isMapUpdate {
			return false
		}
		// Code elsewhere can reach only objects whose address escaped.
		if allocation, isAlloc := base.(*ssa.Alloc); isAlloc {
			if !escapes(allocation, 0, escaped) {
				return false
			}
			if escaped.flow != nil {
				if writes, decided := escaped.flow.confinedWrite(
					instruction,
					allocation,
					field,
					structPointer,
				);
					decided {
					return writes
				}
			}
		}
		return mayWrite(instruction)
	}
	target, isField := store.Addr.(*ssa.FieldAddr)
	if !isField {
		// A store through any other pointer may overwrite the whole object
		// or the field. A local allocation is fresh memory, so a store into
		// it changes only an object that is it or may point into it.
		other, isAlloc := store.Addr.(*ssa.Alloc)
		if !isAlloc {
			return true
		}
		switch base.(type) {
		case *ssa.Alloc, *ssa.Parameter:
			return other == base
		}
		return true
	}
	if target.Field != field || !sameStructUnderlying(target.X.Type(), structPointer) {
		// In a function that converts pointers to unsafe.Pointer, a field
		// store on an object of another struct type may write this one
		// seen through that type, as layout punning does (DEVELOP-7142).
		if escaped.flow.convertsToUnsafe() &&
			!sameStructUnderlying(target.X.Type(), structPointer) &&
			mayView(base, resolve(target.X), escaped) {
			return true
		}
		// A store to a field that holds a struct or an array by value may
		// hold the tracked object.
		switch store.Val.Type().Underlying().(type) {
		case *types.Struct, *types.Array:
			return true
		}
		return false
	}
	other := resolve(target.X)
	if other == base {
		return true
	}
	_, baseAllocated := base.(*ssa.Alloc)
	_, otherAllocated := other.(*ssa.Alloc)
	return !(baseAllocated && otherAllocated)
}

// sameStructUnderlying reports whether two struct pointer types point to
// structs with identical fields, ignoring tags, so a conversion between
// them shares the fields' memory.
func sameStructUnderlying(left, right types.Type) bool {
	// A type parameter's core type, as *T for P interface{ *T }, is the
	// pointer (*p).f goes through (DEVELOP-7108).
	leftPointer, leftIsPointer := typeset.CoreType(left).(*types.Pointer)
	rightPointer, rightIsPointer := typeset.CoreType(right).(*types.Pointer)
	return leftIsPointer &&
		rightIsPointer &&
		types.IdenticalIgnoreTags(
			leftPointer.Elem().Underlying(),
			rightPointer.Elem().Underlying(),
		)
}

// mayView reports whether an object of another struct type, reached
// through other, may be base seen through a punned type. A fresh local
// allocation is only itself, so it views no parameter or other allocation,
// and an allocation whose address stays local is viewed by none.
func mayView(base, other ssa.Value, escaped *escapeMemo) bool {
	if _, fresh := other.(*ssa.Alloc); fresh && other != base {
		switch base.(type) {
		case *ssa.Alloc, *ssa.Parameter:
			return false
		}
	}
	allocation, isAlloc := base.(*ssa.Alloc)
	return !isAlloc || escapes(allocation, 0, escaped)
}

// maxEscapeDepth bounds how deep escapes follows addresses stored into and
// loaded back from other objects.
const maxEscapeDepth = 4

// escapes reports whether an allocation may be reached by code other than
// this function's own field reads and writes. It is a whitelist: the
// allocation is local only if every use of its address is the base of a
// field address that is only loaded or stored through, a store of a new
// whole value, a load of the whole object or a debug reference, and every
// local allocation it is stored into is a container used only as a field
// address base whose fields are stored, or loaded when they hold no
// pointers. Anything else, including a whole load of such a container,
// escapes.
func escapes(allocation *ssa.Alloc, depth int, memo *escapeMemo) bool {
	if result, known := memo.known[allocation]; known {
		return result
	}
	result := allocationEscapes(allocation, depth, memo)
	// A result cut short by the depth bound is conservative, so it is safe
	// to remember too.
	memo.known[allocation] = result
	return result
}

// escapeMemo remembers which allocations escape. With returnsLocal, a
// return of the allocation does not count, for the state of its fields
// at that return: code the return hands it to runs only after it.
//
// With flow, an escaped allocation whose object is confined, reached
// elsewhere only through arguments to complete callee parameters, is
// written by a call only where the callee's effects say.
type escapeMemo struct {
	known map[*ssa.Alloc]bool
	returnsLocal bool
	flow *flow
}

func newEscapeMemo(returnsLocal bool) *escapeMemo {
	return &escapeMemo{known: make(map[*ssa.Alloc]bool), returnsLocal: returnsLocal}
}

func allocationEscapes(allocation *ssa.Alloc, depth int, memo *escapeMemo) bool {
	if depth > maxEscapeDepth || allocation.Referrers() == nil {
		return true
	}
	for _, user := range *allocation.Referrers() {
		switch user := user.(type) {
		case *ssa.FieldAddr:
			if !onlyLoadedOrStored(user, true) {
				return true
			}
		case *ssa.Store:
			if user.Addr == allocation {
				continue
			}
			container, isField := user.Addr.(*ssa.FieldAddr)
			if !isField {
				return true
			}
			owner, isAlloc := container.X.(*ssa.Alloc)
			if !isAlloc ||
				owner == allocation ||
				!containerLocal(owner, container.Field, depth + 1, memo) {
				return true
			}
		case *ssa.UnOp:
			if user.Op != token.MUL {
				return true
			}
		case *ssa.Return:
			if !memo.returnsLocal {
				return true
			}
		case *ssa.Phi:
			// A Phi that takes the allocation, as a loop over a list does,
			// lets it escape only through its own uses.
			if phiEscapes(user, map[*ssa.Phi]bool{}) {
				return true
			}
		case *ssa.DebugRef:
		default:
			return true
		}
	}
	return false
}

// phiEscapes reports whether a Phi's value can reach code elsewhere: any
// use but a field address only loaded or stored through, a load, or
// another Phi whose uses are such.
func phiEscapes(phi *ssa.Phi, seen map[*ssa.Phi]bool) bool {
	if seen[phi] {
		return false
	}
	seen[phi] = true
	if phi.Referrers() == nil {
		return true
	}
	for _, user := range *phi.Referrers() {
		switch user := user.(type) {
		case *ssa.FieldAddr:
			if !onlyLoadedOrStored(user, true) {
				return true
			}
		case *ssa.UnOp:
			if user.Op != token.MUL {
				return true
			}
		case *ssa.Phi:
			if phiEscapes(user, seen) {
				return true
			}
		case *ssa.DebugRef:
		default:
			return true
		}
	}
	return false
}

// containerLocal reports whether a local allocation that holds another
// allocation's address in field keeps it local: its address is only a
// field address base, whose fields are stored or loaded, a pointer loaded
// from field being only a field address base itself, and the container
// does not escape.
func containerLocal(owner *ssa.Alloc, field int, depth int, memo *escapeMemo) bool {
	if owner.Referrers() == nil || escapes(owner, depth, memo) {
		return false
	}
	for _, user := range *owner.Referrers() {
		switch user := user.(type) {
		case *ssa.FieldAddr:
			// Only the field that holds the address can give it back.
			if !onlyLoadedOrStored(user, user.Field != field) {
				return false
			}
		case *ssa.Store:
			if user.Addr != owner {
				return false
			}
		case *ssa.UnOp:
			// A whole load of the container copies the address it holds,
			// so it keeps it local only when the copy is not used.
			if user.Op != token.MUL || !unused(user) {
				return false
			}
		case *ssa.DebugRef:
		default:
			return false
		}
	}
	return true
}

// unused reports whether a value has no uses other than debug references.
func unused(value ssa.Value) bool {
	if value.Referrers() == nil {
		return false
	}
	for _, user := range *value.Referrers() {
		if _, isDebug := user.(*ssa.DebugRef); !isDebug {
			return false
		}
	}
	return true
}

// onlyLoadedOrStored reports whether a field address is only stored
// through or loaded, and, unless pointers may be loaded, only loaded when
// the field holds no pointers.
func onlyLoadedOrStored(address *ssa.FieldAddr, pointersMayBeLoaded bool) bool {
	if address.Referrers() == nil {
		return false
	}
	for _, access := range *address.Referrers() {
		switch access := access.(type) {
		case *ssa.UnOp:
			if access.Op != token.MUL {
				return false
			}
			// A pointer loaded from a container may be the address it
			// holds, so every use of the loaded value must be whitelisted
			// too: the base of a field address that is only loaded or
			// stored through.
			if !pointersMayBeLoaded &&
				holdsPointers(access.Type()) &&
				!onlyFieldBase(access) {
				return false
			}
		case *ssa.Store:
			if access.Addr != address {
				return false
			}
		case *ssa.DebugRef:
		default:
			return false
		}
	}
	return true
}

// onlyFieldBase reports whether every use of a value is the base of a field
// address that is only loaded or stored through, a dereference whose copy
// is not used, or a debug reference.
func onlyFieldBase(value ssa.Value) bool {
	if value.Referrers() == nil {
		return false
	}
	for _, user := range *value.Referrers() {
		switch user := user.(type) {
		case *ssa.FieldAddr:
			if !onlyLoadedOrStored(user, true) {
				return false
			}
		case *ssa.UnOp:
			// Dereferencing it without using the copy, as in `_ = *p`.
			if user.Op != token.MUL || !unused(user) {
				return false
			}
		case *ssa.DebugRef:
		default:
			return false
		}
	}
	return true
}

// holdsPointers reports whether a value of a type can hold an address.
func holdsPointers(type_ types.Type) bool {
	switch underlying := type_.Underlying().(type) {
	case *types.Basic:
		return underlying.Kind() == types.UnsafePointer
	case *types.Struct:
		for field := range underlying.Fields() {
			if holdsPointers(field.Type()) {
				return true
			}
		}
		return false
	case *types.Array:
		return holdsPointers(underlying.Elem())
	}
	return true
}

// precedesInOrder reports whether instruction reaches other without
// going around a loop: earlier in the same block, or along edges that are
// not back edges, whose target dominates their source.
func (f *flow) precedesInOrder(instruction, other ssa.Instruction) bool {
	from, to := instruction.Block(), other.Block()
	if from == to {
		return instructionIndex(instruction) < instructionIndex(other)
	}
	seen := map[int]bool{from.Index: true}
	pending := []*ssa.BasicBlock{from}
	for len(pending) > 0 {
		block := pending[len(pending) - 1]
		pending = pending[:len(pending) - 1]
		for _, next := range block.Succs {
			if seen[next.Index] || f.rpo[next.Index] < 0 || f.dominates(next, block) {
				continue
			}
			if next == to {
				return true
			}
			seen[next.Index] = true
			pending = append(pending, next)
		}
	}
	return false
}

// globalWrites reports the instructions that may change a package
// variable's value, the one predicate behind load forwarding and the
// repeat of a load (DEVELOP-7341). A store to the variable writes it, and
// so does a store into a field or element of a struct or array variable
// made through its own address; a store whose address is rooted at
// another variable or a local allocation does not. A store through any
// other pointer may reach a variable of a struct or array type, whose
// address can be taken apart, or any variable through a pointer to it.
// A map update changes no variable; anything else counts as mayWriteAcross
// does.
func (f *flow) globalWrites(global *ssa.Global) func(ssa.Instruction) bool {
	aggregate := false
	switch global.Type().(*types.Pointer).Elem().Underlying().(type) {
	case *types.Struct, *types.Array:
		aggregate = true
	}
	return func(instruction ssa.Instruction) bool {
		store, isStore := instruction.(*ssa.Store)
		if !isStore {
			if _, isMapUpdate := instruction.(*ssa.MapUpdate); isMapUpdate {
				return false
			}
			return f.mayWriteAcross(instruction)
		}
		address := store.Addr
		projected := false
		for {
			switch step := address.(type) {
			case *ssa.FieldAddr:
				address, projected = step.X, true
				continue
			case *ssa.IndexAddr:
				address, projected = step.X, true
				continue
			}
			break
		}
		switch root := address.(type) {
		case *ssa.Global:
			return root == global
		case *ssa.Alloc:
			return false
		}
		// An unsafe conversion can reinterpret any variable's address as
		// one with fields or elements.
		return !projected || aggregate || f.convertsToUnsafe()
	}
}

// fieldWrites reports the instructions that may change the field address
// selects on base, the one predicate behind field load forwarding and the
// repeat of a field load (DEVELOP-7341).
func (f *flow) fieldWrites(
	address *ssa.FieldAddr,
	base ssa.Value,
	resolve func(ssa.Value) ssa.Value,
) func(ssa.Instruction) bool {
	escaped := f.fieldEscapes()
	return func(instruction ssa.Instruction) bool {
		return mayWriteField(
			instruction,
			address.Field,
			address.X.Type(),
			base,
			resolve,
			escaped,
		)
	}
}

// fieldEscapes returns the function's memo of allocations that escape,
// being returned included, shared by every field write question. Counting
// a return is more than two loads in one function need, since no return
// runs between them; it costs only the precision of repeated reads of a
// returned local's fields under map-reads.
func (f *flow) fieldEscapes() *escapeMemo {
	if f.escapes == nil {
		f.escapes = newEscapeMemo(false)
		f.escapes.flow = f
	}
	return f.escapes
}
