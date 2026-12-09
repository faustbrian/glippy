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
		return types.Identical(store.Addr.Type(), address.Type())
	}
	if !sameField(target, address) {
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

// maxEscapeDepth bounds how deep escapes follows objects stored into the
// fields of other objects.
const maxEscapeDepth = 4

// escapes reports whether code outside this function, or a goroutine,
// defer or closure, could reach an allocation: anything but reading and
// writing its fields, and storing it into a field of an allocation that
// does not escape either, counts.
func escapes(allocation *ssa.Alloc, depth int) bool {
	if depth > maxEscapeDepth || allocation.Referrers() == nil {
		return true
	}
	for _, user := range *allocation.Referrers() {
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
			if user.Addr == allocation {
				continue
			}
			container, isField := user.Addr.(*ssa.FieldAddr)
			if !isField {
				return true
			}
			owner, isAlloc := container.X.(*ssa.Alloc)
			if !isAlloc || escapes(owner, depth + 1) {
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
