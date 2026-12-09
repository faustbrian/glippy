package nilability

import (
	"go/token"
	"go/types"

	"golang.org/x/tools/go/ssa"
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
	escaped := make(map[*ssa.Alloc]bool)
	var accesses []ssa.Instruction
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
				if _, isField := access.Addr.(*ssa.FieldAddr); isField {
					accesses = append(accesses, access)
				}
			case *ssa.UnOp:
				address, isField := access.X.(*ssa.FieldAddr)
				if access.Op != token.MUL || !isField {
					continue
				}
				base := resolve(address.X)
				for index := len(accesses) - 1; index >= 0; index-- {
					earlier := accesses[index]
					earlierAddress := fieldAddress(earlier)
					if !sameField(earlierAddress, address) ||
						resolve(earlierAddress.X) != base ||
						!f.dominates(earlier.Block(), access.Block()) {
						continue
					}
					// Only the nearest such access is tried, as for map reads.
					writes := func(instruction ssa.Instruction) bool {
						return mayWriteField(
							instruction,
							address,
							base,
							resolve,
							escaped,
						)
					}
					if !f.writesBetweenBy(earlier, access, writes) {
						if store, isStore := earlier.(*ssa.Store); isStore {
							sources[access] = store.Val
						} else {
							sources[access] = resolve(
								earlier.(*ssa.UnOp),
							)
						}
					}
					break
				}
				accesses = append(accesses, access)
			}
		}
	}
	return sources
}

// canonical returns the value a chain of forwarded field loads reads, or
// value itself, so a guard stored in a field and loaded back is the same
// guard.
func (f *flow) canonical(value ssa.Value) ssa.Value {
	for range maxForwarding {
		load, isLoad := value.(*ssa.UnOp)
		if !isLoad {
			return value
		}
		source, forwarded := f.fieldSources[load]
		if !forwarded {
			return value
		}
		value = source
	}
	return value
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
// field address, a call other than len and cap, or a goroutine, defer or
// channel operation.
func mayWriteField(
	instruction ssa.Instruction,
	address *ssa.FieldAddr,
	base ssa.Value,
	resolve func(ssa.Value) ssa.Value,
	escaped map[*ssa.Alloc]bool,
) bool {
	store, isStore := instruction.(*ssa.Store)
	if !isStore {
		if _, isMapUpdate := instruction.(*ssa.MapUpdate); isMapUpdate {
			return false
		}
		// Code elsewhere can reach only objects whose address escaped.
		if allocation, isAlloc := base.(*ssa.Alloc); isAlloc {
			escapes_, known := escaped[allocation]
			if !known {
				escapes_ = escapes(allocation, 0)
				escaped[allocation] = escapes_
			}
			if !escapes_ {
				return false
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
	if target.Field != address.Field ||
		!sameStructUnderlying(target.X.Type(), address.X.Type()) {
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
	leftPointer, leftIsPointer := left.Underlying().(*types.Pointer)
	rightPointer, rightIsPointer := right.Underlying().(*types.Pointer)
	return leftIsPointer &&
		rightIsPointer &&
		types.IdenticalIgnoreTags(
			leftPointer.Elem().Underlying(),
			rightPointer.Elem().Underlying(),
		)
}

// maxEscapeDepth bounds how deep escapes follows addresses stored into and
// loaded back from other objects.
const maxEscapeDepth = 4

// escapes reports whether code outside this function, or a goroutine,
// defer or closure, could reach an allocation.
func escapes(allocation *ssa.Alloc, depth int) bool {
	return addressEscapes(allocation, depth)
}

// addressEscapes reports whether a value that is the address of a local
// allocation lets it escape. Reading and writing the fields it points to,
// copying the object, and storing the address into a field of a local
// allocation that does not escape, where every value loaded back from that
// field is checked the same way, are the only uses that keep it local.
func addressEscapes(address ssa.Value, depth int) bool {
	if depth > maxEscapeDepth || address.Referrers() == nil {
		return true
	}
	for _, user := range *address.Referrers() {
		switch user := user.(type) {
		case *ssa.FieldAddr:
			if user.Referrers() == nil {
				return true
			}
			for _, access := range *user.Referrers() {
				switch access := access.(type) {
				case *ssa.UnOp:
					if access.Op != token.MUL {
						return true
					}
				case *ssa.Store:
					if access.Addr != user {
						return true
					}
				case *ssa.DebugRef:
				default:
					return true
				}
			}
		case *ssa.Store:
			if user.Addr == address {
				continue
			}
			container, isField := user.Addr.(*ssa.FieldAddr)
			if !isField {
				return true
			}
			owner, isAlloc := container.X.(*ssa.Alloc)
			if !isAlloc ||
				escapes(owner, depth + 1) ||
				loadedBackEscapes(owner, container.Field, depth + 1) {
				return true
			}
		case *ssa.UnOp:
			if user.Op != token.MUL {
				return true
			}
		case *ssa.DebugRef:
		default:
			return true
		}
	}
	return false
}

// loadedBackEscapes reports whether a value loaded from field index of a
// local allocation, which may be an address stored there, escapes.
func loadedBackEscapes(owner *ssa.Alloc, index int, depth int) bool {
	for _, user := range *owner.Referrers() {
		address, isField := user.(*ssa.FieldAddr)
		if !isField || address.Field != index || address.Referrers() == nil {
			continue
		}
		for _, access := range *address.Referrers() {
			if load, isLoad := access.(*ssa.UnOp);
				isLoad && addressEscapes(load, depth) {
				return true
			}
		}
	}
	return false
}
