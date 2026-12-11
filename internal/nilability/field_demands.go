package nilability

import (
	"cmp"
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
func (f *flow) paramFieldPath(operand ssa.Value, at ssa.Instruction) (int, FieldPath, bool) {
	path, root, chained := f.fieldChain(operand)
	if !chained || path.Len == 0 {
		return 0, FieldPath{}, false
	}
	parameter, isParameter := root.(*ssa.Parameter)
	if !isParameter {
		return 0, FieldPath{}, false
	}
	index, own := f.params[parameter]
	if !own {
		return 0, FieldPath{}, false
	}
	load, isLoad := f.canonical(operand).(*ssa.UnOp)
	if !isLoad {
		return 0, FieldPath{}, false
	}
	// Walk the chain from the parameter, each step a field load whose
	// field nothing before it may have changed.
	base := ssa.Value(parameter)
	for step := range path.Len {
		field := int(path.Fields[step])
		structPointer := base.Type()
		if _, isStruct := pointedStruct(structPointer); !isStruct {
			return 0, FieldPath{}, false
		}
		stepBase := base
		writes := func(instruction ssa.Instruction) bool {
			return mayWriteField(
				instruction,
				field,
				structPointer,
				stepBase,
				f.canonical,
				f.returnEscapes,
			)
		}
		if f.writesFromEntry(load, writes) {
			return 0, FieldPath{}, false
		}
		next, found := f.fieldLoadOf(base, field, load)
		if !found {
			return 0, FieldPath{}, false
		}
		base = next
	}
	return index, path, true
}

// fieldLoadOf returns the load of field of base on the chain that ends in
// last.
func (f *flow) fieldLoadOf(base ssa.Value, field int, last *ssa.UnOp) (ssa.Value, bool) {
	for value := ssa.Value(last); ; {
		load, isLoad := f.canonical(value).(*ssa.UnOp)
		if !isLoad {
			return nil, false
		}
		address, isField := load.X.(*ssa.FieldAddr)
		if !isField {
			return nil, false
		}
		if f.canonical(address.X) == base && address.Field == field {
			return load, true
		}
		value = address.X
	}
}

// checkFieldDemands classifies the arguments a call passes to parameters
// with field demands, by the state of each demanded field of the
// argument's object at the call. A field this function does not decide,
// of an argument that is its own parameter or a field chain of one, is
// demanded of its own callers in turn.
func (a *analyzed) checkFieldDemands(instruction ssa.Instruction, current *facts) {
	call, isCall := instruction.(ssa.CallInstruction)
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
	var index int
	var prefix FieldPath
	switch base := a.flow.canonical(argument).(type) {
	case *ssa.Parameter:
		own, found := a.flow.params[base]
		if !found {
			return
		}
		index = own
	default:
		own, path, found := a.flow.paramFieldPath(argument, at)
		if !found {
			return
		}
		index, prefix = own, path
	}
	if prefix.Len + demand.Path.Len > maxFieldDepth {
		return
	}
	for _, step := range demand.Path.Fields[:demand.Path.Len] {
		prefix = prefix.with(int(step))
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
// struct, joined by dots, as "aptr.ptr", or "" when the type does not
// have them.
func FieldPathName(typ types.Type, path FieldPath) string {
	names := make([]string, 0, path.Len)
	for _, step := range path.Fields[:path.Len] {
		structure, isStruct := pointedStruct(typ)
		if !isStruct || int(step) >= structure.NumFields() {
			return ""
		}
		field := structure.Field(int(step))
		names = append(names, field.Name())
		typ = field.Type()
	}
	return strings.Join(names, ".")
}
