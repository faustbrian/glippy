package nilability

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math/bits"
	"slices"
	"strings"
)

// FactSchema is the version of the fact encoding. Changing the encoding or
// the meaning of any field changes it. Schema 19 adds complete effects,
// schema 20 lets shapes and field demands name paths from struct values
// as well as pointers to structs, schema 21 adds result aliases, schema 22
// adds inferred conditions on bool parameters, schema 23 adds the
// declared-field sink, and schema 24 adds results not nil beside a
// sentinel error. Schema 25 adds the parameters the function may leave
// nil, as a decode wrapper that passes its target to json.Unmarshal does.
const FactSchema = 25

// maxFactBesides bounds a fact's sentinel relations, as the contract form
// bounds its list.
const maxFactBesides = 64

// ResultSummary is the fact form of one Result.
type ResultSummary struct {
	State uint8
	// Guards and Inverted are the guard bits of a NilWithError result, as in
	// Result.
	Guards uint64
	Inverted uint64
	Params uint64
	ElementParams uint64
	Floor uint8
	Reason uint8
}

// ShapeSummary is the fact form of one shape entry: the path of result
// Result and its state.
type ShapeSummary struct {
	Result uint8
	Path FieldPath
	State ResultSummary
}

// FieldDemandSummary is the fact form of one FieldDemand.
type FieldDemandSummary struct {
	Param int8
	Path FieldPath
	Demands uint16
}

// ParamSummary is the fact form of one Param.
type ParamSummary struct {
	Demands uint16
	Reason uint8
}

// ConditionKind says when an inferred condition holds.
type ConditionKind uint8

const (
	// WhenFalse holds when the function's bool result is false.
	WhenFalse ConditionKind = iota
	// WhenTrue holds when the function's bool result is true.
	WhenTrue
	// WhenReturns holds whenever the function returns normally.
	WhenReturns
	// WhenNilError holds when the function's final error result is nil.
	WhenNilError
	// WhenNilErrorNil holds when the final error result is nil, and says
	// the parameter is nil then, as an error parameter that
	// `if err != nil { return nil, err }` passes on.
	WhenNilErrorNil
	// WhenFalseTrue and WhenFalseFalse hold when the function's bool
	// result is false and say the bool parameter is true or false;
	// WhenTrueTrue and WhenTrueFalse likewise when the result is true, as
	// exists in `return exists && v.Content != nil` (DEVELOP-7338).
	WhenFalseTrue
	WhenFalseFalse
	WhenTrueTrue
	WhenTrueFalse
	maxConditionKind
)

// ConditionSummary is the fact form of one inferred condition: parameter
// Param, or the receiver at -1, is non-nil when the function's bool result
// is false or true or its final error result is nil, is nil whenever the
// function returns, or is nil when its final error result is; or, for a
// bool parameter, is true or false when the bool result is false or true.
type ConditionSummary struct {
	Kind ConditionKind
	Param int8
}

// FunctionNilability is the per-function fact: a summary with no position,
// pointer, type string or located reason in it, so it stays the same when
// lines move.
type FunctionNilability struct {
	Schema uint8
	Results []ResultSummary
	Receiver ParamSummary
	Params []ParamSummary
	// Conditions are the inferred conditions, sorted by kind and then by
	// parameter. WhenFalse, WhenTrue and the bool parameter kinds need a
	// result, the bool first one, and WhenNilError and WhenNilErrorNil at
	// least one.
	Conditions []ConditionSummary
	// Shapes are the result shapes' entries, sorted by result and path.
	Shapes []ShapeSummary
	// FieldDemands are the demands on parameters' field paths, sorted by
	// parameter, -1 the receiver, and path.
	FieldDemands []FieldDemandSummary
	// FieldEffects are what parameters' written field paths hold after a
	// normal return, sorted by parameter, -1 the receiver, and path.
	FieldEffects []FieldEffectSummary
	// CompleteEffects holds the parameters whose effects are complete, in
	// Result.Params bits.
	CompleteEffects uint64
	// ResultAliases are the results, or field paths of them, that alias
	// an argument or a field chain of it, sorted by result and result
	// path, no result path a prefix of another of the same result.
	ResultAliases []ResultAliasSummary
	// Besides are the results not nil beside a sentinel error, sorted by
	// result, error and sentinel.
	Besides []BesideSummary
	// MayLeaveNil holds, in Result.Params bits, the parameters whose
	// pointee the function may leave nil even when it succeeds, and
	// MayLeaveNilOnError those of them it may also leave nil when it fails.
	MayLeaveNil uint64
	MayLeaveNilOnError uint64
}

// BesideSummary is the fact form of one Beside.
type BesideSummary struct {
	Result uint8
	Error uint8
	Sentinel string
}

// ResultAliasSummary is the fact form of one ResultAlias.
type ResultAliasSummary struct {
	Result uint8
	ResultPath FieldPath
	Param int8
	Path FieldPath
}

func (a ResultAliasSummary) alias() ResultAlias {
	return ResultAlias{
		Result: int(a.Result),
		ResultPath: a.ResultPath,
		Param: int(a.Param),
		Path: a.Path,
	}
}

// FieldEffectSummary is the fact form of one FieldEffect.
type FieldEffectSummary struct {
	Param int8
	Path FieldPath
	State ResultSummary
}

// AFact marks FunctionNilability as an object fact.
func (*FunctionNilability) AFact() {}

func (f *FunctionNilability) String() string {
	return fmt.Sprintf("nilability%+v", *f)
}

// NewFact converts an inferred summary to its fact.
func NewFact(summary Summary) (FunctionNilability, error) {
	fact := FunctionNilability{
		Schema: FactSchema,
		Results: make([]ResultSummary, len(summary.Results)),
		Receiver: paramFact(summary.Receiver),
		Params: make([]ParamSummary, len(summary.Params)),
		CompleteEffects: summary.CompleteEffects,
	}
	for _, param := range summary.MayLeaveNil {
		bit, fits := paramBit(param)
		if !fits {
			return FunctionNilability{}, fmt.Errorf(
				"nilability may-leave-nil parameter %d cannot be a fact",
				param,
			)
		}
		fact.MayLeaveNil |= bit
	}
	for _, param := range summary.MayLeaveNilOnError {
		bit, fits := paramBit(param)
		if !fits {
			return FunctionNilability{}, fmt.Errorf(
				"nilability may-leave-nil parameter %d cannot be a fact",
				param,
			)
		}
		fact.MayLeaveNilOnError |= bit
	}
	for index, result := range summary.Results {
		fact.Results[index] = resultFact(result)
	}
	for index, shape := range summary.Shapes {
		if len(shape) > 0 && index > 0xff {
			return FunctionNilability{}, fmt.Errorf(
				"nilability shape of result %d cannot be a fact",
				index,
			)
		}
		for _, entry := range shape {
			fact.Shapes = append(
				fact.Shapes,
				ShapeSummary{
					Result: uint8(index),
					Path: entry.Path,
					State: resultFact(entry.Result),
				},
			)
		}
	}
	for index, param := range summary.Params {
		fact.Params[index] = paramFact(param)
	}
	for _, beside := range summary.Besides {
		if beside.Result > 0xff ||
			beside.Error > 0xff ||
			len(fact.Besides) == maxFactBesides {
			return FunctionNilability{}, fmt.Errorf(
				"nilability sentinel relation of result %d cannot be a fact",
				beside.Result,
			)
		}
		fact.Besides = append(
			fact.Besides,
			BesideSummary{
				Result: uint8(beside.Result),
				Error: uint8(beside.Error),
				Sentinel: beside.Sentinel,
			},
		)
	}
	for _, alias := range summary.ResultAliases {
		if alias.Param < -1 || alias.Param > maxFactParam || alias.Result > 0xff {
			return FunctionNilability{}, fmt.Errorf(
				"nilability result alias of result %d cannot be a fact",
				alias.Result,
			)
		}
		fact.ResultAliases = append(
			fact.ResultAliases,
			ResultAliasSummary{
				Result: uint8(alias.Result),
				ResultPath: alias.ResultPath,
				Param: int8(alias.Param),
				Path: alias.Path,
			},
		)
	}
	for _, effect := range summary.FieldEffects {
		if effect.Param < -1 || effect.Param > maxFactParam {
			return FunctionNilability{}, fmt.Errorf(
				"nilability field effect on parameter %d cannot be a fact",
				effect.Param,
			)
		}
		fact.FieldEffects = append(
			fact.FieldEffects,
			FieldEffectSummary{
				Param: int8(effect.Param),
				Path: effect.Path,
				State: resultFact(effect.Result),
			},
		)
	}
	for _, demand := range summary.FieldDemands {
		if demand.Param < -1 || demand.Param > 127 {
			return FunctionNilability{}, fmt.Errorf(
				"nilability field demand on parameter %d cannot be a fact",
				demand.Param,
			)
		}
		fact.FieldDemands = append(
			fact.FieldDemands,
			FieldDemandSummary{
				Param: int8(demand.Param),
				Path: demand.Path,
				Demands: uint16(demand.Demands),
			},
		)
	}
	for _, list := range
		[]struct {
			kind ConditionKind
			holds ConditionState
			conditions []Condition
		}{
			{WhenFalse, ConditionNonNil, summary.FalseOnlyIf},
			{WhenTrue, ConditionNonNil, summary.TrueOnlyIf},
			{WhenReturns, ConditionNil, summary.ReturnsOnlyIf},
			{WhenNilError, ConditionNonNil, summary.NilErrorOnlyIf},
			{WhenNilErrorNil, ConditionNil, summary.NilErrorOnlyIf},
			{WhenFalseTrue, ConditionTrue, summary.FalseOnlyIf},
			{WhenFalseFalse, ConditionFalse, summary.FalseOnlyIf},
			{WhenTrueTrue, ConditionTrue, summary.TrueOnlyIf},
			{WhenTrueFalse, ConditionFalse, summary.TrueOnlyIf},
		} {
		for _, condition := range list.conditions {
			if !condition.Inferred {
				continue
			}
			// Several kinds share one list, each for one state; each pass
			// leaves the others' states to them, and any other state fails.
			if condition.Holds != list.holds &&
				sharedState(list.kind, condition.Holds) {
				continue
			}
			if condition.Holds != list.holds ||
				condition.Param < -1 ||
				condition.Param > 127 {
				return FunctionNilability{}, fmt.Errorf(
					"nilability condition on parameter %d cannot be a fact",
					condition.Param,
				)
			}
			fact.Conditions = append(
				fact.Conditions,
				ConditionSummary{Kind: list.kind, Param: int8(condition.Param)},
			)
		}
	}
	if err := fact.validate(); err != nil {
		return FunctionNilability{}, err
	}
	return fact, nil
}

func resultFact(result Result) ResultSummary {
	return ResultSummary{
		State: uint8(result.State),
		Guards: result.Guards,
		Inverted: result.Inverted,
		Params: result.Params,
		ElementParams: result.ElementParams,
		Floor: uint8(result.Floor),
		Reason: uint8(result.Reason),
	}
}

func resultFromFact(result ResultSummary) Result {
	return Result{
		State: ResultState(result.State),
		Guards: result.Guards,
		Inverted: result.Inverted,
		Params: result.Params,
		ElementParams: result.ElementParams,
		Floor: State(result.Floor),
		Reason: Reason(result.Reason),
	}
}

func paramFact(param Param) ParamSummary {
	return ParamSummary{Demands: uint16(param.Demands), Reason: uint8(param.Reason)}
}

// Summary converts the fact back to the summary it was made from.
func (f FunctionNilability) Summary() Summary {
	// A fact holds the conditions of an analysis, so joining it with another
	// variant's intersects them.
	summary := Summary{
		analyzed: true,
		Results: make([]Result, len(f.Results)),
		Receiver: Param{
			Demands: Demands(f.Receiver.Demands),
			Reason: Reason(f.Receiver.Reason),
		},
		Params: make([]Param, len(f.Params)),
		CompleteEffects: f.CompleteEffects,
	}
	if f.MayLeaveNil != 0 {
		summary.MayLeaveNil = paramIndexes(f.MayLeaveNil)
	}
	if f.MayLeaveNilOnError != 0 {
		summary.MayLeaveNilOnError = paramIndexes(f.MayLeaveNilOnError)
	}
	for index, result := range f.Results {
		summary.Results[index] = resultFromFact(result)
	}
	if len(f.Shapes) > 0 {
		summary.Shapes = make([]Shape, len(f.Results))
		for _, entry := range f.Shapes {
			summary.Shapes[entry.Result] = append(
				summary.Shapes[entry.Result],
				ShapeEntry{Path: entry.Path, Result: resultFromFact(entry.State)},
			)
		}
	}
	for index, param := range f.Params {
		summary.Params[index] = Param{
			Demands: Demands(param.Demands),
			Reason: Reason(param.Reason),
		}
	}
	for _, alias := range f.ResultAliases {
		summary.ResultAliases = append(summary.ResultAliases, alias.alias())
	}
	for _, beside := range f.Besides {
		summary.Besides = append(
			summary.Besides,
			Beside{
				Result: int(beside.Result),
				Error: int(beside.Error),
				Sentinel: beside.Sentinel,
			},
		)
	}
	for _, effect := range f.FieldEffects {
		summary.FieldEffects = append(
			summary.FieldEffects,
			FieldEffect{
				Param: int(effect.Param),
				Path: effect.Path,
				Result: resultFromFact(effect.State),
			},
		)
	}
	for _, demand := range f.FieldDemands {
		summary.FieldDemands = append(
			summary.FieldDemands,
			FieldDemand{
				Param: int(demand.Param),
				Path: demand.Path,
				Demands: Demands(demand.Demands),
			},
		)
	}
	for _, condition := range f.Conditions {
		entry := Condition{
			Param: int(condition.Param),
			Holds: ConditionNonNil,
			Inferred: true,
		}
		switch condition.Kind {
		case WhenTrue:
			summary.TrueOnlyIf = append(summary.TrueOnlyIf, entry)
		case WhenFalse:
			summary.FalseOnlyIf = append(summary.FalseOnlyIf, entry)
		case WhenReturns:
			entry.Holds = ConditionNil
			summary.ReturnsOnlyIf = append(summary.ReturnsOnlyIf, entry)
		case WhenNilError:
			summary.NilErrorOnlyIf = append(summary.NilErrorOnlyIf, entry)
		case WhenNilErrorNil:
			entry.Holds = ConditionNil
			summary.NilErrorOnlyIf = append(summary.NilErrorOnlyIf, entry)
		case WhenFalseTrue, WhenFalseFalse:
			entry.Holds = boolHolds(condition.Kind)
			summary.FalseOnlyIf = append(summary.FalseOnlyIf, entry)
		case WhenTrueTrue, WhenTrueFalse:
			entry.Holds = boolHolds(condition.Kind)
			summary.TrueOnlyIf = append(summary.TrueOnlyIf, entry)
		}
	}
	return summary
}

func (f FunctionNilability) validate() error {
	if f.Schema != FactSchema {
		return fmt.Errorf("nilability fact schema %d is not %d", f.Schema, FactSchema)
	}
	for index, result := range f.Results {
		// Only a collection's element entry follows parameters' elements.
		if result.ElementParams != 0 {
			return fmt.Errorf("nilability result %d has element parameters", index)
		}
		if err := f.validateResult(index, result); err != nil {
			return err
		}
	}
	if err := f.validateShapes(); err != nil {
		return err
	}
	return f.validateRest()
}

// validateShapes checks that shape entries name a result, have a valid
// path and a nilable state, and come sorted with at most maxShapePaths a
// result.
func (f FunctionNilability) validateShapes() error {
	count := 0
	for index, entry := range f.Shapes {
		if int(entry.Result) >= len(f.Results) {
			return fmt.Errorf(
				"nilability shape %d names a result the function lacks",
				index,
			)
		}
		if entry.Path.Len == 0 || entry.Path.Len > maxFieldDepth {
			return fmt.Errorf("nilability shape %d has an invalid path", index)
		}
		for step := entry.Path.Len; step < maxFieldDepth; step++ {
			if entry.Path.Fields[step] != 0 {
				return fmt.Errorf("nilability shape %d has an invalid path", index)
			}
		}
		state := ResultState(entry.State.State)
		if entry.State.ElementParams != 0 && entry.Path != elementPath {
			return fmt.Errorf(
				"nilability shape %d has element parameters on a field",
				index,
			)
		}
		elementParams := state == ResultFromParams && entry.Path == elementPath
		if state != ResultNilWithError && state != ResultMayNil && !elementParams {
			return fmt.Errorf("nilability shape %d has state %s", index, state)
		}
		if err := f.validateResult(int(entry.Result), entry.State); err != nil {
			return fmt.Errorf("nilability shape %d: %w", index, err)
		}
		count++
		if index > 0 {
			previous := f.Shapes[index - 1]
			if previous.Result > entry.Result ||
				previous.Result == entry.Result &&
					comparePaths(previous.Path, entry.Path) >= 0 {
				return fmt.Errorf("nilability shapes are not sorted at %d", index)
			}
			if previous.Result != entry.Result {
				count = 1
			}
		}
		if count > maxShapePaths {
			return fmt.Errorf("nilability shape %d exceeds the path limit", index)
		}
	}
	return nil
}

// validateResult checks one result summary of result index.
func (f FunctionNilability) validateResult(index int, result ResultSummary) error {
	{
		state := ResultState(result.State)
		if state > ResultMayNil {
			return fmt.Errorf(
				"nilability result %d has invalid state %d",
				index,
				result.State,
			)
		}
		if Reason(result.Reason) >= maxReason {
			return fmt.Errorf(
				"nilability result %d has invalid reason %d",
				index,
				result.Reason,
			)
		}
		if state == ResultNilWithError {
			own := uint64(1) << index
			if result.Guards == 0 ||
				result.Guards & own != 0 ||
				bits.Len64(result.Guards) > len(f.Results) ||
				result.Guards >> 63 != 0 ||
				bits.OnesCount64(result.Guards) > maxGuards ||
				result.Inverted &^ result.Guards != 0 {
				return fmt.Errorf(
					"nilability result %d has invalid guards %b/%b",
					index,
					result.Guards,
					result.Inverted,
				)
			}
		} else if result.Guards != 0 || result.Inverted != 0 {
			return fmt.Errorf(
				"nilability result %d has a guard but is %s",
				index,
				state,
			)
		}
		if result.ElementParams != 0 {
			highest := 63 - bits.LeadingZeros64(result.ElementParams)
			if state != ResultFromParams && state != ResultNilWithError ||
				highest - 1 >= len(f.Params) {
				return fmt.Errorf(
					"nilability result %d has invalid element parameters",
					index,
				)
			}
		}
		if state == ResultFromParams ||
			(state == ResultNilWithError && result.Params != 0) {
			if state == ResultFromParams &&
				result.Params == 0 &&
				result.ElementParams == 0 {
				return fmt.Errorf(
					"nilability result %d has invalid parameters",
					index,
				)
			}
			if state == ResultFromParams &&
				State(result.Floor) != NonNil &&
				State(result.Floor) != Unknown {
				return fmt.Errorf("nilability result %d has invalid floor", index)
			}
			if state == ResultNilWithError && result.Floor != 0 {
				return fmt.Errorf(
					"nilability result %d has a floor but is %s",
					index,
					state,
				)
			}
			highest := 63 - bits.LeadingZeros64(result.Params)
			if result.Params != 0 && highest - 1 >= len(f.Params) {
				return fmt.Errorf(
					"nilability result %d names a parameter the function lacks",
					index,
				)
			}
		} else if result.Params != 0 || result.Floor != 0 {
			return fmt.Errorf(
				"nilability result %d has parameters but is %s",
				index,
				state,
			)
		}
	}
	return nil
}

// validateRest checks the conditions and parameters.
func (f FunctionNilability) validateRest() error {
	for index, condition := range f.Conditions {
		if int(condition.Param) < -1 || int(condition.Param) >= len(f.Params) {
			return fmt.Errorf(
				"nilability condition %d names a parameter the function lacks",
				index,
			)
		}
		if condition.Kind >= maxConditionKind {
			return fmt.Errorf("nilability condition %d has an invalid kind", index)
		}
		if (condition.Kind == WhenTrue ||
			condition.Kind == WhenFalse ||
			condition.Kind >= WhenFalseTrue) &&
			len(f.Results) == 0 {
			return fmt.Errorf("nilability condition %d needs a bool result", index)
		}
		if (condition.Kind == WhenNilError || condition.Kind == WhenNilErrorNil) &&
			len(f.Results) == 0 {
			return fmt.Errorf("nilability condition %d needs an error result", index)
		}
		if index > 0 {
			previous := f.Conditions[index - 1]
			if previous.Kind > condition.Kind ||
				previous.Kind == condition.Kind &&
					previous.Param >= condition.Param {
				return fmt.Errorf(
					"nilability conditions are not sorted at %d",
					index,
				)
			}
		}
	}
	for index, alias := range f.ResultAliases {
		if int(alias.Result) >= len(f.Results) ||
			int(alias.Param) < -1 ||
			int(alias.Param) >= len(f.Params) {
			return fmt.Errorf(
				"nilability result alias %d names a result or parameter the function lacks",
				index,
			)
		}
		if !canonicalFieldPath(alias.ResultPath) || !canonicalFieldPath(alias.Path) {
			return fmt.Errorf("nilability result alias %d has an invalid path", index)
		}
		if index > 0 {
			previous := f.ResultAliases[index - 1].alias()
			if compareResultAliases(previous, alias.alias()) >= 0 ||
				previous.Result == int(alias.Result) &&
					previous.ResultPath.prefixOf(alias.ResultPath) {
				return fmt.Errorf(
					"nilability result aliases are not sorted, unique and disjoint",
				)
			}
		}
	}
	if len(f.FieldEffects) > maxFieldEffects {
		return fmt.Errorf("nilability fact has %d field effects", len(f.FieldEffects))
	}
	if len(f.Besides) > maxFactBesides {
		return fmt.Errorf("nilability fact has %d sentinel relations", len(f.Besides))
	}
	for index, beside := range f.Besides {
		if int(beside.Result) >= len(f.Results) ||
			int(beside.Error) >= len(f.Results) ||
			beside.Result == beside.Error ||
			beside.Sentinel == "" ||
			strings.Contains(beside.Sentinel, ",") {
			return fmt.Errorf("nilability sentinel relation %d is invalid", index)
		}
		if index > 0 {
			previous := f.Besides[index - 1]
			if compareBesides(
				Beside{
					Result: int(previous.Result),
					Error: int(previous.Error),
					Sentinel: previous.Sentinel,
				},
				Beside{
					Result: int(beside.Result),
					Error: int(beside.Error),
					Sentinel: beside.Sentinel,
				},
			) >=
				0 {
				return fmt.Errorf(
					"nilability sentinel relations are not sorted and unique",
				)
			}
		}
	}
	if len(f.Params) < 63 && f.CompleteEffects >> (len(f.Params) + 1) != 0 {
		return errors.New("nilability complete effects name a parameter the function lacks")
	}
	if len(f.Params) < 63 && f.MayLeaveNil >> (len(f.Params) + 1) != 0 {
		return errors.New("nilability may-leave-nil names a parameter the function lacks")
	}
	if f.MayLeaveNilOnError &^ f.MayLeaveNil != 0 {
		return errors.New(
			"nilability may-leave-nil on error names a parameter outside may-leave-nil",
		)
	}
	for index, effect := range f.FieldEffects {
		if int(effect.Param) < -1 || int(effect.Param) >= len(f.Params) {
			return fmt.Errorf(
				"nilability field effect %d names a parameter the function lacks",
				index,
			)
		}
		if effect.Path.Len == 0 ||
			effect.Path.Len > maxFieldDepth ||
			slices.Contains(effect.Path.Fields[:effect.Path.Len], elementStep) {
			return fmt.Errorf("nilability field effect %d has an invalid path", index)
		}
		state := ResultState(effect.State.State)
		if state == ResultBottom ||
			state == ResultNilWithError ||
			effect.State.Guards != 0 ||
			effect.State.Inverted != 0 ||
			effect.State.ElementParams != 0 {
			return fmt.Errorf("nilability field effect %d has an invalid state", index)
		}
		if err := f.validateResult(0, effect.State); err != nil {
			return fmt.Errorf("nilability field effect %d: %w", index, err)
		}
		if index > 0 {
			previous := f.FieldEffects[index - 1]
			order := compareFieldDemands(
				FieldDemand{Param: int(previous.Param), Path: previous.Path},
				FieldDemand{Param: int(effect.Param), Path: effect.Path},
			)
			if order >= 0 {
				return fmt.Errorf(
					"nilability field effects are not sorted and unique",
				)
			}
		}
	}
	if len(f.FieldDemands) > maxFieldDemands {
		return fmt.Errorf("nilability fact has %d field demands", len(f.FieldDemands))
	}
	for index, demand := range f.FieldDemands {
		if int(demand.Param) < -1 || int(demand.Param) >= len(f.Params) {
			return fmt.Errorf(
				"nilability field demand %d names a parameter the function lacks",
				index,
			)
		}
		if demand.Path.Len == 0 ||
			demand.Path.Len > maxFieldDepth ||
			slices.Contains(demand.Path.Fields[:demand.Path.Len], elementStep) {
			return fmt.Errorf("nilability field demand %d has an invalid path", index)
		}
		if demand.Demands == 0 || demand.Demands &^ validDemands != 0 {
			return fmt.Errorf("nilability field demand %d has invalid demands", index)
		}
		if index > 0 {
			previous := f.FieldDemands[index - 1]
			order := compareFieldDemands(
				FieldDemand{Param: int(previous.Param), Path: previous.Path},
				FieldDemand{Param: int(demand.Param), Path: demand.Path},
			)
			if order >= 0 {
				return fmt.Errorf(
					"nilability field demands are not sorted and unique",
				)
			}
		}
	}
	params := append([]ParamSummary{f.Receiver}, f.Params...)
	for index, param := range params {
		if param.Demands &^ validDemands != 0 {
			return fmt.Errorf("nilability parameter %d has invalid demands", index - 1)
		}
		if Reason(param.Reason) >= maxReason {
			return fmt.Errorf("nilability parameter %d has invalid reason", index - 1)
		}
	}
	return nil
}

const validDemands = uint16(1) << maxSinkKind - 2

// MarshalBinary returns the canonical encoding of the fact.
func (f *FunctionNilability) MarshalBinary() ([]byte, error) {
	if err := f.validate(); err != nil {
		return nil, err
	}
	encoded := []byte{f.Schema}
	encoded = binary.AppendUvarint(encoded, uint64(len(f.Results)))
	for _, result := range f.Results {
		encoded = appendResult(encoded, result)
	}
	encoded = appendParam(encoded, f.Receiver)
	encoded = binary.AppendUvarint(encoded, uint64(len(f.Params)))
	for _, param := range f.Params {
		encoded = appendParam(encoded, param)
	}
	encoded = binary.AppendUvarint(encoded, uint64(len(f.Conditions)))
	for _, condition := range f.Conditions {
		encoded = append(encoded, byte(condition.Kind), byte(condition.Param))
	}
	encoded = binary.AppendUvarint(encoded, uint64(len(f.Shapes)))
	for _, entry := range f.Shapes {
		encoded = append(encoded, entry.Result, entry.Path.Len)
		for _, field := range entry.Path.Fields[:entry.Path.Len] {
			encoded = binary.AppendUvarint(encoded, uint64(field))
		}
		encoded = appendResult(encoded, entry.State)
	}
	encoded = binary.AppendUvarint(encoded, uint64(len(f.FieldDemands)))
	for _, demand := range f.FieldDemands {
		encoded = append(encoded, byte(demand.Param), demand.Path.Len)
		for _, field := range demand.Path.Fields[:demand.Path.Len] {
			encoded = binary.AppendUvarint(encoded, uint64(field))
		}
		encoded = binary.AppendUvarint(encoded, uint64(demand.Demands))
	}
	encoded = binary.AppendUvarint(encoded, uint64(len(f.FieldEffects)))
	for _, effect := range f.FieldEffects {
		encoded = append(encoded, byte(effect.Param), effect.Path.Len)
		for _, field := range effect.Path.Fields[:effect.Path.Len] {
			encoded = binary.AppendUvarint(encoded, uint64(field))
		}
		encoded = appendResult(encoded, effect.State)
	}
	encoded = binary.AppendUvarint(encoded, f.CompleteEffects)
	encoded = binary.AppendUvarint(encoded, uint64(len(f.ResultAliases)))
	for _, alias := range f.ResultAliases {
		encoded = append(encoded, alias.Result)
		encoded = appendPath(encoded, alias.ResultPath)
		encoded = append(encoded, byte(alias.Param))
		encoded = appendPath(encoded, alias.Path)
	}
	encoded = binary.AppendUvarint(encoded, uint64(len(f.Besides)))
	for _, beside := range f.Besides {
		encoded = append(encoded, beside.Result, beside.Error)
		encoded = binary.AppendUvarint(encoded, uint64(len(beside.Sentinel)))
		encoded = append(encoded, beside.Sentinel...)
	}
	encoded = binary.AppendUvarint(encoded, f.MayLeaveNil)
	encoded = binary.AppendUvarint(encoded, f.MayLeaveNilOnError)
	return encoded, nil
}

func appendResult(encoded []byte, result ResultSummary) []byte {
	encoded = append(encoded, result.State)
	encoded = binary.AppendUvarint(encoded, result.Guards)
	encoded = binary.AppendUvarint(encoded, result.Inverted)
	encoded = binary.AppendUvarint(encoded, result.Params)
	encoded = binary.AppendUvarint(encoded, result.ElementParams)
	return append(encoded, result.Floor, result.Reason)
}

func appendParam(encoded []byte, param ParamSummary) []byte {
	encoded = binary.AppendUvarint(encoded, uint64(param.Demands))
	return append(encoded, param.Reason)
}

var errTruncatedFact = errors.New("nilability fact is truncated")

// UnmarshalBinary decodes a canonical encoding and rejects anything else:
// an unknown schema, an invalid field, or trailing bytes.
func (f *FunctionNilability) UnmarshalBinary(data []byte) error {
	reader := factReader{data: data}
	decoded := FunctionNilability{Schema: reader.byte()}
	if reader.err == nil && decoded.Schema != FactSchema {
		return fmt.Errorf("nilability fact schema %d is not %d", decoded.Schema, FactSchema)
	}
	results := reader.count()
	decoded.Results = make([]ResultSummary, 0, results)
	for range results {
		decoded.Results = append(decoded.Results, reader.result())
	}
	decoded.Receiver = reader.param()
	params := reader.count()
	decoded.Params = make([]ParamSummary, 0, params)
	for range params {
		decoded.Params = append(decoded.Params, reader.param())
	}
	conditions := reader.count()
	for range conditions {
		kind := ConditionKind(reader.byte())
		param := int8(reader.byte())
		decoded.Conditions = append(
			decoded.Conditions,
			ConditionSummary{Kind: kind, Param: param},
		)
	}
	shapes := reader.count()
	for range shapes {
		entry := ShapeSummary{Result: reader.byte()}
		entry.Path.Len = reader.byte()
		if entry.Path.Len > maxFieldDepth {
			return fmt.Errorf(
				"nilability shape path of %d fields is too long",
				entry.Path.Len,
			)
		}
		for step := range entry.Path.Len {
			field := reader.uvarint()
			if field > 0xffff {
				return errors.New("nilability fact field index overflow")
			}
			entry.Path.Fields[step] = uint16(field)
		}
		entry.State = reader.result()
		decoded.Shapes = append(decoded.Shapes, entry)
	}
	demands := reader.count()
	for range demands {
		entry := FieldDemandSummary{Param: int8(reader.byte())}
		entry.Path.Len = reader.byte()
		if entry.Path.Len > maxFieldDepth {
			return fmt.Errorf(
				"nilability field demand path of %d fields is too long",
				entry.Path.Len,
			)
		}
		for step := range entry.Path.Len {
			field := reader.uvarint()
			if field > 0xffff {
				return errors.New("nilability fact field index overflow")
			}
			entry.Path.Fields[step] = uint16(field)
		}
		kinds := reader.uvarint()
		if kinds > 0xffff {
			return errors.New("nilability fact demand overflow")
		}
		entry.Demands = uint16(kinds)
		decoded.FieldDemands = append(decoded.FieldDemands, entry)
	}
	effects := reader.count()
	for range effects {
		entry := FieldEffectSummary{Param: int8(reader.byte())}
		entry.Path.Len = reader.byte()
		if entry.Path.Len > maxFieldDepth {
			return fmt.Errorf(
				"nilability field effect path of %d fields is too long",
				entry.Path.Len,
			)
		}
		for step := range entry.Path.Len {
			field := reader.uvarint()
			if field > 0xffff {
				return errors.New("nilability fact field index overflow")
			}
			entry.Path.Fields[step] = uint16(field)
		}
		entry.State = reader.result()
		decoded.FieldEffects = append(decoded.FieldEffects, entry)
	}
	decoded.CompleteEffects = reader.uvarint()
	aliases := reader.count()
	for range aliases {
		entry := ResultAliasSummary{Result: reader.byte()}
		if err := reader.path(&entry.ResultPath); err != nil {
			return err
		}
		entry.Param = int8(reader.byte())
		if err := reader.path(&entry.Path); err != nil {
			return err
		}
		decoded.ResultAliases = append(decoded.ResultAliases, entry)
	}
	besides := reader.count()
	for range besides {
		entry := BesideSummary{Result: reader.byte(), Error: reader.byte()}
		length := reader.count()
		if reader.err == nil {
			entry.Sentinel = string(reader.data[reader.offset:reader.offset + length])
			reader.offset += length
		}
		decoded.Besides = append(decoded.Besides, entry)
	}
	decoded.MayLeaveNil = reader.uvarint()
	decoded.MayLeaveNilOnError = reader.uvarint()
	if reader.err != nil {
		return reader.err
	}
	if reader.offset != len(data) {
		return fmt.Errorf(
			"nilability fact has %d trailing bytes",
			len(data) - reader.offset,
		)
	}
	if err := decoded.validate(); err != nil {
		return err
	}
	canonical, err := decoded.MarshalBinary()
	if err != nil {
		return err
	}
	if !slices.Equal(canonical, data) {
		return errors.New("nilability fact is not canonically encoded")
	}
	*f = decoded
	return nil
}

type factReader struct {
	data []byte
	offset int
	err error
}

func (r *factReader) byte() byte {
	if r.err != nil {
		return 0
	}
	if r.offset >= len(r.data) {
		r.err = errTruncatedFact
		return 0
	}
	value := r.data[r.offset]
	r.offset++
	return value
}

func (r *factReader) uvarint() uint64 {
	if r.err != nil {
		return 0
	}
	value, size := binary.Uvarint(r.data[r.offset:])
	if size <= 0 {
		r.err = errTruncatedFact
		return 0
	}
	r.offset += size
	return value
}

// count reads a length and bounds it by the bytes left. Every counted element
// takes at least one byte, so a corrupt length allocates at most a fixed
// multiple of the input size.
func (r *factReader) count() int {
	value := r.uvarint()
	if r.err == nil && value > uint64(len(r.data) - r.offset) {
		r.err = errTruncatedFact
		return 0
	}
	return int(value)
}

func (r *factReader) result() ResultSummary {
	result := ResultSummary{State: r.byte()}
	result.Guards = r.uvarint()
	result.Inverted = r.uvarint()
	result.Params = r.uvarint()
	result.ElementParams = r.uvarint()
	result.Floor = r.byte()
	result.Reason = r.byte()
	return result
}

func (r *factReader) param() ParamSummary {
	demands := r.uvarint()
	if r.err == nil && demands > 0xffff {
		r.err = errors.New("nilability fact demands overflow")
	}
	return ParamSummary{Demands: uint16(demands), Reason: r.byte()}
}

// canonicalFieldPath reports whether a path a fact names fits, has no
// element step and leaves its unused steps zero.
func canonicalFieldPath(path FieldPath) bool {
	if path.Len > maxFieldDepth || slices.Contains(path.Fields[:path.Len], elementStep) {
		return false
	}
	for step := path.Len; step < maxFieldDepth; step++ {
		if path.Fields[step] != 0 {
			return false
		}
	}
	return true
}

// appendPath appends a path's length and fields.
func appendPath(encoded []byte, path FieldPath) []byte {
	encoded = append(encoded, path.Len)
	for _, field := range path.Fields[:path.Len] {
		encoded = binary.AppendUvarint(encoded, uint64(field))
	}
	return encoded
}

// path reads a path's length and fields.
func (r *factReader) path(path *FieldPath) error {
	path.Len = r.byte()
	if path.Len > maxFieldDepth {
		return fmt.Errorf("nilability fact path of %d fields is too long", path.Len)
	}
	for step := range path.Len {
		field := r.uvarint()
		if field > 0xffff {
			return errors.New("nilability fact field index overflow")
		}
		path.Fields[step] = uint16(field)
	}
	return nil
}

// sharedState reports whether a condition of state holds belongs to
// another kind that reads the same summary list as kind.
func sharedState(kind ConditionKind, holds ConditionState) bool {
	switch kind {
	case WhenNilError, WhenNilErrorNil:
		return holds == ConditionNil || holds == ConditionNonNil
	case WhenTrue, WhenFalse, WhenTrueTrue, WhenTrueFalse, WhenFalseTrue, WhenFalseFalse:
		return holds == ConditionNonNil || holds == ConditionTrue || holds == ConditionFalse
	}
	return false
}

// boolHolds is the state a bool parameter condition kind gives.
func boolHolds(kind ConditionKind) ConditionState {
	if kind == WhenTrueTrue || kind == WhenFalseTrue {
		return ConditionTrue
	}
	return ConditionFalse
}
