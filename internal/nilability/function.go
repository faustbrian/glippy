package nilability

import (
	"go/token"
	"go/types"
	"slices"

	"golang.org/x/tools/go/ssa"
)

// Function is the analysis of one SSA function, as rules consume it.
type Function interface {
	// At returns v's state just before instruction at, after refinement.
	At(v ssa.Value, at ssa.Instruction) Value
	// Sinks lists the function's nil-panicking sinks whose operand is MayNil
	// or unchecked NilWithError, excluding operands whose only nil origins
	// are the function's own parameters.
	Sinks() []Sink
	// Explain returns the steps from origin to sink.
	Explain(s Sink) Explanation
	// Reaches reports whether some execution can reach instruction: false
	// past a call whose model or contract cannot hold, a dereference of a
	// value found nil, or on a branch the observed values rule out.
	Reaches(instruction ssa.Instruction) bool
}

// Sink is one candidate finding: an instruction that panics when its operand
// is nil, where the operand may be nil.
type Sink struct {
	Instr ssa.Instruction
	Operand ssa.Value
	Kind SinkKind
	Value Value
	// Callee and Param name the demanded parameter of a SinkDemandedParam
	// or SinkElements, with Param -1 for the receiver. For SinkElements the
	// operand is the passed collection and Value its elements' state.
	Callee *types.Func
	Param int
	// Field, when not empty, is the field path of the operand's object
	// whose value Value is: a SinkDemandedParam on a field the callee
	// reads from the parameter, as `c.aptr` for parameter c.
	Field FieldPath
}

// analyzed is the Function implementation: a solved flow plus the sinks and
// parameter demands read from it.
type analyzed struct {
	flow *flow
	sinks []Sink
	// demands holds each parameter's demands, with -1 for the receiver, and
	// direct records which came from a sink in this function rather than
	// only from passing the parameter on.
	demands map[int]Demands
	direct map[int]bool
	// fieldDemands holds the demands on parameters' field paths.
	fieldDemands map[FieldDemand]struct{}
	// unreached holds the instructions no execution reaches.
	unreached map[ssa.Instruction]struct{}
}

// Analyze solves one SSA function, resolving calls through resolver. A
// function whose solving exceeds its limit has no sinks or demands, and
// every value in it is Unknown.
func Analyze(function *ssa.Function, resolver Resolver) Function {
	return analyze(function, resolver)
}

func analyze(function *ssa.Function, resolver Resolver) *analyzed {
	result := &analyzed{
		flow: newFlow(function, resolver),
		demands: make(map[int]Demands),
		direct: make(map[int]bool),
	}
	if result.flow.exceeded {
		return result
	}
	for _, block := range result.flow.order {
		current := result.flow.entry[block.Index].clone()
		for _, instruction := range result.flow.instructions(block) {
			// Nothing reaches the rest of the block.
			if current.dead {
				if result.unreached == nil {
					result.unreached = make(map[ssa.Instruction]struct{})
				}
				result.unreached[instruction] = struct{}{}
				continue
			}
			for _, sink := range sinksOf(instruction) {
				result.check(instruction, sink.kind, sink.operand, nil, 0, current)
			}
			if stored := result.flow.declaredFieldStore(instruction); stored != nil {
				result.check(
					instruction,
					SinkDeclaredField,
					stored,
					nil,
					0,
					current,
				)
			}
			// A literal made here that dereferences a parameter it
			// captures, never written again and not checked by a
			// comparison or a predicate, demands it non-nil, as templ's
			// components that take a pointer do. A literal only called
			// right here is left to the captured-variable rules, which
			// read the value at each call.
			if closure, isClosure := instruction.(*ssa.MakeClosure); isClosure {
				if _, onlyCalled := closureCalls(closure); !onlyCalled {
					for _, captured := range
						capturedDereferences(closure, resolver) {
						result.check(
							instruction,
							captured.kind,
							captured.parameter,
							nil,
							0,
							current,
						)
					}
				}
			}
			// A method called through an interface holding a pointer, whose
			// method has a value receiver or is promoted from an embedded
			// field, dereferences that pointer.
			if pointer := result.flow.dynamicValueReceiver(instruction);
				pointer != nil {
				result.check(instruction, SinkLoad, pointer, nil, 0, current)
			}
			result.checkFieldDemands(instruction, current)
			for _, sink := range demandSinks(instruction, resolver) {
				if sink.elements {
					result.checkElements(
						instruction,
						sink.operand,
						sink.callee,
						sink.param,
						current,
					)
					continue
				}
				result.check(
					instruction,
					SinkDemandedParam,
					sink.operand,
					sink.callee,
					sink.param,
					current,
				)
			}
			result.flow.step(instruction, current)
		}
	}
	return result
}

// check classifies one sink: a nilable operand whose only nil origins are
// parameters adds to their demands, and any other nilable operand is a sink.
func (a *analyzed) check(
	instruction ssa.Instruction,
	kind SinkKind,
	operand ssa.Value,
	callee *types.Func,
	param int,
	current *facts,
) {
	if !nilCapable(operand.Type()) {
		return
	}
	value := a.flow.lookupAt(operand, instruction, current)
	// A field of a parameter the function reads unchecked and unset is
	// demanded of its callers, as the parameter itself would be.
	if value.State == Unknown {
		if index, path, found := a.flow.paramFieldPath(operand);
			found && a.flow.alwaysReached(instruction.Block()) {
			if a.fieldDemands == nil {
				a.fieldDemands = make(map[FieldDemand]struct{})
			}
			demandKind := kind
			if kind == SinkElements {
				demandKind = SinkDemandedParam
			}
			a.fieldDemands[FieldDemand{
				Param: index,
				Path: path,
				Demands: Demands(0).With(demandKind),
			}] = struct{}{}
		}
	}
	a.checkValue(instruction, kind, operand, value, callee, param, FieldPath{})
}

// checkElements classifies an argument passed to a parameter whose
// elements reach a sink, by the deep state of the argument's elements.
func (a *analyzed) checkElements(
	instruction ssa.Instruction,
	operand ssa.Value,
	callee *types.Func,
	param int,
	current *facts,
) {
	if !deepElements(operand.Type()) {
		return
	}
	elements := a.flow.deepState(a.flow.deepRoot(operand), instruction, current)
	a.checkValue(instruction, SinkElements, operand, elements, callee, param, FieldPath{})
}

// checkValue classifies a sink by the operand's value there.
func (a *analyzed) checkValue(
	instruction ssa.Instruction,
	kind SinkKind,
	operand ssa.Value,
	value Value,
	callee *types.Func,
	param int,
	field FieldPath,
) {
	// The parameters whose elements the value may be, unchecked, get an
	// element demand, whatever else it may be.
	if value.State != NonNil && value.State != Bottom {
		for _, index := range paramIndexes(value.deepParams) {
			a.demands[index] = a.demands[index].With(SinkElements)
			if kind != SinkDemandedParam && kind != SinkElements {
				a.direct[index] = true
			}
		}
	}
	if !value.Nilable() {
		return
	}
	// Every parameter the value may come from reaches this sink unrefined,
	// so each gets the demand, whatever else the value may come from; that
	// keeps demands growing as solving raises the value. The value reports
	// only when it has an origin that is not one of the function's own
	// parameters. A parameter past the last summary bit gets no demand,
	// which only loses findings in functions of over 63 parameters.
	// A parameter stored into the passed collection is itself passed on,
	// so it gets a plain demand.
	paramKind := kind
	if kind == SinkElements {
		paramKind = SinkDemandedParam
	}
	for _, index := range paramIndexes(value.params) {
		a.demands[index] = a.demands[index].With(paramKind)
		if paramKind != SinkDemandedParam {
			a.direct[index] = true
		}
	}
	if value.kinds != 0 && value.kinds &^ (1 << Parameter) == 0 {
		return
	}
	if value.State == NilWithError {
		value = value.withOrigin(
			Origin{Kind: ErrorUnchecked, Pos: guardPos(value.Guards.first())},
		)
	}
	// The function's own parameters got their demands above; the finding
	// names only the other sources.
	value.Origins = slices.DeleteFunc(
		slices.Clone(value.Origins),
		func(origin Origin) bool {
			return origin.Kind == Parameter
		},
	)
	a.sinks = append(
		a.sinks,
		Sink{
			Instr: instruction,
			Operand: operand,
			Kind: kind,
			Value: value,
			Callee: callee,
			Param: param,
			Field: field,
		},
	)
}

func (a *analyzed) At(value ssa.Value, at ssa.Instruction) Value {
	return a.flow.at(value, at)
}

func (a *analyzed) Sinks() []Sink {
	return a.sinks
}

func (a *analyzed) Reaches(instruction ssa.Instruction) bool {
	_, unreached := a.unreached[instruction]
	return !unreached
}

// guardPos returns where a guard comes from: the call or comma-ok
// expression whose result it is, since an Extract has no position.
func guardPos(guard ssa.Value) token.Pos {
	if extract, isExtract := guard.(*ssa.Extract); isExtract {
		return extract.Tuple.Pos()
	}
	return guard.Pos()
}
