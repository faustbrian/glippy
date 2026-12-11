package nilability

import (
	"go/constant"
	"go/token"
	"go/types"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/tools/go/ssa"
)

// deepWrite is a value stored into an element of a collection: a slice,
// array, map or channel.
type deepWrite struct {
	value ssa.Value
	at ssa.Instruction
	// copied, when set, names the array whose elements a whole-array
	// store copies in, as `b = a` does; value is then nil, so every
	// reader of writes must handle it.
	copied *deepKey
}

// deepKey names a collection within a function: the value its forwarded
// loads, conversions and reslices go back to, and the field path from it
// when the collection is a field. Writes into and reads from the same key
// share one deep state.
type deepKey struct {
	root ssa.Value
	fields string
}

// deepRoot returns the key of the collection a slice, array, map or
// channel value stands for.
func (f *flow) deepRoot(value ssa.Value) deepKey {
	key := f.deepRootOf(value, false)
	for range maxForwarding {
		alias, aliased := f.appended[key]
		if !aliased {
			return key
		}
		key = alias
	}
	return key
}

// deepRootOf resolves a collection value's key, without the keys of
// argument arrays an append copied into another collection. An exact key,
// which element forwarding compares indexes under, stops at a reslice
// with a lower bound, whose indexes are offset from its collection's.
func (f *flow) deepRootOf(value ssa.Value, exact bool) deepKey {
	var fields string
	for range maxForwarding {
		value = f.canonical(value)
		switch converted := value.(type) {
		case *ssa.ChangeType:
			value = converted.X
		case *ssa.Slice:
			if exact && !zeroBound(converted.Low) {
				return deepKey{root: value, fields: fields}
			}
			value = converted.X
		case *ssa.Call:
			// append returns its first argument's collection, grown.
			if !isAppend(converted) {
				return deepKey{root: value, fields: fields}
			}
			value = converted.Call.Args[0]
		case *ssa.Field:
			fields = "." + strconv.Itoa(converted.Field) + fields
			value = converted.X
		case *ssa.FieldAddr:
			// An array field indexed through its address, as `p.i[0]`
			// does, is the field of the object p points to.
			if _, isArray := derefType(converted.Type()).Underlying().(*types.Array);
				!isArray {
				return deepKey{root: value, fields: fields}
			}
			fields = "." + strconv.Itoa(converted.Field) + fields
			value = converted.X
		case *ssa.IndexAddr:
			// An array nested in another, as a[i] of a [5][5]*int, is
			// part of the outer collection, whatever the index.
			if _, isArray := derefType(converted.Type()).Underlying().(*types.Array);
				!isArray {
				return deepKey{root: value, fields: fields}
			}
			fields = nestedArrayElements + fields
			value = converted.X
		case *ssa.UnOp:
			// A load of an address-taken local, a field or a pointer to an
			// array reads the collection the address holds.
			if converted.Op != token.MUL {
				return deepKey{root: value, fields: fields}
			}
			switch address := converted.X.(type) {
			case *ssa.Alloc:
				value = address
			case *ssa.FieldAddr:
				fields = "." + strconv.Itoa(address.Field) + fields
				value = address.X
			case *ssa.IndexAddr:
				// A pointer read from a slot its one store set, as a[0]
				// in `a[0] = &t{}; a[0].i[0]`, is what that store put
				// there.
				source, single := f.slotSources[converted]
				if !single {
					return deepKey{root: value, fields: fields}
				}
				value = source
			default:
				return deepKey{root: value, fields: fields}
			}
		default:
			return deepKey{root: value, fields: fields}
		}
	}
	return deepKey{root: value, fields: fields}
}

// localSlotSources maps a load from a constant index of a local array
// to the value the one store into that slot put there: the only store
// into the array at that index, at no non-constant index, dominating the
// load, with the array's address kept in this function.
func (f *flow) localSlotSources() map[*ssa.UnOp]ssa.Value {
	type slot struct {
		array ssa.Value
		index int64
	}
	stores := map[slot][]*ssa.Store{}
	unknown := map[ssa.Value]bool{}
	var loads []*ssa.UnOp
	for _, block := range f.order {
		for _, instruction := range f.instructions(block) {
			switch access := instruction.(type) {
			case *ssa.Store:
				address, isIndex := access.Addr.(*ssa.IndexAddr)
				if !isIndex {
					continue
				}
				index, isConst := intConst(address.Index)
				if !isConst {
					unknown[address.X] = true
					continue
				}
				key := slot{address.X, index}
				stores[key] = append(stores[key], access)
			case *ssa.UnOp:
				if _, isIndex := access.X.(*ssa.IndexAddr);
					isIndex && access.Op == token.MUL {
					loads = append(loads, access)
				}
			}
		}
	}
	sources := map[*ssa.UnOp]ssa.Value{}
	for _, load := range loads {
		address := load.X.(*ssa.IndexAddr)
		allocation, isAlloc := address.X.(*ssa.Alloc)
		index, isConst := intConst(address.Index)
		if !isAlloc || !isConst || unknown[address.X] || !arrayKeptLocal(allocation) {
			continue
		}
		found := stores[slot{address.X, index}]
		if len(found) != 1 || !f.precedes(found[0], load) {
			continue
		}
		// A whole array stored over the slot's, as `a = b` or
		// `a = [2]*T{}`, replaces it; one before the slot store, such as
		// a parameter's spill, does not.
		if f.writesBetweenBy(
			found[0],
			load,
			func(instruction ssa.Instruction) bool {
				store, isStore := instruction.(*ssa.Store)
				return isStore && store.Addr == allocation
			},
		) {
			continue
		}
		sources[load] = found[0].Val
	}
	return sources
}

// arrayKeptLocal reports whether a local array's address stays in this
// function: it is only stored to, loaded and indexed, and each element
// address is only stored to and loaded.
func arrayKeptLocal(allocation *ssa.Alloc) bool {
	only := func(value ssa.Value, address func(ssa.Instruction) bool) bool {
		if value.Referrers() == nil {
			return false
		}
		for _, user := range *value.Referrers() {
			switch user := user.(type) {
			case *ssa.Store:
				if user.Addr != value {
					return false
				}
			case *ssa.UnOp:
				if user.Op != token.MUL {
					return false
				}
			case *ssa.DebugRef:
			default:
				if !address(user) {
					return false
				}
			}
		}
		return true
	}
	return only(
		allocation,
		func(user ssa.Instruction) bool {
			element, isIndex := user.(*ssa.IndexAddr)
			return isIndex &&
				only(
					element,
					func(ssa.Instruction) bool {
						return false
					},
				)
		},
	)
}

// zeroBound reports whether a reslice's lower bound is absent or zero.
func zeroBound(low ssa.Value) bool {
	if low == nil {
		return true
	}
	bound, isConst := low.(*ssa.Const)
	return isConst && bound.Value != nil && constant.Sign(bound.Value) == 0
}

// isAppend reports whether a call is of the append builtin.
func isAppend(call *ssa.Call) bool {
	builtin, isBuiltin := call.Call.Value.(*ssa.Builtin)
	return isBuiltin && builtin.Name() == "append" && len(call.Call.Args) == 2
}

// appendedArrays maps the key of the array an append's listed arguments
// are put in to the key of the collection it appends them to, so the
// element stores that fill the array write into that collection. A
// spread of another slice is not followed.
func (f *flow) appendedArrays() map[deepKey]deepKey {
	appended := make(map[deepKey]deepKey)
	for _, block := range f.order {
		for _, instruction := range f.instructions(block) {
			call, isCall := instruction.(*ssa.Call)
			if !isCall || !isAppend(call) {
				continue
			}
			arguments, isSlice := call.Call.Args[1].(*ssa.Slice)
			if !isSlice {
				continue
			}
			if _, isAlloc := arguments.X.(*ssa.Alloc); !isAlloc {
				continue
			}
			from := f.deepRootOf(arguments.X, false)
			if to := f.deepRootOf(call.Call.Args[0], false); to != from {
				appended[from] = to
			}
		}
	}
	return appended
}

// deepWrites collects every element store of the function by root, leaving
// out clearing stores: a nil stored into an element the function read
// before at the same index, as a removal that frees the element for the
// garbage collector does, which says nothing about what later reads see.
func (f *flow) deepWrites() map[deepKey][]deepWrite {
	writes := make(map[deepKey][]deepWrite)
	var reads []*ssa.IndexAddr
	for _, block := range f.order {
		for _, instruction := range f.instructions(block) {
			switch access := instruction.(type) {
			case *ssa.UnOp:
				address, isIndex := access.X.(*ssa.IndexAddr)
				if isIndex && access.Op == token.MUL && nilCapable(access.Type()) {
					reads = append(reads, address)
				}
			case *ssa.Store:
				// A whole array copied in, as `b = a` stores the load of a,
				// brings a's elements along.
				if source, copies := arrayCopySource(access); copies {
					root := f.deepRoot(access.Addr)
					copied := f.deepRoot(source)
					if copied != root {
						writes[root] = append(
							writes[root],
							deepWrite{at: access, copied: &copied},
						)
					}
					continue
				}
				address, isIndex := access.Addr.(*ssa.IndexAddr)
				if !isIndex ||
					!nilCapable(access.Val.Type()) ||
					literalElement(address) {
					continue
				}
				if f.clearing(access, address, reads) {
					continue
				}
				root := f.deepRoot(address.X)
				writes[root] = append(
					writes[root],
					deepWrite{value: access.Val, at: access},
				)
			case *ssa.MapUpdate:
				if nilCapable(access.Value.Type()) && !literalEntry(access) {
					root := f.deepRoot(access.Map)
					writes[root] = append(
						writes[root],
						deepWrite{value: access.Value, at: access},
					)
				}
			case *ssa.Send:
				if nilCapable(access.X.Type()) {
					root := f.deepRoot(access.Chan)
					writes[root] = append(
						writes[root],
						deepWrite{value: access.X, at: access},
					)
				}
			}
		}
	}
	return writes
}

// arrayCopySource returns the array whose loaded value a store writes
// whole, as `b = a` for arrays of nil-capable elements, or of arrays of
// them, stores `*a`.
func arrayCopySource(store *ssa.Store) (ssa.Value, bool) {
	if !nilCapableArray(store.Val.Type()) {
		return nil, false
	}
	load, isLoad := store.Val.(*ssa.UnOp)
	if !isLoad || load.Op != token.MUL {
		return nil, false
	}
	return load.X, true
}

// nilCapableArray reports whether a type is an array whose elements, or
// its nested arrays' elements, can be nil.
func nilCapableArray(typ types.Type) bool {
	array, isArray := typ.Underlying().(*types.Array)
	if !isArray {
		return false
	}
	return nilCapable(array.Elem()) || nilCapableArray(array.Elem())
}

// nestedArrayElements is the key segment for the elements of an array
// nested in another, whatever the outer index.
const nestedArrayElements = "[]"

// copiedElements returns what an array copied in at a store holds there.
// A cycle of copies, as a loop swapping two arrays makes, reads nothing
// more around it.
func (f *flow) copiedElements(
	source deepKey,
	at ssa.Instruction,
	current *facts,
	params bool,
) Value {
	if f.copying[source] {
		return Value{State: Unknown}
	}
	if f.copying == nil {
		f.copying = make(map[deepKey]bool)
	}
	f.copying[source] = true
	defer delete(f.copying, source)
	return f.deepStateOf(source, at, current, params)
}

// clearing reports whether a store of the nil constant clears an element:
// one an earlier read of the same root and index dominates, or one at an
// index a loop bounds by the collection's length, as a loop that clears a
// buffer or the tail left after compacting it does.
func (f *flow) clearing(store *ssa.Store, address *ssa.IndexAddr, reads []*ssa.IndexAddr) bool {
	constant_, isConst := store.Val.(*ssa.Const)
	if !isConst || !constant_.IsNil() {
		return false
	}
	root := f.deepRoot(address.X)
	// A reslice cuts off only a store into the collection itself, not an
	// appended value that lands at an index of another array.
	direct := f.deepRootOf(address.X, false) == root
	if f.boundedByLength(address.Index, root) ||
		direct && f.cutOff(store, address.Index, root) {
		return true
	}
	// An appended nil that a copy within the same collection shifts on,
	// as inserting into a slice does (`s = append(s, nil); copy(s[i+1:],
	// s[i:]); s[i] = v`), is overwritten before the collection is used.
	if f.deepRootOf(address.X, false) != root && f.copiesWithin(root) {
		return true
	}
	for _, earlier := range reads {
		if f.sameCollection(f.deepRoot(earlier.X), root) &&
			f.sameIndex(earlier.Index, address.Index) &&
			f.sameOuterIndexes(earlier.X, address.X) &&
			f.dominates(earlier.Block(), store.Block()) {
			return true
		}
	}
	return false
}

// sameCollection reports whether two keys name the same collection: equal
// keys, or loads of the same package variable, which a call between them
// keeps from being one forwarded value.
func (f *flow) sameCollection(left, right deepKey) bool {
	if left == right {
		return true
	}
	global := globalOf(left)
	return global != nil && global == globalOf(right)
}

// globalOf returns the package variable a key loads, or nil.
func globalOf(key deepKey) *ssa.Global {
	load, isLoad := key.root.(*ssa.UnOp)
	if !isLoad || load.Op != token.MUL || key.fields != "" {
		return nil
	}
	global, _ := load.X.(*ssa.Global)
	return global
}

// cutOff reports whether an index is the upper bound of a reslice of the
// collection root that the store can reach, as removing an element clears
// the old last element and then cuts it off (`s[len(s)-1] = nil; s =
// s[:len(s)-1]`).
func (f *flow) cutOff(store *ssa.Store, index ssa.Value, root deepKey) bool {
	for _, block := range f.order {
		for _, instruction := range f.instructions(block) {
			slice, isSlice := instruction.(*ssa.Slice)
			if !isSlice ||
				!f.sameCollection(f.deepRoot(slice.X), root) ||
				!f.reaches(store, slice) {
				continue
			}
			if slice.High != nil && f.sameIndex(slice.High, index) {
				return true
			}
			// Popping the front clears the old first elements and cuts
			// them off (`q[0] = nil; q = q[1:]`).
			if below(index, slice.Low) {
				return true
			}
		}
	}
	return false
}

// below reports whether an index is a constant smaller than a constant
// lower bound.
func below(index, low ssa.Value) bool {
	indexConst, isIndexConst := index.(*ssa.Const)
	lowConst, isLowConst := low.(*ssa.Const)
	return isIndexConst &&
		isLowConst &&
		indexConst.Value != nil &&
		lowConst.Value != nil &&
		constant.Compare(indexConst.Value, token.LSS, lowConst.Value)
}

// copiesWithin reports whether the function copies elements of the
// collection root into itself.
func (f *flow) copiesWithin(root deepKey) bool {
	for _, block := range f.order {
		for _, instruction := range f.instructions(block) {
			call, isCall := instruction.(*ssa.Call)
			if !isCall {
				continue
			}
			builtin, isBuiltin := call.Call.Value.(*ssa.Builtin)
			if isBuiltin &&
				builtin.Name() == "copy" &&
				f.deepRoot(call.Call.Args[0]) == root &&
				f.deepRoot(call.Call.Args[1]) == root {
				return true
			}
		}
	}
	return false
}

// boundedByLength reports whether an index is compared below the length
// of the collection root, as a loop over it compares its counter.
func (f *flow) boundedByLength(index ssa.Value, root deepKey) bool {
	referrers := index.Referrers()
	if referrers == nil {
		return false
	}
	for _, user := range *referrers {
		comparison, isBinOp := user.(*ssa.BinOp)
		if !isBinOp || comparison.Op != token.LSS || comparison.X != index {
			continue
		}
		length, isCall := comparison.Y.(*ssa.Call)
		if isCall && lengthCall(length) && f.deepRoot(length.Call.Args[0]) == root {
			return true
		}
	}
	return false
}

// literalElement reports whether an element store fills a slice or array
// composite literal. As NilAway does, deep nilability does not follow the
// contents of composite literals.
func literalElement(address *ssa.IndexAddr) bool {
	array, isAlloc := address.X.(*ssa.Alloc)
	return isAlloc && (array.Comment == "slicelit" || array.Comment == "complit")
}

// literalEntry reports whether a map write fills a map composite literal:
// one of the writes that directly follow a map made with a constant size
// in its block, as many as the size. A make with a constant size filled
// right after counts too, which can only lose findings.
func literalEntry(update *ssa.MapUpdate) bool {
	made, isMake := update.Map.(*ssa.MakeMap)
	if !isMake || made.Block() != update.Block() {
		return false
	}
	reserve, isConst := made.Reserve.(*ssa.Const)
	if !isConst || reserve.Value == nil {
		return false
	}
	size, exact := constant.Int64Val(reserve.Value)
	if !exact {
		return false
	}
	entries := int64(0)
	for _, instruction := range made.Block().Instrs[instructionIndex(made) + 1:] {
		if instruction == ssa.Instruction(update) {
			return entries < size
		}
		if other, isUpdate := instruction.(*ssa.MapUpdate); isUpdate {
			if other.Map != made {
				return false
			}
			entries++
		}
	}
	return false
}

// sameIndex reports whether two indexes are structurally equal: the same
// value, equal constants, or the same operation on structurally equal
// operands, such as `n-1` computed twice or `len(a)-1` of the same
// collection.
func (f *flow) sameIndex(left, right ssa.Value) bool {
	return f.sameIndexAt(left, right, 0)
}

// maxIndexDepth bounds how deep two index expressions are compared.
const maxIndexDepth = 4

func (f *flow) sameIndexAt(left, right ssa.Value, depth int) bool {
	left, right = f.canonical(left), f.canonical(right)
	if left == right {
		return true
	}
	if depth == maxIndexDepth {
		return false
	}
	switch left := left.(type) {
	case *ssa.Const:
		right, isConst := right.(*ssa.Const)
		return isConst &&
			left.Value != nil &&
			right.Value != nil &&
			constant.Compare(left.Value, token.EQL, right.Value)
	case *ssa.BinOp:
		right, isBinOp := right.(*ssa.BinOp)
		return isBinOp &&
			left.Op == right.Op &&
			f.sameIndexAt(left.X, right.X, depth + 1) &&
			f.sameIndexAt(left.Y, right.Y, depth + 1)
	case *ssa.Convert:
		right, isConvert := right.(*ssa.Convert)
		return isConvert &&
			types.Identical(left.Type(), right.Type()) &&
			f.sameIndexAt(left.X, right.X, depth + 1)
	case *ssa.Call:
		// len and cap of the same collection, with nothing appended to
		// it between, as the two reads share a key.
		right, isCall := right.(*ssa.Call)
		if !isCall || !lengthCall(left) || !lengthCall(right) {
			return false
		}
		return left.Call.Value.(*ssa.Builtin).Name() ==
			right.Call.Value.(*ssa.Builtin).Name() &&
			f.sameIndexAt(left.Call.Args[0], right.Call.Args[0], depth + 1)
	}
	return false
}

// lengthCall reports whether a call is of the len or cap builtin.
func lengthCall(call *ssa.Call) bool {
	builtin, isBuiltin := call.Call.Value.(*ssa.Builtin)
	return isBuiltin && (builtin.Name() == "len" || builtin.Name() == "cap")
}

// deepState returns the deep state a read of an element of root sees: the
// join of the writes into root that can reach the read, each judged where
// it was stored. A guarded value counts as Unknown, since its guard is
// not visible at the read, and a value nil only through the function's
// own parameters does not count. With no such write it is Unknown.
func (f *flow) deepState(root deepKey, read ssa.Instruction, current *facts) Value {
	return f.deepStateOf(root, read, current, false)
}

// deepStateOf is deepState, keeping values nil only through parameters
// when params is set, as a result's element state does: there they make
// the result's elements nil exactly when the caller passes nil.
func (f *flow) deepStateOf(root deepKey, read ssa.Instruction, current *facts, params bool) Value {
	joined := Value{State: Unknown}
	// A collection a call returned holds what its callee's summary says
	// it stored, unless it is only a field of that result.
	if call, index, isCall := callRoot(root.root); isCall && root.fields == "" {
		elements := current.applyGuards(f.resultElementState(call, index, current))
		joined = joinDeep(joined, elements)
		// The caller's own collections the result's elements may be stay
		// demanded, nilable or not, unless the function checks those
		// elements for nil itself.
		if !f.elementsCheckedNil(root) {
			joined.deepParams |= elements.deepParams
		}
	}
	// An outer array copied whole brings its nested arrays along.
	for prefix := root.fields; strings.HasSuffix(prefix, nestedArrayElements); {
		prefix = strings.TrimSuffix(prefix, nestedArrayElements)
		suffix := root.fields[len(prefix):]
		for _, write := range f.writes[deepKey{root: root.root, fields: prefix}] {
			if write.copied == nil || !f.reaches(write.at, read) {
				continue
			}
			source := deepKey{
				root: write.copied.root,
				fields: write.copied.fields + suffix,
			}
			copied := f.copiedElements(source, write.at, current, params)
			joined = joinDeep(joined, copied)
			joined.deepParams |= copied.deepParams
		}
	}
	for _, write := range f.writes[root] {
		if !f.reaches(write.at, read) {
			continue
		}
		if write.copied != nil {
			// Index by index precision is lost: a copy brings every
			// element the source may hold, as reads of it without an
			// element source of their own get.
			copied := f.copiedElements(*write.copied, write.at, current, params)
			joined = joinDeep(joined, copied)
			joined.deepParams |= copied.deepParams
			continue
		}
		state := f.at(write.value, write.at)
		// For a result's elements, a parameter's elements stored here are
		// nil where the caller's are.
		// A destination whose elements the function checks for nil, as a
		// default filled in, does not pass the source's nil on.
		if params && state.State != NonNil && !f.elementsCheckedNil(root) {
			joined.deepParams |= state.deepParams
		}
		if state.State != MayNil {
			continue
		}
		if _, _, only := onlyParameterOrigins(state); only && !params {
			continue
		}
		joined = Join(joined, state)
	}
	// A package variable's elements hold what the package's functions
	// store into them.
	if load, isLoad := root.root.(*ssa.UnOp);
		isLoad && load.Op == token.MUL && root.fields == "" {
		if global, isGlobal := load.X.(*ssa.Global); isGlobal {
			if globals, resolves := f.resolver.(globalElementsResolver); resolves {
				joined = joinDeep(joined, globals.GlobalElements(global))
			}
		}
	}
	// A parameter's elements are whatever the caller put there, unless
	// the function wrote into it on the way: the read carries the
	// parameter's bit for a sink to turn into an element demand.
	if parameter, isParameter := root.root.(*ssa.Parameter);
		isParameter &&
			root.fields == "" &&
			!f.writtenBefore(root, read) &&
			!f.elementsCheckedNil(root) {
		if index, own := f.params[parameter]; own {
			if bit, fits := paramBit(index); fits {
				joined.deepParams |= bit
			}
		}
	}
	return joined
}

// elementsCheckedNil reports whether the function compares an element of
// the collection root with nil anywhere, as a function that validates its
// arguments before using them does (`for _, h := range hs { if h == nil {
// return err } }`): it then handles nil elements itself.
func (f *flow) elementsCheckedNil(root deepKey) bool {
	if checked, known := f.nilChecked[root]; known {
		return checked
	}
	checked := false
	for _, block := range f.order {
		for _, instruction := range f.instructions(block) {
			comparison, isBinOp := instruction.(*ssa.BinOp)
			if !isBinOp || comparison.Op != token.EQL && comparison.Op != token.NEQ {
				continue
			}
			for _, operands := range
				[][2]ssa.Value{
					{comparison.X, comparison.Y},
					{comparison.Y, comparison.X},
				} {
				constant_, isConst := operands[1].(*ssa.Const)
				if !isConst || !constant_.IsNil() {
					continue
				}
				compared := f.canonical(operands[0])
				if read, isRead := f.deepRead(compared); isRead && read == root {
					checked = true
				}
				// A map read compared with nil checks an element too.
				if lookup := mapLookupOf(compared);
					lookup != nil && f.deepRoot(lookup.X) == root {
					checked = true
				}
			}
		}
	}
	if f.nilChecked == nil {
		f.nilChecked = make(map[deepKey]bool)
	}
	f.nilChecked[root] = checked
	return checked
}

// mapLookupOf returns the map read value is: a plain read, or the value
// of a comma-ok read, or nil.
func mapLookupOf(value ssa.Value) *ssa.Lookup {
	switch value := value.(type) {
	case *ssa.Lookup:
		if !value.CommaOk {
			return value
		}
	case *ssa.Extract:
		if lookup, isLookup := value.Tuple.(*ssa.Lookup); isLookup && value.Index == 0 {
			return lookup
		}
	}
	return nil
}

// writtenBefore reports whether a write into the collection root can
// reach the read, after which its elements are partly the function's own.
func (f *flow) writtenBefore(root deepKey, read ssa.Instruction) bool {
	for _, write := range f.writes[root] {
		if f.reaches(write.at, read) {
			return true
		}
	}
	return false
}

// reaches reports whether instruction from can run before to: earlier in
// the same block, or in a block from which to's block can be reached,
// around a loop too.
func (f *flow) reaches(from, to ssa.Instruction) bool {
	if from.Block() == to.Block() && instructionIndex(from) < instructionIndex(to) {
		return true
	}
	seen := map[int]bool{}
	pending := f.liveSuccessors(from.Block(), nil)
	for len(pending) > 0 {
		block := pending[len(pending) - 1]
		pending = pending[:len(pending) - 1]
		if seen[block.Index] || f.rpo[block.Index] < 0 {
			continue
		}
		if block == to.Block() {
			return true
		}
		seen[block.Index] = true
		pending = f.liveSuccessors(block, pending)
	}
	return false
}

// liveSuccessors appends the successors a block's live edges lead to.
func (f *flow) liveSuccessors(
	block *ssa.BasicBlock,
	successors []*ssa.BasicBlock,
) []*ssa.BasicBlock {
	for index, successor := range block.Succs {
		if f.live(block, index) {
			successors = append(successors, successor)
		}
	}
	return successors
}

// elementSource is what an element load reads: the value an earlier store
// put there or an earlier load read, and whether a call or other write
// that does not store to the element ran between, after which only a
// non-nil state of that value is taken.
type elementSource struct {
	value ssa.Value
	called bool
}

// elementSources finds, for each load of an element at an index, what it
// reads within this function: the value the nearest dominating store to
// the same exact key and index put there, or the nearest dominating
// load's, when nothing that may write that element runs between.
func (f *flow) elementSources() map[*ssa.UnOp]elementSource {
	sources := make(map[*ssa.UnOp]elementSource)
	var accesses []ssa.Instruction
	for _, block := range f.order {
		for _, instruction := range f.instructions(block) {
			switch access := instruction.(type) {
			case *ssa.Store:
				_, isIndex := access.Addr.(*ssa.IndexAddr)
				if isIndex && nilCapable(access.Val.Type()) {
					accesses = append(accesses, access)
				}
			case *ssa.UnOp:
				address, isIndex := access.X.(*ssa.IndexAddr)
				if !isIndex ||
					access.Op != token.MUL ||
					!nilCapable(access.Type()) {
					continue
				}
				if source, found := f.elementSource(access, address, accesses);
					found {
					sources[access] = source
				}
				accesses = append(accesses, access)
			}
		}
	}
	return sources
}

// elementSource finds what one element load reads from the nearest
// dominating access to the same exact key and index.
func (f *flow) elementSource(
	load *ssa.UnOp,
	address *ssa.IndexAddr,
	accesses []ssa.Instruction,
) (elementSource, bool) {
	key, root := f.deepRootOf(address.X, true), f.deepRoot(address.X)
	for index := len(accesses) - 1; index >= 0; index-- {
		earlier := accesses[index]
		earlierAddress := elementAddress(earlier)
		if f.deepRootOf(earlierAddress.X, true) != key ||
			!f.sameIndex(earlierAddress.Index, address.Index) ||
			!f.sameOuterIndexes(earlierAddress.X, address.X) ||
			!f.dominates(earlier.Block(), load.Block()) {
			continue
		}
		if f.writesBetweenBy(
			earlier,
			load,
			func(instruction ssa.Instruction) bool {
				return f.writesElement(instruction, key, root, address)
			},
		) {
			return elementSource{}, false
		}
		source := elementSource{
			called: f.writesBetweenBy(
				earlier,
				load,
				func(instruction ssa.Instruction) bool {
					_, isStore := instruction.(*ssa.Store)
					_, isMapUpdate := instruction.(*ssa.MapUpdate)
					return !isStore && !isMapUpdate && mayWrite(instruction)
				},
			),
		}
		if store, isStore := earlier.(*ssa.Store); isStore {
			source.value = store.Val
		} else {
			source.value = earlier.(*ssa.UnOp)
		}
		return source, true
	}
	return elementSource{}, false
}

// writesElement reports whether an instruction may write the element at
// index of the collection with exact key and root: a store to an element
// of the root at an index that may be the same, or one through another
// key of the root, such as an append's argument array or an offset
// reslice, a store of a whole array or struct, or a map write. A call,
// copy included, only limits what is taken (elementSource.called).
func (f *flow) writesElement(
	instruction ssa.Instruction,
	key, root deepKey,
	address *ssa.IndexAddr,
) bool {
	switch write := instruction.(type) {
	case *ssa.MapUpdate:
		return true
	case *ssa.Store:
		target, isIndex := write.Addr.(*ssa.IndexAddr)
		if !isIndex {
			switch write.Val.Type().Underlying().(type) {
			case *types.Array, *types.Struct:
				return true
			}
			// Other field and local stores cannot reach an element.
			switch write.Addr.(type) {
			case *ssa.FieldAddr, *ssa.Alloc:
				return false
			}
			return true
		}
		// A whole row stored, as `a[0] = row`, replaces the elements of
		// that nested array.
		if _, isArray := write.Val.Type().Underlying().(*types.Array); isArray {
			return true
		}
		if f.deepRoot(target.X) != root {
			return false
		}
		return f.deepRootOf(target.X, true) != key ||
			!differentIndex(target.Index, address.Index) &&
				!differentOuterIndex(f, target.X, address.X)
	}
	return false
}

// outerIndexes lists the indexes of the arrays an element's array is
// nested in, innermost first, as [i] of a[i][j].
func (f *flow) outerIndexes(array ssa.Value) []ssa.Value {
	var indexes []ssa.Value
	for range maxForwarding {
		address, isIndex := f.canonical(array).(*ssa.IndexAddr)
		if !isIndex {
			break
		}
		if _, isArray := derefType(address.Type()).Underlying().(*types.Array); !isArray {
			break
		}
		indexes = append(indexes, address.Index)
		array = address.X
	}
	return indexes
}

// sameOuterIndexes reports whether two element addresses lie in nested
// arrays at the same outer indexes.
func (f *flow) sameOuterIndexes(left, right ssa.Value) bool {
	return slices.EqualFunc(f.outerIndexes(left), f.outerIndexes(right), f.sameIndex)
}

// differentOuterIndex reports whether two element addresses lie in nested
// arrays at an outer index that differs as constants.
func differentOuterIndex(f *flow, left, right ssa.Value) bool {
	leftIndexes, rightIndexes := f.outerIndexes(left), f.outerIndexes(right)
	for level := range min(len(leftIndexes), len(rightIndexes)) {
		if differentIndex(leftIndexes[level], rightIndexes[level]) {
			return true
		}
	}
	return false
}

// differentIndex reports whether two indexes are distinct constants.
func differentIndex(left, right ssa.Value) bool {
	leftConst, leftIsConst := left.(*ssa.Const)
	rightConst, rightIsConst := right.(*ssa.Const)
	return leftIsConst &&
		rightIsConst &&
		leftConst.Value != nil &&
		rightConst.Value != nil &&
		!constant.Compare(leftConst.Value, token.EQL, rightConst.Value)
}

// elementAddress returns the element address a store writes or a load
// reads.
func elementAddress(instruction ssa.Instruction) *ssa.IndexAddr {
	switch access := instruction.(type) {
	case *ssa.Store:
		address, _ := access.Addr.(*ssa.IndexAddr)
		return address
	case *ssa.UnOp:
		address, _ := access.X.(*ssa.IndexAddr)
		return address
	}
	return nil
}

// joinDeep joins a read's own state with the deep state of what it reads,
// when that is nilable.
func joinDeep(read, deep Value) Value {
	if !deep.Nilable() {
		return read
	}
	return Join(read, deep)
}

// deepRead returns the root of the collection a read of an element reads
// from, and reports whether value is one: an element load or index, a
// receive, or a range over a map's value. Map reads join their own state
// with the root's.
func (f *flow) deepRead(value ssa.Value) (deepKey, bool) {
	switch read := value.(type) {
	case *ssa.UnOp:
		switch read.Op {
		case token.MUL:
			if address, isIndex := read.X.(*ssa.IndexAddr); isIndex {
				return f.deepRoot(address.X), true
			}
		case token.ARROW:
			if !read.CommaOk {
				return f.deepRoot(read.X), true
			}
		}
	case *ssa.Index:
		return f.deepRoot(read.X), true
	case *ssa.Extract:
		switch tuple := read.Tuple.(type) {
		case *ssa.UnOp:
			if tuple.Op == token.ARROW && read.Index == 0 {
				return f.deepRoot(tuple.X), true
			}
		case *ssa.Next:
			if read.Index == 2 {
				if ranged, isRange := tuple.Iter.(*ssa.Range); isRange {
					return f.deepRoot(ranged.X), true
				}
			}
		}
	}
	return deepKey{}, false
}
