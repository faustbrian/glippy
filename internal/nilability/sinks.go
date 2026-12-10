package nilability

import (
	"go/token"
	"go/types"

	"golang.org/x/tools/go/ssa"
)

// rawSink is an instruction operand that panics when nil.
type rawSink struct {
	kind SinkKind
	operand ssa.Value
}

// sinksOf lists the sinks of one instruction.
func sinksOf(instruction ssa.Instruction) []rawSink {
	switch instruction := instruction.(type) {
	case *ssa.UnOp:
		if instruction.Op == token.MUL {
			return []rawSink{{kind: SinkLoad, operand: instruction.X}}
		}
	case *ssa.Store:
		return []rawSink{{kind: SinkStore, operand: instruction.Addr}}
	case *ssa.FieldAddr:
		return []rawSink{{kind: SinkFieldAddr, operand: instruction.X}}
	case *ssa.IndexAddr:
		if isPointer(instruction.X.Type()) {
			return []rawSink{{kind: SinkIndexAddr, operand: instruction.X}}
		}
	case *ssa.Slice:
		if isPointer(instruction.X.Type()) {
			return []rawSink{{kind: SinkSlice, operand: instruction.X}}
		}
	case *ssa.MapUpdate:
		return []rawSink{{kind: SinkMapUpdate, operand: instruction.Map}}
	case ssa.CallInstruction:
		return callSinks(instruction.Common())
	}
	return nil
}

func callSinks(common *ssa.CallCommon) []rawSink {
	switch callee := common.Value.(type) {
	case *ssa.Builtin:
		if callee.Name() == "close" && len(common.Args) == 1 {
			return []rawSink{{kind: SinkClose, operand: common.Args[0]}}
		}
	case *ssa.Function, *ssa.MakeClosure:
	default:
		if common.IsInvoke() {
			return []rawSink{{kind: SinkInvoke, operand: common.Value}}
		}
		return []rawSink{{kind: SinkCallValue, operand: common.Value}}
	}
	return nil
}

// argumentFor returns the argument a call passes to parameter param of the
// called method or function, with -1 for the receiver, or nil when there is
// none. A method expression such as (*T).M calls a thunk whose first
// parameter is the receiver, and a bound method value such as t.M calls a
// closure that holds the receiver in its first binding.
func argumentFor(common *ssa.CallCommon, param int) ssa.Value {
	if common.IsInvoke() {
		if param == -1 {
			return common.Value
		}
		if param >= 0 && param < len(common.Args) {
			return common.Args[param]
		}
		return nil
	}
	offset := 0
	if callee := common.StaticCallee(); callee != nil && isMethod(callee) {
		if closure, bound := common.Value.(*ssa.MakeClosure);
			bound && callee.Signature.Recv() == nil {
			if param == -1 {
				if len(closure.Bindings) == 0 {
					return nil
				}
				return closure.Bindings[0]
			}
			offset = 0
		} else {
			offset = 1
			if param == -1 && !thunkReceiverMatches(common, callee) {
				return nil
			}
		}
	}
	if param == -1 {
		if offset == 0 || len(common.Args) == 0 {
			return nil
		}
		return common.Args[0]
	}
	if param >= 0 && param + offset < len(common.Args) {
		return common.Args[param + offset]
	}
	return nil
}

// isMethod reports whether an SSA function is a method or stands for one: a
// method expression thunk or a bound method wrapper has no receiver in its
// own signature, but its object is the method.
func isMethod(function *ssa.Function) bool {
	if function.Signature.Recv() != nil {
		return true
	}
	object, isFunc := function.Object().(*types.Func)
	if !isFunc {
		return false
	}
	signature, _ := object.Type().(*types.Signature)
	return signature != nil && signature.Recv() != nil
}

// calleeSignature returns the signature that summary parameter indexes refer
// to: the method's own, without the receiver, for thunks and bound methods.
func calleeSignature(common *ssa.CallCommon) *types.Signature {
	if callee := common.StaticCallee(); callee != nil && isMethod(callee) {
		if object, isFunc := callee.Object().(*types.Func); isFunc {
			if signature, _ := object.Type().(*types.Signature); signature != nil {
				return signature
			}
		}
	}
	return common.Signature()
}

// demandSinks lists the arguments a call passes to callee parameters or a
// receiver with a demand. They are sinks but refine nothing: a demand says
// the callee may dereference the parameter, not that it always does.
func demandSinks(instruction ssa.Instruction, resolver Resolver) []demandSink {
	call, isCall := instruction.(ssa.CallInstruction)
	if !isCall {
		return nil
	}
	common := call.Common()
	callee, known := resolver.Resolve(common)
	if !known {
		return nil
	}
	sinks := make([]demandSink, 0)
	for param := -1; param < len(callee.Summary.Params); param++ {
		argument := argumentFor(common, param)
		demands := callee.Summary.Param(param).Demands
		if argument == nil {
			continue
		}
		if demands &^ Demands(0).With(SinkElements) != 0 {
			sinks = append(
				sinks,
				demandSink{operand: argument, callee: callee.Object, param: param},
			)
		}
		if demands.Has(SinkElements) {
			sinks = append(
				sinks,
				demandSink{
					operand: argument,
					callee: callee.Object,
					param: param,
					elements: true,
				},
			)
		}
	}
	return sinks
}

// demandSink is an argument passed to a demanded parameter.
type demandSink struct {
	operand ssa.Value
	callee *types.Func
	param int
	// elements makes the sink the argument's elements rather than the
	// argument itself.
	elements bool
}

// nilCapable reports whether values of a type can be nil in a way that
// panics: pointers, interfaces, maps, channels, functions and unsafe
// pointers. Slices are nil-capable in Go, but a nil slice cannot cause a nil
// panic, so they are not tracked (divergence N7).
func nilCapable(type_ types.Type) bool {
	if _, typeParam := type_.(*types.TypeParam); typeParam {
		return false
	}
	switch underlying := type_.Underlying().(type) {
	case *types.Pointer, *types.Interface, *types.Map, *types.Chan, *types.Signature:
		return true
	case *types.Basic:
		return underlying.Kind() == types.UnsafePointer
	}
	return false
}

func isPointer(type_ types.Type) bool {
	_, pointer := type_.Underlying().(*types.Pointer)
	return pointer
}

// referrers returns a value's referrers, or nil when it has none.
func referrers(value ssa.Value) []ssa.Instruction {
	if users := value.Referrers(); users != nil {
		return *users
	}
	return nil
}

// hasUses reports whether a value is used by anything but debug references.
func hasUses(value ssa.Value) bool {
	for _, referrer := range referrers(value) {
		if _, debug := referrer.(*ssa.DebugRef); !debug {
			return true
		}
	}
	return false
}

// extractOf returns the Extract of result index of a tuple, or nil.
func extractOf(tuple ssa.Value, index int) *ssa.Extract {
	for _, referrer := range referrers(tuple) {
		if extract, isExtract := referrer.(*ssa.Extract);
			isExtract && extract.Index == index {
			return extract
		}
	}
	return nil
}

// comparedWithNil returns the operand a comparison checks against the nil
// constant, or nil when it is not such a comparison.
func comparedWithNil(comparison *ssa.BinOp) ssa.Value {
	if isNilConst(comparison.Y) {
		return comparison.X
	}
	if isNilConst(comparison.X) {
		return comparison.Y
	}
	return nil
}

func isNilConst(value ssa.Value) bool {
	constant, isConst := value.(*ssa.Const)
	return isConst && constant.IsNil() && nilCapable(constant.Type())
}

// rangeKeyLookups finds the map reads keyed by the key of a range over the
// same map value (divergence N5). Such a read cannot miss while nothing
// writes the map and the key equals itself, and a write can go through another reference to the same
// map, so the rule holds only in a function with no map update, no call
// other than len and cap, no go or defer statement and no channel
// operation, and never for a map that is itself a Phi.
func rangeKeyLookups(function *ssa.Function) map[*ssa.Lookup]struct{} {
	found := make(map[*ssa.Lookup]struct{})
	if mayWriteMaps(function) {
		return found
	}
	for _, block := range function.Blocks {
		for _, instruction := range block.Instrs {
			lookup, isLookup := instruction.(*ssa.Lookup)
			if !isLookup || lookup.CommaOk {
				continue
			}
			if _, isMap := lookup.X.Type().Underlying().(*types.Map); !isMap {
				continue
			}
			_, isPhi := lookup.X.(*ssa.Phi)
			if !isPhi && rangedKey(lookup) && reflexiveKey(lookup.Index.Type()) {
				found[lookup] = struct{}{}
			}
		}
	}
	return found
}

// reflexiveKey reports whether every value of a key type equals itself. A
// NaN key does not, so a map read keyed by it misses even right after
// ranging produced it: floats, complex numbers and interfaces, and structs
// and arrays holding them, are excluded.
func reflexiveKey(key types.Type) bool {
	switch underlying := key.Underlying().(type) {
	case *types.Basic:
		return underlying.Info() & (types.IsFloat | types.IsComplex) == 0
	case *types.Interface:
		return false
	case *types.Array:
		return reflexiveKey(underlying.Elem())
	case *types.Struct:
		for field := range underlying.Fields() {
			if !reflexiveKey(field.Type()) {
				return false
			}
		}
	}
	return true
}

func rangedKey(lookup *ssa.Lookup) bool {
	key, isExtract := lookup.Index.(*ssa.Extract)
	if !isExtract || key.Index != 1 {
		return false
	}
	next, isNext := key.Tuple.(*ssa.Next)
	if !isNext {
		return false
	}
	iteration, isRange := next.Iter.(*ssa.Range)
	return isRange && iteration.X == lookup.X
}

// mayWriteMaps reports whether anything in a function could write a map.
func mayWriteMaps(function *ssa.Function) bool {
	for _, block := range function.Blocks {
		for _, instruction := range block.Instrs {
			switch user := instruction.(type) {
			case *ssa.MapUpdate, *ssa.Go, *ssa.Defer, *ssa.Send, *ssa.Select:
				// A channel operation can hand control to a goroutine that
				// writes the map.
				return true
			case *ssa.UnOp:
				if user.Op == token.ARROW {
					return true
				}
			case *ssa.Call:
				builtin, isBuiltin := user.Call.Value.(*ssa.Builtin)
				if !isBuiltin ||
					(builtin.Name() != "len" && builtin.Name() != "cap") {
					return true
				}
			}
		}
	}
	return false
}

// thunkReceiverMatches reports whether a method expression thunk passes the
// method's own receiver. A thunk of a promoted method takes the outer value
// and selects the embedded receiver inside, so its first argument is not
// the receiver the method's summary describes.
func thunkReceiverMatches(common *ssa.CallCommon, callee *ssa.Function) bool {
	object, isFunc := callee.Object().(*types.Func)
	if !isFunc || len(common.Args) == 0 {
		return false
	}
	signature, _ := object.Type().(*types.Signature)
	if signature == nil || signature.Recv() == nil {
		return false
	}
	return types.Identical(derefType(common.Args[0].Type()), derefType(signature.Recv().Type()))
}

func derefType(type_ types.Type) types.Type {
	if pointer, isPointer := types.Unalias(type_).(*types.Pointer); isPointer {
		return pointer.Elem()
	}
	return type_
}
