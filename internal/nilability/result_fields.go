package nilability

import (
	"go/token"
	"go/types"
	"slices"

	"golang.org/x/tools/go/ssa"
)

func (p FieldPath) with(field int) FieldPath {
	p.Fields[p.Len] = uint16(field)
	p.Len++
	return p
}

// pointedStruct returns the struct a pointer type points to.
func pointedStruct(type_ types.Type) (*types.Struct, bool) {
	pointer, isPointer := type_.Underlying().(*types.Pointer)
	if !isPointer {
		return nil, false
	}
	structure, isStruct := pointer.Elem().Underlying().(*types.Struct)
	return structure, isStruct
}

// valueStruct returns the struct a struct value's type is.
func valueStruct(type_ types.Type) (*types.Struct, bool) {
	structure, isStruct := type_.Underlying().(*types.Struct)
	return structure, isStruct
}

// rootStruct returns the struct the first step of a field path selects
// from: the one a pointer type points to, or a struct value's own.
func rootStruct(type_ types.Type) (*types.Struct, bool) {
	if structure, isStruct := valueStruct(type_); isStruct {
		return structure, true
	}
	return pointedStruct(type_)
}

// elementStep is the step of a field path that reads an element of a
// collection, and elementPath the path of a collection result's elements.
const elementStep = 1 << 16 - 1

var elementPath = FieldPath{Fields: [maxFieldDepth]uint16{elementStep}, Len: 1}

// deepElements reports whether a value of a type is a collection whose
// elements may be nil: a slice, array, map or channel of a nil-capable
// element type.
func deepElements(type_ types.Type) bool {
	var element types.Type
	switch collection := type_.Underlying().(type) {
	case *types.Slice:
		element = collection.Elem()
	case *types.Array:
		element = collection.Elem()
	case *types.Map:
		element = collection.Elem()
	case *types.Chan:
		element = collection.Elem()
	default:
		return false
	}
	return nilCapable(element)
}

// shapePaths lists the field paths a shape of a pointer-to-struct or
// struct type tracks: its nil-capable fields, level by level in field order, going on
// through pointer-to-struct fields up to maxFieldDepth, and stopping at
// maxShapePaths.
func shapePaths(type_ types.Type) []FieldPath {
	// A collection's shape is its elements' deep state.
	if deepElements(type_) {
		return []FieldPath{elementPath}
	}
	type parent struct {
		path FieldPath
		type_ types.Type
	}
	var paths []FieldPath
	level := []parent{{type_: type_}}
	for depth := 0; depth < maxFieldDepth && len(level) > 0; depth++ {
		var next []parent
		for _, current := range level {
			structure, isStruct := pointedStruct(current.type_)
			// A struct-valued result's own fields are its first steps.
			if depth == 0 {
				structure, isStruct = rootStruct(current.type_)
			}
			if !isStruct {
				continue
			}
			for field := range structure.NumFields() {
				fieldType := structure.Field(field).Type()
				if !nilCapable(fieldType) {
					continue
				}
				path := current.path.with(field)
				paths = append(paths, path)
				if len(paths) == maxShapePaths {
					return paths
				}
				if _, nested := pointedStruct(fieldType); nested {
					next = append(next, parent{path: path, type_: fieldType})
				}
			}
		}
		level = next
	}
	return paths
}

// fieldType returns the type of field of the struct a pointer type points
// to, or of a struct value's.
func fieldType(structPointer types.Type, field int) types.Type {
	structure, _ := rootStruct(structPointer)
	return structure.Field(field).Type()
}

// prepend returns the path with field put before its first step.
func (p FieldPath) prepend(field int) FieldPath {
	copy(p.Fields[1:], p.Fields[:p.Len])
	p.Fields[0] = uint16(field)
	p.Len++
	return p
}

// rest returns the path without its first step.
func (p FieldPath) rest() FieldPath {
	copy(p.Fields[:], p.Fields[1:p.Len])
	p.Len--
	p.Fields[p.Len] = 0
	return p
}

// returnShape returns what one Return contributes to the shape of result
// index: each tracked path whose field may be nil at the return, with the
// contribution its state makes, as a returned value's would.
func (f *flow) returnShape(ret *ssa.Return, index int, current *facts) Shape {
	value := ret.Results[index]
	var shape Shape
	for _, path := range shapePaths(value.Type()) {
		state := f.pathValue(value, path, ret, current)
		// Elements that are a parameter's own elements, unchecked, are nil
		// where the caller's are.
		if path == elementPath && state.deepParams != 0 && state.State != NonNil {
			result := Result{
				State: ResultFromParams,
				ElementParams: state.deepParams,
				Floor: NonNil,
			}
			if state.State == NilWithError || state.State == MayNil {
				result = JoinResult(
					result,
					f.stateContribution(ret, index, path, state, current),
				)
			}
			if result.State == ResultFromParams ||
				result.State == ResultNilWithError ||
				result.State == ResultMayNil {
				shape = append(shape, ShapeEntry{Path: path, Result: result})
			}
			continue
		}
		if state.State != NilWithError && state.State != MayNil {
			continue
		}
		// A struct left partly unset on a branch that tests an argument,
		// while another return sets the field, as `if broken(dep) { return
		// &S{} }` before a fully built return does, is partial only for
		// some arguments, which a shape cannot say yet: the field is not
		// tracked rather than nil for every caller (N36).
		if state.kinds == 1 << Field &&
			f.branchesOnParameter(ret) &&
			f.otherReturnSets(ret, index, path) {
			continue
		}
		result := f.stateContribution(ret, index, path, state, current)
		// A collection's elements may be nil only through parameters, as
		// `s[i] = p` makes them.
		fromParams := result.State == ResultFromParams && path == elementPath
		if result.State == ResultNilWithError ||
			result.State == ResultMayNil ||
			fromParams {
			shape = append(shape, ShapeEntry{Path: path, Result: result})
		}
	}
	// shapePaths goes level by level; a shape is sorted by path.
	slices.SortFunc(
		shape,
		func(left, right ShapeEntry) int {
			return comparePaths(left.Path, right.Path)
		},
	)
	return shape
}

// pathValue returns the state of the field at path from base, at
// instruction at: what this function's own stores and loads, or a local
// allocation's zero value, put there, or what a callee's result shape
// gives. Anything else is Unknown.
func (f *flow) pathValue(base ssa.Value, path FieldPath, at ssa.Instruction, current *facts) Value {
	if path == elementPath {
		return f.deepStateOf(f.deepRoot(base), at, current, true)
	}
	base = f.canonical(base)
	if _, isValue := valueStruct(base.Type()); isValue {
		return f.valuePathValue(base, path, at, current)
	}
	if _, isStruct := pointedStruct(base.Type()); !isStruct {
		return Value{State: Unknown}
	}
	// A call that writes the path, with nothing after it that may, left
	// what is there.
	if value, effected := f.effectAt(base, path, at, current); effected {
		return value
	}
	value, zero, found, accessed := f.fieldAt(base, int(path.Fields[0]), at)
	// A may-leave-nil call that wrote the field, with nothing after it that
	// may, left it possibly nil, as for a direct load (DEVELOP-7808).
	if !found {
		if call, left := f.leftNilFieldAt(base, int(path.Fields[0]), at); left {
			if path.Len > 1 {
				// The field may be nil, which the shorter path reports.
				return Value{State: Unknown}
			}
			return f.decodedFieldState(call, int(path.Fields[0]), current)
		}
	}
	// A local copy of a struct value holds that value's fields, unless an
	// earlier load of the field on the copy, which a check may have
	// narrowed since, decides it.
	if local, isAlloc := base.(*ssa.Alloc); isAlloc && !found {
		if source, copied, isCopy := f.copiedValue(local, at); isCopy {
			return f.snapshotPathValue(source, path, copied, at, current)
		}
	}
	switch {
	case !found && !accessed:
		// Nothing in this function decides the field, so a call result's
		// shape does, through the facts at this point: a guard checked
		// here passes for its entries too.
		if prefix, root, chained := f.fieldChain(base); chained {
			if call, index, isCall := callRoot(root);
				isCall && prefix.Len + path.Len <= maxFieldDepth {
				for _, step := range path.Fields[:path.Len] {
					prefix = prefix.with(int(step))
				}
				if state, aliased := f.aliasPathState(
					call,
					index,
					root,
					prefix,
					at,
					current,
				);
					aliased {
					return state
				}
				return current.applyGuards(
					f.resultPathState(call, index, root, prefix, at, current),
				)
			}
		}
		return Value{State: Unknown}
	case !found:
		return Value{State: Unknown}
	case zero:
		if path.Len > 1 {
			// The field is nil, which the shorter path reports.
			return Value{State: Unknown}
		}
		return Value{State: MayNil}.withOrigin(Origin{Kind: Field, Pos: base.Pos()})
	case path.Len == 1:
		return f.lookup(value, current)
	}
	return f.pathValue(value, path.rest(), at, current)
}

// decodedFieldState returns the state a may-leave-nil call left in field
// of the object whose field address it takes: possibly nil, except where
// the call's error is known not to be nil and the call is not one that may
// leave it nil also when it fails. A failed decode never sets a target that
// held a value to nil, and what the field held before is not followed, so
// the read is unknown there (DEVELOP-7795, DEVELOP-7808).
func (f *flow) decodedFieldState(call *ssa.Call, field int, current *facts) Value {
	origin := Origin{Kind: LeftNil, Pos: call.Pos(), Index: leftNilField}
	onError := false
	if callee, known := f.resolver.Resolve(&call.Call); known {
		origin.Callee = callee.Object
		for _, param := range callee.Summary.MayLeaveNilOnError {
			argument := argumentFor(&call.Call, param)
			for {
				converted, isInterface := argument.(*ssa.MakeInterface)
				if !isInterface {
					break
				}
				argument = converted.X
			}
			if target, isField := argument.(*ssa.FieldAddr);
				isField && target.Field == field {
				onError = true
			}
		}
	}
	if guard := finalError(call); guard != nil && !onError {
		if _, failed := current.failed[guard]; failed {
			return Value{State: Unknown}
		}
	}
	return Value{State: MayNil}.withOrigin(origin)
}

// leftNilFieldAt returns the nearest may-leave-nil call that takes the
// address of field of base and dominates at, when nothing between the
// call and at may write that field.
func (f *flow) leftNilFieldAt(base ssa.Value, field int, at ssa.Instruction) (*ssa.Call, bool) {
	structPointer := base.Type()
	for index := len(f.leftNilFieldCalls) - 1; index >= 0; index-- {
		call := f.leftNilFieldCalls[index]
		if !f.dominates(call.Block(), at.Block()) ||
			call.Block() == at.Block() &&
				instructionIndex(call) > instructionIndex(at) ||
			!slices.ContainsFunc(
				f.leftNilFields(call),
				func(target *ssa.FieldAddr) bool {
					return target.Field == field &&
						types.Identical(target.X.Type(), structPointer) &&
						f.canonical(target.X) == base
				},
			) {
			continue
		}
		writes := func(instruction ssa.Instruction) bool {
			return mayWriteField(
				instruction,
				field,
				structPointer,
				base,
				f.canonical,
				f.returnEscapes,
			)
		}
		return call, !f.writesBetweenBy(call, at, writes)
	}
	return nil, false
}

// valuePathValue returns the state of the field at path from a struct
// value, which nothing can change once it exists: a zero value's nil
// field, what the object a load copied it from held there, or what a
// callee's shape of its struct result gives. Anything else is Unknown.
func (f *flow) valuePathValue(
	base ssa.Value,
	path FieldPath,
	at ssa.Instruction,
	current *facts,
) Value {
	switch value := base.(type) {
	case *ssa.Const:
		if path.Len > 1 {
			// The field is nil, which the shorter path reports.
			return Value{State: Unknown}
		}
		return Value{State: MayNil}.withOrigin(Origin{Kind: Field, Pos: at.Pos()})
	case *ssa.UnOp:
		if value.Op == token.MUL {
			return f.snapshotPathValue(value.X, path, value, at, current)
		}
	}
	if call, index, isCall := callRoot(base); isCall {
		return current.applyGuards(f.resultPathState(call, index, base, path, at, current))
	}
	return Value{State: Unknown}
}

// snapshotPathValue returns the state of the field at path from base, as
// it was at snapshot, where a struct value was taken from base, read at
// instruction at: the value keeps the first step's field as it was, but
// the objects deeper steps go through may change between.
func (f *flow) snapshotPathValue(
	base ssa.Value,
	path FieldPath,
	snapshot ssa.Instruction,
	at ssa.Instruction,
	current *facts,
) Value {
	if path.Len > 1 && snapshot != at {
		var taken ssa.Value
		switch snapshot := snapshot.(type) {
		case *ssa.Store:
			taken = snapshot.Val
		case ssa.Value:
			taken = snapshot
		}
		// pathWrites leaves out the first step of a struct value.
		if f.writesBetweenBy(snapshot, at, f.pathWrites(taken, path)) {
			return Value{State: Unknown}
		}
	}
	return f.pathValue(base, path, snapshot, current)
}

// copiedValue returns the struct value a local copy holds at instruction
// at, and the store that put it there: the local's one whole store, which
// runs before at, when its address is otherwise only loaded or used to
// load its fields, as the copy of a value receiver or of a struct result
// is.
func (f *flow) copiedValue(local *ssa.Alloc, at ssa.Instruction) (ssa.Value, *ssa.Store, bool) {
	copied, known := f.copies[local]
	if !known {
		copied = copyStore(local)
		if f.copies == nil {
			f.copies = make(map[*ssa.Alloc]*ssa.Store)
		}
		f.copies[local] = copied
	}
	if copied == nil || !f.dominatesInstruction(copied, at) {
		return nil, nil, false
	}
	return f.canonical(copied.Val), copied, true
}

// copyStore returns the one whole store of a struct local whose address
// is otherwise only loaded or used to load its fields, or nil.
func copyStore(local *ssa.Alloc) *ssa.Store {
	if _, isStruct := valueStruct(derefType(local.Type()));
		!isStruct || local.Referrers() == nil {
		return nil
	}
	var copied *ssa.Store
	for _, user := range *local.Referrers() {
		switch user := user.(type) {
		case *ssa.Store:
			if user.Addr != local || copied != nil {
				return nil
			}
			copied = user
		case *ssa.FieldAddr:
			if !onlyLoaded(user) {
				return nil
			}
		case *ssa.UnOp:
			if user.Op != token.MUL {
				return nil
			}
		case *ssa.DebugRef:
		default:
			return nil
		}
	}
	return copied
}

// onlyLoaded reports whether a field address is only loaded through.
func onlyLoaded(address *ssa.FieldAddr) bool {
	if address.Referrers() == nil {
		return false
	}
	for _, user := range *address.Referrers() {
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
	return true
}

// fieldAt finds what field of base holds just before at: the value the
// nearest dominating store to it put there, or the source of the nearest
// dominating load of it, when nothing that could change it runs between,
// or its zero value when base is an allocation nothing set it on since.
//
// It reports, last, whether an access to the field decided it, even when
// a write after that access leaves it unknown.
func (f *flow) fieldAt(
	base ssa.Value,
	field int,
	at ssa.Instruction,
) (ssa.Value, bool, bool, bool) {
	structPointer := base.Type()
	for index := len(f.fieldAccesses) - 1; index >= 0; index-- {
		earlier := f.fieldAccesses[index]
		address := fieldAddress(earlier)
		if address.Field != field ||
			!types.Identical(address.X.Type(), structPointer) ||
			f.canonical(address.X) != base ||
			!f.dominates(earlier.Block(), at.Block()) ||
			earlier.Block() == at.Block() &&
				instructionIndex(earlier) > instructionIndex(at) {
			continue
		}
		writes := func(instruction ssa.Instruction) bool {
			return mayWriteField(
				instruction,
				field,
				structPointer,
				base,
				f.canonical,
				f.returnEscapes,
			)
		}
		if f.writesBetweenBy(earlier, at, writes) {
			return nil, false, false, true
		}
		if store, isStore := earlier.(*ssa.Store); isStore {
			return store.Val, false, true, true
		}
		return f.canonical(earlier.(*ssa.UnOp)), false, true, true
	}
	allocation, isAlloc := base.(*ssa.Alloc)
	if isAlloc {
		zero := f.zeroAt(allocation, field, structPointer, at, f.canonical, f.returnEscapes)
		return nil, zero, zero, true
	}
	return nil, false, false, false
}

// fieldChain returns the path of field loads that value ends and the value
// at its root, as `r.next.inner` gives [next, inner] and r; a value that is
// not a field load is its own root with an empty path. A field of a struct
// value, or a field load from a local copy of one, ends the chain at that
// struct value, as a value receiver's `c.aptr` gives [aptr] and c.
func (f *flow) fieldChain(value ssa.Value) (FieldPath, ssa.Value, bool) {
	var path FieldPath
	base := f.canonical(value)
	for path.Len < maxFieldDepth {
		if field, isField := base.(*ssa.Field); isField {
			return path.prepend(field.Field), f.canonical(field.X), true
		}
		load, isLoad := base.(*ssa.UnOp)
		if !isLoad || load.Op != token.MUL {
			return path, base, true
		}
		address, isField := load.X.(*ssa.FieldAddr)
		if !isField {
			return path, base, true
		}
		path = path.prepend(address.Field)
		base = f.canonical(address.X)
		if local, isAlloc := base.(*ssa.Alloc); isAlloc {
			if source, _, isCopy := f.copiedValue(local, load); isCopy {
				return path, source, true
			}
		}
	}
	return path, base, false
}

// callRoot returns the call and result index a value is a result of.
func callRoot(value ssa.Value) (*ssa.Call, int, bool) {
	switch value := value.(type) {
	case *ssa.Call:
		return value, 0, true
	case *ssa.Extract:
		if call, isCall := value.Tuple.(*ssa.Call); isCall {
			return call, value.Index, true
		}
	}
	return nil, 0, false
}

// resultFieldState returns the state a load of a field reads when the
// chain of field loads it ends leads back to a call's result, from the
// callee's shape of that result, as in `r := f(); r.next.f`.
func (f *flow) resultFieldState(load *ssa.UnOp, current *facts) (Value, bool) {
	address, isField := load.X.(*ssa.FieldAddr)
	if !isField || load.Op != token.MUL {
		return Value{}, false
	}
	prefix, base, chained := f.fieldChain(address.X)
	if !chained || prefix.Len == maxFieldDepth {
		return Value{}, false
	}
	call, index, isCall := callRoot(base)
	if !isCall {
		return Value{}, false
	}
	path := prefix.with(address.Field)
	if state, aliased := f.aliasPathState(call, index, base, path, load, current); aliased {
		return state, true
	}
	return f.resultPathState(call, index, base, path, load, current), true
}

// valueFieldState returns the state a field read decided by the struct
// value its chain of field reads starts from, as `r := f(); r.p` of a
// struct result or `v := w{p: x}; v.p` of a local composite reads.
func (f *flow) valueFieldState(value ssa.Value, at ssa.Instruction, current *facts) (Value, bool) {
	if !nilCapable(value.Type()) {
		return Value{}, false
	}
	path, root, chained := f.fieldChain(value)
	if !chained || path.Len == 0 {
		return Value{}, false
	}
	if _, isValue := valueStruct(root.Type()); !isValue {
		return Value{}, false
	}
	state := f.valuePathValue(root, path, at, current)
	return state, state.State != Unknown
}

// shapeGuard returns the guards of a field load that a callee's shape
// entry makes NilWithError, as a call result's are.
func (f *flow) shapeGuard(load *ssa.UnOp) guardSet {
	address, isField := load.X.(*ssa.FieldAddr)
	if !isField || load.Op != token.MUL {
		return nil
	}
	prefix, base, chained := f.fieldChain(address.X)
	if !chained || prefix.Len == maxFieldDepth {
		return nil
	}
	call, index, isCall := callRoot(base)
	if !isCall {
		return nil
	}
	callee, known := f.resolver.Resolve(&call.Call)
	if !known || index >= len(callee.Summary.Shapes) {
		return nil
	}
	entry, found := callee.Summary.Shapes[index].entry(prefix.with(address.Field))
	if !found || entry.State != ResultNilWithError {
		return nil
	}
	guards, kept := resultGuards(call, entry)
	if !kept {
		return nil
	}
	return guards
}

// resultPathState instantiates the callee's shape entry for path of result
// index at a call, read at instruction at, unless something between them
// may change a field on the path.
func (f *flow) resultPathState(
	call *ssa.Call,
	index int,
	root ssa.Value,
	path FieldPath,
	at ssa.Instruction,
	current *facts,
) Value {
	callee, known := f.resolver.Resolve(&call.Call)
	if !known || index >= len(callee.Summary.Shapes) {
		return Value{State: Unknown}
	}
	entry, found := callee.Summary.Shapes[index].entry(path)
	if !found {
		return Value{State: Unknown}
	}
	if f.resultPathWritten(call, root, path, at) {
		return Value{State: Unknown}
	}
	origin := Origin{
		Kind: ResultField,
		Callee: callee.Object,
		Index: index,
		Reason: entry.Reason,
		Pos: call.Pos(),
	}
	return f.instantiate(call, entry, origin, current)
}

// resultPathWritten reports whether something between a call and at may
// change a field on path from root, the call's result.
func (f *flow) resultPathWritten(
	call *ssa.Call,
	root ssa.Value,
	path FieldPath,
	at ssa.Instruction,
) bool {
	types_ := make([]types.Type, path.Len)
	structPointer := root.Type()
	// Nothing can change a field of a struct value itself.
	_, valueRoot := valueStruct(structPointer)
	for step := range path.Len {
		if _, isStruct := pointedStruct(structPointer);
			!isStruct && !(step == 0 && valueRoot) {
			return true
		}
		types_[step] = structPointer
		structPointer = fieldType(structPointer, int(path.Fields[step]))
	}
	writes := func(instruction ssa.Instruction) bool {
		for step := range path.Len {
			if step == 0 && valueRoot {
				continue
			}
			// Only the first step's base is known; deeper objects may be
			// anything a store reaches.
			var base ssa.Value
			if step == 0 {
				base = root
			}
			if mayWriteField(
				instruction,
				int(path.Fields[step]),
				types_[step],
				base,
				f.canonical,
				f.returnEscapes,
			) {
				return true
			}
		}
		return false
	}
	return f.writesBetweenBy(call, at, writes)
}

// resultElementState instantiates the callee's shape entry for the
// elements of result index at a call.
func (f *flow) resultElementState(call *ssa.Call, index int, current *facts) Value {
	callee, known := f.resolver.Resolve(&call.Call)
	if !known || index >= len(callee.Summary.Shapes) {
		return Value{State: Unknown}
	}
	entry, found := callee.Summary.Shapes[index].entry(elementPath)
	if !found {
		return Value{State: Unknown}
	}
	origin := Origin{
		Kind: ResultElement,
		Callee: callee.Object,
		Index: index,
		Reason: entry.Reason,
		Pos: call.Pos(),
	}
	return f.instantiate(call, entry, origin, current)
}

// otherReturnSets reports whether a return other than ret gives result
// index a struct whose field at path is set: stored by this function, or
// built by a callee whose result is never nil and whose shape leaves the
// path out.
func (f *flow) otherReturnSets(ret *ssa.Return, index int, path FieldPath) bool {
	for _, block := range f.order {
		instructions := f.instructions(block)
		if len(instructions) == 0 {
			continue
		}
		other, isReturn := instructions[len(instructions) - 1].(*ssa.Return)
		if isReturn && other != ret && f.pathStored(other.Results[index], path, other) {
			return true
		}
	}
	return false
}

// pathStored reports whether the field at path from base was set before
// at, by this function's stores or by a never-nil callee result whose
// shape leaves the path out.
func (f *flow) pathStored(base ssa.Value, path FieldPath, at ssa.Instruction) bool {
	base = f.canonical(base)
	if call, index, isCall := callRoot(base); isCall {
		callee, known := f.resolver.Resolve(&call.Call)
		if !known ||
			index >= len(callee.Summary.Results) ||
			callee.Summary.Results[index].State != ResultNonNil {
			return false
		}
		if index < len(callee.Summary.Shapes) {
			if _, nilable := callee.Summary.Shapes[index].entry(path); nilable {
				return false
			}
		}
		return true
	}
	// A struct value holds what the object it was loaded from held then.
	if _, isValue := valueStruct(base.Type()); isValue {
		load, isLoad := base.(*ssa.UnOp)
		return isLoad && load.Op == token.MUL && f.pathStored(load.X, path, load)
	}
	if _, isStruct := pointedStruct(base.Type()); !isStruct {
		return false
	}
	value, zero, found, _ := f.fieldAt(base, int(path.Fields[0]), at)
	if local, isAlloc := base.(*ssa.Alloc); isAlloc && !found {
		if source, copied, isCopy := f.copiedValue(local, at); isCopy {
			return f.pathStored(source, path, copied)
		}
	}
	if !found || zero {
		return false
	}
	if path.Len == 1 {
		return true
	}
	return f.pathStored(value, path.rest(), at)
}

// branchesOnParameter reports whether a return runs only on one side of a
// branch whose condition depends on a parameter of the function.
func (f *flow) branchesOnParameter(ret *ssa.Return) bool {
	block := ret.Block()
	for block.Index != 0 {
		dominator := f.function.Blocks[f.idom[block.Index]]
		if branch, isIf := dominator.Instrs[len(dominator.Instrs) - 1].(*ssa.If);
			isIf &&
				f.edgeDominates(dominator, block) &&
				f.dependsOnParameter(branch.Cond, 0) {
			return true
		}
		block = dominator
	}
	return false
}

// maxParameterDepth bounds how far dependsOnParameter follows operands.
const maxParameterDepth = 4

// dependsOnParameter reports whether a value is computed from one of the
// function's parameters, through operators, conversions, field and
// element reads, and calls' arguments.
func (f *flow) dependsOnParameter(value ssa.Value, depth int) bool {
	if depth > maxParameterDepth {
		return false
	}
	if parameter, isParameter := value.(*ssa.Parameter); isParameter {
		_, own := f.params[parameter]
		return own
	}
	// A parameter a closure captures lives in a local the function stores
	// it into.
	if local, isAlloc := value.(*ssa.Alloc); isAlloc && local.Referrers() != nil {
		for _, user := range *local.Referrers() {
			if store, isStore := user.(*ssa.Store);
				isStore &&
					store.Addr == local &&
					f.dependsOnParameter(store.Val, depth + 1) {
				return true
			}
		}
		return false
	}
	instruction, isInstruction := value.(ssa.Instruction)
	if !isInstruction {
		return false
	}
	switch instruction.(type) {
	case *ssa.BinOp,
		*ssa.UnOp,
		*ssa.Call,
		*ssa.Extract,
		*ssa.ChangeType,
		*ssa.ChangeInterface,
		*ssa.Convert,
		*ssa.MakeInterface,
		*ssa.Field,
		*ssa.FieldAddr,
		*ssa.Index,
		*ssa.IndexAddr,
		*ssa.TypeAssert,
		*ssa.Lookup:
	default:
		return false
	}
	var operands [8]*ssa.Value
	for _, operand := range instruction.Operands(operands[:0]) {
		if operand != nil && *operand != nil && f.dependsOnParameter(*operand, depth + 1) {
			return true
		}
	}
	return false
}
