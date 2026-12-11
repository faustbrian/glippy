package models

import (
	"go/types"

	"github.com/faustbrian/glippy/internal/contracts"
)

// Origin names the source of one declared result or parameter entry.
type Origin uint8

const (
	// FromContract is a project contract entry.
	FromContract Origin = iota + 1
	// FromModel is a library model entry.
	FromModel
)

// Result is the declared state of one result: either its nil-error
// relations, one per guard result, or a nil-results state.
type Result struct {
	NilError []contracts.NilErrorRelation
	State *contracts.NilResult
	Origin Origin
}

// Param is everything declared about one parameter, or the receiver at
// index -1.
type Param struct {
	RequiresNonNil bool
	ReturnsOnlyIf *contracts.Condition
	TrueOnlyIf *contracts.Condition
	// TrueOnlyIfWhenNonNil names the parameter the true-only-if condition
	// depends on, when it holds unless that parameter is known to be nil at
	// the call (N37).
	TrueOnlyIfWhenNonNil *int
	NilErrorOnlyIf *contracts.Condition
	AssumesOnlyIf *contracts.Condition
	// ReturnsOnlyIfOther, TrueOnlyIfOther and AssumesOnlyIfOther name the
	// parameter a compared condition relates the argument to.
	ReturnsOnlyIfOther *int
	TrueOnlyIfOther *int
	AssumesOnlyIfOther *int
	Origin Origin
}

// Declared is what the project contract and the library model state about
// one function, after precedence. Precedence for the engine is: project
// contract, library model, inferred summary, the convention for error- and
// ok-returning callees, then Unknown. Declared covers the first two; a
// result or parameter it does not hold falls through to the inferred
// summary and the rest.
type Declared struct {
	// WritesNothing states that the function writes no memory its caller
	// can reach. Like noreturn, a later source cannot retract it.
	WritesNothing bool
	NoReturn bool
	NoReturnOrigin Origin
	Results map[int]Result
	Params map[int]Param
}

// Result returns the declared entry of one result.
func (d Declared) Result(index int) (Result, bool) {
	result, found := d.Results[index]
	return result, found
}

// Param returns the declared entry of one parameter, or of the receiver
// when index is -1.
func (d Declared) Param(index int) (Param, bool) {
	param, found := d.Params[index]
	return param, found
}

// Empty reports whether neither source declares anything.
func (d Declared) Empty() bool {
	return !d.NoReturn && !d.WritesNothing && len(d.Results) == 0 && len(d.Params) == 0
}

// Lookup returns what the project contracts and library models declare
// about one function. A contract replaces the whole result or parameter
// entry it names and leaves the other indexes to the model. A contract
// cannot retract a model's noreturn, and contracts do not resolve interface
// methods, so a model entry on an interface method has no override yet.
func Lookup(contractSet contracts.Resolved, modelSet Resolved, function *types.Func) Declared {
	declared := Declared{Results: map[int]Result{}, Params: map[int]Param{}}
	if function == nil {
		return declared
	}
	// Contracts are keyed by the generic declaration, not an instance.
	if contract, found := contractSet.Lookup(function.Origin()); found {
		declared.add(contract, FromContract)
	}
	if model, found := modelSet.Function(function); found {
		declared.add(model, FromModel)
	}
	return declared
}

// add fills the results and parameters that no earlier source declared.
func (d *Declared) add(function contracts.Function, origin Origin) {
	if function.NoReturn && !d.NoReturn {
		d.NoReturn, d.NoReturnOrigin = true, origin
	}
	d.WritesNothing = d.WritesNothing || function.WritesNothing
	results := map[int]Result{}
	for _, relation := range function.NilError {
		result := results[relation.Value]
		result.NilError = append(result.NilError, relation)
		result.Origin = origin
		results[relation.Value] = result
	}
	for _, state := range function.NilResults {
		results[state.Result] = Result{State: &state, Origin: origin}
	}
	for index, result := range results {
		if _, declared := d.Results[index]; !declared {
			d.Results[index] = result
		}
	}
	params := map[int]Param{}
	param := func(index int) Param {
		entry := params[index]
		entry.Origin = origin
		return entry
	}
	for _, index := range function.RequiresNonNil {
		entry := param(index)
		entry.RequiresNonNil = true
		params[index] = entry
	}
	if function.ReceiverRequiresNonNil {
		entry := param(-1)
		entry.RequiresNonNil = true
		params[-1] = entry
	}
	for _, condition := range function.ReturnsOnlyIf {
		entry := param(condition.Param)
		entry.ReturnsOnlyIf = &condition.State
		entry.ReturnsOnlyIfOther = condition.Other
		params[condition.Param] = entry
	}
	for _, condition := range function.TrueOnlyIf {
		entry := param(condition.Param)
		entry.TrueOnlyIf = &condition.State
		entry.TrueOnlyIfWhenNonNil = condition.WhenNonNil
		entry.TrueOnlyIfOther = condition.Other
		params[condition.Param] = entry
	}
	for _, condition := range function.NilErrorOnlyIf {
		entry := param(condition.Param)
		entry.NilErrorOnlyIf = &condition.State
		params[condition.Param] = entry
	}
	for _, condition := range function.AssumesOnlyIf {
		entry := param(condition.Param)
		entry.AssumesOnlyIf = &condition.State
		entry.AssumesOnlyIfOther = condition.Other
		params[condition.Param] = entry
	}
	for index, entry := range params {
		if _, declared := d.Params[index]; !declared {
			d.Params[index] = entry
		}
	}
}
