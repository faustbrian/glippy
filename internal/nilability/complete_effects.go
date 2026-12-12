package nilability

import (
	"go/token"
	"go/types"
	"slices"

	"golang.org/x/tools/go/ssa"
)

// completeEffects returns, in Result.Params bits, the pointer-to-struct
// parameters whose object, and the objects reached from it along field
// chains, the function writes only at the field paths its effects list:
// every use of the parameter and of each pointer loaded along a field
// chain from it is a field load or store, a comparison, a return, or an
// argument to a complete parameter of a resolved callee, or a store into
// a field of a fresh result that aliases it there. A function that
// defers, or whose effects may have been cut at their bound, has none.
func (f *flow) completeEffects(
	written []FieldDemand,
	effects []FieldEffect,
	aliases []ResultAlias,
) uint64 {
	if hasDefer(f.function) || f.exceeded || len(written) >= maxFieldEffects {
		return 0
	}
	listed := make(map[FieldDemand]bool, len(effects))
	for _, effect := range effects {
		listed[FieldDemand{Param: effect.Param, Path: effect.Path}] = true
	}
	var complete uint64
	for parameter, index := range f.params {
		bit, fits := paramBit(index)
		if !fits {
			continue
		}
		if _, isStruct := pointedStruct(parameter.Type()); !isStruct {
			continue
		}
		// A path written only beside a failing error is not an effect, so
		// a caller could not see that the call writes it.
		unlisted := false
		for _, path := range written {
			if path.Param == index && !listed[path] {
				unlisted = true
			}
		}
		if unlisted {
			continue
		}
		walk := newConfinement(f, true)
		walk.param = index
		walk.aliases = aliases
		if walk.value(parameter, FieldPath{}, true) {
			complete |= bit
		}
	}
	return complete
}

// confinement walks the values derived from one object: the object's
// address, the pointers loaded along field chains from it, and the
// results of calls it is passed to, which may be any of them or a fresh
// container that holds one in a field. It records
// each derived value's field path from the object, or that the path is
// unknown, and fails on any use that lets code elsewhere reach the
// object or that writes it in a way no field effect lists.
type confinement struct {
	flow *flow
	// strict walks a parameter for its function's summary: a store of a
	// whole new object, or through a value of unknown path, is a write
	// no effect lists. Otherwise it walks a local allocation, whose own
	// stores its function sees, and admits the allocations stored once
	// into its fields as part of it.
	strict bool
	paths map[ssa.Value]FieldPath
	unknown map[ssa.Value]bool
	// members maps each admitted allocation to the one store that puts
	// it into a field of the object.
	members map[ssa.Value]*ssa.Store
	// root is the local allocation a non-strict walk confines.
	root ssa.Value
	// param is the parameter a strict walk confines, and aliases its
	// function's result aliases.
	param int
	aliases []ResultAlias
	// replaced is set when a whole object is stored over a derived
	// value, or a container field that holds a member is stored more
	// than once, so a member may not be at its path any more.
	replaced bool
}

func newConfinement(f *flow, strict bool) *confinement {
	return &confinement{
		flow: f,
		strict: strict,
		paths: make(map[ssa.Value]FieldPath),
		unknown: make(map[ssa.Value]bool),
		members: make(map[ssa.Value]*ssa.Store),
	}
}

// value walks the uses of a pointer to a struct derived from the object,
// at path when known.
func (c *confinement) value(value ssa.Value, path FieldPath, known bool) bool {
	if known {
		if previous, seen := c.paths[value]; seen {
			return previous == path
		}
		c.paths[value] = path
	} else {
		if c.unknown[value] {
			return true
		}
		if _, seen := c.paths[value]; seen {
			return false
		}
		c.unknown[value] = true
	}
	referrers := value.Referrers()
	if referrers == nil {
		return false
	}
	for _, user := range *referrers {
		switch user := user.(type) {
		case *ssa.FieldAddr:
			if known && path.Len >= maxFieldDepth {
				return false
			}
			next := path
			if known {
				next = path.with(user.Field)
			}
			if !c.fieldAddress(user, next, known) {
				return false
			}
		case *ssa.Store:
			if user.Val == value {
				if c.strict && known && c.intoResult(user, path) {
					continue
				}
				if container := c.members[value];
					container != user || user.Addr == value {
					return false
				}
				continue
			}
			// A store of a whole new object writes every field.
			if c.strict {
				return false
			}
			c.replaced = true
		case *ssa.BinOp:
			if user.Op != token.EQL && user.Op != token.NEQ {
				return false
			}
		case *ssa.DebugRef, *ssa.Return:
		case *ssa.Call:
			if !c.call(user, value, path, known) {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// intoResult reports whether a store puts a derived value at path into
// a field of a fresh allocation the function only fills and returns
// from one result. Soundness rests on that: the allocation is never
// loaded from, stored anywhere or captured, so code elsewhere reaches
// the value only through the result, and a caller walks every
// pointer-to-struct result of a complete call as derived from its
// argument at an unknown path. The result alias at that field and path,
// which every return must agree on, is not needed for soundness: it is
// deliberate extra strictness that keeps the store to the shape a
// caller can read back through the alias.
func (c *confinement) intoResult(store *ssa.Store, path FieldPath) bool {
	address, isField := store.Addr.(*ssa.FieldAddr)
	if !isField {
		return false
	}
	allocation, isAlloc := address.X.(*ssa.Alloc)
	if !isAlloc || allocation.Referrers() == nil {
		return false
	}
	if _, isStruct := pointedStruct(allocation.Type()); !isStruct {
		return false
	}
	result := -1
	for _, user := range *allocation.Referrers() {
		switch user := user.(type) {
		case *ssa.FieldAddr:
			if !onlyStoredInto(user) {
				return false
			}
		case *ssa.Return:
			for index, returned := range user.Results {
				if returned != allocation {
					continue
				}
				if result != -1 && result != index {
					return false
				}
				result = index
			}
		case *ssa.DebugRef:
		default:
			return false
		}
	}
	if result == -1 {
		return false
	}
	return slices.Contains(
		c.aliases,
		ResultAlias{
			Result: result,
			ResultPath: FieldPath{}.with(address.Field),
			Param: c.param,
			Path: path,
		},
	)
}

// onlyStoredInto reports whether a field address is used only to store
// into it.
func onlyStoredInto(address *ssa.FieldAddr) bool {
	if address.Referrers() == nil {
		return false
	}
	for _, user := range *address.Referrers() {
		switch user := user.(type) {
		case *ssa.Store:
			if user.Addr != address || user.Val == address {
				return false
			}
		case *ssa.DebugRef:
		default:
			return false
		}
	}
	return true
}

// fieldAddress walks the uses of a field address of a derived value,
// path being the field's own path.
func (c *confinement) fieldAddress(address *ssa.FieldAddr, path FieldPath, known bool) bool {
	referrers := address.Referrers()
	if referrers == nil {
		return false
	}
	for _, access := range *referrers {
		switch access := access.(type) {
		case *ssa.Store:
			if access.Addr != address {
				return false
			}
			if !known && c.strict {
				return false
			}
			if known && !c.strict && !c.admit(access, path) {
				return false
			}
		case *ssa.UnOp:
			if access.Op != token.MUL {
				return false
			}
			if _, isStruct := pointedStruct(access.Type()); isStruct {
				if !c.value(access, path, known) {
					return false
				}
			}
		case *ssa.DebugRef:
		default:
			return false
		}
	}
	return true
}

// admit walks an allocation a store puts into a field at path, when that
// store is the only one that stores it anywhere: the allocation is then
// reached only through the object. Any other value stored there is an
// object of its own, which the object does not answer for.
func (c *confinement) admit(store *ssa.Store, path FieldPath) bool {
	allocation, isAlloc := store.Val.(*ssa.Alloc)
	if !isAlloc || allocation.Referrers() == nil {
		return true
	}
	if _, isStruct := pointedStruct(allocation.Type()); !isStruct {
		return true
	}
	for _, user := range *allocation.Referrers() {
		if other, isStore := user.(*ssa.Store);
			isStore && other.Val == allocation && other != store {
			return true
		}
	}
	// Only a container that is the confined object or one of its members
	// holds a member: a field loaded from memory may be an object others
	// reach, as `n.mid = x; n.mid.mid = d` makes x's.
	container, isField := store.Addr.(*ssa.FieldAddr)
	if !isField {
		return true
	}
	if base := c.flow.canonical(container.X); base != c.root {
		if _, member := c.members[base]; !member {
			return true
		}
	}
	// Another store into the same container field may replace the
	// member, as `n.mid = &B{}` after `n := &A{mid: b}` does.
	if container, isField := store.Addr.(*ssa.FieldAddr);
		isField && container.Referrers() != nil {
		base := c.flow.canonical(container.X)
		for _, block := range c.flow.order {
			for _, instruction := range c.flow.instructions(block) {
				other, isStore := instruction.(*ssa.Store)
				if !isStore || other == store {
					continue
				}
				address, isOther := other.Addr.(*ssa.FieldAddr)
				if isOther &&
					address.Field == container.Field &&
					c.flow.canonical(address.X) == base {
					c.replaced = true
				}
			}
		}
	}
	c.members[allocation] = store
	return c.value(allocation, path, true)
}

// call checks a call that a derived value is an argument of: each
// parameter it is passed to must be complete in the resolved callee,
// with its effects within the path bound, and the call's results, which
// may be the object, one reached from it, or a fresh container that
// holds one in a field, are derived values of unknown path. Walking the
// container as the object itself is safe only because the path is
// unknown: every use of it, a field reached from it or a store into one
// is then treated as a use of the object, and no path is claimed.
func (c *confinement) call(call *ssa.Call, value ssa.Value, path FieldPath, known bool) bool {
	common := call.Common()
	if !known || common.Value == value || common.IsInvoke() || common.StaticCallee() == nil {
		return false
	}
	callee, resolved := c.flow.resolver.Resolve(common)
	if !resolved {
		return false
	}
	occurrences := 0
	for _, argument := range common.Args {
		if argument == value {
			occurrences++
		}
	}
	matched := 0
	for position := -1; position < len(common.Args); position++ {
		if argumentFor(common, position) != value {
			continue
		}
		matched++
		bit, fits := paramBit(position)
		if !fits || callee.Summary.CompleteEffects & bit == 0 {
			return false
		}
		for _, effect := range callee.Summary.FieldEffects {
			if effect.Param == position && path.Len + effect.Path.Len > maxFieldDepth {
				return false
			}
		}
	}
	if matched != occurrences {
		return false
	}
	return c.results(call)
}

// results walks the pointer-to-struct results of a call as derived values
// of unknown path, which covers a result that is a fresh container
// holding the object: escaping it escapes the object.
func (c *confinement) results(call *ssa.Call) bool {
	if _, isTuple := call.Type().(*types.Tuple); !isTuple {
		if _, isStruct := pointedStruct(call.Type()); isStruct {
			return c.value(call, FieldPath{}, false)
		}
		return true
	}
	if call.Referrers() == nil {
		return false
	}
	for _, user := range *call.Referrers() {
		extract, isExtract := user.(*ssa.Extract)
		if !isExtract {
			continue
		}
		if _, isStruct := pointedStruct(extract.Type()); isStruct {
			if !c.value(extract, FieldPath{}, false) {
				return false
			}
		}
	}
	return true
}

// confinedAt returns the confinement of the local allocation whose
// object, or one stored once into its fields, allocation is, with
// allocation's field path from it, when every value derived from it is
// confined. Calls then reach the allocation only through their
// arguments.
func (f *flow) confinedAt(allocation *ssa.Alloc) (*confinement, FieldPath, bool) {
	root, found := containerRoot(allocation)
	if !found {
		return nil, FieldPath{}, false
	}
	if f.confinements == nil {
		f.confinements = make(map[*ssa.Alloc]*confinement)
	}
	walk, known := f.confinements[root]
	if !known {
		walk = newConfinement(f, false)
		walk.root = root
		if _, isStruct := pointedStruct(root.Type());
			!isStruct || !walk.value(root, FieldPath{}, true) {
			walk = nil
		}
		f.confinements[root] = walk
	}
	if walk == nil {
		return nil, FieldPath{}, false
	}
	path, member := walk.paths[allocation]
	return walk, path, member
}

// containerRoot follows the one store that puts an allocation into a
// field, up through the loads its field address is based on, to an
// allocation no store puts anywhere.
func containerRoot(allocation *ssa.Alloc) (*ssa.Alloc, bool) {
	var value ssa.Value = allocation
	for range 2 * maxFieldDepth + 2 {
		switch current := value.(type) {
		case *ssa.Alloc:
			if current.Referrers() == nil {
				return nil, false
			}
			var container *ssa.Store
			for _, user := range *current.Referrers() {
				if store, isStore := user.(*ssa.Store);
					isStore && store.Val == current {
					if container != nil {
						return nil, false
					}
					container = store
				}
			}
			if container == nil {
				return current, true
			}
			address, isField := container.Addr.(*ssa.FieldAddr)
			if !isField {
				return nil, false
			}
			value = address.X
		case *ssa.UnOp:
			address, isField := current.X.(*ssa.FieldAddr)
			if current.Op != token.MUL || !isField {
				return nil, false
			}
			value = address.X
		default:
			return nil, false
		}
	}
	return nil, false
}

// confinedWrite reports, for a local allocation whose object is confined,
// whether an instruction other than a store may write field of it: only
// a call may, when it passes the object, or one the field's object is
// reached from along a field chain, to a parameter whose effects list
// the rest of the path. The second result is false when the allocation
// is not confined, and the caller decides as before.
func (f *flow) confinedWrite(
	instruction ssa.Instruction,
	allocation *ssa.Alloc,
	field int,
	structPointer types.Type,
) (bool, bool) {
	if !types.Identical(structPointer, allocation.Type()) {
		return false, false
	}
	walk, path, confined := f.confinedAt(allocation)
	if !confined || path.Len >= maxFieldDepth {
		return false, false
	}
	call, isCall := instruction.(*ssa.Call)
	if !isCall {
		return false, true
	}
	target := path.with(field)
	common := call.Common()
	callee, resolved := f.resolver.Resolve(common)
	for position := -1; position < len(common.Args); position++ {
		argument := argumentFor(common, position)
		if argument == nil {
			continue
		}
		prefix, derived := walk.paths[argument]
		if !derived {
			if walk.unknown[argument] {
				return true, true
			}
			continue
		}
		if !hasPathPrefix(target, prefix) {
			continue
		}
		if !resolved {
			return true, true
		}
		rest := FieldPath{}
		for _, step := range target.Fields[prefix.Len:target.Len] {
			rest = rest.with(int(step))
		}
		for _, effect := range callee.Summary.FieldEffects {
			if effect.Param == position && effect.Path == rest {
				return true, true
			}
		}
	}
	return false, true
}

// hasPathPrefix reports whether prefix is a proper prefix of path.
func hasPathPrefix(path, prefix FieldPath) bool {
	if prefix.Len >= path.Len {
		return false
	}
	return slices.Equal(path.Fields[:prefix.Len], prefix.Fields[:prefix.Len])
}

// confinedEffect reports whether an effect at effectPath on an argument
// writes the field at path of root, a local allocation stored once into
// a field of a confined object the argument is derived from, as `n :=
// &A{mid: &B{}}; clear(n)` writes n.mid's own field through n.
func (f *flow) confinedEffect(
	root ssa.Value,
	path FieldPath,
	argument ssa.Value,
	effectPath FieldPath,
	call *ssa.Call,
) bool {
	allocation, isAlloc := root.(*ssa.Alloc)
	if !isAlloc {
		return false
	}
	walk, rootPath, confined := f.confinedAt(allocation)
	if !confined || walk.replaced && rootPath.Len > 0 {
		return false
	}
	// Each container on the chain must still hold the member when the
	// call runs: nothing between the store that put it there and the
	// call may write that field, as an earlier call that replaces it or
	// a store through an alias would.
	if !f.membersHeldAt(walk, allocation, call) {
		return false
	}
	argumentPath, derived := walk.paths[argument]
	if !derived ||
		rootPath.Len + path.Len > maxFieldDepth ||
		argumentPath.Len + effectPath.Len > maxFieldDepth {
		return false
	}
	for _, step := range path.Fields[:path.Len] {
		rootPath = rootPath.with(int(step))
	}
	for _, step := range effectPath.Fields[:effectPath.Len] {
		argumentPath = argumentPath.with(int(step))
	}
	return rootPath == argumentPath
}

// membersHeldAt reports whether, at call, every container field on the
// chain from the confined object down to the member still holds what the
// one store into it put there.
func (f *flow) membersHeldAt(walk *confinement, member ssa.Value, call *ssa.Call) bool {
	for value := member; ; {
		store, isMember := walk.members[value]
		if !isMember {
			return true
		}
		container, isField := store.Addr.(*ssa.FieldAddr)
		if !isField {
			return false
		}
		base := f.canonical(container.X)
		field, structPointer := container.Field, container.X.Type()
		writes := func(instruction ssa.Instruction) bool {
			if instruction == ssa.Instruction(store) {
				return false
			}
			return mayWriteField(
				instruction,
				field,
				structPointer,
				base,
				f.canonical,
				f.returnEscapes,
			)
		}
		if !f.dominatesInstruction(store, call) || f.writesBetweenBy(store, call, writes) {
			return false
		}
		value = base
	}
}
