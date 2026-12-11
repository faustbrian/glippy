package nilability

import (
	"cmp"
	"go/token"
	"slices"
	"strings"

	"go/types"

	"golang.org/x/tools/go/ssa"
)

// maxFieldDemands bounds the field demands of one function.
const maxFieldDemands = 32

// FieldDemand is a demand on a field path of a parameter, -1 the receiver:
// the function reaches the sinks in Demands with the value at Path of the
// object the argument points to, as `c.aptr.ptr` dereferences the field
// aptr of parameter c, without checking or setting it first.
type FieldDemand struct {
	Param int
	Path FieldPath
	Demands Demands
}

func compareFieldDemands(left, right FieldDemand) int {
	if order := cmp.Compare(left.Param, right.Param); order != 0 {
		return order
	}
	return comparePaths(left.Path, right.Path)
}

// joinFieldDemands unites two sorted demand lists path by path. Past the
// bound the later entries are dropped, which only loses findings.
func joinFieldDemands(left, right []FieldDemand) []FieldDemand {
	if len(left) == 0 {
		return slices.Clone(right)
	}
	if len(right) == 0 {
		return slices.Clone(left)
	}
	joined := make([]FieldDemand, 0, len(left) + len(right))
	for len(left) > 0 || len(right) > 0 {
		switch {
		case len(right) == 0 || len(left) > 0 && compareFieldDemands(left[0], right[0]) < 0:
			joined = append(joined, left[0])
			left = left[1:]
		case len(left) == 0 || compareFieldDemands(left[0], right[0]) > 0:
			joined = append(joined, right[0])
			right = right[1:]
		default:
			entry := left[0]
			entry.Demands |= right[0].Demands
			joined = append(joined, entry)
			left, right = left[1:], right[1:]
		}
	}
	if len(joined) > maxFieldDemands {
		joined = joined[:maxFieldDemands]
	}
	return joined
}

// fieldDemandsOf returns the sorted field demands of one function's
// analysis.
func fieldDemandsOf(demands map[FieldDemand]struct{}) []FieldDemand {
	merged := make(map[FieldDemand]Demands)
	for demand := range demands {
		key := FieldDemand{Param: demand.Param, Path: demand.Path}
		merged[key] |= demand.Demands
	}
	list := make([]FieldDemand, 0, len(merged))
	for key, kinds := range merged {
		key.Demands = kinds
		list = append(list, key)
	}
	slices.SortFunc(list, compareFieldDemands)
	if len(list) > maxFieldDemands {
		list = list[:maxFieldDemands]
	}
	return list
}

// paramFieldPath returns the parameter, and the field path from it, that a
// load of operand reads, when operand is a chain of field loads from one
// of the function's own pointer-to-struct parameters, as `c.aptr` is, and
// nothing that could change a field on the chain runs before the load.
func (f *flow) paramFieldPath(operand ssa.Value) (int, FieldPath, bool) {
	path, root, chained := f.fieldChain(operand)
	if !chained || path.Len == 0 {
		return 0, FieldPath{}, false
	}
	parameter, isParameter := root.(*ssa.Parameter)
	if !isParameter {
		return 0, FieldPath{}, false
	}
	index, own := f.params[parameter]
	if !own || index > maxFactParam {
		return 0, FieldPath{}, false
	}
	load, isLoad := f.canonical(operand).(*ssa.UnOp)
	if !isLoad {
		return 0, FieldPath{}, false
	}
	if f.writesFromEntry(load, f.pathWrites(parameter, path)) {
		return 0, FieldPath{}, false
	}
	return index, path, true
}

// maxFactParam is the last parameter index a fact can name.
const maxFactParam = 127

// pathWrites returns whether an instruction may change a field on path
// from root: the first step's field of root itself, and each later step's
// field of any object of its type.
func (f *flow) pathWrites(root ssa.Value, path FieldPath) func(ssa.Instruction) bool {
	structTypes := make([]types.Type, 0, path.Len)
	structPointer := root.Type()
	// Nothing can change a field of a struct value itself, as of a value
	// receiver.
	_, valueRoot := valueStruct(structPointer)
	for step := range path.Len {
		if _, isStruct := pointedStruct(structPointer);
			!isStruct && !(step == 0 && valueRoot) {
			return func(ssa.Instruction) bool {
				return true
			}
		}
		structTypes = append(structTypes, structPointer)
		structPointer = fieldType(structPointer, int(path.Fields[step]))
	}
	return func(instruction ssa.Instruction) bool {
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
				structTypes[step],
				base,
				f.canonical,
				f.returnEscapes,
			) {
				return true
			}
		}
		return false
	}
}

// alwaysReached reports whether every normal return of the function runs
// the block, so a field read there is read whatever path a caller takes.
// A field a function reads only on some paths, such as after checking a
// flag or another field, demands nothing: a caller may well leave it nil.
func (f *flow) alwaysReached(block *ssa.BasicBlock) bool {
	if reached, known := f.alwaysReachedBlocks[block.Index]; known {
		return reached
	}
	if f.alwaysReachedBlocks == nil {
		f.alwaysReachedBlocks = make(map[int]bool)
	}
	reached := f.reachedOnEveryReturn(block)
	f.alwaysReachedBlocks[block.Index] = reached
	return reached
}

func (f *flow) reachedOnEveryReturn(block *ssa.BasicBlock) bool {
	seen := map[int]bool{block.Index: true}
	pending := []*ssa.BasicBlock{f.function.Blocks[0]}
	if f.function.Blocks[0] == block {
		return true
	}
	seen[0] = true
	for len(pending) > 0 {
		current := pending[len(pending) - 1]
		pending = pending[:len(pending) - 1]
		if f.ends[current.Index] < len(current.Instrs) {
			continue
		}
		instructions := current.Instrs
		if len(instructions) > 0 {
			if _, isReturn := instructions[len(instructions) - 1].(*ssa.Return);
				isReturn {
				return false
			}
		}
		for index, next := range current.Succs {
			if !f.live(current, index) || seen[next.Index] {
				continue
			}
			seen[next.Index] = true
			pending = append(pending, next)
		}
	}
	return true
}

// checkFieldDemands classifies the arguments a call passes to parameters
// with field demands, by the state of each demanded field of the
// argument's object at the call. A field this function does not decide,
// of an argument that is its own parameter or a field chain of one, is
// demanded of its own callers in turn.
func (a *analyzed) checkFieldDemands(instruction ssa.Instruction, current *facts) {
	// A deferred or spawned call reads the fields later, when this
	// function may have set them.
	call, isCall := instruction.(*ssa.Call)
	if !isCall {
		return
	}
	common := call.Common()
	callee, known := a.flow.resolver.Resolve(common)
	if !known || len(callee.Summary.FieldDemands) == 0 {
		return
	}
	for _, demand := range callee.Summary.FieldDemands {
		argument := argumentFor(common, demand.Param)
		if argument == nil {
			continue
		}
		value := a.flow.pathValue(argument, demand.Path, instruction, current)
		if value.State == Unknown {
			a.passFieldDemand(argument, demand, instruction)
			continue
		}
		a.checkValue(
			instruction,
			SinkDemandedParam,
			argument,
			value,
			callee.Object,
			demand.Param,
			demand.Path,
		)
	}
}

// passFieldDemand demands a field of this function's own parameter that
// an argument passes on undecided: the argument is the parameter itself,
// or a field chain of it the function reads unchecked and unset.
func (a *analyzed) passFieldDemand(argument ssa.Value, demand FieldDemand, at ssa.Instruction) {
	if !a.flow.alwaysReached(at.Block()) {
		return
	}
	var index int
	var prefix FieldPath
	var root ssa.Value
	base := a.flow.canonical(argument)
	// A struct value loaded from a local copy is the value copied, as a
	// value parameter passed on is.
	if load, isLoad := base.(*ssa.UnOp); isLoad && load.Op == token.MUL {
		if local, isAlloc := load.X.(*ssa.Alloc); isAlloc {
			if source, _, isCopy := a.flow.copiedValue(local, load); isCopy {
				base = source
			}
		}
	}
	switch base := base.(type) {
	case *ssa.Parameter:
		own, found := a.flow.params[base]
		if !found || own > maxFactParam {
			return
		}
		index, root = own, base
	default:
		own, path, found := a.flow.paramFieldPath(argument)
		if !found {
			return
		}
		_, chainRoot, _ := a.flow.fieldChain(argument)
		index, prefix, root = own, path, chainRoot
	}
	if prefix.Len + demand.Path.Len > maxFieldDepth {
		return
	}
	for _, step := range demand.Path.Fields[:demand.Path.Len] {
		prefix = prefix.with(int(step))
	}
	// Nothing before the call may set a field on the whole path, as
	// `init(n); use(n)` or a lazy initialization does.
	first := a.flow.function.Blocks[0].Instrs[0]
	writes := a.flow.pathWrites(root, prefix)
	if first != at && (writes(first) || a.flow.writesBetweenBy(first, at, writes)) {
		return
	}
	if a.fieldDemands == nil {
		a.fieldDemands = make(map[FieldDemand]struct{})
	}
	a.fieldDemands[FieldDemand{
		Param: index,
		Path: prefix,
		Demands: Demands(0).With(SinkDemandedParam),
	}] = struct{}{}
}

// FieldPathName returns the names of a path's fields from a pointer to a
// struct or a struct value, joined by dots, as "aptr.ptr", or "" when the
// type does not have them.
func FieldPathName(typ types.Type, path FieldPath) string {
	names := make([]string, 0, path.Len)
	for index, step := range path.Fields[:path.Len] {
		structure, isStruct := pointedStruct(typ)
		if index == 0 {
			structure, isStruct = rootStruct(typ)
		}
		if !isStruct || int(step) >= structure.NumFields() {
			return ""
		}
		field := structure.Field(int(step))
		names = append(names, field.Name())
		typ = field.Type()
	}
	return strings.Join(names, ".")
}
