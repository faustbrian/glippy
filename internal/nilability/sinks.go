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
		if callee.Summary.Param(param).Demands == 0 || argument == nil {
			continue
		}
		sinks = append(
			sinks,
			demandSink{operand: argument, callee: callee.Object, param: param},
		)
	}
	return sinks
}

// demandSink is an argument passed to a demanded parameter.
type demandSink struct {
	operand ssa.Value
	callee *types.Func
	param int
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
