package nilability

import (
	"cmp"
	"slices"

	"golang.org/x/tools/go/ssa"
)

// ResultAlias says a result, or the field at ResultPath of it, is at
// every normal return an argument or one of its field chains, as
// `return x`, `return x.In` or `return &Pair{Existing: x}` is: Param, -1
// the receiver, and Path, empty for the argument itself. A caller reads
// that part of the result as the argument's, after the call.
type ResultAlias struct {
	Result int
	ResultPath FieldPath
	Param int
	Path FieldPath
}

func compareResultAliases(left, right ResultAlias) int {
	if order := cmp.Compare(left.Result, right.Result); order != 0 {
		return order
	}
	if order := comparePaths(left.ResultPath, right.ResultPath); order != 0 {
		return order
	}
	if order := cmp.Compare(left.Param, right.Param); order != 0 {
		return order
	}
	return comparePaths(left.Path, right.Path)
}

// prefixOf reports whether p is a prefix of other, itself included.
func (p FieldPath) prefixOf(other FieldPath) bool {
	return p.Len <= other.Len && slices.Equal(p.Fields[:p.Len], other.Fields[:p.Len])
}

// intersectResultAliases keeps the aliases both sides have: a result is
// an alias only when every analysis agrees.
func intersectResultAliases(left, right []ResultAlias) []ResultAlias {
	var both []ResultAlias
	for _, alias := range left {
		if slices.Contains(right, alias) {
			both = append(both, alias)
		}
	}
	return both
}

// returnAliases returns what one return gives result index: the whole
// result when it is a parameter or a field chain of one, and otherwise
// each shortest field path of it that holds one. A field path counts
// when this function stored the value there, or when the result is a
// call's whose callee aliases that path, with nothing after the call
// that may change it.
func (f *flow) returnAliases(ret *ssa.Return, index int) []ResultAlias {
	value := f.canonical(stripConversions(ret.Results[index]))
	if _, isStruct := pointedStruct(value.Type()); !isStruct {
		return nil
	}
	var hops []aliasHop
	if parameter, path, chained := f.parameterChain(value, maxFieldDepth, &hops); chained {
		param, checked := f.checkedAlias(parameter, path, hops, ret)
		if !checked {
			return nil
		}
		return []ResultAlias{{Result: index, Param: param, Path: path}}
	}
	if call, callIndex, isCall := callRoot(value); isCall {
		return f.forwardedAliases(call, callIndex, value, index, ret)
	}
	var aliases []ResultAlias
	for _, resultPath := range shapePaths(value.Type()) {
		if slices.ContainsFunc(
			aliases,
			func(alias ResultAlias) bool {
				return alias.ResultPath.prefixOf(resultPath)
			},
		) {
			continue
		}
		stored, found := f.storedAt(value, resultPath, ret)
		if !found {
			continue
		}
		hops = nil
		parameter, path, chained := f.parameterChain(stored, maxFieldDepth, &hops)
		if !chained {
			continue
		}
		if param, checked := f.checkedAlias(parameter, path, hops, ret); checked {
			aliases = append(
				aliases,
				ResultAlias{
					Result: index,
					ResultPath: resultPath,
					Param: param,
					Path: path,
				},
			)
		}
	}
	return aliases
}

// forwardedAliases returns the field path aliases of a returned call
// result, as `return g(x)` gives g's own, put in this function's terms.
// The returned value, the call or its Extract, is the root a write
// after the call would change the field through.
func (f *flow) forwardedAliases(
	call *ssa.Call,
	callIndex int,
	root ssa.Value,
	index int,
	ret *ssa.Return,
) []ResultAlias {
	callee, known := f.resolver.Resolve(&call.Call)
	if !known {
		return nil
	}
	var aliases []ResultAlias
	for _, alias := range callee.Summary.ResultAliases {
		if alias.Result != callIndex || alias.ResultPath.Len == 0 {
			continue
		}
		argument := argumentFor(&call.Call, alias.Param)
		if argument == nil || f.resultPathWritten(call, root, alias.ResultPath, ret) {
			continue
		}
		var hops []aliasHop
		parameter, path, chained := f.parameterChain(argument, maxFieldDepth, &hops)
		if !chained || path.Len + alias.Path.Len > maxFieldDepth {
			continue
		}
		for _, step := range alias.Path.Fields[:alias.Path.Len] {
			path = path.with(int(step))
		}
		hops = append(hops, aliasHop{call: call, path: alias.Path})
		if param, checked := f.checkedAlias(parameter, path, hops, ret); checked {
			aliases = append(
				aliases,
				ResultAlias{
					Result: index,
					ResultPath: alias.ResultPath,
					Param: param,
					Path: path,
				},
			)
		}
	}
	return aliases
}

// storedAt returns the value this function's own stores or loads leave
// at a field path of base just before at.
func (f *flow) storedAt(base ssa.Value, path FieldPath, at ssa.Instruction) (ssa.Value, bool) {
	for _, field := range path.Fields[:path.Len] {
		if _, isStruct := pointedStruct(base.Type()); !isStruct {
			return nil, false
		}
		value, zero, found, _ := f.fieldAt(f.canonical(base), int(field), at)
		if !found || zero {
			return nil, false
		}
		base = value
	}
	return f.canonical(stripConversions(base)), true
}

// checkedAlias returns a parameter's index when nothing before ret may
// change a field on its path.
func (f *flow) checkedAlias(
	parameter *ssa.Parameter,
	path FieldPath,
	hops []aliasHop,
	ret *ssa.Return,
) (int, bool) {
	param, own := f.params[parameter]
	if !own || param > maxFactParam {
		return 0, false
	}
	if path.Len > 0 {
		chainWrites := f.pathWrites(parameter, path)
		// A call the alias passes through writes no field on its own
		// alias path, so it leaves the chain alone when that path is the
		// whole chain. It may write anything else, as any call may.
		writes := func(instruction ssa.Instruction) bool {
			for _, hop := range hops {
				if hop.call == instruction && hop.path == path {
					return false
				}
			}
			return chainWrites(instruction)
		}
		first := f.function.Blocks[0].Instrs[0]
		if writes(first) || f.writesBetweenBy(first, ret, writes) {
			return 0, false
		}
	}
	return param, true
}

// aliasHop is a call a result alias passes through and the callee's own
// alias path.
type aliasHop struct {
	call *ssa.Call
	path FieldPath
}

// parameterChain returns the parameter and field path a value is, as
// `x.In` is x and [In]. A field chain may start at a call's result that
// its callee aliases to an argument, as `return g(x).In` or
// `return g(x)` does: the argument's own chain then comes first, and
// the call is added to hops. The path stays within maxFieldDepth fields
// and the calls within limit.
func (f *flow) parameterChain(
	value ssa.Value,
	limit int,
	hops *[]aliasHop,
) (*ssa.Parameter, FieldPath, bool) {
	path, root, chained := f.fieldChain(value)
	if !chained {
		return nil, FieldPath{}, false
	}
	if parameter, isParameter := root.(*ssa.Parameter); isParameter {
		return parameter, path, true
	}
	call, index, isCall := callRoot(root)
	if !isCall || limit == 0 {
		return nil, FieldPath{}, false
	}
	callee, known := f.resolver.Resolve(&call.Call)
	if !known {
		return nil, FieldPath{}, false
	}
	for _, alias := range callee.Summary.ResultAliases {
		if alias.Result != index || alias.ResultPath.Len != 0 {
			continue
		}
		argument := argumentFor(&call.Call, alias.Param)
		if argument == nil {
			return nil, FieldPath{}, false
		}
		parameter, prefix, aliased := f.parameterChain(argument, limit - 1, hops)
		if !aliased || prefix.Len + alias.Path.Len + path.Len > maxFieldDepth {
			return nil, FieldPath{}, false
		}
		for _, step := range alias.Path.Fields[:alias.Path.Len] {
			prefix = prefix.with(int(step))
		}
		for _, step := range path.Fields[:path.Len] {
			prefix = prefix.with(int(step))
		}
		*hops = append(*hops, aliasHop{call: call, path: alias.Path})
		return parameter, prefix, true
	}
	return nil, FieldPath{}, false
}

// aliasKey names a result or a field path of one.
type aliasKey struct {
	result int
	path FieldPath
}

// summarizeAliases returns the aliases every normal return agrees on.
// Each return's aliases have no result path a prefix of another's, so
// neither do those all of them share.
func summarizeAliases(aliases map[aliasKey][]ResultAlias, returns int) []ResultAlias {
	var agreed []ResultAlias
	for _, list := range aliases {
		if len(list) != returns || len(list) == 0 {
			continue
		}
		first := list[0]
		same := true
		for _, alias := range list[1:] {
			if alias != first {
				same = false
			}
		}
		if same {
			agreed = append(agreed, first)
		}
	}
	slices.SortFunc(agreed, compareResultAliases)
	return agreed
}

// aliasPathState returns what a field path of a call's result holds when
// the callee aliases a prefix of it, or the whole result, to an argument:
// the argument's field at the alias path followed by the rest of path,
// at the instruction. A result path alias holds only while nothing after
// the call may change a field on it.
func (f *flow) aliasPathState(
	call *ssa.Call,
	index int,
	root ssa.Value,
	path FieldPath,
	at ssa.Instruction,
	current *facts,
) (Value, bool) {
	callee, known := f.resolver.Resolve(&call.Call)
	if !known {
		return Value{}, false
	}
	for _, alias := range callee.Summary.ResultAliases {
		if alias.Result != index || !alias.ResultPath.prefixOf(path) {
			continue
		}
		argument := argumentFor(&call.Call, alias.Param)
		rest := path.Len - alias.ResultPath.Len
		if argument == nil || alias.Path.Len + rest > maxFieldDepth {
			return Value{}, false
		}
		if alias.ResultPath.Len > 0 &&
			f.resultPathWritten(call, root, alias.ResultPath, at) {
			return Value{}, false
		}
		// The alias is the argument's chain as the callee returned; a
		// write after the call may move the chain off that object.
		if alias.Path.Len > 0 &&
			f.writesBetweenBy(
				call,
				at,
				f.pathWrites(f.canonical(argument), alias.Path),
			) {
			return Value{}, false
		}
		// A path the callee's shape guards, as one left nil beside a
		// failing error is, takes the shape's guards instead.
		if guardedShapePrefix(callee.Summary, index, path) {
			return Value{}, false
		}
		full := alias.Path
		for _, step := range path.Fields[alias.ResultPath.Len:path.Len] {
			full = full.with(int(step))
		}
		if full.Len == 0 {
			return f.argumentState(call, alias.Param, current), true
		}
		return f.pathValue(argument, full, at, current), true
	}
	return Value{}, false
}

// aliasedResult returns a call's result index from the callee's alias of
// it to a field chain of an argument, read just before the call: the
// callee writes no field on the chain.
func (f *flow) aliasedResult(call *ssa.Call, index int, current *facts) (Value, bool) {
	callee, known := f.resolver.Resolve(&call.Call)
	if !known {
		return Value{}, false
	}
	for _, alias := range callee.Summary.ResultAliases {
		if alias.Result != index || alias.ResultPath.Len != 0 || alias.Path.Len == 0 {
			continue
		}
		argument := argumentFor(&call.Call, alias.Param)
		if argument == nil {
			return Value{}, false
		}
		state := f.pathValue(argument, alias.Path, call, current)
		return state, state.State != Unknown
	}
	return Value{}, false
}

// guardedShapePrefix reports whether result index's shape has a
// NilWithError entry at path or a prefix of it.
func guardedShapePrefix(summary Summary, index int, path FieldPath) bool {
	if index >= len(summary.Shapes) {
		return false
	}
	for _, entry := range summary.Shapes[index] {
		if entry.Path.Len > 0 &&
			entry.Path.prefixOf(path) &&
			entry.Result.State == ResultNilWithError {
			return true
		}
	}
	return false
}
